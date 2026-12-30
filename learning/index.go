package learning

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"sync"
)

const (
	fuzzyMinSharedTokens = 2
	fuzzyMinSimilarity   = 0.55 // IDF-weighted Dice threshold (2-of-3 equal-IDF words ≈ 0.67)
	fuzzyMaxPostingDF    = 600
)

type indexedContext struct {
	id        int64
	keywords  string
	tokens    []string
	idfSum    float64
	count     int
	updatedAt int64
}

type scoredContext struct {
	contextID  int64
	similarity float64
	score      float64
}

// contextIndex is a lightweight in-memory inverted index over multi-keyword
// ChatContexts enabling sub-millisecond IDF-weighted Jaccard fuzzy retrieval
// without any database schema changes.
type contextIndex struct {
	mu          sync.RWMutex
	byID        map[int64]indexedContext
	idByKeyword map[string]int64
	postings    map[string][]int64
}

func newContextIndex() *contextIndex {
	return &contextIndex{
		byID:        make(map[int64]indexedContext),
		idByKeyword: make(map[string]int64),
		postings:    make(map[string][]int64),
	}
}

func splitIndexTokens(keywords string) []string {
	if keywords == "" || strings.Contains(keywords, "[meme:") || strings.Contains(keywords, "[face:") {
		return nil
	}
	if !strings.ContainsRune(keywords, ' ') {
		return nil
	}
	fields := strings.Fields(keywords)
	if len(fields) < 2 {
		return nil
	}
	// Deduplicate in-place while preserving order.
	out := fields[:0]
	for _, f := range fields {
		if f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

func (idx *contextIndex) Rebuild(contexts []ChatContext, tok *Tokenizer) {
	byID := make(map[int64]indexedContext, len(contexts))
	idByKW := make(map[string]int64, len(contexts))
	postings := make(map[string][]int64, len(contexts))

	for _, c := range contexts {
		tokens := splitIndexTokens(c.Keywords)
		if len(tokens) < 2 {
			continue
		}
		idfSum := 0.0
		for _, w := range tokens {
			idfSum += tok.IDF(w)
			postings[w] = append(postings[w], c.ID)
		}
		byID[c.ID] = indexedContext{
			id:        c.ID,
			keywords:  c.Keywords,
			tokens:    tokens,
			idfSum:    idfSum,
			count:     c.Count,
			updatedAt: c.UpdatedAt,
		}
		idByKW[c.Keywords] = c.ID
	}
	// Keep every posting list sorted ascending by context ID for zero-alloc K-way merge intersection.
	for _, list := range postings {
		slices.Sort(list)
	}

	idx.mu.Lock()
	idx.byID = byID
	idx.idByKeyword = idByKW
	idx.postings = postings
	idx.mu.Unlock()
}

func (idx *contextIndex) HasKeyword(keywords string) bool {
	idx.mu.RLock()
	_, ok := idx.idByKeyword[keywords]
	idx.mu.RUnlock()
	return ok
}

func (idx *contextIndex) TouchKeyword(keywords string, nowUnix int64, maxCount int) bool {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	id, ok := idx.idByKeyword[keywords]
	if !ok {
		return false
	}
	ic := idx.byID[id]
	if maxCount <= 0 || ic.count < maxCount {
		ic.count++
	}
	ic.updatedAt = nowUnix
	idx.byID[id] = ic
	return true
}

func (idx *contextIndex) Upsert(c ChatContext, tok *Tokenizer) {
	tokens := splitIndexTokens(c.Keywords)
	if len(tokens) < 2 {
		return
	}
	idfSum := 0.0
	for _, w := range tokens {
		idfSum += tok.IDF(w)
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	if existing, exists := idx.byID[c.ID]; exists {
		existing.count = c.Count
		existing.updatedAt = c.UpdatedAt
		idx.byID[c.ID] = existing
		return
	}
	idx.byID[c.ID] = indexedContext{
		id:        c.ID,
		keywords:  c.Keywords,
		tokens:    tokens,
		idfSum:    idfSum,
		count:     c.Count,
		updatedAt: c.UpdatedAt,
	}
	idx.idByKeyword[c.Keywords] = c.ID
	for _, w := range tokens {
		list := idx.postings[w]
		if len(list) == 0 || c.ID > list[len(list)-1] {
			idx.postings[w] = append(list, c.ID)
		} else {
			pos, exists := slices.BinarySearch(list, c.ID)
			if !exists {
				list = append(list, 0)
				copy(list[pos+1:], list[pos:])
				list[pos] = c.ID
				idx.postings[w] = list
			}
		}
	}
}

func (idx *contextIndex) RemoveByKeywords(keywords string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	id, ok := idx.idByKeyword[keywords]
	if !ok {
		return
	}
	ic := idx.byID[id]
	delete(idx.idByKeyword, keywords)
	delete(idx.byID, id)
	for _, w := range ic.tokens {
		list := idx.postings[w]
		if pos, found := slices.BinarySearch(list, id); found {
			list = append(list[:pos], list[pos+1:]...)
		}
		if len(list) == 0 {
			delete(idx.postings, w)
		} else {
			idx.postings[w] = list
		}
	}
}

// SearchFuzzy returns up to topK multi-keyword contexts sharing at least 2 keywords
// with queryTokens and meeting fuzzyMinSimilarity under IDF-weighted Jaccard.
// Uses a zero-allocation K-way merge over sorted posting lists.
func (idx *contextIndex) SearchFuzzy(queryTokens []string, excludeKeywords string, tok *Tokenizer, topK int) []scoredContext {
	if idx == nil || len(queryTokens) < fuzzyMinSharedTokens || topK <= 0 {
		return nil
	}

	// Deduplicate query tokens and compute IDF weights on stack.
	type qTok struct {
		word string
		idf  float64
	}
	var qBuf [8]qTok
	qList := qBuf[:0]
	qIDFSum := 0.0
	for _, w := range queryTokens {
		if w == "" {
			continue
		}
		dup := false
		for _, prev := range qList {
			if prev.word == w {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		wIDF := tok.IDF(w)
		if len(qList) < len(qBuf) {
			qList = append(qList, qTok{word: w, idf: wIDF})
		}
		qIDFSum += wIDF
	}
	if len(qList) < fuzzyMinSharedTokens || qIDFSum <= 0 {
		return nil
	}

	type activePosting struct {
		ids []int64
		idf float64
		pos int
	}
	var pBuf [8]activePosting
	active := pBuf[:0]

	idx.mu.RLock()
	for _, qt := range qList {
		posting := idx.postings[qt.word]
		if len(posting) == 0 {
			continue
		}
		if len(posting) > fuzzyMaxPostingDF && len(qList) > fuzzyMinSharedTokens {
			continue
		}
		active = append(active, activePosting{ids: posting, idf: qt.idf})
	}
	if len(active) < fuzzyMinSharedTokens {
		idx.mu.RUnlock()
		return nil
	}

	var results []scoredContext
	for {
		// Find smallest current contextID across non-exhausted posting lists.
		minID := int64(math.MaxInt64)
		remaining := 0
		for i := range active {
			if active[i].pos < len(active[i].ids) {
				remaining++
				if id := active[i].ids[active[i].pos]; id < minID {
					minID = id
				}
			}
		}
		if remaining < fuzzyMinSharedTokens {
			break
		}

		sharedCount := 0
		sharedIDF := 0.0
		for i := range active {
			if active[i].pos < len(active[i].ids) && active[i].ids[active[i].pos] == minID {
				sharedCount++
				sharedIDF += active[i].idf
				active[i].pos++
			}
		}
		if sharedCount < fuzzyMinSharedTokens {
			continue
		}

		ic, ok := idx.byID[minID]
		if !ok || ic.keywords == excludeKeywords {
			continue
		}
		denom := qIDFSum + ic.idfSum
		if denom <= 0 {
			continue
		}
		sim := (2.0 * sharedIDF) / denom
		if sim < fuzzyMinSimilarity {
			continue
		}
		rankScore := sim * (1.0 + 0.15*math.Log1p(float64(max(ic.count, 1))))
		results = append(results, scoredContext{
			contextID:  minID,
			similarity: sim,
			score:      rankScore,
		})
	}
	idx.mu.RUnlock()

	if len(results) == 0 {
		return nil
	}
	slices.SortFunc(results, func(a, b scoredContext) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return cmp.Compare(a.contextID, b.contextID)
	})
	if len(results) > topK {
		results = results[:topK]
	}
	return results
}
