package yes

import (
	"crypto/sha1"
	"strings"
	"unicode/utf8"
)

const (
	TypIs = iota
	TypHave
	TypIsAB
	TypHaveAB
	TypIsYesNo
	TypHaveYesNo
	TypShouldYesNo
	TypHaveSo

	TypRight
	TypCan
	TypLook

	TypUnknown
)

const marks = `[啊阿呀吗嘛吧呢捏罢,.?!;，。？！；]`

// Hint bits returned by ScanHints indicating which tokenizers can possibly match.
const (
	HintRight uint16 = 1 << iota
	HintIs
	HintCan
	HintLook
	HintOr
)

var determiners = [...]string{
	"什么", "什麽", "什麼", "哪个", "哪样", "啥", "甚", "哪",
}

var conjunctions = [...]string{
	"虽然", "但是", "然而", "偏偏", "只是", "不过", "至于", "那么", "原来",
	"因为", "由于", "因此", "所以", "或者", "如果", "假如", "只要", "除非",
	"倘若", "即使", "要是", "似乎", "不如", "不及", "尽管", "而且", "况且",
	"以免", "为了", "于是", "然后", "此外", "接着", "应该",
}

type Token struct {
	Typ  uint8
	Sub  string
	Obj  string
	Ind  string
	Word string
}

func (t *Token) String() string {
	if t == nil {
		return ""
	}
	if t.Obj == "" {
		return "sub=" + t.Sub
	}
	if t.Ind == "" {
		return "sub=" + t.Sub + ", obj=" + t.Obj
	}
	return "sub=" + t.Sub + ", obj=" + t.Obj + ", ind=" + t.Ind
}

// StableChoice produces the deterministic branch used for most responses.
func StableChoice(t *Token) int {
	if t == nil {
		return int(sha1.Sum(nil)[0] & 1)
	}
	var stackBuf [128]byte
	b := append(stackBuf[:0], "sub="...)
	b = append(b, t.Sub...)
	if t.Obj != "" {
		b = append(b, ", obj="...)
		b = append(b, t.Obj...)
		if t.Ind != "" {
			b = append(b, ", ind="...)
			b = append(b, t.Ind...)
		}
	}
	return int(sha1.Sum(b)[0] & 1)
}

