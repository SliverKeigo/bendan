package learning

import (
	"cmp"
	"context"
	"log"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sxyazi/bendan/platform"
)

const (
	contextWindowSeconds    = 3600
	recentContextLimit      = 5
	minSpeakDayMessages     = 30
	speakTickInterval       = 3 * time.Minute
	pruneTickInterval       = time.Hour
	maxLearnPlainRunes      = 150
	maxLearnLines           = 4
	memeRepeatThreshold     = 2
	memeReplyProbability    = 0.20
	memeReplyCooldownSec    = 90
	memeSpeakProbability    = 0.30
	memePopularMinHits      = 3
	popularMemePoolLimit    = 50
	maxPopularMemeWeight    = 20
)

// System replies that must never be learned or treated as bannable corpus items.
var (
	NoPermissionWords = []string{"Bendan 就喜欢说这个，哼！", "你管得着 Bendan 吗！"}
	EnableWords       = []string{"Bendan 会尝试学你们说怪话！", "好的呢，让 Bendan 学学你们的说话方式~"}
	DisableWords      = []string{"好好好，Bendan 不学说话就是了！", "果面呐噻，Bendan 以后不学了..."}
	SorryWords        = []string{"Bendan 知道错了...达咩！", "Bendan 不会再这么说了...", "果面呐噻，Bendan 说错话了..."}
	DoubtWords        = []string{"Bendan 有说什么奇怪的话吗？"}
	BreakRepeatWords  = []string{"打断复读", "打断！"}
)

func isSystemPhrase(s string) bool {
	return slices.Contains(NoPermissionWords, s) ||
		slices.Contains(EnableWords, s) ||
		slices.Contains(DisableWords, s) ||
		slices.Contains(SorryWords, s) ||
		slices.Contains(DoubtWords, s) ||
		slices.Contains(BreakRepeatWords, s)
}

// Observation carries the normalized, recorded incoming group message for follow-up reply selection.
type Observation struct {
	Message    ChatMessage
	GlobalCfg  GlobalConfig
	GroupCfg   GroupConfig
	TargetsBot bool
	IsRepeat   bool
}

// Engine orchestrates learning, repeat/break-repeat, proactive warm-up speaking,
// blacklist moderation, and media caching.
type Engine struct {
	store    Store
	media    *MediaStore
	tok      *Tokenizer
	isHushed func(chatID string) bool
	now      func() time.Time

	cfgMu     sync.RWMutex
	globalCfg GlobalConfig
	groupCfgs map[string]GroupConfig

	memeMu        sync.Mutex
	lastMemeReply map[string]int64
}

// NewEngine constructs a learning Engine and loads initial global configuration.
func NewEngine(ctx context.Context, store Store, media *MediaStore, tok *Tokenizer, isHushed func(string) bool) (*Engine, error) {
	globalCfg, err := store.GetGlobalConfig(ctx)
	if err != nil {
		globalCfg = DefaultGlobalConfig()
	}
	globalCfg.Normalize()
	if tok != nil && len(globalCfg.Dictionary) > 0 {
		_ = tok.SetCustomDict(globalCfg.Dictionary)
	}
	return &Engine{
		store:         store,
		media:         media,
		tok:           tok,
		isHushed:      isHushed,
		now:           time.Now,
		globalCfg:     globalCfg,
		groupCfgs:     make(map[string]GroupConfig),
		lastMemeReply: make(map[string]int64),
	}, nil
}

// Store exposes the backing store for admin commands and Web UI queries.
func (e *Engine) Store() Store { return e.store }

// Media exposes the local mounted media cache.
func (e *Engine) Media() *MediaStore { return e.media }

// GlobalConfig returns a copy of the active global configuration.
func (e *Engine) GlobalConfig() GlobalConfig {
	e.cfgMu.RLock()
	cfg := e.globalCfg
	cfg.BanWords = slices.Clone(cfg.BanWords)
	cfg.BanUsers = slices.Clone(cfg.BanUsers)
	cfg.Dictionary = slices.Clone(cfg.Dictionary)
	e.cfgMu.RUnlock()
	return cfg
}

