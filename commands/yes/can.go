package yes

import (
	"strings"
	"unicode/utf8"
)

var canKeywords = [...]string{"能不能", "会不会", "可不可以", "行不行", "好不好"}

func matchCan1(clause string) *Token {
	for i := 0; i < len(clause); {
		for _, kw := range canKeywords {
			if strings.HasPrefix(clause[i:], kw) {
				if obj, ok := extractRE2Obj(clause[i+len(kw):]); ok {
					return &Token{
						Typ:  TypCan,
						Sub:  extractRE2Sub(clause[:i]),
						Obj:  obj,
						Word: kw,
					}
				}
				break
			}
		}
		_, sz := utf8.DecodeRuneInString(clause[i:])
		i += sz
	}
	return nil
}

func matchCan2(clause string) *Token {
	s := trimRightRE2Space(clause)
	for len(s) > 0 {
		r, sz := utf8.DecodeLastRuneInString(s)
		if !isTrailingDotOrQuestion(r) {
			break
		}
		s = s[:len(s)-sz]
	}
	s = trimRightRE2Space(s)
	if len(s) < 6 {
		return nil
	}
	r2, sz2 := utf8.DecodeLastRuneInString(s)
	if !isModalRune(r2) {
		return nil
	}
	r1, sz1 := utf8.DecodeLastRuneInString(s[:len(s)-sz2])
	if r1 != '能' && r1 != '会' {
		return nil
	}
	wordStart := len(s) - sz2 - sz1
	return &Token{
		Typ:  TypCan,
		Sub:  extractRE2Sub(s[:wordStart]),
		Word: s[wordStart:],
	}
}

func CanTokenize(s string) *Token {
	if ScanHints(s)&HintCan == 0 {
		return nil
	}

	var buf [8]string
	ps := explodeInto(s, buf[:0])
	for i := len(ps) - 1; i >= 0; i-- {
		if tok := matchCan1(ps[i]); tok != nil {
			return tok
		}
		if tok := matchCan2(ps[i]); tok != nil {
			return tok
		}
	}
	return nil
}
