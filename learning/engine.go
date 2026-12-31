package learning

import (
	"cmp"
	"context"
	"log"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sxyazi/bendan/platform"
)

const (
	contextWindowSeconds  = 3600
	linkWindowSeconds     = 180 // implicit conversational linking window (3 min)
	repeatWindowSeconds   = 300 // group repeat detection window (5 min)
	topicWindowSeconds    = 45  // sliding-window multi-turn topic memory
	topicWindowMaxEntries = 3
	recentContextLimit    = 8
	minSpeakDayMessages   = 30
	speakTickInterval     = 3 * time.Minute
	pruneTickInterval     = time.Hour
	maxLearnPlainRunes    = 150
	maxLearnLines         = 4
	memeRepeatThreshold   = 2
	memeReplyProbability  = 0.08
	memeReplyCooldownSec  = 300
	memeSpeakProbability  = 0.30
	memeSpeakFallbackProb = 0.30
	memePopularMinHits    = 3
	minPopularMemePool    = 5
	popularMemePoolLimit  = 50
	maxPopularMemeWeight  = 20
	fuzzyTopContexts      = 5
	semanticContextMinSim = 0.78
	semanticMemeMinSim    = 0.78
	textToMemeProbability = 0.06
	freshnessHalfLifeSec  = 7 * 86400.0
	recentReplyMemory     = 8
	repeatPenaltyFactor   = 0.10
	cacheTTLSeconds       = 60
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

type topicEntry struct {
	keywords []string
	ts       int64
}

// Engine orchestrates learning, repeat/break-repeat, proactive warm-up speaking,
// blacklist moderation, Bandit exploration-exploitation, semantic retrieval, and media caching.
type Engine struct {
	store    Store
	media    *MediaStore
	tok      *Tokenizer
	isHushed func(chatID string) bool
	now      func() time.Time

	aiMu sync.RWMutex
	ai   *AIClient

	cfgMu     sync.RWMutex
	globalCfg GlobalConfig
	groupCfgs map[string]GroupConfig

	blMu       sync.RWMutex
	blEntries  map[string]BlacklistEntry
	blLoadedAt int64

	ctxIndex         *contextIndex
	ctxIndexMu       sync.Mutex
	ctxIndexLoadedAt int64

	ctxVecs  *vectorIndex[int64]
	memeVecs *vectorIndex[string]

	mediaTagsMu sync.RWMutex
	mediaTags   map[string]MediaTag

	feedback *feedbackTracker

	topicMu     sync.Mutex
	groupTopics map[string][]topicEntry

	recentMu         sync.RWMutex
	recentBotReplies map[string][]string

	memeMu        sync.Mutex
	lastMemeReply map[string]int64

	aiEmbedCh chan ChatContext
	aiMediaCh chan string
}

// NewEngine constructs a learning Engine and loads initial global configuration,
// blacklist cache, inverted context index, and any persisted embeddings/media tags.
func NewEngine(ctx context.Context, store Store, media *MediaStore, tok *Tokenizer, isHushed func(string) bool) (*Engine, error) {
	globalCfg, err := store.GetGlobalConfig(ctx)
	if err != nil {
		globalCfg = DefaultGlobalConfig()
	}
	globalCfg.Normalize()
	if tok != nil && (len(globalCfg.Dictionary) > 0 || len(globalCfg.Synonyms) > 0) {
		_ = tok.SetConfig(globalCfg.Dictionary, globalCfg.Synonyms)
	}
	e := &Engine{
		store:            store,
		media:            media,
		tok:              tok,
		isHushed:         isHushed,
		now:              time.Now,
		globalCfg:        globalCfg,
		groupCfgs:        make(map[string]GroupConfig),
		blEntries:        make(map[string]BlacklistEntry),
		ctxIndex:         newContextIndex(),
		ctxVecs:          newVectorIndex[int64](),
		memeVecs:         newVectorIndex[string](),
		mediaTags:        make(map[string]MediaTag),
		feedback:         newFeedbackTracker(),
		groupTopics:      make(map[string][]topicEntry),
		recentBotReplies: make(map[string][]string),
		lastMemeReply:    make(map[string]int64),
		aiEmbedCh:        make(chan ChatContext, 256),
		aiMediaCh:        make(chan string, 128),
	}
	e.refreshBlacklist(ctx)
	e.refreshContextIndex(ctx)
	e.loadVectorsAndMediaTags(ctx)
	return e, nil
}

// SetAIClient attaches an optional local AI sidecar / VLM client for semantic
// embeddings and meme OCR/vision tagging. Nil disables external model calls.
func (e *Engine) SetAIClient(client *AIClient) {
	if e == nil {
		return
	}
	e.aiMu.Lock()
	e.ai = client
	e.aiMu.Unlock()
}

func (e *Engine) aiClient() *AIClient {
	e.aiMu.RLock()
	c := e.ai
	e.aiMu.RUnlock()
	return c
}

func (e *Engine) loadVectorsAndMediaTags(ctx context.Context) {
	if embs, err := e.store.ListAllContextEmbeddings(ctx); err == nil {
		for _, ce := range embs {
			e.ctxVecs.Upsert(ce.ContextID, ce.Embedding)
		}
	}
	if tags, err := e.store.ListAllMediaTags(ctx); err == nil {
		e.mediaTagsMu.Lock()
		for _, t := range tags {
			e.mediaTags[t.MediaID] = t
			if len(t.Embedding) > 0 {
				e.memeVecs.Upsert(t.MediaID, t.Embedding)
			}
		}
		e.mediaTagsMu.Unlock()
	}
}

// InvalidateCaches marks the in-memory blacklist and context inverted index stale
// so they reload cleanly on next access (e.g. after Web UI deletions).
func (e *Engine) InvalidateCaches() {
	if e == nil {
		return
	}
	e.blMu.Lock()
	e.blLoadedAt = 0
	e.blMu.Unlock()

	e.ctxIndexMu.Lock()
	e.ctxIndexLoadedAt = 0
	e.ctxIndexMu.Unlock()
}

func (e *Engine) refreshBlacklist(ctx context.Context) {
	entries, err := e.store.ListAllBlacklist(ctx)
	if err != nil {
		return
	}
	m := make(map[string]BlacklistEntry, len(entries))
	for _, b := range entries {
		m[b.Keywords] = b
	}
	e.blMu.Lock()
	e.blEntries = m
	e.blLoadedAt = time.Now().Unix()
	e.blMu.Unlock()
}

func (e *Engine) blacklistView(ctx context.Context) map[string]BlacklistEntry {
	wallNow := time.Now().Unix()
	e.blMu.RLock()
	if e.blLoadedAt > 0 && wallNow-e.blLoadedAt < cacheTTLSeconds {
		m := e.blEntries
		e.blMu.RUnlock()
		return m
	}
	e.blMu.RUnlock()

	e.refreshBlacklist(ctx)
	e.blMu.RLock()
	m := e.blEntries
	e.blMu.RUnlock()
	return m
}

func isBlacklistedIn(entries map[string]BlacklistEntry, keywords, groupID string) bool {
	if len(entries) == 0 {
		return false
	}
	b, ok := entries[keywords]
	if !ok {
		return false
	}
	return b.GlobalBan || slices.Contains(b.BanGroupIDs, groupID)
}

func (e *Engine) isBlacklisted(ctx context.Context, keywords, groupID string) bool {
	return isBlacklistedIn(e.blacklistView(ctx), keywords, groupID)
}

func (e *Engine) recordLocalBan(keywords, groupID string, forceGlobal, globalPromoted bool, nowUnix int64) {
	e.blMu.Lock()
	next := make(map[string]BlacklistEntry, len(e.blEntries)+1)
	for k, v := range e.blEntries {
		next[k] = v
	}
	b := next[keywords]
	b.Keywords = keywords
	b.BanGroupIDs = slices.Clone(b.BanGroupIDs)
	if groupID != "" && !slices.Contains(b.BanGroupIDs, groupID) {
		b.BanGroupIDs = append(b.BanGroupIDs, groupID)
	}
	if forceGlobal || globalPromoted || len(b.BanGroupIDs) >= 2 {
		b.GlobalBan = true
	}
	b.UpdatedAt = nowUnix
	next[keywords] = b
	e.blEntries = next
	e.blLoadedAt = time.Now().Unix()
	e.blMu.Unlock()
	e.ctxIndex.RemoveByKeywords(keywords)
}

func (e *Engine) recordLocalUnban(keywords string) {
	e.blMu.Lock()
	next := make(map[string]BlacklistEntry, len(e.blEntries))
	for k, v := range e.blEntries {
		if k != keywords {
			next[k] = v
		}
	}
	e.blEntries = next
	e.blLoadedAt = time.Now().Unix()
	e.blMu.Unlock()
}

func (e *Engine) refreshContextIndex(ctx context.Context) {
	contexts, err := e.store.ListAllContexts(ctx)
	if err != nil {
		return
	}
	e.ctxIndex.Rebuild(contexts, e.tok)
	e.ctxIndexMu.Lock()
	e.ctxIndexLoadedAt = time.Now().Unix()
	e.ctxIndexMu.Unlock()
}

func (e *Engine) ensureContextIndex(ctx context.Context) {
	wallNow := time.Now().Unix()
	e.ctxIndexMu.Lock()
	fresh := e.ctxIndexLoadedAt > 0 && wallNow-e.ctxIndexLoadedAt < cacheTTLSeconds
	e.ctxIndexMu.Unlock()
	if !fresh {
		e.refreshContextIndex(ctx)
	}
}

func (e *Engine) noteContextUpserted(ctx context.Context, keywords string, nowUnix int64, maxCount int) {
	if HasMediaTokens(keywords) {
		return
	}
	if e.ctxIndex.TouchKeyword(keywords, nowUnix, maxCount) {
		return
	}
	if cNode, err := e.store.FindContext(ctx, keywords); err == nil && cNode != nil {
		e.ctxIndex.Upsert(*cNode, e.tok)
		if e.aiClient().HasEmbedding() && !e.ctxVecs.Has(cNode.ID) {
			select {
			case e.aiEmbedCh <- *cNode:
			default:
			}
		}
	}
}

func (e *Engine) enqueueUntaggedMemes(canonical string) {
	ai := e.aiClient()
	if !ai.HasVision() {
		return
	}
	rest := canonical
	for {
		idx := strings.Index(rest, "[meme:")
		if idx < 0 {
			return
		}
		rest = rest[idx+len("[meme:"):]
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return
		}
		mediaID := rest[:end]
		rest = rest[end+1:]
		if !IsValidMediaID(mediaID) {
			continue
		}
		e.mediaTagsMu.RLock()
		tag, exists := e.mediaTags[mediaID]
		e.mediaTagsMu.RUnlock()
		if !exists || tag.VLMDesc == "" {
			select {
			case e.aiMediaCh <- mediaID:
			default:
			}
		}
	}
}