// UpdateGlobalConfig persists and hot-applies updated global settings.
func (e *Engine) UpdateGlobalConfig(ctx context.Context, cfg GlobalConfig) error {
	cfg.Normalize()
	if err := e.store.SaveGlobalConfig(ctx, cfg); err != nil {
		return err
	}
	if err := e.store.CapLearnCounts(ctx, cfg.LearnMaxCount); err != nil {
		log.Printf("learning cap learn counts failed: %v", err)
	}
	if e.tok != nil {
		if err := e.tok.SetCustomDict(cfg.Dictionary); err != nil {
			log.Printf("learning reload custom dict failed: %v", err)
		}
	}
	e.cfgMu.Lock()
	e.globalCfg = cfg
	e.globalCfg.BanWords = slices.Clone(cfg.BanWords)
	e.globalCfg.BanUsers = slices.Clone(cfg.BanUsers)
	e.globalCfg.Dictionary = slices.Clone(cfg.Dictionary)
	e.cfgMu.Unlock()
	return nil
}

// GroupConfig returns the active per-group configuration (loading from store on first access).
func (e *Engine) GroupConfig(ctx context.Context, groupID string) GroupConfig {
	e.cfgMu.RLock()
	cfg, ok := e.groupCfgs[groupID]
	e.cfgMu.RUnlock()
	if ok {
		cfg.BanWords = slices.Clone(cfg.BanWords)
		cfg.BanUsers = slices.Clone(cfg.BanUsers)
		cfg.AnswerThresholdWeights = slices.Clone(cfg.AnswerThresholdWeights)
		return cfg
	}

	loaded, err := e.store.GetGroupConfig(ctx, groupID)
	if err != nil {
		loaded = DefaultGroupConfig(groupID)
	}
	loaded.GroupID = groupID
	loaded.Normalize()

	e.cfgMu.Lock()
	e.groupCfgs[groupID] = loaded
	e.cfgMu.Unlock()
	return loaded
}

// UpdateGroupConfig persists and hot-applies updated per-group settings.
func (e *Engine) UpdateGroupConfig(ctx context.Context, cfg GroupConfig) error {
	cfg.Normalize()
	if err := e.store.SaveGroupConfig(ctx, cfg); err != nil {
		return err
	}
	cp := cfg
	cp.BanWords = slices.Clone(cfg.BanWords)
	cp.BanUsers = slices.Clone(cfg.BanUsers)
	cp.AnswerThresholdWeights = slices.Clone(cfg.AnswerThresholdWeights)
	e.cfgMu.Lock()
	e.groupCfgs[cfg.GroupID] = cp
	e.cfgMu.Unlock()
	return nil
}

// SetGroupEnable toggles learning for a single group.
func (e *Engine) SetGroupEnable(ctx context.Context, groupID string, enabled bool) error {
	cfg := e.GroupConfig(ctx, groupID)
	cfg.Enable = enabled
	return e.UpdateGroupConfig(ctx, cfg)
}

func combineStringSets(a, b []string) map[string]struct{} {
	set := make(map[string]struct{}, len(a)+len(b))
	for _, s := range a {
		if s != "" {
			set[s] = struct{}{}
		}
	}
	for _, s := range b {
		if s != "" {
			set[s] = struct{}{}
		}
	}
	return set
}

func isBotCommandText(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	switch s[0] {
	case '/', '%', '*', '#':
		return true
	case '!', '.':
		if len(s) >= 2 {
			c := s[1]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				return true
			}
		}
	}
	return false
}

func isAllowedCanonical(canonical string, banWords []string) bool {
	if canonical == "" {
		return false
	}
	if strings.HasPrefix(canonical, "&#91;") && strings.HasSuffix(canonical, "&#93;") {
		return false
	}
	if strings.Contains(canonical, "@@") || strings.Contains(canonical, "-----") {
		return false
	}
	if isBotCommandText(canonical) {
		return false
	}
	if strings.Count(canonical, "\n")+1 > maxLearnLines {
		return false
	}
	plain := canonical
	if HasMediaTokens(canonical) {
		plain = stripMediaTokens(canonical)
	}
	if utf8.RuneCountInString(plain) > maxLearnPlainRunes {
		return false
	}
	for _, cq := range [...]string{"[CQ:xml", "[CQ:json", "[CQ:at", "[CQ:video", "[CQ:record", "[CQ:share", "[CQ:forward"} {
		if strings.Contains(canonical, cq) {
			return false
		}
	}
	for _, w := range banWords {
		if w != "" && strings.Contains(canonical, w) {
			return false
		}
	}
	return true
}