// ScanHints performs a single linear byte pass over s and returns a sound
// over-approximation bitmask of which tokenizers (and "还是") could match s.
// Soundness invariant: if a tokenizer returns non-nil for s, its Hint bit is set.
func ScanHints(s string) uint16 {
	const (
		bitShi uint32 = 1 << iota
		bitYou
		bitYao
		bitGai
		bitZhi
		bitDui
		bitXing
		bitNeng
		bitHui
		bitKe
		bitHao
		bitModal
		bitHai
		bitBu
		bitQ
		bitMe
		bitFou
		bitMei
		bitMu
		bitWu
	)

	const hintB1Mask uint64 = (1 << (0x98 & 63)) | (1 << (0x9C & 63)) | (1 << (0xA6 & 63)) |
		(1 << (0xAF & 63)) | (1 << (0x80 & 63)) | (1 << (0xA1 & 63)) | (1 << (0x83 & 63)) |
		(1 << (0xBC & 63)) | (1 << (0x8F & 63)) | (1 << (0xA5 & 63)) | (1 << (0x90 & 63)) |
		(1 << (0xBD & 63)) | (1 << (0xBF & 63)) | (1 << (0xB8 & 63)) | (1 << (0xB9 & 63)) |
		(1 << (0xB2 & 63)) | (1 << (0x97 & 63))

	const hintB2Mask uint64 = (1 << (0xAF & 63)) | (1 << (0x89 & 63)) | (1 << (0x81 & 63)) |
		(1 << (0xA5 & 63)) | (1 << (0xBC & 63)) | (1 << (0xB9 & 63)) | (1 << (0x8C & 63)) |
		(1 << (0xBD & 63)) | (1 << (0x9A & 63)) | (1 << (0x8B & 63)) | (1 << (0x97 & 63)) |
		(1 << (0x9B & 63)) | (1 << (0xA7 & 63)) | (1 << (0xA2 & 63)) | (1 << (0x98 & 63)) |
		(1 << (0x8D & 63)) | (1 << (0x9F & 63)) | (1 << (0x88 & 63)) | (1 << (0xA6 & 63)) |
		(1 << (0xA1 & 63)) | (1 << (0xA8 & 63)) | (1 << (0xA0 & 63))

	var m uint32
	lookCount := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b == '?' {
				m |= bitQ
			}
			i++
			continue
		}
		if b >= 0xE0 && b <= 0xEF && i+2 < len(s) {
			b1, b2 := s[i+1], s[i+2]
			if hintB1Mask&(1<<(b1&63)) != 0 && hintB2Mask&(1<<(b2&63)) != 0 {
				v := uint32(b)<<16 | uint32(b1)<<8 | uint32(b2)
				switch v {
				case 0xE698AF: // 是
					m |= bitShi
				case 0xE69C89: // 有
					m |= bitYou
				case 0xE8A681: // 要
					m |= bitYao
				case 0xE8AFA5: // 该
					m |= bitGai
				case 0xE580BC: // 值
					m |= bitZhi
				case 0xE5AFB9: // 对
					m |= bitDui
				case 0xE8A18C: // 行
					m |= bitXing
				case 0xE883BD: // 能
					m |= bitNeng
				case 0xE4BC9A: // 会
					m |= bitHui
				case 0xE58FAF: // 可
					m |= bitKe
				case 0xE5A5BD: // 好
					m |= bitHao
				case 0xE79C8B: // 看
					lookCount++
				case 0xE59097, 0xE5989B, 0xE590A7, 0xE7BDA2: // 吗 嘛 吧 罢
					m |= bitModal
				case 0xE8BF98: // 还
					m |= bitHai
				case 0xE4B88D: // 不
					m |= bitBu
				case 0xEFBC9F: // ？
					m |= bitQ
				case 0xE4B988: // 么
					m |= bitMe
				case 0xE590A6: // 否
					m |= bitFou
				case 0xE6B2A1: // 没
					m |= bitMei
				case 0xE69CA8: // 木
					m |= bitMu
				case 0xE697A0: // 无
					m |= bitWu
				}
			}
			i += 3
			continue
		}
		if b >= 0xC0 && b <= 0xDF {
			i += 2
		} else if b >= 0xF0 {
			i += 4
		} else {
			i++
		}
	}

	var hints uint16
	if m&(bitHai|bitShi) == (bitHai | bitShi) {
		hints |= HintOr | HintIs
	}
	if (m&bitBu != 0 && m&(bitDui|bitXing) != 0) ||
		(m&bitModal != 0 && m&(bitDui|bitShi|bitYou|bitXing) != 0) {
		hints |= HintRight
	}
	if (m&bitBu != 0 && m&(bitShi|bitYao|bitGai|bitZhi) != 0) ||
		(m&(bitShi|bitFou) == (bitShi | bitFou)) ||
		(m&bitYou != 0 && m&(bitMei|bitMu|bitWu|bitMe) != 0) ||
		(m&(bitShi|bitYou) != 0 && m&(bitModal|bitQ) != 0) {
		hints |= HintIs
	}
	if (m&bitBu != 0 && m&(bitNeng|bitHui|bitKe|bitXing|bitHao) != 0) ||
		(m&bitModal != 0 && m&(bitNeng|bitHui) != 0) {
		hints |= HintCan
	}
	if lookCount >= 2 {
		hints |= HintLook
	}
	return hints
}

func isClausePunct(r rune) bool {
	switch r {
	case ',', '.', '?', '!', ':', ';', '(', ')',
		'，', '。', '？', '！', '：', '；', '（', '）':
		return true
	}
	return false
}

// explode splits s into clause slices on clause-ending punctuation while preserving
// every byte of s (Invariant: strings.Join(explode(s), "") == s for all s) and
// re-attaching continuation clauses starting with "是", "有", or "还是".
func explode(s string) []string {
	return explodeInto(s, nil)
}

