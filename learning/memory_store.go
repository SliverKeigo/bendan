package learning

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
)

type answerLookupKey struct {
	contextID int64
	groupID   string
	keywords  string
}

type memeHitStat struct {
	total       int
	posFeedback float64
	negFeedback float64
	updatedAt   int64
}

// MemoryStore is a concurrency-safe in-memory implementation of Store used for
// offline unit tests, property tests, and fallback environments.
type MemoryStore struct {
	mu            sync.RWMutex
	globalCfg     GlobalConfig
	groupCfgs     map[string]GroupConfig
	messages      []ChatMessage
	msgsByGroup   map[string][]ChatMessage // kept sorted by (Timestamp ASC, ID ASC)
	contexts      map[int64]*ChatContext
	hotContexts   map[int64]*ChatContext // contexts with Count >= 2 for O(|Hot|) speak queries
	ctxByKeyword  map[string]int64
	answers       map[int64]*ChatAnswer
	answersByCtx  map[int64][]*ChatAnswer
	answerByKey   map[answerLookupKey]*ChatAnswer
	kwGroupCounts map[string]map[string]int
	popularMemes  map[string]map[string]*memeHitStat
	ctxEmbeddings map[int64][]float32
	mediaTags     map[string]MediaTag
	blacklist     map[string]*BlacklistEntry
	nextID        int64
}

// NewMemoryStore initializes an empty MemoryStore with default configuration.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		globalCfg:     DefaultGlobalConfig(),
		groupCfgs:     make(map[string]GroupConfig),
		msgsByGroup:   make(map[string][]ChatMessage),
		contexts:      make(map[int64]*ChatContext),
		hotContexts:   make(map[int64]*ChatContext),
		ctxByKeyword:  make(map[string]int64),
		answers:       make(map[int64]*ChatAnswer),
		answersByCtx:  make(map[int64][]*ChatAnswer),
		answerByKey:   make(map[answerLookupKey]*ChatAnswer),
		kwGroupCounts: make(map[string]map[string]int),
		popularMemes:  make(map[string]map[string]*memeHitStat),
		ctxEmbeddings: make(map[int64][]float32),
		mediaTags:     make(map[string]MediaTag),
		blacklist:     make(map[string]*BlacklistEntry),
		nextID:        1,
	}
}

func (m *MemoryStore) allocID() int64 {
	id := m.nextID
	m.nextID++
	return id
}

func (m *MemoryStore) Close() {}

func (m *MemoryStore) GetGlobalConfig(context.Context) (GlobalConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.globalCfg
	cp.BanWords = slices.Clone(cp.BanWords)
	cp.BanUsers = slices.Clone(cp.BanUsers)
	cp.Dictionary = slices.Clone(cp.Dictionary)
	return cp, nil
}

func (m *MemoryStore) SaveGlobalConfig(_ context.Context, cfg GlobalConfig) error {
	cfg.Normalize()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.globalCfg = cfg
	m.globalCfg.BanWords = slices.Clone(cfg.BanWords)
	m.globalCfg.BanUsers = slices.Clone(cfg.BanUsers)
	m.globalCfg.Dictionary = slices.Clone(cfg.Dictionary)
	return nil
}

func (m *MemoryStore) GetGroupConfig(_ context.Context, groupID string) (GroupConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg, ok := m.groupCfgs[groupID]
	if !ok {
		return DefaultGroupConfig(groupID), nil
	}
	cfg.BanWords = slices.Clone(cfg.BanWords)
	cfg.BanUsers = slices.Clone(cfg.BanUsers)
	cfg.AnswerThresholdWeights = slices.Clone(cfg.AnswerThresholdWeights)
	return cfg, nil
}

func (m *MemoryStore) SaveGroupConfig(_ context.Context, cfg GroupConfig) error {
	cfg.Normalize()
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg.BanWords = slices.Clone(cfg.BanWords)
	cfg.BanUsers = slices.Clone(cfg.BanUsers)
	cfg.AnswerThresholdWeights = slices.Clone(cfg.AnswerThresholdWeights)
	m.groupCfgs[cfg.GroupID] = cfg
	return nil
}