func sharesKeyword(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

// Observe records an eligible group message and updates learned context->answer
// pairs. It is intentionally safe to invoke even when the chat is hushed so the
// bot keeps learning silently while silenced.
func (e *Engine) Observe(ctx context.Context, msg *platform.Message, botID string, targetsBot bool) (*Observation, error) {
	if e == nil || msg == nil || msg.Chat.Kind != "group" || msg.Chat.ID == "" {
		return nil, nil
	}
	if msg.IsBot || (botID != "" && msg.Sender.ID == botID) {
		return nil, nil
	}

	globalCfg := e.GlobalConfig()
	groupCfg := e.GroupConfig(ctx, msg.Chat.ID)
	if !globalCfg.TotalEnable || !groupCfg.Enable {
		return nil, nil
	}

	// Never learn bot/admin command prefixes.
	if isBotCommandText(msg.Text) {
		return nil, nil
	}

	banUsers := combineStringSets(globalCfg.BanUsers, groupCfg.BanUsers)
	if _, banned := banUsers[msg.Sender.ID]; banned {
		return nil, nil
	}

	canonical, plainText, isPureText, ok := BuildCanonical(ctx, msg, e.media)
	if !ok {
		return nil, nil
	}
	banWords := append(slices.Clone(globalCfg.BanWords), groupCfg.BanWords...)
	if !isAllowedCanonical(canonical, banWords) {
		return nil, nil
	}

	keywords, keywordSet := ComputeKeywords(canonical, plainText, isPureText, e.tok, globalCfg.KeywordsSize)
	if banned, err := e.store.IsBlacklisted(ctx, keywords, msg.Chat.ID); err != nil || banned {
		return nil, err
	}

	ts := msg.Timestamp
	if ts <= 0 {
		ts = e.now().Unix()
	}

	cur := ChatMessage{
		GroupID:    msg.Chat.ID,
		UserID:     msg.Sender.ID,
		MessageID:  msg.ID,
		Canonical:  canonical,
		PlainText:  plainText,
		Keywords:   keywords,
		KeywordSet: keywordSet,
		IsPureText: isPureText,
		Timestamp:  ts,
	}

	isRepeat := false
	isAllowedMsg := func(candidate *ChatMessage) bool {
		if candidate == nil {
			return false
		}
		if _, banned := banUsers[candidate.UserID]; banned {
			return false
		}
		if !isAllowedCanonical(candidate.Canonical, banWords) {
			return false
		}
		bl, err := e.store.IsBlacklisted(ctx, candidate.Keywords, msg.Chat.ID)
		return err == nil && !bl
	}

	// Link current message to the most relevant prior message before saving cur.
	if msg.ReplyTo != nil && msg.ReplyTo.ID != "" {
		replied, err := e.store.FindMessageByMessageID(ctx, msg.Chat.ID, msg.ReplyTo.ID)
		if err == nil && isAllowedMsg(replied) {
			_, _ = e.store.UpsertLearningPair(ctx, replied.Keywords, cur.Keywords, msg.Chat.ID, cur.Canonical, ts, globalCfg.LearnMaxCount, MaxAnswerVariants)
		}
	} else {
		recent, err := e.store.ListRecentGroupMessages(ctx, msg.Chat.ID, ts-contextWindowSeconds, recentContextLimit)
		if err == nil && len(recent) > 0 {
			if recent[0].Canonical == cur.Canonical {
				isRepeat = true
			} else {
				var target *ChatMessage
				for i := range recent {
					cand := &recent[i]
					if sharesKeyword(cur.KeywordSet, cand.KeywordSet) &&
						!slices.Equal(cur.KeywordSet, cand.KeywordSet) &&
						isAllowedMsg(cand) {
						target = cand
						break
					}
				}
				if target == nil && isAllowedMsg(&recent[0]) {
					target = &recent[0]
				}
				if target != nil {
					_, _ = e.store.UpsertLearningPair(ctx, target.Keywords, cur.Keywords, msg.Chat.ID, cur.Canonical, ts, globalCfg.LearnMaxCount, MaxAnswerVariants)
				}
			}
		}
	}

	if err := e.store.SaveMessage(ctx, cur); err != nil {
		return nil, err
	}

	return &Observation{
		Message:    cur,
		GlobalCfg:  globalCfg,
		GroupCfg:   groupCfg,
		TargetsBot: targetsBot,
		IsRepeat:   isRepeat,
	}, nil
}

// DecideRepeat checks whether an observed repeated message should trigger group
// repeat or break-repeat. Must only be called when the group is NOT hushed.
func (e *Engine) DecideRepeat(ctx context.Context, obs *Observation, botID string) (replyCanonical, handler string, ok bool) {
	if e == nil || obs == nil || !obs.IsRepeat {
		return "", "", false
	}
	cur := obs.Message
	cfg := obs.GroupCfg
	if cur.IsPureText && utf8.RuneCountInString(cur.PlainText) <= 1 {
		return "", "", false
	}
	threshold := cfg.RepeatThreshold
	if isPureMemeCanonical(cur.Canonical) && threshold > memeRepeatThreshold {
		threshold = memeRepeatThreshold
	}
	since := cur.Timestamp - contextWindowSeconds
	alreadyRepeated, err := e.store.HasBotSentRecently(ctx, cur.GroupID, botID, cur.Canonical, since, threshold+5)
	if err != nil || alreadyRepeated {
		return "", "", false
	}
	recent, err := e.store.ListRecentGroupMessages(ctx, cur.GroupID, since, threshold)
	if err != nil || len(recent) < threshold {
		return "", "", false
	}
	distinctOther := false
	for _, m := range recent {
		if m.Canonical != cur.Canonical {
			return "", "", false
		}
		if m.UserID != cur.UserID {
			distinctOther = true
		}
	}
	if !distinctOther {
		return "", "", false
	}
	if rand.Float64() < cfg.BreakProbability {
		return BreakRepeatWords[rand.IntN(len(BreakRepeatWords))], "learning_break", true
	}
	return cur.Canonical, "learning_repeat", true
}

// DecideReply selects a learned reply from the context->answer graph using
// weighted probabilistic sampling. Must only be called when the group is NOT hushed.
func (e *Engine) DecideReply(ctx context.Context, obs *Observation) (replyCanonical string, ok bool) {
	if e == nil || obs == nil || obs.IsRepeat {
		return "", false
	}
	cur := obs.Message
	cfg := obs.GroupCfg
	globalCfg := obs.GlobalCfg

	if cur.IsPureText && utf8.RuneCountInString(cur.PlainText) <= 1 {
		return "", false
	}

	banWords := append(slices.Clone(globalCfg.BanWords), cfg.BanWords...)

	ctxNode, err := e.store.FindContext(ctx, cur.Keywords)
	if err == nil && ctxNode != nil {
		answerThreshold := 1
		crossThreshold := 1
		if !obs.TargetsBot {
			answerThreshold = pickWeightedThreshold(cfg.AnswerThreshold, cfg.AnswerThresholdWeights)
			if len(cur.KeywordSet) >= globalCfg.KeywordsSize && answerThreshold > 1 {
				answerThreshold--
			}
			crossThreshold = globalCfg.CrossGroupThreshold
		}

		candidates, err := e.store.ListCandidateAnswers(ctx, ctxNode.ID, cur.GroupID, answerThreshold, crossThreshold)
		if err == nil && len(candidates) > 0 {
			filtered := make([]ChatAnswer, 0, len(candidates))
			for _, cand := range candidates {
				if len(cand.Messages) == 0 {
					continue
				}
				if !isAllowedCanonical(cand.Messages[0], banWords) {
					continue
				}
				if banned, err := e.store.IsBlacklisted(ctx, cand.Keywords, cur.GroupID); err != nil || banned {
					continue
				}
				filtered = append(filtered, cand)
			}
			if len(filtered) > 0 {
				if chosen, picked := weightedSelectAnswer(filtered, obs.TargetsBot); picked {
					if msg, ok := e.pickSendableVariant(chosen.Messages, banWords); ok {
						return msg, true
					}
				}
			}
		}
	}

	if strings.Contains(cur.Canonical, "[meme:") {
		return e.decideMemeBattleReply(ctx, obs, ctxNode, banWords)
	}
	return "", false
}

func isPureMemeCanonical(s string) bool {
	return strings.HasPrefix(s, "[meme:") && strings.HasSuffix(s, "]") && stripMediaTokens(s) == ""
}

func (e *Engine) isMemeReplyCoolingDown(groupID string, nowUnix int64) bool {
	e.memeMu.Lock()
	defer e.memeMu.Unlock()
	last, ok := e.lastMemeReply[groupID]
	return ok && nowUnix-last < memeReplyCooldownSec
}

func (e *Engine) markMemeReply(groupID string, nowUnix int64) {
	e.memeMu.Lock()
	e.lastMemeReply[groupID] = nowUnix
	e.memeMu.Unlock()
}

func (e *Engine) decideMemeBattleReply(ctx context.Context, obs *Observation, ctxNode *ChatContext, banWords []string) (string, bool) {
	cur := obs.Message
	nowUnix := e.now().Unix()
	if !obs.TargetsBot {
		if e.isMemeReplyCoolingDown(cur.GroupID, nowUnix) {
			return "", false
		}
		if rand.Float64() >= memeReplyProbability {
			return "", false
		}
	} else if rand.Float64() >= 0.5 {
		return "", false
	}

	var preferred map[string]struct{}
	if ctxNode != nil {
		if paired, err := e.store.ListCandidateAnswers(ctx, ctxNode.ID, cur.GroupID, 1, obs.GlobalCfg.CrossGroupThreshold); err == nil && len(paired) > 0 {
			preferred = make(map[string]struct{}, len(paired))
			for _, a := range paired {
				if isPureMemeCanonical(a.Keywords) {
					preferred[a.Keywords] = struct{}{}
				}
			}
		}
	}

	msg, ok := e.pickPopularMeme(ctx, cur.GroupID, cur.Canonical, preferred, banWords)
	if !ok {
		return "", false
	}
	if !obs.TargetsBot {
		e.markMemeReply(cur.GroupID, nowUnix)
	}
	return msg, true
}

func (e *Engine) pickPopularMeme(ctx context.Context, groupID, excludeCanonical string, preferred map[string]struct{}, banWords []string) (string, bool) {
	popular, err := e.store.ListPopularMemes(ctx, groupID, memePopularMinHits, popularMemePoolLimit)
	if err != nil || len(popular) == 0 {
		return "", false
	}
	filtered := make([]ChatAnswer, 0, len(popular))
	for _, cand := range popular {
		if !isPureMemeCanonical(cand.Keywords) || cand.Keywords == excludeCanonical {
			continue
		}
		if !isAllowedCanonical(cand.Keywords, banWords) {
			continue
		}
		if banned, err := e.store.IsBlacklisted(ctx, cand.Keywords, groupID); err != nil || banned {
			continue
		}
		if _, ok := e.pickSendableVariant([]string{cand.Keywords}, banWords); !ok {
			continue
		}
		filtered = append(filtered, cand)
	}
	if len(filtered) == 0 {
		return "", false
	}
	if len(preferred) > 0 {
		matched := make([]ChatAnswer, 0, len(filtered))
		for _, cand := range filtered {
			if _, ok := preferred[cand.Keywords]; ok {
				matched = append(matched, cand)
			}
		}
		if len(matched) > 0 {
			filtered = matched
		}
	}
	chosen, ok := weightedPickPopularMeme(filtered)
	if !ok {
		return "", false
	}
	return chosen.Keywords, true
}

func weightedPickPopularMeme(candidates []ChatAnswer) (ChatAnswer, bool) {
	if len(candidates) == 0 {
		return ChatAnswer{}, false
	}
	total := 0
	weights := make([]int, len(candidates))
	for i, c := range candidates {
		w := min(max(c.Count, 1), maxPopularMemeWeight)
		weights[i] = w
		total += w
	}
	r := rand.IntN(total)
	acc := 0
	for i, w := range weights {
		acc += w
		if r < acc {
			return candidates[i], true
		}
	}
	return candidates[0], true
}

func pickWeightedThreshold(base int, weights []int) int {
	if base <= 1 || len(weights) == 0 {
		return max(base, 1)
	}
	start := base - len(weights) + 1
	total := 0
	for _, w := range weights {
		if w > 0 {
			total += w
		}
	}
	if total <= 0 {
		return max(base, 1)
	}
	r := rand.IntN(total)
	acc := 0
	for i, w := range weights {
		if w <= 0 {
			continue
		}
		acc += w
		if r < acc {
			return max(start+i, 1)
		}
	}
	return max(base, 1)
}

func weightedSelectAnswer(candidates []ChatAnswer, targetsBot bool) (ChatAnswer, bool) {
	sumCount := 0.0
	for _, c := range candidates {
		sumCount += float64(max(c.Count, 1))
	}
	if sumCount <= 0 {
		return ChatAnswer{}, false
	}

	weights := make([]float64, len(candidates))
	totalProb := 0.0
	for i, c := range candidates {
		cnt := float64(max(c.Count, 1))
		// Fix upstream bug: when count==1 (e.g. direct @bot mention), 1 - 1/1 == 0
		// previously prevented replying at all.
		confidence := 1.0 - 1.0/cnt
		if cnt == 1 && targetsBot {
			confidence = 0.5
		}
		p := (cnt / sumCount) * confidence
		weights[i] = p
		totalProb += p
	}

	silentProb := max(1.0-totalProb, 0.0)
	draw := rand.Float64() * (totalProb + silentProb)
	acc := 0.0
	for i, p := range weights {
		acc += p
		if draw < acc {
			return candidates[i], true
		}
	}
	return ChatAnswer{}, false
}

func (e *Engine) pickSendableVariant(variants, banWords []string) (string, bool) {
	if len(variants) == 0 {
		return "", false
	}
	perm := rand.Perm(len(variants))
	for _, idx := range perm {
		v := variants[idx]
		if !isAllowedCanonical(v, banWords) {
			continue
		}
		if HasMediaTokens(v) {
			if _, err := BuildOutgoingSegments(v, e.media); err != nil {
				continue
			}
		}
		return v, true
	}
	return "", false
}

// RecordBotSent logs a bot-sent learning/repeat/speak message so ban, repeat
// cooldown, and proactive speak-up stay accurate.
func (e *Engine) RecordBotSent(ctx context.Context, groupID, botID, messageID, canonical string) {
	if e == nil || groupID == "" || canonical == "" {
		return
	}
	globalCfg := e.GlobalConfig()
	isPureText := !HasMediaTokens(canonical)
	plainText := canonical
	if !isPureText {
		plainText = stripMediaTokens(canonical)
	}
	keywords, kwSet := ComputeKeywords(canonical, plainText, isPureText, e.tok, globalCfg.KeywordsSize)
	_ = e.store.SaveMessage(ctx, ChatMessage{
		GroupID:    groupID,
		UserID:     botID,
		MessageID:  messageID,
		Canonical:  canonical,
		PlainText:  plainText,
		Keywords:   keywords,
		KeywordSet: kwSet,
		IsPureText: isPureText,
		Timestamp:  e.now().Unix(),
	})
}

func stripMediaTokens(canonical string) string {
	var b strings.Builder
	rest := canonical
	for rest != "" {
		idx := strings.Index(rest, "[meme:")
		if faceIdx := strings.Index(rest, "[face:"); faceIdx >= 0 && (idx < 0 || faceIdx < idx) {
			idx = faceIdx
		}
		if idx < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:idx])
		end := strings.IndexByte(rest[idx:], ']')
		if end < 0 {
			break
		}
		rest = rest[idx+end+1:]
	}
	return strings.TrimSpace(b.String())
}

