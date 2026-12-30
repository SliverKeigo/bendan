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
	bigramMinShared      = 2
	bigramMinSimilarity  = 0.55
	bigramMaxContextRune = 12
)

type indexedContext struct {
	id        int64
	keywords  string
	tokens    []string
	idfSum    float64
	count     int
	updatedAt int64
}

type indexedBigramContext struct {
	id        int64
	keywords  string
	bigrams   []string
	count     int
	updatedAt int64
}

type scoredContext struct {
	contextID  int64
	similarity float64
	score      float64
}

// contextIndex is a lightweight in-memory inverted index over ChatContexts supporting:
// 1. Multi-keyword IDF-weighted Dice retrieval (zero-alloc K-way merge)
// 2. Short-phrase character 2-gram retrieval for 3..12 rune phrases where segmentation yields <2 tokens.
type contextIndex struct {
	mu             sync.RWMutex
	byID           map[int64]indexedContext
	idByKeyword    map[string]int64
	postings       map[string][]int64
	bigramByID     map[int64]indexedBigramContext
	bigramPostings map[string][]int64
}

func newContextIndex() *contextIndex {
	return &contextIndex{
		byID:           make(map[int64]indexedContext),
		idByKeyword:    make(map[string]int64),
		postings:       make(map[string][]int64),
		bigramByID:     make(map[int64]indexedBigramContext),
		bigramPostings: make(map[string][]int64),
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

func extractShortContextBigrams(keywords string) []string {
	if keywords == "" || strings.Contains(keywords, "[meme:") || strings.Contains(keywords, "[face:") || strings.ContainsRune(keywords, ' ') {
		return nil
	}
	if len([]rune(keywords)) > bigramMaxContextRune {
		return nil
	}
	return ExtractCharBigrams(keywords)
}

func (idx *contextIndex) Rebuild(contexts []ChatContext, tok *Tokenizer) {
	byID := make(map[int64]indexedContext, len(contexts))
	idByKW := make(map[string]int64, len(contexts))
	postings := make(map[string][]int64, len(contexts))
	bgByID := make(map[int64]indexedBigramContext, len(contexts)/2)
	bgPostings := make(map[string][]int64, len(contexts))

	for _, c := range contexts {
		if tokens := splitIndexTokens(c.Keywords); len(tokens) >= 2 {
			idfSum := 0.0
			for _, w := range tokens {
				nw := tok.NormalizeToken(w)
				if nw == "" {
					nw = w
				}
				idfSum += tok.IDF(nw)
				postings[nw] = append(postings[nw], c.ID)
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
		} else if bgs := extractShortContextBigrams(c.Keywords); len(bgs) >= bigramMinShared {
			for _, bg := range bgs {
				bgPostings[bg] = append(bgPostings[bg], c.ID)
			}
			bgByID[c.ID] = indexedBigramContext{
				id:        c.ID,
				keywords:  c.Keywords,
				bigrams:   bgs,
				count:     c.Count,
				updatedAt: c.UpdatedAt,
			}
			idByKW[c.Keywords] = c.ID
		}
	}
	// Keep every posting list sorted ascending by context ID for zero-alloc K-way merge intersection.
	for _, list := range postings {
		slices.Sort(list)
	}
	for _, list := range bgPostings {
		slices.Sort(list)
	}

	idx.mu.Lock()
	idx.byID = byID
	idx.idByKeyword = idByKW
	idx.postings = postings
	idx.bigramByID = bgByID
	idx.bigramPostings = bgPostings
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
	if ic, exists := idx.byID[id]; exists {
		if maxCount <= 0 || ic.count < maxCount {
			ic.count++
		}
		ic.updatedAt = nowUnix
		idx.byID[id] = ic
		return true
	}
	if bg, exists := idx.bigramByID[id]; exists {
		if maxCount <= 0 || bg.count < maxCount {
			bg.count++
		}
		bg.updatedAt = nowUnix
		idx.bigramByID[id] = bg
		return true
	}
	return false
}

func insertSortedID(list []int64, id int64) []int64 {
	if len(list) == 0 || id > list[len(list)-1] {
		return append(list, id)
	}
	pos, exists := slices.BinarySearch(list, id)
	if exists {
		return list
	}
	list = append(list, 0)
	copy(list[pos+1:], list[pos:])
	list[pos] = id
	return list
}

func (idx *contextIndex) Upsert(c ChatContext, tok *Tokenizer) {
	if tokens := splitIndexTokens(c.Keywords); len(tokens) >= 2 {
		normTokens := make([]string, len(tokens))
		idfSum := 0.0
		for i, w := range tokens {
			nw := tok.NormalizeToken(w)
			if nw == "" {
				nw = w
			}
			normTokens[i] = nw
			idfSum += tok.IDF(nw)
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
			tokens:    normTokens,
			idfSum:    idfSum,
			count:     c.Count,
			updatedAt: c.UpdatedAt,
		}
		idx.idByKeyword[c.Keywords] = c.ID
		for _, w := range normTokens {
			idx.postings[w] = insertSortedID(idx.postings[w], c.ID)
		}
		return
	}

	if bgs := extractShortContextBigrams(c.Keywords); len(bgs) >= bigramMinShared {
		idx.mu.Lock()
		defer idx.mu.Unlock()
		if existing, exists := idx.bigramByID[c.ID]; exists {
			existing.count = c.Count
			existing.updatedAt = c.UpdatedAt
			idx.bigramByID[c.ID] = existing
			return
		}
		idx.bigramByID[c.ID] = indexedBigramContext{
			id:        c.ID,
			keywords:  c.Keywords,
			bigrams:   bgs,
			count:     c.Count,
			updatedAt: c.UpdatedAt,
		}
		idx.idByKeyword[c.Keywords] = c.ID
		for _, bg := range bgs {
			idx.bigramPostings[bg] = insertSortedID(idx.bigramPostings[bg], c.ID)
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
	delete(idx.idByKeyword, keywords)
	if ic, exists := idx.byID[id]; exists {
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
	if bg, exists := idx.bigramByID[id]; exists {
		delete(idx.bigramByID, id)
		for _, w := range bg.bigrams {
			list := idx.bigramPostings[w]
			if pos, found := slices.BinarySearch(list, id); found {
				list = append(list[:pos], list[pos+1:]...)
			}
			if len(list) == 0 {
				delete(idx.bigramPostings, w)
			} else {
				idx.bigramPostings[w] = list
			}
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
		nw := tok.NormalizeToken(w)
		if nw == "" {
			continue
		}
		dup := false
		for _, prev := range qList {
			if prev.word == nw {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		wIDF := tok.IDF(nw)
		if len(qList) < len(qBuf) {
			qList = append(qList, qTok{word: nw, idf: wIDF})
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

// SearchShortBigram retrieves short contexts (3..12 runes) overlapping by >=2
// character bigrams using zero-alloc K-way merge and Dice similarity >= 0.55.
func (idx *contextIndex) SearchShortBigram(plainText, excludeKeywords string, topK int) []scoredContext {
	if idx == nil || topK <= 0 || len([]rune(plainText)) > bigramMaxContextRune {
		return nil
	}
	bgs := ExtractCharBigrams(plainText)
	if len(bgs) < bigramMinShared {
		return nil
	}
	if len(bgs) > 12 {
		bgs = bgs[:12]
	}

	type activePosting struct {
		ids []int64
		pos int
	}
	var pBuf [12]activePosting
	active := pBuf[:0]

	idx.mu.RLock()
	for _, bg := range bgs {
		posting := idx.bigramPostings[bg]
		if len(posting) == 0 || (len(posting) > fuzzyMaxPostingDF && len(bgs) > bigramMinShared) {
			continue
		}
		active = append(active, activePosting{ids: posting})
	}
	if len(active) < bigramMinShared {
		idx.mu.RUnlock()
		return nil
	}

	var results []scoredContext
	for {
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
		if remaining < bigramMinShared {
			break
		}

		shared := 0
		for i := range active {
			if active[i].pos < len(active[i].ids) && active[i].ids[active[i].pos] == minID {
				shared++
				active[i].pos++
			}
		}
		if shared < bigramMinShared {
			continue
		}

		bgc, ok := idx.bigramByID[minID]
		if !ok || bgc.keywords == excludeKeywords {
			continue
		}
		sim := float64(2*shared) / float64(len(bgs)+len(bgc.bigrams))
		if sim < bigramMinSimilarity {
			continue
		}
		rankScore := sim * (1.0 + 0.15*math.Log1p(float64(max(bgc.count, 1))))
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