func explodeInto(s string, ps []string) []string {
	if s == "" {
		return nil
	}
	start := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if isClausePunct(rune(b)) {
				j := i + 1
				for j < len(s) {
					r2, sz2 := utf8.DecodeRuneInString(s[j:])
					if !isClausePunct(r2) {
						break
					}
					j += sz2
				}
				ps = append(ps, s[start:j])
				start = j
				i = j
				continue
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if isClausePunct(r) {
			j := i + size
			for j < len(s) {
				r2, sz2 := utf8.DecodeRuneInString(s[j:])
				if !isClausePunct(r2) {
					break
				}
				j += sz2
			}
			ps = append(ps, s[start:j])
			start = j
			i = j
			continue
		}
		i += size
	}
	if start < len(s) {
		ps = append(ps, s[start:])
	}

	// Re-join clauses starting with "是", "有", or "还是" into their predecessor
	// without discarding subsequent clauses (ps[i+1:]).
	for i := len(ps) - 1; i > 0; i-- {
		if !strings.HasPrefix(ps[i], "是") &&
			!strings.HasPrefix(ps[i], "有") &&
			!strings.HasPrefix(ps[i], "还是") {
			continue
		}
		ps[i-1] += ps[i]
		ps = append(ps[:i], ps[i+1:]...)
	}
	return ps
}

func isRE2Space(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func trimLeftRE2Space(s string) string {
	i := 0
	for i < len(s) && isRE2Space(s[i]) {
		i++
	}
	return s[i:]
}

func trimRightRE2Space(s string) string {
	end := len(s)
	for end > 0 && isRE2Space(s[end-1]) {
		end--
	}
	return s[:end]
}

func trimRE2Space(s string) string {
	return trimRightRE2Space(trimLeftRE2Space(s))
}

func isMarkRune(r rune) bool {
	switch r {
	case '啊', '阿', '呀', '吗', '嘛', '吧', '呢', '捏', '罢',
		',', '.', '?', '!', ';', '，', '。', '？', '！', '；':
		return true
	}
	return false
}

func indexFirstMark(s string) int {
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b == ',' || b == '.' || b == '?' || b == '!' || b == ';' {
				return i
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if isMarkRune(r) {
			return i
		}
		i += sz
	}
	return len(s)
}

func isModalRune(r rune) bool {
	return r == '吗' || r == '嘛' || r == '吧' || r == '罢'
}

func isModalOrQuestionRune(r rune) bool {
	return r == '吗' || r == '嘛' || r == '吧' || r == '罢' || r == '?' || r == '？'
}

func isTrailingDotOrQuestion(r rune) bool {
	return r == '.' || r == '?' || r == '。' || r == '？'
}

// extractRE2Sub extracts what `\s*(.*?)\s*` captures in `(.*?)` before a keyword
// at the end of beforeKW: trailing RE2 whitespace (including '\n') is consumed by
// `\s*`, while `(.*?)` cannot cross '\n'.
func extractRE2Sub(beforeKW string) string {
	s := trimRightRE2Space(beforeKW)
	if nl := strings.LastIndexByte(s, '\n'); nl >= 0 {
		s = s[nl+1:]
	}
	return trimLeftRE2Space(s)
}

// extractRE2Obj extracts what `\s*(.*?)(?:marks+|$)` captures in `(.*?)` after a
// keyword. Returns ok=false if '\n' occurs before any mark or end-of-string.
func extractRE2Obj(afterKW string) (string, bool) {
	rest := trimLeftRE2Space(afterKW)
	for i := 0; i < len(rest); {
		b := rest[i]
		if b < utf8.RuneSelf {
			if b == '\n' {
				return "", false
			}
			if b == ',' || b == '.' || b == '?' || b == '!' || b == ';' {
				return rest[:i], true
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(rest[i:])
		if isMarkRune(r) {
			return rest[:i], true
		}
		i += sz
	}
	return rest, true
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func stripPrefixesRec(s string, prefixes []string) string {
	for s != "" {
		matched := false
		for _, p := range prefixes {
			if strings.HasPrefix(s, p) {
				s = s[len(p):]
				matched = true
				break
			}
		}
		if !matched {
			return s
		}
	}
	return s
}

func collapseSpaces(s string) string {
	if !strings.Contains(s, "  ") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		} else {
			b.WriteByte(c)
			prevSpace = false
		}
	}
	return b.String()
}