// BanFromMessage bans the keywords of either a specific replied message ID or
// the bot's most recent message in groupID.
func (e *Engine) BanFromMessage(ctx context.Context, groupID, botID, replyMessageID string) (keywords, targetMsgID string, globalPromoted, found bool, err error) {
	if e == nil {
		return "", "", false, false, nil
	}
	var target *ChatMessage
	if replyMessageID != "" {
		target, err = e.store.FindMessageByMessageID(ctx, groupID, replyMessageID)
	} else {
		target, err = e.store.FindLatestBotMessage(ctx, groupID, botID)
	}
	if err != nil || target == nil || isSystemPhrase(target.Canonical) {
		return "", "", false, false, err
	}
	globalPromoted, err = e.store.BanKeywords(ctx, target.Keywords, groupID, false, e.now().Unix())
	if err != nil {
		return "", "", false, false, err
	}
	return target.Keywords, target.MessageID, globalPromoted, true, nil
}

// BanKeyword explicitly bans a keyword/phrase in a group (or globally).
func (e *Engine) BanKeyword(ctx context.Context, keywords, groupID string, forceGlobal bool) (bool, error) {
	return e.store.BanKeywords(ctx, strings.TrimSpace(keywords), groupID, forceGlobal, e.now().Unix())
}

// UnbanKeyword removes a keyword from the blacklist.
func (e *Engine) UnbanKeyword(ctx context.Context, keywords string) (bool, error) {
	return e.store.UnbanKeywords(ctx, strings.TrimSpace(keywords))
}