func (e *Engine) recordGroupTopic(groupID string, kwSet []string, nowUnix int64) {
	if groupID == "" || len(kwSet) == 0 {
		return
	}
	e.topicMu.Lock()
	list := e.groupTopics[groupID]
	cutoff := nowUnix - topicWindowSeconds
	kept := list[:0]
	for _, item := range list {
		if item.ts >= cutoff {
			kept = append(kept, item)
		}
	}
	kept = append(kept, topicEntry{keywords: slices.Clone(kwSet), ts: nowUnix})
	if len(kept) > topicWindowMaxEntries {
		kept = kept[len(kept)-topicWindowMaxEntries:]
	}
	e.groupTopics[groupID] = kept
	e.topicMu.Unlock()
}

func (e *Engine) recentTopicKeywords(groupID string, nowUnix int64) []string {
	if groupID == "" {
		return nil
	}
	cutoff := nowUnix - topicWindowSeconds
	e.topicMu.Lock()
	list := e.groupTopics[groupID]
	var out []string
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].ts < cutoff {
			continue
		}
		for _, w := range list[i].keywords {
			if w != "" && !slices.Contains(out, w) {
				out = append(out, w)
				if len(out) >= 6 {
					e.topicMu.Unlock()
					return out
				}
			}
		}
	}
	e.topicMu.Unlock()
	return out
}

func (e *Engine) recordRecentBotReply(groupID, keywords string) {
	if groupID == "" || keywords == "" {
		return
	}
	e.recentMu.Lock()
	list := e.recentBotReplies[groupID]
	list = append(list, keywords)
	if len(list) > recentReplyMemory {
		list = list[len(list)-recentReplyMemory:]
	}
	e.recentBotReplies[groupID] = list
	e.recentMu.Unlock()
}

func (e *Engine) isRecentBotReply(groupID, keywords string) bool {
	if groupID == "" || keywords == "" {
		return false
	}
	e.recentMu.RLock()
	found := slices.Contains(e.recentBotReplies[groupID], keywords)
	e.recentMu.RUnlock()
	return found
}

