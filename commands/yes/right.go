package yes

import (
	"strings"
	"unicode/utf8"
)

var rightPrefixes = [...]string{"应该", "我猜", "其实", "确实", "大概"}

func matchRight1(clause string) *Token {
	for i := 0; i < len(clause); {
		kw := ""
		if strings.HasPrefix(clause[i:], "对不对") {
			kw = "对不对"
		} else if strings.HasPrefix(clause[i:], "行不行") {
			kw = "行不行"
		}
		if kw != "" {
			after := trimLeftRE2Space(clause[i+len(kw):])
			if after == "" {
				return &Token{Typ: TypRight, Sub: extractRE2Sub(clause[:i]), Word: kw}
			}
			r, _ := utf8.DecodeRuneInString(after)
			if isMarkRune(r) {
				return &Token{Typ: TypRight, Sub: extractRE2Sub(clause[:i]), Word: kw}
			}
		}
		_, sz := utf8.DecodeRuneInString(clause[i:])
		i += sz
	}
	return nil
}

func matchRight2(clause string) *Token {
	s := trimRightRE2Space(clause)
	for len(s) > 0 {
		r, sz := utf8.DecodeLastRuneInString(s)
		if !isTrailingDotOrQuestion(r) {
			break
		}
		s = s[:len(s)-sz]
	}
	s = trimRightRE2Space(s)

	hadModal := false
	for len(s) > 0 {
		r, sz := utf8.DecodeLastRuneInString(s)
		if !isModalRune(r) {
			break
		}
		hadModal = true
		s = s[:len(s)-sz]
	}
	if !hadModal {
		return nil
	}
	body := trimRightRE2Space(s)

	// Find leftmost ((?:应该|我猜|其实|确实|大概)?[对是有行]) whose Obj has no '\n'.
	for i := 0; i < len(body); {
		wordLen := 0
		for _, p := range rightPrefixes {
			if strings.HasPrefix(body[i:], p) && len(body) >= i+len(p)+3 {
				r, sz := utf8.DecodeRuneInString(body[i+len(p):])
				if r == '对' || r == '是' || r == '有' || r == '行' {
					wordLen = len(p) + sz
					break
				}
			}
		}
		if wordLen == 0 {
			r, sz := utf8.DecodeRuneInString(body[i:])
			if r == '对' || r == '是' || r == '有' || r == '行' {
				wordLen = sz
			}
		}
		if wordLen > 0 {
			obj := trimRE2Space(body[i+wordLen:])
			if strings.IndexByte(obj, '\n') < 0 {
				word := body[i : i+wordLen]
				sub := extractRE2Sub(body[:i])
				if strings.HasSuffix(word, "是") || strings.HasSuffix(word, "有") {
					return &Token{Typ: TypRight, Sub: sub, Obj: obj, Word: word}
				}
				if obj == "" {
					return &Token{Typ: TypRight, Sub: sub, Word: word}
				}
				return nil
			}
		}
		_, sz := utf8.DecodeRuneInString(body[i:])
		i += sz
	}
	return nil
}

func matchOfRight(s string) *Token {
	if ScanHints(s)&HintRight == 0 {
		return nil
	}

	var buf [8]string
	ps := explodeInto(s, buf[:0])
	for i := len(ps) - 1; i >= 0; i-- {
		if tok := matchRight1(ps[i]); tok != nil {
			return tok
		}
		if tok := matchRight2(ps[i]); tok != nil {
			return tok
		}
	}
	return nil
}

func RightTokenize(s string) *Token {
	token := matchOfRight(s)
	if token == nil {
		return nil
	}

	token.Sub = stripPrefixesRec(token.Sub, conjunctions[:])
	if hasAnyPrefix(token.Sub, determiners[:]) {
		return nil
	}
	return token
}
