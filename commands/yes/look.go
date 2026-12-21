package yes

import "strings"

func matchLookClause(clause string) *Token {
	rest := trimLeftRE2Space(clause)
	if !strings.HasPrefix(rest, "看") {
		return nil
	}
	rest = trimLeftRE2Space(rest[len("看"):])
	if !strings.HasPrefix(rest, "看") {
		return nil
	}
	obj := trimRE2Space(rest[len("看"):])
	if strings.IndexByte(obj, '\n') >= 0 {
		return nil
	}
	return &Token{Typ: TypLook, Obj: obj, Word: "看看"}
}

func LookTokenize(s string) *Token {
	idx := strings.Index(s, "看")
	if idx < 0 || strings.Index(s[idx+len("看"):], "看") < 0 {
		return nil
	}

	var buf [8]string
	ps := explodeInto(s, buf[:0])
	for i := len(ps) - 1; i >= 0; i-- {
		if tok := matchLookClause(ps[i]); tok != nil {
			return tok
		}
	}
	return nil
}
