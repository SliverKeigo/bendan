package learning

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/go-ego/gse"
)

var (
	baseIDFOnce   sync.Once
	baseIDFMap    map[string]float64
	baseIDFMedian float64

	baseSegOnce sync.Once
	baseSeg     gse.Segmenter
	baseSegErr  error
)

func loadBaseSegmenter() (gse.Segmenter, error) {
	baseSegOnce.Do(func() {
		baseSeg, baseSegErr = buildSegmenter(nil)
	})
	return baseSeg, baseSegErr
}

func loadBaseIDF() (map[string]float64, float64) {
	baseIDFOnce.Do(func() {
		raw := gse.ZhIdf
		lines := strings.Count(raw, "\n") + 1
		m := make(map[string]float64, lines)
		vals := make([]float64, 0, lines)

		rest := raw
		for rest != "" {
			var line string
			var more bool
			line, rest, more = strings.Cut(rest, "\n")
			line = strings.TrimSpace(line)
			if line != "" {
				word, scoreStr, ok := strings.Cut(line, " ")
				if ok {
					if score, err := strconv.ParseFloat(strings.TrimSpace(scoreStr), 64); err == nil && score > 0 {
						m[word] = score
						vals = append(vals, score)
					}
				}
			}
			if !more {
				break
			}
		}

		median := 6.0
		if len(vals) > 0 {
			slices.Sort(vals)
			median = vals[len(vals)/2]
		}
		baseIDFMap = m
		baseIDFMedian = median
	})
	return baseIDFMap, baseIDFMedian
}

type tokenizerState struct {
	seg      gse.Segmenter
	stopMap  map[string]bool
	userDict []string
}

// Tokenizer wraps pure-Go gse segmentation and deterministic TF-IDF keyword extraction.
type Tokenizer struct {
	reloadMu sync.Mutex
	state    atomic.Pointer[tokenizerState]
	idf      map[string]float64
	median   float64
}

// NewTokenizer initializes a pure-Go gse segmenter using embedded Simplified Chinese
// dictionary, stop words, and IDF weights (compatible with CGO_ENABLED=0).
func NewTokenizer(customDict []string) (*Tokenizer, error) {
	var seg gse.Segmenter
	var err error
	if len(customDict) == 0 {
		seg, err = loadBaseSegmenter()
	} else {
		seg, err = buildSegmenter(customDict)
	}
	if err != nil {
		return nil, err
	}
	idf, median := loadBaseIDF()
	t := &Tokenizer{
		idf:    idf,
		median: median,
	}
	t.state.Store(&tokenizerState{
		seg:      seg,
		stopMap:  seg.StopWordMap,
		userDict: slices.Clone(customDict),
	})
	return t, nil
}

// IDF returns the inverse document frequency weight of word (defaulting to the corpus median).
func (t *Tokenizer) IDF(word string) float64 {
	if t == nil {
		return 6.0
	}
	if v, ok := t.idf[word]; ok {
		return v
	}
	return t.median
}

func buildSegmenter(customDict []string) (gse.Segmenter, error) {
	var seg gse.Segmenter
	seg.SkipLog = true
	seg.SkipSubSeg = true // saves ~40% dictionary RAM when CutSearch is unused
	if err := seg.LoadDictEmbed("zh_s"); err != nil {
		return gse.Segmenter{}, err
	}
	_ = seg.LoadStopEmbed()
	for _, word := range customDict {
		word = strings.TrimSpace(word)
		if word != "" {
			_ = seg.AddToken(word, 10000)
		}
	}
	return seg, nil
}

// SetCustomDict hot-reloads user dictionary terms safely.
func (t *Tokenizer) SetCustomDict(words []string) error {
	cleaned := make([]string, 0, len(words))
	seen := make(map[string]struct{}, len(words))
	for _, w := range words {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if _, dup := seen[w]; dup {
			continue
		}
		seen[w] = struct{}{}
		cleaned = append(cleaned, w)
	}

	t.reloadMu.Lock()
	defer t.reloadMu.Unlock()

	if cur := t.state.Load(); cur != nil && slices.Equal(cur.userDict, cleaned) {
		return nil
	}

	seg, err := buildSegmenter(cleaned)
	if err != nil {
		return err
	}
	t.state.Store(&tokenizerState{
		seg:      seg,
		stopMap:  seg.StopWordMap,
		userDict: cleaned,
	})
	return nil
}

