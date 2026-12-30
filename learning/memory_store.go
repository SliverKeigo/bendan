package learning

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
)

// MemoryStore is a concurrency-safe in-memory implementation of Store used for
// offline unit tests, property tests, and fallback environments.
type MemoryStore struct {
	mu           sync.RWMutex
	globalCfg    GlobalConfig
	groupCfgs    map[string]GroupConfig
	messages     []ChatMessage
	contexts     map[int64]*ChatContext
	ctxByKeyword map[string]int64
	answers      map[int64]*ChatAnswer
	blacklist    map[string]*BlacklistEntry
	nextID       int64
}

// NewMemoryStore initializes an empty MemoryStore with default configuration.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		globalCfg:    DefaultGlobalConfig(),
		groupCfgs:    make(map[string]GroupConfig),
		contexts:     make(map[int64]*ChatContext),
		ctxByKeyword: make(map[string]int64),
		answers:      make(map[int64]*ChatAnswer),
		blacklist:    make(map[string]*BlacklistEntry),
		nextID:       1,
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
	return nil
}

func (m *MemoryStore) FindMessageByMessageID(_ context.Context, groupID, messageID string) (*ChatMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := len(m.messages) - 1; i >= 0; i-- {
		msg := m.messages[i]
		if msg.GroupID == groupID && msg.MessageID == messageID {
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
	var best *ChatMessage
	for i := range m.messages {
		msg := &m.messages[i]
		if msg.GroupID == groupID && msg.UserID == botUserID {
			if best == nil || msg.Timestamp > best.Timestamp || (msg.Timestamp == best.Timestamp && msg.ID > best.ID) {
				cp := *msg
				cp.KeywordSet = slices.Clone(msg.KeywordSet)
				best = &cp
			}
		}
	}
	return best, nil
}

func (m *MemoryStore) ListRecentGroupMessages(_ context.Context, groupID string, sinceUnix int64, limit int) ([]ChatMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ChatMessage
	for _, msg := range m.messages {
		if msg.GroupID == groupID && msg.Timestamp >= sinceUnix {
			cp := msg
			cp.KeywordSet = slices.Clone(msg.KeywordSet)
			out = append(out, cp)
		}
	}
	slices.SortFunc(out, func(a, b ChatMessage) int {
		if c := cmp.Compare(b.Timestamp, a.Timestamp); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) HasBotSentRecently(ctx context.Context, groupID, botUserID, canonical string, sinceUnix int64, limit int) (bool, error) {
	recent, err := m.ListRecentGroupMessages(ctx, groupID, sinceUnix, limit)
	if err != nil {
		return false, err
	}
	for _, msg := range recent {
		if msg.UserID == botUserID && msg.Canonical == canonical {
			return true, nil
		}
	}
	return false, nil
}

func (m *MemoryStore) ListMessagesSince(_ context.Context, sinceUnix int64, minGroupMessages int) (map[string][]ChatMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	grouped := make(map[string][]ChatMessage)
	for _, msg := range m.messages {
		if msg.Timestamp >= sinceUnix {
			cp := msg
			cp.KeywordSet = slices.Clone(msg.KeywordSet)
			grouped[msg.GroupID] = append(grouped[msg.GroupID], cp)
		}
	}
	for gid, list := range grouped {
		if len(list) < minGroupMessages {
			delete(grouped, gid)
			continue
		}
		slices.SortFunc(list, func(a, b ChatMessage) int {
			if c := cmp.Compare(b.Timestamp, a.Timestamp); c != 0 {
				return c
			}
			return cmp.Compare(b.ID, a.ID)
		})
		grouped[gid] = list
	}
	return grouped, nil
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
	return removed, nil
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
	}

	for _, a := range m.answers {
		if a.ContextID == ctxID && a.GroupID == groupID && a.Keywords == answerKeywords {
			if maxCount <= 0 || a.Count < maxCount {
				a.Count++
			}
			a.UpdatedAt = nowUnix
			if !slices.Contains(a.Messages, answerCanonical) {
				a.Messages = append(a.Messages, answerCanonical)
				if maxVariants > 0 && len(a.Messages) > maxVariants {
					a.Messages = a.Messages[len(a.Messages)-maxVariants:]
				}
			}
			return a.Count, nil
		}
	}

	aid := m.allocID()
	m.answers[aid] = &ChatAnswer{
		ID:        aid,
		ContextID: ctxID,
		GroupID:   groupID,
		Keywords:  answerKeywords,
		Count:     1,
		UpdatedAt: nowUnix,
		Messages:  []string{answerCanonical},
	}
	return 1, nil
}

func (m *MemoryStore) CapLearnCounts(_ context.Context, maxCount int) error {
	if maxCount < 1 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.contexts {
		if c.Count > maxCount {
			c.Count = maxCount
		}
	}
	for _, a := range m.answers {
		if a.Count > maxCount {
			a.Count = maxCount
		}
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

func (m *MemoryStore) ListCandidateAnswers(_ context.Context, contextID int64, groupID string, minCount, crossGroupThreshold int) ([]ChatAnswer, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	kwGroups := make(map[string]map[string]struct{})
	for _, a := range m.answers {
		g := kwGroups[a.Keywords]
		if g == nil {
			g = make(map[string]struct{})
			kwGroups[a.Keywords] = g
		}
		g[a.GroupID] = struct{}{}
	}

	var out []ChatAnswer
	for _, a := range m.answers {
		if a.ContextID != contextID || a.Count < minCount {
			continue
		}
		if a.GroupID == groupID || len(kwGroups[a.Keywords]) >= crossGroupThreshold {
			cp := *a
			cp.Messages = slices.Clone(a.Messages)
			out = append(out, cp)
		}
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
	var out []ChatContext
	for _, c := range m.contexts {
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
	for _, a := range m.answers {
		if a.ContextID == contextID && a.GroupID == groupID && a.Count >= minCount {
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

func (m *MemoryStore) ListPopularMemes(_ context.Context, groupID string, minTotalHits, limit int) ([]ChatAnswer, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	type agg struct {
		total     int
		updatedAt int64
	}
	byKey := make(map[string]agg)
	for _, a := range m.answers {
		if a.GroupID != groupID || !isPureMemeCanonical(a.Keywords) {
			continue
		}
		cur := byKey[a.Keywords]
		cur.total += a.Count
		if a.UpdatedAt > cur.updatedAt {
			cur.updatedAt = a.UpdatedAt
		}
		byKey[a.Keywords] = cur
	}

	var out []ChatAnswer
	for kw, st := range byKey {
		if st.total < minTotalHits {
			continue
		}
		out = append(out, ChatAnswer{
			GroupID:   groupID,
			Keywords:  kw,
			Count:     st.total,
			UpdatedAt: st.updatedAt,
			Messages:  []string{kw},
		})
	}
	slices.SortFunc(out, func(a, b ChatAnswer) int {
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

func (m *MemoryStore) IsBlacklisted(_ context.Context, keywords, groupID string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.blacklist[keywords]
	if !ok {
		return false, nil
	}
	return b.GlobalBan || slices.Contains(b.BanGroupIDs, groupID), nil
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

	for id, a := range m.answers {
		if a.Keywords == keywords && (b.GlobalBan || groupID == "" || a.GroupID == groupID) {
			delete(m.answers, id)
		}
	}
	if ctxID, exists := m.ctxByKeyword[keywords]; exists {
		delete(m.ctxByKeyword, keywords)
		delete(m.contexts, ctxID)
		for id, a := range m.answers {
			if a.ContextID == ctxID {
				delete(m.answers, id)
			}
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
	}
	for aid, a := range m.answers {
		if a.ContextID == id {
			delete(m.answers, aid)
		}
	}
	return nil
}

func (m *MemoryStore) DeleteAnswerByID(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.answers, id)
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
