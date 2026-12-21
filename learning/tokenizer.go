package learning

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"sync"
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

// Tokenizer wraps pure-Go gse segmentation and deterministic TF-IDF keyword extraction.
type Tokenizer struct {
	mu       sync.RWMutex
	seg      gse.Segmenter
	idf      map[string]float64
	median   float64
	userDict []string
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
	return &Tokenizer{
		seg:      seg,
		idf:      idf,
		median:   median,
		userDict: slices.Clone(customDict),
	}, nil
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

	t.mu.RLock()
	unchanged := slices.Equal(t.userDict, cleaned)
	t.mu.RUnlock()
	if unchanged {
		return nil
	}

	seg, err := buildSegmenter(cleaned)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.seg = seg
	t.userDict = cleaned
	t.mu.Unlock()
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

	t.mu.RLock()
	tokens := t.seg.Cut(plainText, true)
	stopMap := t.seg.StopWordMap
	t.mu.RUnlock()

	freq := make(map[string]float64, len(tokens))
	total := 0.0
	for _, w := range tokens {
		w = strings.TrimSpace(w)
		if !isMeaningfulToken(w) {
			continue
		}
		if stopMap != nil && stopMap[w] {
			continue
		}
		freq[w]++
		total++
	}
	if len(freq) == 0 || total == 0 {
		return nil
	}

	scored := make([]scoredWord, 0, len(freq))
	for w, count := range freq {
		idfVal, ok := t.idf[w]
		if !ok {
			idfVal = t.median
		}
		scored = append(scored, scoredWord{
			word:  w,
			score: (count / total) * idfVal,
		})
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