func freshnessMultiplier(updatedAt, nowUnix int64) float64 {
	if updatedAt <= 0 || nowUnix <= updatedAt {
		return 1.0
	}
	age := float64(nowUnix - updatedAt)
	return 0.35 + 0.65*math.Exp(-age/freshnessHalfLifeSec)
}

// Store exposes the backing store for admin commands and Web UI queries.
func (e *Engine) Store() Store { return e.store }

// Media exposes the local mounted media cache.
func (e *Engine) Media() *MediaStore { return e.media }

func cloneSynonyms(src [][]string) [][]string {
	if len(src) == 0 {
		return [][]string{}
	}
	out := make([][]string, len(src))
	for i, g := range src {
		out[i] = slices.Clone(g)
	}
	return out
}

// GlobalConfig returns a copy of the active global configuration.
func (e *Engine) GlobalConfig() GlobalConfig {
	e.cfgMu.RLock()
	cfg := e.globalCfg
	cfg.BanWords = slices.Clone(cfg.BanWords)
	cfg.BanUsers = slices.Clone(cfg.BanUsers)
	cfg.Dictionary = slices.Clone(cfg.Dictionary)
	cfg.Synonyms = cloneSynonyms(cfg.Synonyms)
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
		if err := e.tok.SetConfig(cfg.Dictionary, cfg.Synonyms); err != nil {
			log.Printf("learning reload custom dict/synonyms failed: %v", err)
		}
	}
	e.cfgMu.Lock()
	e.globalCfg = cfg
	e.globalCfg.BanWords = slices.Clone(cfg.BanWords)
	e.globalCfg.BanUsers = slices.Clone(cfg.BanUsers)
	e.globalCfg.Dictionary = slices.Clone(cfg.Dictionary)
	e.globalCfg.Synonyms = cloneSynonyms(cfg.Synonyms)
	e.cfgMu.Unlock()
	e.InvalidateCaches()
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

func idfOverlap(a, b []string, tok *Tokenizer) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	shared := 0.0
	sumA := 0.0
	for _, x := range a {
		w := tok.IDF(x)
		sumA += w
		if slices.Contains(b, x) {
			shared += w
		}
	}
	if shared == 0 {
		return 0
	}
	sumB := 0.0
	for _, y := range b {
		sumB += tok.IDF(y)
	}
	denom := sumA + sumB - shared
	if denom <= 0 {
		return 0
	}
	return shared / denom
}