// PlanSpeak evaluates active groups and returns a proactive warm-up speaking plan
// if any eligible, un-hushed group has been silent long enough.
func (e *Engine) PlanSpeak(ctx context.Context, botID string) (groupID string, messages []string, pokeUserID string, ok bool) {
	if e == nil {
		return "", nil, "", false
	}
	globalCfg := e.GlobalConfig()
	if !globalCfg.TotalEnable {
		return "", nil, "", false
	}

	now := e.now()
	nowUnix := now.Unix()
	todayUnix := startOfDayUnix(now)

	byGroup, err := e.store.ListMessagesSince(ctx, todayUnix, minSpeakDayMessages)
	if err != nil || len(byGroup) == 0 {
		return "", nil, "", false
	}

	type groupActivity struct {
		groupID  string
		messages []ChatMessage // sorted newest first
		rate     float64
	}
	ranked := make([]groupActivity, 0, len(byGroup))
	for gid, msgs := range byGroup {
		if len(msgs) < minSpeakDayMessages {
			continue
		}
		// Fix upstream division-by-zero bug when all timestamps are identical.
		duration := msgs[0].Timestamp - msgs[len(msgs)-1].Timestamp
		if duration < 1 {
			duration = 1
		}
		ranked = append(ranked, groupActivity{
			groupID:  gid,
			messages: msgs,
			rate:     float64(len(msgs)) / float64(duration),
		})
	}
	slices.SortFunc(ranked, func(a, b groupActivity) int {
		if c := cmp.Compare(b.rate, a.rate); c != 0 {
			return c
		}
		return cmp.Compare(a.groupID, b.groupID)
	})

	for _, ga := range ranked {
		gid := ga.groupID
		if e.isHushed != nil && e.isHushed(gid) {
			continue
		}
		cfg := e.GroupConfig(ctx, gid)
		if !cfg.Enable || !cfg.SpeakEnable {
			continue
		}

		newest := ga.messages[0]
		oldest := ga.messages[len(ga.messages)-1]
		lastBotCanonical := ""
		if botID != "" {
			if lastBot, err := e.store.FindLatestBotMessage(ctx, gid, botID); err == nil && lastBot != nil {
				if lastBot.Timestamp >= newest.Timestamp {
					continue
				}
				if nowUnix-lastBot.Timestamp < int64(cfg.SpeakMinInterval) {
					continue
				}
				lastBotCanonical = lastBot.Canonical
			}
		}

		duration := max(newest.Timestamp-oldest.Timestamp, int64(1))
		avgInterval := float64(duration) / float64(len(ga.messages))
		silentTime := float64(nowUnix - newest.Timestamp)
		if silentTime < avgInterval*float64(cfg.SpeakThreshold) {
			continue
		}

		banWords := append(slices.Clone(globalCfg.BanWords), cfg.BanWords...)
		speakList := make([]string, 0, cfg.SpeakContinuouslyMaxLen)
		contexts, err := e.store.ListSpeakContexts(ctx, cfg.AnswerThreshold, 100)
		if err == nil && len(contexts) > 0 {
			rand.Shuffle(len(contexts), func(i, j int) { contexts[i], contexts[j] = contexts[j], contexts[i] })
			for _, c := range contexts {
				if len(speakList) > 0 && rand.Float64() >= cfg.SpeakContinuouslyProbability {
					break
				}
				if len(speakList) >= cfg.SpeakContinuouslyMaxLen {
					break
				}
				answers, err := e.store.ListGroupAnswersForContext(ctx, c.ID, gid, cfg.AnswerThreshold)
				if err != nil || len(answers) == 0 {
					continue
				}
				chosen, ok := pickSpeakAnswer(answers, todayUnix)
				if !ok {
					continue
				}
				if banned, err := e.store.IsBlacklisted(ctx, chosen.Keywords, gid); err != nil || banned {
					continue
				}
				text, ok := e.pickSendableVariant(chosen.Messages, banWords)
				if !ok || (!HasMediaTokens(text) && utf8.RuneCountInString(text) < 2) {
					continue
				}
				speakList = append(speakList, text)

				// Optional follow-up chain along learned context->answer edges.
				follow := chosen
				for len(speakList) < cfg.SpeakContinuouslyMaxLen && rand.Float64() < cfg.SpeakContinuouslyProbability {
					nextCtx, err := e.store.FindContext(ctx, follow.Keywords)
					if err != nil || nextCtx == nil {
						break
					}
					nextAnswers, err := e.store.ListGroupAnswersForContext(ctx, nextCtx.ID, gid, cfg.AnswerThreshold)
					if err != nil || len(nextAnswers) == 0 {
						break
					}
					nextChosen, ok := pickSpeakAnswer(nextAnswers, todayUnix)
					if !ok {
						break
					}
					if banned, err := e.store.IsBlacklisted(ctx, nextChosen.Keywords, gid); err != nil || banned {
						break
					}
					nextText, ok := e.pickSendableVariant(nextChosen.Messages, banWords)
					if !ok || (!HasMediaTokens(nextText) && utf8.RuneCountInString(nextText) < 2) {
						break
					}
					speakList = append(speakList, nextText)
					follow = nextChosen
				}
			}
		}

		if len(speakList) == 0 {
			if meme, ok := e.pickPopularMeme(ctx, gid, lastBotCanonical, nil, banWords); ok {
				speakList = append(speakList, meme)
			}
		} else if rand.Float64() < memeSpeakProbability {
			if meme, ok := e.pickPopularMeme(ctx, gid, lastBotCanonical, nil, banWords); ok {
				if len(speakList) < cfg.SpeakContinuouslyMaxLen && rand.IntN(2) == 0 {
					speakList = append(speakList, meme)
				} else {
					speakList = []string{meme}
				}
			}
		}

		if len(speakList) == 0 {
			continue
		}

		// Fix upstream empty-slice poke crash: only pick from non-bot recent speakers if non-empty.
		poke := ""
		if rand.Float64() < cfg.SpeakPokeProbability {
			limit := min(5, len(ga.messages))
			speakers := make([]string, 0, limit)
			for _, m := range ga.messages[:limit] {
				if m.UserID != "" && m.UserID != botID && !slices.Contains(speakers, m.UserID) {
					speakers = append(speakers, m.UserID)
				}
			}
			if len(speakers) > 0 {
				poke = speakers[rand.IntN(len(speakers))]
			}
		}
		return gid, speakList, poke, true
	}
	return "", nil, "", false
}