func (m *MemoryStore) ListConfiguredGroups(context.Context) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := make(map[string]struct{})
	for gid := range m.groupCfgs {
		seen[gid] = struct{}{}
	}
	for _, msg := range m.messages {
		seen[msg.GroupID] = struct{}{}
	}
	for _, a := range m.answers {
		seen[a.GroupID] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for gid := range seen {
		if gid != "" {
			out = append(out, gid)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (m *MemoryStore) SaveMessage(_ context.Context, msg ChatMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg.ID = m.allocID()
	msg.KeywordSet = slices.Clone(msg.KeywordSet)
	m.messages = append(m.messages, msg)

	gList := m.msgsByGroup[msg.GroupID]
	if len(gList) == 0 || msg.Timestamp >= gList[len(gList)-1].Timestamp {
		m.msgsByGroup[msg.GroupID] = append(gList, msg)
	} else {
		idx := len(gList)
		for idx > 0 && (gList[idx-1].Timestamp > msg.Timestamp || (gList[idx-1].Timestamp == msg.Timestamp && gList[idx-1].ID > msg.ID)) {
			idx--
		}
		gList = append(gList, ChatMessage{})
		copy(gList[idx+1:], gList[idx:])
		gList[idx] = msg
		m.msgsByGroup[msg.GroupID] = gList
	}
	return nil
}

func (m *MemoryStore) FindMessageByMessageID(_ context.Context, groupID, messageID string) (*ChatMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	gList := m.msgsByGroup[groupID]
	for i := len(gList) - 1; i >= 0; i-- {
		msg := gList[i]
		if msg.MessageID == messageID {
			cp := msg
			cp.KeywordSet = slices.Clone(msg.KeywordSet)
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemoryStore) FindLatestBotMessage(_ context.Context, groupID, botUserID string) (*ChatMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	gList := m.msgsByGroup[groupID]
	for i := len(gList) - 1; i >= 0; i-- {
		msg := gList[i]
		if msg.UserID == botUserID {
			cp := msg
			cp.KeywordSet = slices.Clone(msg.KeywordSet)
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemoryStore) ListRecentGroupMessages(_ context.Context, groupID string, sinceUnix int64, limit int) ([]ChatMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	gList := m.msgsByGroup[groupID]
	if len(gList) == 0 {
		return nil, nil
	}
	capHint := len(gList)
	if limit > 0 && limit < capHint {
		capHint = limit
	}
	out := make([]ChatMessage, 0, capHint)
	for i := len(gList) - 1; i >= 0; i-- {
		msg := gList[i]
		if msg.Timestamp < sinceUnix {
			break
		}
		cp := msg
		cp.KeywordSet = slices.Clone(msg.KeywordSet)
		out = append(out, cp)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemoryStore) HasBotSentRecently(_ context.Context, groupID, botUserID, canonical string, sinceUnix int64, limit int) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	gList := m.msgsByGroup[groupID]
	checked := 0
	for i := len(gList) - 1; i >= 0; i-- {
		msg := gList[i]
		if msg.Timestamp < sinceUnix {
			break
		}
		if msg.UserID == botUserID && msg.Canonical == canonical {
			return true, nil
		}
		checked++
		if limit > 0 && checked >= limit {
			break
		}
	}
	return false, nil
}

func (m *MemoryStore) ListMessagesSince(_ context.Context, sinceUnix int64, minGroupMessages int) (map[string][]ChatMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	grouped := make(map[string][]ChatMessage)
	for gid, gList := range m.msgsByGroup {
		if len(gList) < minGroupMessages {
			continue
		}
		// Count matching tail messages first.
		start := len(gList)
		for start > 0 && gList[start-1].Timestamp >= sinceUnix {
			start--
		}
		cnt := len(gList) - start
		if cnt < minGroupMessages {
			continue
		}
		list := make([]ChatMessage, cnt)
		for i := 0; i < cnt; i++ {
			cp := gList[len(gList)-1-i]
			cp.KeywordSet = slices.Clone(cp.KeywordSet)
			list[i] = cp
		}
		grouped[gid] = list
	}
	return grouped, nil
}

func (m *MemoryStore) ListActiveGroupSummaries(_ context.Context, sinceUnix int64, minGroupMessages, recentSpeakerLimit int) ([]GroupActivitySummary, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []GroupActivitySummary
	for gid, gList := range m.msgsByGroup {
		if len(gList) < minGroupMessages {
			continue
		}
		start := len(gList)
		for start > 0 && gList[start-1].Timestamp >= sinceUnix {
			start--
		}
		cnt := len(gList) - start
		if cnt < minGroupMessages {
			continue
		}
		limit := recentSpeakerLimit
		if limit <= 0 || limit > cnt {
			limit = cnt
		}
		speakers := make([]string, limit)
		for i := 0; i < limit; i++ {
			speakers[i] = gList[len(gList)-1-i].UserID
		}
		out = append(out, GroupActivitySummary{
			GroupID:        gid,
			MessageCount:   cnt,
			OldestTS:       gList[start].Timestamp,
			NewestTS:       gList[len(gList)-1].Timestamp,
			RecentSpeakers: speakers,
		})
	}
	return out, nil
}

func (m *MemoryStore) PruneMessagesBefore(_ context.Context, beforeUnix int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.messages[:0]
	var removed int64
	for _, msg := range m.messages {
		if msg.Timestamp < beforeUnix {
			removed++
			continue
		}
		kept = append(kept, msg)
	}
	m.messages = kept
	for gid, gList := range m.msgsByGroup {
		cut := 0
		for cut < len(gList) && gList[cut].Timestamp < beforeUnix {
			cut++
		}
		if cut == len(gList) {
			delete(m.msgsByGroup, gid)
		} else if cut > 0 {
			m.msgsByGroup[gid] = append([]ChatMessage(nil), gList[cut:]...)
		}
	}
	return removed, nil
}

func (m *MemoryStore) rebuildPopularMemesLocked() {
	m.popularMemes = make(map[string]map[string]*memeHitStat)
	for _, a := range m.answers {
		if !isPureMemeCanonical(a.Keywords) {
			continue
		}
		gm := m.popularMemes[a.GroupID]
		if gm == nil {
			gm = make(map[string]*memeHitStat)
			m.popularMemes[a.GroupID] = gm
		}
		st := gm[a.Keywords]
		if st == nil {
			st = &memeHitStat{}
			gm[a.Keywords] = st
		}
		st.total += a.Count
		st.posFeedback += a.PosFeedback
		st.negFeedback += a.NegFeedback
		if a.UpdatedAt > st.updatedAt {
			st.updatedAt = a.UpdatedAt
		}
	}
}

func (m *MemoryStore) removeAnswerLocked(a *ChatAnswer) {
	delete(m.answers, a.ID)
	delete(m.answerByKey, answerLookupKey{contextID: a.ContextID, groupID: a.GroupID, keywords: a.Keywords})

	if list := m.answersByCtx[a.ContextID]; len(list) > 0 {
		for i, item := range list {
			if item.ID == a.ID {
				list[i] = list[len(list)-1]
				list = list[:len(list)-1]
				break
			}
		}
		if len(list) == 0 {
			delete(m.answersByCtx, a.ContextID)
		} else {
			m.answersByCtx[a.ContextID] = list
		}
	}

	if gm := m.kwGroupCounts[a.Keywords]; gm != nil {
		gm[a.GroupID]--
		if gm[a.GroupID] <= 0 {
			delete(gm, a.GroupID)
		}
		if len(gm) == 0 {
			delete(m.kwGroupCounts, a.Keywords)
		}
	}

	if isPureMemeCanonical(a.Keywords) {
		if gm := m.popularMemes[a.GroupID]; gm != nil {
			if st := gm[a.Keywords]; st != nil {
				st.total -= a.Count
				if st.total <= 0 {
					delete(gm, a.Keywords)
				}
			}
			if len(gm) == 0 {
				delete(m.popularMemes, a.GroupID)
			}
		}
	}
}

func (m *MemoryStore) UpsertLearningPair(_ context.Context, contextKeywords, answerKeywords, groupID, answerCanonical string, nowUnix int64, maxCount, maxVariants int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ctxID, ok := m.ctxByKeyword[contextKeywords]
	if !ok {
		ctxID = m.allocID()
		m.contexts[ctxID] = &ChatContext{ID: ctxID, Keywords: contextKeywords, Count: 1, UpdatedAt: nowUnix}
		m.ctxByKeyword[contextKeywords] = ctxID
	} else {
		c := m.contexts[ctxID]
		if maxCount <= 0 || c.Count < maxCount {
			c.Count++
		}
		c.UpdatedAt = nowUnix
		if c.Count >= 2 {
			m.hotContexts[ctxID] = c
		}
	}

	key := answerLookupKey{contextID: ctxID, groupID: groupID, keywords: answerKeywords}
	if a, exists := m.answerByKey[key]; exists {
		delta := 0
		if maxCount <= 0 || a.Count < maxCount {
			a.Count++
			delta = 1
		}
		a.UpdatedAt = nowUnix
		if !slices.Contains(a.Messages, answerCanonical) {
			a.Messages = append(a.Messages, answerCanonical)
			if maxVariants > 0 && len(a.Messages) > maxVariants {
				a.Messages = a.Messages[len(a.Messages)-maxVariants:]
			}
		}
		if isPureMemeCanonical(answerKeywords) {
			gm := m.popularMemes[groupID]
			if gm == nil {
				gm = make(map[string]*memeHitStat)
				m.popularMemes[groupID] = gm
			}
			st := gm[answerKeywords]
			if st == nil {
				st = &memeHitStat{}
				gm[answerKeywords] = st
			}
			st.total += delta
			if nowUnix > st.updatedAt {
				st.updatedAt = nowUnix
			}
		}
		return a.Count, nil
	}

	aid := m.allocID()
	a := &ChatAnswer{
		ID:        aid,
		ContextID: ctxID,
		GroupID:   groupID,
		Keywords:  answerKeywords,
		Count:     1,
		UpdatedAt: nowUnix,
		Messages:  []string{answerCanonical},
	}
	m.answers[aid] = a
	m.answerByKey[key] = a
	m.answersByCtx[ctxID] = append(m.answersByCtx[ctxID], a)

	gm := m.kwGroupCounts[answerKeywords]
	if gm == nil {
		gm = make(map[string]int)
		m.kwGroupCounts[answerKeywords] = gm
	}
	gm[groupID]++

	if isPureMemeCanonical(answerKeywords) {
		pm := m.popularMemes[groupID]
		if pm == nil {
			pm = make(map[string]*memeHitStat)
			m.popularMemes[groupID] = pm
		}
		st := pm[answerKeywords]
		if st == nil {
			st = &memeHitStat{}
			pm[answerKeywords] = st
		}
		st.total++
		if nowUnix > st.updatedAt {
			st.updatedAt = nowUnix
		}
	}
	return 1, nil
}

func (m *MemoryStore) CapLearnCounts(_ context.Context, maxCount int) error {
	if maxCount < 1 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, c := range m.contexts {
		if c.Count > maxCount {
			c.Count = maxCount
			if c.Count < 2 {
				delete(m.hotContexts, id)
			}
		}
	}
	cappedMeme := false
	for _, a := range m.answers {
		if a.Count > maxCount {
			a.Count = maxCount
			if isPureMemeCanonical(a.Keywords) {
				cappedMeme = true
			}
		}
	}
	if cappedMeme {
		m.rebuildPopularMemesLocked()
	}
	return nil
}

func (m *MemoryStore) FindContext(_ context.Context, keywords string) (*ChatContext, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.ctxByKeyword[keywords]
	if !ok {
		return nil, nil
	}
	cp := *m.contexts[id]
	return &cp, nil
}

func (m *MemoryStore) ListAllContexts(context.Context) ([]ChatContext, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ChatContext, 0, len(m.contexts))
	for _, c := range m.contexts {
		out = append(out, *c)
	}
	return out, nil
}

func (m *MemoryStore) collectCandidatesLocked(contextID int64, groupID string, minCount, crossGroupThreshold int, out []ChatAnswer) []ChatAnswer {
	for _, a := range m.answersByCtx[contextID] {
		if a.Count < minCount {
			continue
		}
		if a.GroupID == groupID || len(m.kwGroupCounts[a.Keywords]) >= crossGroupThreshold {
			cp := *a
			cp.Messages = slices.Clone(a.Messages)
			out = append(out, cp)
		}
	}
	return out
}

func (m *MemoryStore) ListCandidateAnswers(_ context.Context, contextID int64, groupID string, minCount, crossGroupThreshold int) ([]ChatAnswer, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := m.collectCandidatesLocked(contextID, groupID, minCount, crossGroupThreshold, nil)
	slices.SortFunc(out, func(a, b ChatAnswer) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (m *MemoryStore) ListCandidateAnswersBatch(_ context.Context, contextIDs []int64, groupID string, minCount, crossGroupThreshold int) ([]ChatAnswer, error) {
	if len(contextIDs) == 0 {
		return nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ChatAnswer
	for _, cid := range contextIDs {
		out = m.collectCandidatesLocked(cid, groupID, minCount, crossGroupThreshold, out)
	}
	slices.SortFunc(out, func(a, b ChatAnswer) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (m *MemoryStore) ListSpeakContexts(_ context.Context, minCount, limit int) ([]ChatContext, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	source := m.contexts
	if minCount >= 2 {
		source = m.hotContexts
	}
	var out []ChatContext
	for _, c := range source {
		if c.Count >= minCount {
			out = append(out, *c)
		}
	}
	slices.SortFunc(out, func(a, b ChatContext) int {
		return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) ListGroupAnswersForContext(_ context.Context, contextID int64, groupID string, minCount int) ([]ChatAnswer, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ChatAnswer
	for _, a := range m.answersByCtx[contextID] {
		if a.GroupID == groupID && a.Count >= minCount {
			cp := *a
			cp.Messages = slices.Clone(a.Messages)
			out = append(out, cp)
		}
	}
	slices.SortFunc(out, func(a, b ChatAnswer) int {
		return cmp.Compare(b.Count, a.Count)
	})
	return out, nil
}

func (m *MemoryStore) ListPopularMemes(_ context.Context, groupID string, minTotalHits, limit int) ([]PopularMeme, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	gm := m.popularMemes[groupID]
	if len(gm) == 0 {
		return nil, nil
	}
	out := make([]PopularMeme, 0, len(gm))
	for kw, st := range gm {
		if st.total < minTotalHits {
			continue
		}
		out = append(out, PopularMeme{
			GroupID:     groupID,
			Keywords:    kw,
			Count:       st.total,
			PosFeedback: st.posFeedback,
			NegFeedback: st.negFeedback,
			UpdatedAt:   st.updatedAt,
		})
	}
	slices.SortFunc(out, func(a, b PopularMeme) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.Keywords, b.Keywords)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) RecordAnswerFeedback(_ context.Context, groupID, answerKeywords, answerCanonical string, posDelta, negDelta float64) error {
	if groupID == "" || (answerKeywords == "" && answerCanonical == "") || (posDelta == 0 && negDelta == 0) {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	matchedMemeKW := ""
	for _, a := range m.answers {
		if a.GroupID != groupID {
			continue
		}
		if a.Keywords == answerKeywords || (answerCanonical != "" && slices.Contains(a.Messages, answerCanonical)) {
			a.PosFeedback += posDelta
			a.NegFeedback += negDelta
			if isPureMemeCanonical(a.Keywords) {
				matchedMemeKW = a.Keywords
			}
		}
	}
	if matchedMemeKW != "" {
		if gm := m.popularMemes[groupID]; gm != nil {
			if st := gm[matchedMemeKW]; st != nil {
				st.posFeedback += posDelta
				st.negFeedback += negDelta
			}
		}
	}
	return nil
}

func (m *MemoryStore) UpsertContextEmbedding(_ context.Context, contextID int64, embedding []float32, _ int64) error {
	if contextID <= 0 || len(embedding) == 0 {
		return nil
	}
	m.mu.Lock()
	m.ctxEmbeddings[contextID] = slices.Clone(embedding)
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) ListAllContextEmbeddings(context.Context) ([]ContextEmbedding, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ContextEmbedding, 0, len(m.ctxEmbeddings))
	for id, vec := range m.ctxEmbeddings {
		out = append(out, ContextEmbedding{ContextID: id, Embedding: slices.Clone(vec)})
	}
	return out, nil
}

func (m *MemoryStore) UpsertMediaTag(_ context.Context, tag MediaTag) error {
	if tag.MediaID == "" {
		return nil
	}
	cp := tag
	cp.Tags = slices.Clone(tag.Tags)
	cp.Embedding = slices.Clone(tag.Embedding)
	m.mu.Lock()
	m.mediaTags[tag.MediaID] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) ListAllMediaTags(context.Context) ([]MediaTag, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]MediaTag, 0, len(m.mediaTags))
	for _, t := range m.mediaTags {
		cp := t
		cp.Tags = slices.Clone(t.Tags)
		cp.Embedding = slices.Clone(t.Embedding)
		out = append(out, cp)
	}
	return out, nil
}

func (m *MemoryStore) IsBlacklisted(_ context.Context, keywords, groupID string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.blacklist[keywords]
	if !ok {
		return false, nil
	}
	return b.GlobalBan || slices.Contains(b.BanGroupIDs, groupID), nil
}

func (m *MemoryStore) ListAllBlacklist(context.Context) ([]BlacklistEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]BlacklistEntry, 0, len(m.blacklist))
	for _, b := range m.blacklist {
		cp := *b
		cp.BanGroupIDs = slices.Clone(b.BanGroupIDs)
		out = append(out, cp)
	}
	return out, nil
}

func (m *MemoryStore) BanKeywords(_ context.Context, keywords, groupID string, forceGlobal bool, nowUnix int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.blacklist[keywords]
	if !ok {
		b = &BlacklistEntry{ID: m.allocID(), Keywords: keywords, BanGroupIDs: []string{}}
		m.blacklist[keywords] = b
	}
	if groupID != "" && !slices.Contains(b.BanGroupIDs, groupID) {
		b.BanGroupIDs = append(b.BanGroupIDs, groupID)
	}
	if forceGlobal || len(b.BanGroupIDs) >= 2 {
		b.GlobalBan = true
	}
	b.UpdatedAt = nowUnix

	var toRemove []*ChatAnswer
	for _, a := range m.answers {
		if a.Keywords == keywords && (b.GlobalBan || groupID == "" || a.GroupID == groupID) {
			toRemove = append(toRemove, a)
		}
	}
	for _, a := range toRemove {
		m.removeAnswerLocked(a)
	}
	if ctxID, exists := m.ctxByKeyword[keywords]; exists {
		delete(m.ctxByKeyword, keywords)
		delete(m.contexts, ctxID)
		delete(m.hotContexts, ctxID)
		ctxAnswers := slices.Clone(m.answersByCtx[ctxID])
		for _, a := range ctxAnswers {
			m.removeAnswerLocked(a)
		}
	}
	return b.GlobalBan, nil
}

func (m *MemoryStore) UnbanKeywords(_ context.Context, keywords string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.blacklist[keywords]; !ok {
		return false, nil
	}
	delete(m.blacklist, keywords)
	return true, nil
}

func paginate[T any](items []T, page, perPage int) PageResult[T] {
	page, perPage = clampPage(page, perPage)
	total := int64(len(items))
	start := (page - 1) * perPage
	if start >= len(items) {
		return PageResult[T]{Items: []T{}, Total: total}
	}
	end := min(start+perPage, len(items))
	return PageResult[T]{Items: items[start:end], Total: total}
}

func (m *MemoryStore) QueryMessages(_ context.Context, groupID, userID, query string, page, perPage int) (PageResult[ChatMessage], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	qLower := strings.ToLower(query)
	var out []ChatMessage
	for _, msg := range m.messages {
		if groupID != "" && msg.GroupID != groupID {
			continue
		}
		if userID != "" && msg.UserID != userID {
			continue
		}
		if qLower != "" && !strings.Contains(strings.ToLower(msg.Canonical), qLower) && !strings.Contains(strings.ToLower(msg.PlainText), qLower) {
			continue
		}
		cp := msg
		cp.KeywordSet = slices.Clone(msg.KeywordSet)
		out = append(out, cp)
	}
	slices.SortFunc(out, func(a, b ChatMessage) int {
		if c := cmp.Compare(b.Timestamp, a.Timestamp); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return paginate(out, page, perPage), nil
}

func (m *MemoryStore) QueryContexts(_ context.Context, query string, page, perPage int) (PageResult[ChatContext], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	qLower := strings.ToLower(query)
	var out []ChatContext
	for _, c := range m.contexts {
		if qLower != "" && !strings.Contains(strings.ToLower(c.Keywords), qLower) {
			continue
		}
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b ChatContext) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
	})
	return paginate(out, page, perPage), nil
}

func (m *MemoryStore) QueryAnswers(_ context.Context, contextID int64, groupID, query string, page, perPage int) (PageResult[ChatAnswer], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	qLower := strings.ToLower(query)
	var out []ChatAnswer
	for _, a := range m.answers {
		if contextID != 0 && a.ContextID != contextID {
			continue
		}
		if groupID != "" && a.GroupID != groupID {
			continue
		}
		ctxKW := ""
		if c, ok := m.contexts[a.ContextID]; ok {
			ctxKW = c.Keywords
		}
		if qLower != "" {
			matched := strings.Contains(strings.ToLower(a.Keywords), qLower) || strings.Contains(strings.ToLower(ctxKW), qLower)
			if !matched {
				for _, msg := range a.Messages {
					if strings.Contains(strings.ToLower(msg), qLower) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}
		cp := *a
		cp.ContextKeywords = ctxKW
		cp.Messages = slices.Clone(a.Messages)
		out = append(out, cp)
	}
	slices.SortFunc(out, func(a, b ChatAnswer) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
	})
	return paginate(out, page, perPage), nil
}

func (m *MemoryStore) QueryBlacklist(_ context.Context, query string, page, perPage int) (PageResult[BlacklistEntry], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	qLower := strings.ToLower(query)
	var out []BlacklistEntry
	for _, b := range m.blacklist {
		if qLower != "" && !strings.Contains(strings.ToLower(b.Keywords), qLower) {
			continue
		}
		cp := *b
		cp.BanGroupIDs = slices.Clone(b.BanGroupIDs)
		out = append(out, cp)
	}
	slices.SortFunc(out, func(a, b BlacklistEntry) int {
		return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
	})
	return paginate(out, page, perPage), nil
}

func (m *MemoryStore) DeleteMessageByID(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, msg := range m.messages {
		if msg.ID == id {
			m.messages = append(m.messages[:i], m.messages[i+1:]...)
			if gList := m.msgsByGroup[msg.GroupID]; len(gList) > 0 {
				for j, gm := range gList {
					if gm.ID == id {
						gList = append(gList[:j], gList[j+1:]...)
						break
					}
				}
				if len(gList) == 0 {
					delete(m.msgsByGroup, msg.GroupID)
				} else {
					m.msgsByGroup[msg.GroupID] = gList
				}
			}
			return nil
		}
	}
	return nil
}

func (m *MemoryStore) DeleteContextByID(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.contexts[id]; ok {
		delete(m.ctxByKeyword, c.Keywords)
		delete(m.contexts, id)
		delete(m.hotContexts, id)
		delete(m.ctxEmbeddings, id)
	}
	ctxAnswers := slices.Clone(m.answersByCtx[id])
	for _, a := range ctxAnswers {
		m.removeAnswerLocked(a)
	}
	return nil
}

func (m *MemoryStore) DeleteAnswerByID(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a, ok := m.answers[id]; ok {
		m.removeAnswerLocked(a)
	}
	return nil
}

func (m *MemoryStore) DeleteBlacklistByID(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for kw, b := range m.blacklist {
		if b.ID == id {
			delete(m.blacklist, kw)
			return nil
		}
	}
	return nil
}

func (m *MemoryStore) GetMessageByID(_ context.Context, id int64) (*ChatMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, msg := range m.messages {
		if msg.ID == id {
			cp := msg
			cp.KeywordSet = slices.Clone(msg.KeywordSet)
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *MemoryStore) GetContextByID(_ context.Context, id int64) (*ChatContext, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.contexts[id]
	if !ok {
		return nil, nil
	}
	cp := *c
	return &cp, nil
}

func (m *MemoryStore) GetAnswerByID(_ context.Context, id int64) (*ChatAnswer, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.answers[id]
	if !ok {
		return nil, nil
	}
	cp := *a
	cp.Messages = slices.Clone(a.Messages)
	return &cp, nil
}

func (m *MemoryStore) Stats(context.Context) (Stats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return Stats{
		Messages:  int64(len(m.messages)),
		Contexts:  int64(len(m.contexts)),
		Answers:   int64(len(m.answers)),
		Blacklist: int64(len(m.blacklist)),
	}, nil
}

func (m *MemoryStore) GroupStats(_ context.Context, groupID string) (GroupStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var st GroupStats
	for _, msg := range m.messages {
		if msg.GroupID == groupID {
			st.Messages++
		}
	}
	for _, a := range m.answers {
		if a.GroupID == groupID {
			st.Answers++
		}
	}
	for _, b := range m.blacklist {
		if b.GlobalBan || slices.Contains(b.BanGroupIDs, groupID) {
			st.Blacklist++
		}
	}
	return st, nil
}