func selectLinkTarget(cur ChatMessage, recent []ChatMessage, nowTS int64, tok *Tokenizer, isAllowed func(*ChatMessage) bool) *ChatMessage {
	var best *ChatMessage
	bestScore := -1.0
	for i := range recent {
		cand := &recent[i]
		// Never link a user's consecutive monologue fragments as a Q&A pair.
		if cand.UserID == cur.UserID {
			continue
		}
		dt := nowTS - cand.Timestamp
		if dt < 0 {
			dt = 0
		}
		if dt > linkWindowSeconds {
			continue
		}
		if !isAllowed(cand) {
			continue
		}
		overlap := 0.0
		if !slices.Equal(cur.KeywordSet, cand.KeywordSet) {
			overlap = idfOverlap(cur.KeywordSet, cand.KeywordSet, tok)
		}
		recency := math.Exp(-float64(dt) / 45.0)
		score := 2.0*overlap + recency
		if score > bestScore {
			bestScore = score
			best = cand
		}
	}
	return best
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
	if e.isBlacklisted(ctx, keywords, msg.Chat.ID) {
		return nil, nil
	}

	ts := msg.Timestamp
	if ts <= 0 {
		ts = e.now().Unix()
	}

	// Evaluate implicit Bandit engagement feedback for the bot's previous turn in this group.
	replyToID := ""
	if msg.ReplyTo != nil {
		replyToID = msg.ReplyTo.ID
	}
	if ansKW, ansCanon, posDelta, negDelta, scored := e.feedback.EvaluateHumanMessage(msg.Chat.ID, replyToID, canonical, plainText, ts); scored {
		_ = e.store.RecordAnswerFeedback(ctx, msg.Chat.ID, ansKW, ansCanon, posDelta, negDelta)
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
		return !e.isBlacklisted(ctx, candidate.Keywords, msg.Chat.ID)
	}

	// Link current message to the most relevant prior message from another speaker.
	if replyToID != "" {
		replied, err := e.store.FindMessageByMessageID(ctx, msg.Chat.ID, replyToID)
		if err == nil && replied != nil && replied.UserID != cur.UserID && isAllowedMsg(replied) {
			_, _ = e.store.UpsertLearningPair(ctx, replied.Keywords, cur.Keywords, msg.Chat.ID, cur.Canonical, ts, globalCfg.LearnMaxCount, MaxAnswerVariants)
			e.noteContextUpserted(ctx, replied.Keywords, ts, globalCfg.LearnMaxCount)
		}
	} else {
		recent, err := e.store.ListRecentGroupMessages(ctx, msg.Chat.ID, ts-repeatWindowSeconds, recentContextLimit)
		if err == nil && len(recent) > 0 {
			if recent[0].Canonical == cur.Canonical {
				isRepeat = true
			} else if target := selectLinkTarget(cur, recent, ts, e.tok, isAllowedMsg); target != nil {
				_, _ = e.store.UpsertLearningPair(ctx, target.Keywords, cur.Keywords, msg.Chat.ID, cur.Canonical, ts, globalCfg.LearnMaxCount, MaxAnswerVariants)
				e.noteContextUpserted(ctx, target.Keywords, ts, globalCfg.LearnMaxCount)
			}
		}
	}

	if err := e.store.SaveMessage(ctx, cur); err != nil {
		return nil, err
	}
	if len(keywordSet) > 0 {
		e.recordGroupTopic(msg.Chat.ID, keywordSet, ts)
	}
	if strings.Contains(canonical, "[meme:") {
		e.enqueueUntaggedMemes(canonical)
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

// DecideReply selects a learned reply using two-stage retrieval (exact match
// followed by inverted-index IDF-weighted Jaccard fuzzy fusion), recency decay,
// anti-repetition diversity, and meme-battle fallback.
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
	nowUnix := e.now().Unix()
	blView := e.blacklistView(ctx)

	answerThreshold := 1
	crossThreshold := 1
	if !obs.TargetsBot {
		answerThreshold = pickWeightedThreshold(cfg.AnswerThreshold, cfg.AnswerThresholdWeights)
		if len(cur.KeywordSet) >= globalCfg.KeywordsSize && answerThreshold > 1 {
			answerThreshold--
		}
		crossThreshold = globalCfg.CrossGroupThreshold
	}

	// Stage 1: Exact context match.
	hadExactCandidates := false
	ctxNode, err := e.store.FindContext(ctx, cur.Keywords)
	if err == nil && ctxNode != nil {
		candidates, err := e.store.ListCandidateAnswers(ctx, ctxNode.ID, cur.GroupID, answerThreshold, crossThreshold)
		if err == nil && len(candidates) > 0 {
			scored := make([]scoredAnswer, 0, len(candidates))
			for _, cand := range candidates {
				if len(cand.Messages) == 0 {
					continue
				}
				if !isAllowedCanonical(cand.Messages[0], banWords) {
					continue
				}
				if isBlacklistedIn(blView, cand.Keywords, cur.GroupID) {
					continue
				}
				scored = append(scored, scoredAnswer{
					keywords:    cand.Keywords,
					support:     float64(max(cand.Count, 1)),
					posFeedback: cand.PosFeedback,
					negFeedback: cand.NegFeedback,
					updatedAt:   cand.UpdatedAt,
					messages:    cand.Messages,
				})
			}
			if len(scored) > 0 {
				hadExactCandidates = true
				if chosen, picked := e.weightedSelectScored(scored, cur.GroupID, nowUnix, obs.TargetsBot); picked {
					if msg, ok := e.pickSendableVariant(chosen.messages, banWords); ok {
						return msg, true
					}
				}
			}
		}
	}

	// Stage 2: Local zero-alloc inverted-index retrieval (multi-keyword Dice,
	// short-text character 2-gram, and 45s sliding-window topic fusion).
	if !hadExactCandidates {
		if msg, ok := e.decideLocalFuzzyReply(ctx, obs, answerThreshold, crossThreshold, banWords, blView, nowUnix); ok {
			return msg, true
		}
	}

	// Stage 3: Semantic vector retrieval (bge-small-zh) + contextual text->meme matching.
	if !hadExactCandidates && cur.IsPureText && strings.TrimSpace(cur.PlainText) != "" {
		if msg, ok := e.decideSemanticAndMemeTagReply(ctx, obs, answerThreshold, crossThreshold, banWords, blView, nowUnix); ok {
			return msg, true
		}
	}

	// Stage 4: Meme battle fallback when a group member sends a meme.
	if strings.Contains(cur.Canonical, "[meme:") {
		return e.decideMemeBattleReply(ctx, obs, ctxNode, banWords)
	}
	return "", false
}

type scoredAnswer struct {
	keywords    string
	support     float64
	posFeedback float64
	negFeedback float64
	updatedAt   int64
	messages    []string
}

func (e *Engine) fuseMatchedContexts(ctx context.Context, obs *Observation, matches []scoredContext, answerThreshold, crossThreshold int, banWords []string, blView map[string]BlacklistEntry, nowUnix int64) (string, bool) {
	if len(matches) == 0 {
		return "", false
	}
	cur := obs.Message
	ids := make([]int64, len(matches))
	simByCtx := make(map[int64]float64, len(matches))
	for i, m := range matches {
		ids[i] = m.contextID
		simByCtx[m.contextID] = m.similarity
	}

	rawAnswers, err := e.store.ListCandidateAnswersBatch(ctx, ids, cur.GroupID, 1, crossThreshold)
	if err != nil || len(rawAnswers) == 0 {
		return "", false
	}

	// Fuse identical answers across overlapping contexts so corroborating count=1
	// contexts combine into strong support without lowering precision.
	fusedByKW := make(map[string]*scoredAnswer, len(rawAnswers))
	order := make([]string, 0, len(rawAnswers))
	for _, cand := range rawAnswers {
		if len(cand.Messages) == 0 || !isAllowedCanonical(cand.Messages[0], banWords) {
			continue
		}
		if isBlacklistedIn(blView, cand.Keywords, cur.GroupID) {
			continue
		}
		sim := simByCtx[cand.ContextID]
		if sim <= 0 {
			continue
		}
		contrib := float64(max(cand.Count, 1)) * sim
		if existing, ok := fusedByKW[cand.Keywords]; ok {
			existing.support += contrib
			existing.posFeedback += cand.PosFeedback
			existing.negFeedback += cand.NegFeedback
			if cand.UpdatedAt > existing.updatedAt {
				existing.updatedAt = cand.UpdatedAt
			}
			for _, m := range cand.Messages {
				if len(existing.messages) < MaxAnswerVariants && !slices.Contains(existing.messages, m) {
					existing.messages = append(existing.messages, m)
				}
			}
		} else {
			fusedByKW[cand.Keywords] = &scoredAnswer{
				keywords:    cand.Keywords,
				support:     contrib,
				posFeedback: cand.PosFeedback,
				negFeedback: cand.NegFeedback,
				updatedAt:   cand.UpdatedAt,
				messages:    slices.Clone(cand.Messages),
			}
			order = append(order, cand.Keywords)
		}
	}

	minSupport := float64(max(answerThreshold, 2))
	if obs.TargetsBot {
		minSupport = fuzzyMinSimilarity
	}
	eligible := make([]scoredAnswer, 0, len(order))
	for _, kw := range order {
		sa := fusedByKW[kw]
		if sa.support >= minSupport {
			eligible = append(eligible, *sa)
		}
	}
	if len(eligible) == 0 {
		return "", false
	}
	chosen, picked := e.weightedSelectScored(eligible, cur.GroupID, nowUnix, obs.TargetsBot)
	if !picked {
		return "", false
	}
	return e.pickSendableVariant(chosen.messages, banWords)
}

func (e *Engine) decideLocalFuzzyReply(ctx context.Context, obs *Observation, answerThreshold, crossThreshold int, banWords []string, blView map[string]BlacklistEntry, nowUnix int64) (string, bool) {
	cur := obs.Message
	e.ensureContextIndex(ctx)

	// 2a. Multi-keyword IDF-weighted Dice search.
	if len(cur.KeywordSet) >= fuzzyMinSharedTokens {
		if matches := e.ctxIndex.SearchFuzzy(cur.KeywordSet, cur.Keywords, e.tok, fuzzyTopContexts); len(matches) > 0 {
			if msg, ok := e.fuseMatchedContexts(ctx, obs, matches, answerThreshold, crossThreshold, banWords, blView, nowUnix); ok {
				return msg, true
			}
		}
	}

	// 2b. Short-phrase character 2-gram search (handles 3..12 rune Chinese phrases like "又炸服了" <-> "服务器炸了").
	if cur.IsPureText && len(cur.KeywordSet) < fuzzyMinSharedTokens {
		if matches := e.ctxIndex.SearchShortBigram(cur.PlainText, cur.Keywords, fuzzyTopContexts); len(matches) > 0 {
			if msg, ok := e.fuseMatchedContexts(ctx, obs, matches, answerThreshold, crossThreshold, banWords, blView, nowUnix); ok {
				return msg, true
			}
		}

		// 2c. Sliding-window multi-turn topic fusion: combine short reactive message with recent 45s group topic keywords.
		topicKWs := e.recentTopicKeywords(cur.GroupID, cur.Timestamp)
		if len(topicKWs) > 0 {
			combined := make([]string, 0, len(cur.KeywordSet)+len(topicKWs))
			combined = append(combined, cur.KeywordSet...)
			for _, w := range topicKWs {
				if !slices.Contains(combined, w) {
					combined = append(combined, w)
				}
			}
			if len(combined) >= fuzzyMinSharedTokens {
				matches := e.ctxIndex.SearchFuzzy(combined, cur.Keywords, e.tok, fuzzyTopContexts)
				for i := range matches {
					matches[i].similarity *= 0.75 // discount inherited topic matches to preserve high precision
				}
				if len(matches) > 0 {
					if msg, ok := e.fuseMatchedContexts(ctx, obs, matches, answerThreshold, crossThreshold, banWords, blView, nowUnix); ok {
						return msg, true
					}
				}
			}
		}
	}
	return "", false
}

func (e *Engine) decideSemanticAndMemeTagReply(ctx context.Context, obs *Observation, answerThreshold, crossThreshold int, banWords []string, blView map[string]BlacklistEntry, nowUnix int64) (string, bool) {
	cur := obs.Message
	ai := e.aiClient()

	var qVec []float32
	if ai.HasEmbedding() && (e.ctxVecs.Len() > 0 || e.memeVecs.Len() > 0) {
		if vec, err := ai.Embed(ctx, cur.PlainText); err == nil && len(vec) > 0 {
			qVec = vec
		}
	}

	// 3a. Semantic vector search over learned contexts (catches synonyms/paraphrases like BF1 <-> 战地一).
	if len(qVec) > 0 && e.ctxVecs.Len() > 0 {
		hits := e.ctxVecs.Search(qVec, semanticContextMinSim, fuzzyTopContexts)
		if len(hits) > 0 {
			matches := make([]scoredContext, len(hits))
			for i, h := range hits {
				matches[i] = scoredContext{contextID: h.Key, similarity: h.Similarity, score: h.Similarity}
			}
			if msg, ok := e.fuseMatchedContexts(ctx, obs, matches, answerThreshold, crossThreshold, banWords, blView, nowUnix); ok {
				return msg, true
			}
		}
	}

	// 3b. Contextual text -> tagged meme matching (VLM tags + semantic vector).
	if !obs.TargetsBot {
		if e.isMemeReplyCoolingDown(cur.GroupID, nowUnix) || rand.Float64() >= textToMemeProbability {
			return "", false
		}
	}
	if meme, ok := e.matchTaggedMemeForText(cur.PlainText, cur.KeywordSet, qVec, cur.GroupID, obs.TargetsBot, banWords, blView); ok {
		if !obs.TargetsBot {
			e.markMemeReply(cur.GroupID, nowUnix)
		}
		return meme, true
	}
	return "", false
}

func isGenericMemeWord(w string) bool {
	switch w {
	case "表情包", "表情", "卡通", "图片", "动图", "贴纸", "斗图", "搞笑", "可爱", "惊讶表情", "惊讶表情包":
		return true
	default:
		return false
	}
}

func (e *Engine) matchTaggedMemeForText(plainText string, kwSet []string, qVec []float32, groupID string, targetsBot bool, banWords []string, blView map[string]BlacklistEntry) (string, bool) {
	type memeCand struct {
		canonical string
		score     float64
	}
	var cands []memeCand

	// Vector match against meme VLM embeddings.
	if len(qVec) > 0 && e.memeVecs.Len() > 0 {
		for _, h := range e.memeVecs.Search(qVec, semanticMemeMinSim, 8) {
			canon := "[meme:" + h.Key + "]"
			if !isAllowedCanonical(canon, banWords) || isBlacklistedIn(blView, canon, groupID) || !CanSendCanonical(canon, e.media) {
				continue
			}
			if !targetsBot && e.isRecentBotReply(groupID, canon) {
				continue
			}
			score := h.Similarity
			if e.isRecentBotReply(groupID, canon) {
				score *= repeatPenaltyFactor
			}
			cands = append(cands, memeCand{canonical: canon, score: score})
		}
	}

	// Fast lexical match against VLM tags and description (works even when embedding sidecar is offline).
	if len(cands) == 0 {
		lowerPlain := strings.ToLower(strings.TrimSpace(plainText))
		isMetaQuery := strings.Contains(lowerPlain, "表情包") || strings.Contains(lowerPlain, "斗图")
		if utf8.RuneCountInString(lowerPlain) >= 2 && !isMetaQuery {
			e.mediaTagsMu.RLock()
			for mediaID, tag := range e.mediaTags {
				score := 0.0
				for _, t := range tag.Tags {
					lt := strings.ToLower(t)
					if lt != "" && !isGenericMemeWord(lt) && (lowerPlain == lt || (utf8.RuneCountInString(lt) >= 2 && strings.Contains(lowerPlain, lt))) {
						score += 1.0
					}
				}
				if tag.VLMDesc != "" {
					ld := strings.ToLower(tag.VLMDesc)
					if lowerPlain == ld || (utf8.RuneCountInString(lowerPlain) >= 2 && !isGenericMemeWord(lowerPlain) && strings.Contains(ld, lowerPlain)) {
						score += 1.0
					} else {
						for _, kw := range kwSet {
							lkw := strings.ToLower(kw)
							if utf8.RuneCountInString(lkw) >= 2 && !isGenericMemeWord(lkw) && strings.Contains(ld, lkw) {
								score += 0.6
							}
						}
					}
				}
				if score < 1.0 {
					continue
				}
				canon := "[meme:" + mediaID + "]"
				if !isAllowedCanonical(canon, banWords) || isBlacklistedIn(blView, canon, groupID) || !CanSendCanonical(canon, e.media) {
					continue
				}
				if !targetsBot && e.isRecentBotReply(groupID, canon) {
					continue
				}
				if e.isRecentBotReply(groupID, canon) {
					score *= repeatPenaltyFactor
				}
				cands = append(cands, memeCand{canonical: canon, score: score})
			}
			e.mediaTagsMu.RUnlock()
		}
	}

	if len(cands) == 0 {
		return "", false
	}
	total := 0.0
	for _, c := range cands {
		total += c.score
	}
	r := rand.Float64() * total
	acc := 0.0
	for _, c := range cands {
		acc += c.score
		if r < acc {
			return c.canonical, true
		}
	}
	return cands[len(cands)-1].canonical, true
}

func isPureMemeCanonical(s string) bool {
	if !strings.HasPrefix(s, "[meme:") || !strings.HasSuffix(s, "]") {
		return false
	}
	// Zero-allocation check that s consists solely of [meme:...]/[face:...] tokens and whitespace.
	rest := s
	for rest != "" {
		i := 0
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t' || rest[i] == '\n' || rest[i] == '\r') {
			i++
		}
		rest = rest[i:]
		if rest == "" {
			return true
		}
		if !strings.HasPrefix(rest, "[meme:") && !strings.HasPrefix(rest, "[face:") {
			return false
		}
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return false
		}
		rest = rest[end+1:]
	}
	return true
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

	minPool := minPopularMemePool
	skipRecent := true
	if obs.TargetsBot {
		minPool = 1
		skipRecent = false
	}
	msg, ok := e.pickPopularMeme(ctx, cur.GroupID, cur.Canonical, preferred, banWords, minPool, skipRecent)
	if !ok {
		return "", false
	}
	if !obs.TargetsBot {
		e.markMemeReply(cur.GroupID, nowUnix)
	}
	return msg, true
}