func pickSpeakAnswer(answers []ChatAnswer, todayUnix int64) (ChatAnswer, bool) {
	total := 0
	weights := make([]int, len(answers))
	for i, a := range answers {
		w := max(a.Count, 1)
		if a.UpdatedAt >= todayUnix {
			w++
		}
		weights[i] = w
		total += w
	}
	if total <= 0 {
		return ChatAnswer{}, false
	}
	r := rand.IntN(total)
	acc := 0
	for i, w := range weights {
		acc += w
		if r < acc {
			return answers[i], true
		}
	}
	return answers[0], true
}

// SendCanonical sends a canonical message (plain text, faces, and/or cached memes)
// through bot and records the sent message ID.
func (e *Engine) SendCanonical(ctx context.Context, bot platform.Bot, chat platform.Chat, canonical string) (*platform.Message, error) {
	var sent *platform.Message
	var err error
	if HasMediaTokens(canonical) {
		segs, segErr := BuildOutgoingSegments(canonical, e.media)
		if segErr != nil {
			return nil, segErr
		}
		if rich, ok := bot.(platform.RichSender); ok {
			sent, err = rich.SendSegments(ctx, chat, segs)
		} else {
			sent, err = bot.SendText(ctx, chat, stripMediaTokens(canonical))
		}
	} else {
		sent, err = bot.SendText(ctx, chat, canonical)
	}
	if err != nil {
		return nil, err
	}
	msgID := ""
	if sent != nil {
		msgID = sent.ID
	}
	e.RecordBotSent(ctx, chat.ID, bot.Identity().ID, msgID, canonical)
	return sent, nil
}