type scoredWord struct {
	word  string
	score float64
}

func isMeaningfulToken(w string) bool {
	if utf8.RuneCountInString(w) < 2 {
		return false
	}
	hasWordChar := false
	for _, r := range w {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			hasWordChar = true
			break
		}
	}
	return hasWordChar
}

// ExtractKeywords returns up to topK keywords from plainText ranked deterministically
// by TF-IDF weight descending, breaking ties lexicographically.
func (t *Tokenizer) ExtractKeywords(plainText string, topK int) []string {
	if t == nil || topK <= 0 || strings.TrimSpace(plainText) == "" {
		return nil
	}

	st := t.state.Load()
	if st == nil {
		return nil
	}
	tokens := st.seg.Cut(plainText, true)
	stopMap := st.stopMap

	// Fast stack-allocated path for typical short chat messages (<= 16 unique tokens),
	// avoiding heap map allocation while preserving exact TF-IDF scoring.
	type tokenFreq struct {
		word  string
		count int
	}
	var small [16]tokenFreq
	smallLen := 0
	var spill map[string]int
	total := 0

	for _, w := range tokens {
		w = strings.TrimSpace(w)
		if !isMeaningfulToken(w) {
			continue
		}
		if stopMap != nil && stopMap[w] {
			continue
		}
		total++
		if spill != nil {
			spill[w]++
			continue
		}
		found := false
		for i := 0; i < smallLen; i++ {
			if small[i].word == w {
				small[i].count++
				found = true
				break
			}
		}
		if !found {
			if smallLen < len(small) {
				small[smallLen] = tokenFreq{word: w, count: 1}
				smallLen++
			} else {
				spill = make(map[string]int, len(small)*2)
				for i := 0; i < smallLen; i++ {
					spill[small[i].word] = small[i].count
				}
				spill[w] = 1
			}
		}
	}
	if total == 0 {
		return nil
	}

	invTotal := 1.0 / float64(total)
	var scoredBuf [16]scoredWord
	var scored []scoredWord
	if spill == nil {
		scored = scoredBuf[:smallLen]
		for i := 0; i < smallLen; i++ {
			idfVal, ok := t.idf[small[i].word]
			if !ok {
				idfVal = t.median
			}
			scored[i] = scoredWord{
				word:  small[i].word,
				score: float64(small[i].count) * invTotal * idfVal,
			}
		}
	} else {
		scored = make([]scoredWord, 0, len(spill))
		for w, count := range spill {
			idfVal, ok := t.idf[w]
			if !ok {
				idfVal = t.median
			}
			scored = append(scored, scoredWord{
				word:  w,
				score: float64(count) * invTotal * idfVal,
			})
		}
	}

	slices.SortFunc(scored, func(a, b scoredWord) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return cmp.Compare(a.word, b.word)
	})

	if len(scored) > topK {
		scored = scored[:topK]
	}
	result := make([]string, len(scored))
	for i, sw := range scored {
		result[i] = sw.word
	}
	return result
}

// ComputeKeywords follows learning-chat's rule:
// - Pure non-text messages (e.g. standalone meme/face) key on canonical directly.
// - If fewer than 2 keywords are extracted from plainText, key on canonical directly.
// - Otherwise join topK keywords with spaces.
func ComputeKeywords(canonical, plainText string, isPureText bool, tok *Tokenizer, topK int) (keywords string, keywordList []string) {
	if !isPureText && strings.TrimSpace(plainText) == "" {
		return canonical, nil
	}
	keywordList = tok.ExtractKeywords(plainText, topK)
	if len(keywordList) < 2 {
		return canonical, keywordList
	}
	return strings.Join(keywordList, " "), keywordList
}