func (e *Engine) pickPopularMeme(ctx context.Context, groupID, excludeCanonical string, preferred map[string]struct{}, banWords []string, minPool int, skipRecent bool) (string, bool) {
	popular, err := e.store.ListPopularMemes(ctx, groupID, memePopularMinHits, popularMemePoolLimit)
	if err != nil || len(popular) == 0 {
		return "", false
	}
	blView := e.blacklistView(ctx)
	var filtBuf [64]PopularMeme
	var filtered []PopularMeme
	if len(popular) <= len(filtBuf) {
		filtered = filtBuf[:0]
	} else {
		filtered = make([]PopularMeme, 0, len(popular))
	}
	totalEligible := 0
	for _, cand := range popular {
		if !isPureMemeCanonical(cand.Keywords) || cand.Keywords == excludeCanonical {
			continue
		}
		if !isAllowedCanonical(cand.Keywords, banWords) {
			continue
		}
		if isBlacklistedIn(blView, cand.Keywords, groupID) {
			continue
		}
		if !CanSendCanonical(cand.Keywords, e.media) {
			continue
		}
		totalEligible++
		if skipRecent && e.isRecentBotReply(groupID, cand.Keywords) {
			continue
		}
		filtered = append(filtered, cand)
	}
	if totalEligible < minPool || len(filtered) == 0 {
		return "", false
	}
	if len(preferred) > 0 {
		var matchBuf [64]PopularMeme
		matched := matchBuf[:0]
		for _, cand := range filtered {
			if _, ok := preferred[cand.Keywords]; ok {
				matched = append(matched, cand)
			}
		}
		if len(matched) > 0 {
			filtered = matched
		}
	}
	chosen, ok := e.weightedPickPopularMeme(filtered, groupID, e.now().Unix())
	if !ok {
		return "", false
	}
	return chosen.Keywords, true
}