// RunBackground runs proactive warm-up speaking every 3 minutes and hourly message
// retention cleanup until ctx is cancelled.
func (e *Engine) RunBackground(ctx context.Context, bot platform.Bot) {
	if e == nil || bot == nil {
		return
	}
	speakTicker := time.NewTicker(speakTickInterval)
	pruneTicker := time.NewTicker(pruneTickInterval)
	defer speakTicker.Stop()
	defer pruneTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-speakTicker.C:
			e.runSpeakOnce(ctx, bot)
		case <-pruneTicker.C:
			cutoff := e.now().AddDate(0, 0, -DefaultMessageRetentionDays).Unix()
			if removed, err := e.store.PruneMessagesBefore(ctx, cutoff); err == nil && removed > 0 {
				log.Printf("learning pruned expired messages count=%d", removed)
			}
		}
	}
}

func (e *Engine) runSpeakOnce(ctx context.Context, bot platform.Bot) {
	if provider, ok := bot.(platform.RuntimeStatusProvider); ok && !provider.RuntimeStatus().Connected {
		return
	}
	botID := bot.Identity().ID
	gid, msgs, pokeUser, ok := e.PlanSpeak(ctx, botID)
	if !ok {
		return
	}
	chat := platform.Chat{ID: gid, Kind: "group"}
	for i, text := range msgs {
		if e.isHushed != nil && e.isHushed(gid) {
			return
		}
		if _, err := e.SendCanonical(ctx, bot, chat, text); err != nil {
			log.Printf("learning proactive speak failed group=%s error=%v", gid, err)
			return
		}
		log.Printf("learning proactive speak sent group=%s", gid)
		if i < len(msgs)-1 {
			delay := time.Duration(2+rand.IntN(3)) * time.Second
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
	if pokeUser != "" {
		if poker, ok := bot.(platform.GroupPoker); ok {
			if err := poker.SendGroupPoke(ctx, gid, pokeUser); err != nil {
				log.Printf("learning group poke failed group=%s user=%s error=%v", gid, pokeUser, err)
			}
		}
	}
}

// Stats returns combined database + media cache statistics.
func (e *Engine) Stats(ctx context.Context) (Stats, error) {
	st, err := e.store.Stats(ctx)
	if err != nil {
		return Stats{}, err
	}
	if e.media != nil {
		st.CachedMedia = e.media.Count()
	}
	return st, nil
}
