package yes

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var reAOrB = regexp.MustCompile(fmt.Sprintf(`\s*(.*?)\s*([是有])\s*(.+?)\s*%s*还是\s*(.+?)(?:%s+|$)`, marks, marks))

var yesOrNoKeywords = [...]string{
	"是不是", "是否", "有没有", "有木有", "有无", "要不要", "该不该", "值不值得",
}

var haveSoKeywords = [...]string{"这么", "那么", "多么"}

var openQuestions = [...]string{
	"什么时候", "为什么", "怎么", "怎样", "为何", "哪里", "哪儿", "何处", "何时", "谁",
}

func typeOfIs(i int, s string) uint8 {
	switch i {
	case 0:
		if s == "有" {
			return TypHaveAB
		}
		return TypIsAB
	case 1:
		if strings.Contains(s, "有") {
			return TypHaveYesNo
		}
		if s == "要不要" || s == "该不该" || s == "值不值得" {
			return TypShouldYesNo
		}
		return TypIsYesNo
	case 2:
		if strings.Contains(s, "有") {
			return TypHave
		}
		return TypIs
	default:
		return TypUnknown
	}
}

func matchYesOrNo(clause string) *Token {
	for i := 0; i < len(clause); {
		for _, kw := range yesOrNoKeywords {
			if strings.HasPrefix(clause[i:], kw) {
				if obj, ok := extractRE2Obj(clause[i+len(kw):]); ok {
					return &Token{
						Typ:  typeOfIs(1, kw),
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

func matchHaveSo(clause string) *Token {
	for i := 0; i < len(clause); {
		for _, kw := range haveSoKeywords {
			if strings.HasPrefix(clause[i:], kw) {
				after := trimLeftRE2Space(clause[i+len(kw):])
				if strings.HasPrefix(after, "有") {
					if obj, ok := extractRE2Obj(after[len("有"):]); ok {
						return &Token{
							Typ:  TypHaveSo,
							Sub:  extractRE2Sub(clause[:i]),
							Obj:  obj,
							Word: kw,
						}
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

func matchYesClause(clause string) *Token {
	s := trimRightRE2Space(clause)
	if s == "" {
		return nil
	}
	lastRune, lastSz := utf8.DecodeLastRuneInString(s)
	if !isModalOrQuestionRune(lastRune) {
		return nil
	}
	minTailStart := len(s) - lastSz
	earliestTailStart := minTailStart
	for earliestTailStart > 0 {
		r, sz := utf8.DecodeLastRuneInString(s[:earliestTailStart])
		if !isMarkRune(r) {
			break
		}
		earliestTailStart -= sz
	}

	// Find leftmost ([是有]) leaving a valid non-empty (.+?) without '\n'.
	for i := 0; i < minTailStart; {
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == '是' || r == '有' {
			objStart := i + sz
			for objStart < minTailStart && isRE2Space(s[objStart]) {
				objStart++
			}
			if objStart < minTailStart {
				var obj string
				if objStart < earliestTailStart {
					obj = trimRightRE2Space(s[objStart:earliestTailStart])
				} else {
					_, rsz := utf8.DecodeRuneInString(s[objStart:])
					obj = s[objStart : objStart+rsz]
				}
				if strings.IndexByte(obj, '\n') < 0 {
					sub := extractRE2Sub(s[:i])
					word := s[i : i+sz]
					openQuestion := hasAnyPrefix(obj, openQuestions[:]) && !strings.ContainsAny(clause, "吗嘛")
					if !openQuestion && !hasAnyPrefix(sub, determiners[:]) && !hasAnyPrefix(obj, determiners[:]) {
						return &Token{Typ: typeOfIs(2, word), Sub: sub, Obj: obj, Word: word}
					}
					return nil
				}
			}
		}
		i += sz
	}
	return nil
}

func matchOfIs(s string) *Token {
	hints := ScanHints(s)
	if hints&HintIs == 0 {
		return nil
	}
	hasOr := hints&HintOr != 0

	var buf [8]string
	ps := explodeInto(s, buf[:0])
	for i := len(ps) - 1; i >= 0; i-- {
		clause := collapseSpaces(strings.TrimSpace(ps[i]))

		if hasOr && strings.Contains(clause, "还是") {
			if ms := reAOrB.FindStringSubmatch(clause); ms != nil {
				return &Token{Typ: typeOfIs(0, ms[2]), Sub: ms[1], Obj: ms[3], Ind: ms[4], Word: ms[2]}
			}
		}
		if tok := matchYesOrNo(clause); tok != nil {
			return tok
		}
		if tok := matchHaveSo(clause); tok != nil {
			return tok
		}
		if tok := matchYesClause(clause); tok != nil {
			return tok
		}
	}
	return nil
}

func IsTokenize(s string) *Token {
	token := matchOfIs(s)
	if token == nil || strings.HasSuffix(token.Sub, "但") {
		return nil // ignore "但是"
	}

	token.Sub = stripPrefixesRec(token.Sub, conjunctions[:])
	token.Obj = stripPrefixesRec(token.Obj, determiners[:])
	token.Ind = stripPrefixesRec(token.Ind, determiners[:])

	if token.Obj == "" && token.Ind == "" &&
		(token.Typ == TypIs || token.Typ == TypHave ||
			token.Typ == TypIsAB || token.Typ == TypHaveAB) {
		return nil
	}
	return token
}