func (e *Engine) weightedPickPopularMeme(candidates []PopularMeme, groupID string, nowUnix int64) (PopularMeme, bool) {
	if len(candidates) == 0 {
		return PopularMeme{}, false
	}
	var wBuf [64]float64
	var weights []float64
	if len(candidates) <= len(wBuf) {
		weights = wBuf[:len(candidates)]
	} else {
		weights = make([]float64, len(candidates))
	}
	e.recentMu.RLock()
	recent := e.recentBotReplies[groupID]
	total := 0.0
	for i, c := range candidates {
		w := float64(min(max(c.Count, 1), maxPopularMemeWeight))
		w *= freshnessMultiplier(c.UpdatedAt, nowUnix)
		w *= thompsonMultiplier(float64(c.Count), c.PosFeedback, c.NegFeedback)
		if len(recent) > 0 && slices.Contains(recent, c.Keywords) {
			w *= repeatPenaltyFactor
		}
		weights[i] = w
		total += w
	}
	e.recentMu.RUnlock()
	if total <= 0 {
		return candidates[0], true
	}
	r := rand.Float64() * total
	acc := 0.0
	for i, w := range weights {
		acc += w
		if r < acc {
			return candidates[i], true
		}
	}
	return candidates[len(candidates)-1], true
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

func (e *Engine) weightedSelectScored(candidates []scoredAnswer, groupID string, nowUnix int64, targetsBot bool) (scoredAnswer, bool) {
	var rawBuf [16]float64
	var rawWeights []float64
	if len(candidates) <= len(rawBuf) {
		rawWeights = rawBuf[:len(candidates)]
	} else {
		rawWeights = make([]float64, len(candidates))
	}
	sumWeight := 0.0
	for i, c := range candidates {
		w := max(c.support, 0.5) * freshnessMultiplier(c.updatedAt, nowUnix)
		w *= thompsonMultiplier(c.support, c.posFeedback, c.negFeedback)
		if e.isRecentBotReply(groupID, c.keywords) {
			w *= repeatPenaltyFactor
		}
		rawWeights[i] = w
		sumWeight += w
	}
	if sumWeight <= 0 {
		return scoredAnswer{}, false
	}

	var probBuf [16]float64
	var probs []float64
	if len(candidates) <= len(probBuf) {
		probs = probBuf[:len(candidates)]
	} else {
		probs = make([]float64, len(candidates))
	}
	totalProb := 0.0
	for i, c := range candidates {
		cnt := max(c.support, 0.5)
		confidence := 1.0 - 1.0/cnt
		if cnt <= 1.0 {
			if targetsBot {
				confidence = 0.5 * min(cnt, 1.0)
			} else {
				confidence = 0
			}
		}
		p := (rawWeights[i] / sumWeight) * confidence
		probs[i] = p
		totalProb += p
	}
	if totalProb <= 0 {
		return scoredAnswer{}, false
	}

	silentProb := max(1.0-totalProb, 0.0)
	draw := rand.Float64() * (totalProb + silentProb)
	acc := 0.0
	for i, p := range probs {
		acc += p
		if draw < acc {
			return candidates[i], true
		}
	}
	return scoredAnswer{}, false
}

func (e *Engine) pickSendableVariant(variants, banWords []string) (string, bool) {
	if len(variants) == 0 {
		return "", false
	}
	if len(variants) == 1 {
		v := variants[0]
		if !isAllowedCanonical(v, banWords) {
			return "", false
		}
		if HasMediaTokens(v) && !CanSendCanonical(v, e.media) {
			return "", false
		}
		return v, true
	}
	perm := rand.Perm(len(variants))
	for _, idx := range perm {
		v := variants[idx]
		if !isAllowedCanonical(v, banWords) {
			continue
		}
		if HasMediaTokens(v) && !CanSendCanonical(v, e.media) {
			continue
		}
		return v, true
	}
	return "", false
}

// RecordBotSent logs a bot-sent learning/repeat/speak message so ban, repeat
// cooldown, diversity memory, and proactive speak-up stay accurate.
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
	nowUnix := e.now().Unix()
	e.recordRecentBotReply(groupID, keywords)
	e.feedback.RecordBotTurn(groupID, messageID, keywords, canonical, nowUnix)
	_ = e.store.SaveMessage(ctx, ChatMessage{
		GroupID:    groupID,
		UserID:     botID,
		MessageID:  messageID,
		Canonical:  canonical,
		PlainText:  plainText,
		Keywords:   keywords,
		KeywordSet: kwSet,
		IsPureText: isPureText,
		Timestamp:  nowUnix,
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
	nowUnix := e.now().Unix()
	globalPromoted, err = e.store.BanKeywords(ctx, target.Keywords, groupID, false, nowUnix)
	if err != nil {
		return "", "", false, false, err
	}
	e.recordLocalBan(target.Keywords, groupID, false, globalPromoted, nowUnix)
	return target.Keywords, target.MessageID, globalPromoted, true, nil
}

// BanKeyword explicitly bans a keyword/phrase in a group (or globally).
func (e *Engine) BanKeyword(ctx context.Context, keywords, groupID string, forceGlobal bool) (bool, error) {
	kw := strings.TrimSpace(keywords)
	nowUnix := e.now().Unix()
	globalPromoted, err := e.store.BanKeywords(ctx, kw, groupID, forceGlobal, nowUnix)
	if err == nil {
		e.recordLocalBan(kw, groupID, forceGlobal, globalPromoted, nowUnix)
	}
	return globalPromoted, err
}

// UnbanKeyword removes a keyword from the blacklist.
func (e *Engine) UnbanKeyword(ctx context.Context, keywords string) (bool, error) {
	kw := strings.TrimSpace(keywords)
	removed, err := e.store.UnbanKeywords(ctx, kw)
	if err == nil && removed {
		e.recordLocalUnban(kw)
	}
	return removed, err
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

	summaries, err := e.store.ListActiveGroupSummaries(ctx, todayUnix, minSpeakDayMessages, 5)
	if err != nil || len(summaries) == 0 {
		return "", nil, "", false
	}

	type groupActivity struct {
		summary GroupActivitySummary
		rate    float64
	}
	ranked := make([]groupActivity, 0, len(summaries))
	for _, s := range summaries {
		if s.MessageCount < minSpeakDayMessages {
			continue
		}
		// Fix upstream division-by-zero bug when all timestamps are identical.
		duration := s.NewestTS - s.OldestTS
		if duration < 1 {
			duration = 1
		}
		ranked = append(ranked, groupActivity{
			summary: s,
			rate:    float64(s.MessageCount) / float64(duration),
		})
	}
	slices.SortFunc(ranked, func(a, b groupActivity) int {
		if c := cmp.Compare(b.rate, a.rate); c != 0 {
			return c
		}
		return cmp.Compare(a.summary.GroupID, b.summary.GroupID)
	})

	for _, ga := range ranked {
		gid := ga.summary.GroupID
		if e.isHushed != nil && e.isHushed(gid) {
			continue
		}
		cfg := e.GroupConfig(ctx, gid)
		if !cfg.Enable || !cfg.SpeakEnable {
			continue
		}

		newestTS := ga.summary.NewestTS
		oldestTS := ga.summary.OldestTS
		lastBotCanonical := ""
		if botID != "" {
			if lastBot, err := e.store.FindLatestBotMessage(ctx, gid, botID); err == nil && lastBot != nil {
				if lastBot.Timestamp >= newestTS {
					continue
				}
				if nowUnix-lastBot.Timestamp < int64(cfg.SpeakMinInterval) {
					continue
				}
				lastBotCanonical = lastBot.Canonical
			}
		}

		duration := max(newestTS-oldestTS, int64(1))
		avgInterval := float64(duration) / float64(ga.summary.MessageCount)
		silentTime := float64(nowUnix - newestTS)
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
				chosen, ok := e.pickSpeakAnswer(answers, gid, nowUnix)
				if !ok {
					continue
				}
				if e.isBlacklisted(ctx, chosen.Keywords, gid) {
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
					nextChosen, ok := e.pickSpeakAnswer(nextAnswers, gid, nowUnix)
					if !ok {
						break
					}
					if e.isBlacklisted(ctx, nextChosen.Keywords, gid) {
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
			if rand.Float64() < memeSpeakFallbackProb {
				if meme, ok := e.pickPopularMeme(ctx, gid, lastBotCanonical, nil, banWords, minPopularMemePool, true); ok {
					speakList = append(speakList, meme)
				}
			}
		} else if rand.Float64() < memeSpeakProbability {
			if meme, ok := e.pickPopularMeme(ctx, gid, lastBotCanonical, nil, banWords, minPopularMemePool, true); ok {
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
			speakers := make([]string, 0, len(ga.summary.RecentSpeakers))
			for _, uid := range ga.summary.RecentSpeakers {
				if uid != "" && uid != botID && !slices.Contains(speakers, uid) {
					speakers = append(speakers, uid)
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

func (e *Engine) pickSpeakAnswer(answers []ChatAnswer, groupID string, nowUnix int64) (ChatAnswer, bool) {
	if len(answers) == 0 {
		return ChatAnswer{}, false
	}
	var wBuf [16]float64
	var weights []float64
	if len(answers) <= len(wBuf) {
		weights = wBuf[:len(answers)]
	} else {
		weights = make([]float64, len(answers))
	}
	total := 0.0
	for i, a := range answers {
		w := float64(max(a.Count, 1)) * freshnessMultiplier(a.UpdatedAt, nowUnix)
		w *= thompsonMultiplier(float64(a.Count), a.PosFeedback, a.NegFeedback)
		if e.isRecentBotReply(groupID, a.Keywords) {
			w *= repeatPenaltyFactor
		}
		weights[i] = w
		total += w
	}
	if total <= 0 {
		return ChatAnswer{}, false
	}
	r := rand.Float64() * total
	acc := 0.0
	for i, w := range weights {
		acc += w
		if r < acc {
			return answers[i], true
		}
	}
	return answers[len(answers)-1], true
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

// RunBackground runs proactive warm-up speaking every 3 minutes, hourly message
// retention cleanup, and optional background AI embedding/OCR/VLM indexing until ctx is cancelled.
func (e *Engine) RunBackground(ctx context.Context, bot platform.Bot) {
	if e == nil || bot == nil {
		return
	}
	if e.aiClient() != nil {
		go e.runAIWorker(ctx)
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

func (e *Engine) runAIWorker(ctx context.Context) {
	// Gently backfill existing contexts and memes once on startup, then process live arrivals.
	go e.runStartupAIBackfill(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case c := <-e.aiEmbedCh:
			e.embedSingleContext(ctx, c)
		case mediaID := <-e.aiMediaCh:
			e.tagSingleMedia(ctx, mediaID)
		}
	}
}

func (e *Engine) embedSingleContext(ctx context.Context, c ChatContext) {
	ai := e.aiClient()
	if !ai.HasEmbedding() || HasMediaTokens(c.Keywords) || e.ctxVecs.Has(c.ID) {
		return
	}
	vecs, err := ai.EmbedBatch(ctx, []string{c.Keywords})
	if err != nil || len(vecs) == 0 {
		return
	}
	if err := e.store.UpsertContextEmbedding(ctx, c.ID, vecs[0], e.now().Unix()); err == nil {
		e.ctxVecs.Upsert(c.ID, vecs[0])
	}
}

func (e *Engine) tagSingleMedia(ctx context.Context, mediaID string) {
	ai := e.aiClient()
	if e.media == nil || (!ai.HasVision() && !ai.HasEmbedding()) {
		return
	}
	e.mediaTagsMu.RLock()
	existing, hasExisting := e.mediaTags[mediaID]
	e.mediaTagsMu.RUnlock()

	needVision := ai.HasVision() && (!hasExisting || existing.VLMDesc == "")
	needEmbed := ai.HasEmbedding() && !e.memeVecs.Has(mediaID)
	if !needVision && !needEmbed {
		return
	}

	tag := existing
	tag.MediaID = mediaID
	if needVision {
		data, _, err := e.media.LoadMedia(mediaID)
		if err != nil || len(data) == 0 {
			return
		}
		b64 := EncodeImageForAI(data, mediaID)
		if desc, tags, vErr := ai.VisionTag(ctx, b64); vErr == nil {
			if desc != "" {
				tag.VLMDesc = desc
			}
			if len(tags) > 0 {
				tag.Tags = tags
			}
		}
	}

	// Build combined searchable description from VLM description + emotion/scene tags.
	var parts []string
	if tag.VLMDesc != "" {
		parts = append(parts, tag.VLMDesc)
	}
	if len(tag.Tags) > 0 {
		parts = append(parts, strings.Join(tag.Tags, " "))
	}
	summary := strings.TrimSpace(strings.Join(parts, " "))
	if summary != "" && ai.HasEmbedding() {
		if vecs, embErr := ai.EmbedBatch(ctx, []string{summary}); embErr == nil && len(vecs) > 0 {
			tag.Embedding = vecs[0]
		}
	}
	if tag.VLMDesc == "" && len(tag.Embedding) == 0 {
		return
	}
	tag.UpdatedAt = e.now().Unix()
	if err := e.store.UpsertMediaTag(ctx, tag); err == nil {
		e.mediaTagsMu.Lock()
		e.mediaTags[mediaID] = tag
		e.mediaTagsMu.Unlock()
		if len(tag.Embedding) > 0 {
			e.memeVecs.Upsert(mediaID, tag.Embedding)
		}
	}
}

func (e *Engine) runStartupAIBackfill(ctx context.Context) {
	ai := e.aiClient()
	if ai == nil {
		return
	}
	// Backfill missing context embeddings in gentle batches of 32.
	if ai.HasEmbedding() {
		if contexts, err := e.store.ListAllContexts(ctx); err == nil {
			var missing []ChatContext
			for _, c := range contexts {
				if !HasMediaTokens(c.Keywords) && !e.ctxVecs.Has(c.ID) {
					missing = append(missing, c)
				}
			}
			if len(missing) > 0 {
				log.Printf("learning ai backfill contexts missing=%d", len(missing))
				embedded := 0
				for i := 0; i < len(missing); i += 32 {
					if ctx.Err() != nil {
						return
					}
					end := min(i+32, len(missing))
					batch := missing[i:end]
					texts := make([]string, len(batch))
					for j, c := range batch {
						texts[j] = c.Keywords
					}
					vecs, err := ai.EmbedBatch(ctx, texts)
					if err != nil {
						log.Printf("learning ai context backfill paused error=%v", err)
						break
					}
					nowUnix := e.now().Unix()
					for j := 0; j < len(batch) && j < len(vecs); j++ {
						if err := e.store.UpsertContextEmbedding(ctx, batch[j].ID, vecs[j], nowUnix); err == nil {
							e.ctxVecs.Upsert(batch[j].ID, vecs[j])
							embedded++
						}
					}
				}
				log.Printf("learning ai backfill contexts done embedded=%d total_vectors=%d", embedded, e.ctxVecs.Len())
			}
		}
	}

	// Backfill untagged or un-embedded cached memes (VLM + semantic embedding).
	if e.media != nil && (ai.HasVision() || ai.HasEmbedding()) {
		ids := e.media.ListMediaIDs()
		var todo []string
		e.mediaTagsMu.RLock()
		for _, id := range ids {
			tag, exists := e.mediaTags[id]
			if (ai.HasVision() && (!exists || tag.VLMDesc == "")) || (ai.HasEmbedding() && exists && tag.VLMDesc != "" && !e.memeVecs.Has(id)) {
				todo = append(todo, id)
			}
		}
		e.mediaTagsMu.RUnlock()
		if len(todo) > 0 {
			log.Printf("learning ai backfill memes todo=%d", len(todo))
			for _, id := range todo {
				if ctx.Err() != nil {
					return
				}
				e.tagSingleMedia(ctx, id)
			}
			log.Printf("learning ai backfill memes done tagged_vectors=%d", e.memeVecs.Len())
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
