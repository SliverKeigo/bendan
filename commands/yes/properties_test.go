package yes

import (
	"crypto/sha1"
	"fmt"
	"math/rand/v2"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Reference regex specifications used strictly in tests to prove differential
// equivalence of the zero-regex linear matchers and ScanHints.
var (
	refReRight1  = regexp.MustCompile(fmt.Sprintf(`\s*(.*?)\s*(对不对|行不行)\s*(?:%s+|$)`, marks))
	refReRight2  = regexp.MustCompile(`\s*(.*?)\s*((?:应该|我猜|其实|确实|大概)?[对是有行])\s*(.*?)\s*[吗嘛吧罢]+\s*[.?。？]*\s*$`)
	refReCan1    = regexp.MustCompile(fmt.Sprintf(`\s*(.*?)\s*(能不能|会不会|可不可以|行不行|好不好)\s*(.*?)(?:%s+|$)`, marks))
	refReCan2    = regexp.MustCompile(`\s*(.*?)\s*([能会][吗嘛吧罢])\s*[.?。？]*\s*$`)
	refReLook    = regexp.MustCompile(`^\s*(看\s*看)\s*(.*?)\s*$`)
	refReAOrB    = regexp.MustCompile(fmt.Sprintf(`\s*(.*?)\s*([是有])\s*(.+?)\s*%s*还是\s*(.+?)(?:%s+|$)`, marks, marks))
	refReYesOrNo = regexp.MustCompile(fmt.Sprintf(`\s*(.*?)\s*(是不是|是否|有没有|有木有|有无|要不要|该不该|值不值得)\s*(.*?)(?:%s+|$)`, marks))
	refReHaveSo  = regexp.MustCompile(fmt.Sprintf(`\s*(.*?)\s*(这么|那么|多么)\s*有\s*(.*?)(?:%s+|$)`, marks))
	refReYes     = regexp.MustCompile(fmt.Sprintf(`\s*(.*?)\s*([是有])\s*(.+?)\s*%s*[吗嘛吧罢?？]+\s*$`, marks))
)

func refRightTokenize(s string) *Token {
	ps := explode(s)
	var token *Token
	for i := len(ps) - 1; i >= 0; i-- {
		if ms := refReRight1.FindStringSubmatch(ps[i]); ms != nil {
			token = &Token{Typ: TypRight, Sub: ms[1], Word: ms[2]}
			break
		}
		if ms := refReRight2.FindStringSubmatch(ps[i]); ms != nil {
			if strings.HasSuffix(ms[2], "是") || strings.HasSuffix(ms[2], "有") {
				token = &Token{Typ: TypRight, Sub: ms[1], Obj: ms[3], Word: ms[2]}
				break
			}
			if ms[3] == "" {
				token = &Token{Typ: TypRight, Sub: ms[1], Word: ms[2]}
				break
			}
		}
	}
	if token == nil {
		return nil
	}
	token.Sub = stripPrefixesRec(token.Sub, conjunctions[:])
	if hasAnyPrefix(token.Sub, determiners[:]) {
		return nil
	}
	return token
}

func refCanTokenize(s string) *Token {
	ps := explode(s)
	for i := len(ps) - 1; i >= 0; i-- {
		if ms := refReCan1.FindStringSubmatch(ps[i]); ms != nil {
			return &Token{Typ: TypCan, Sub: ms[1], Obj: ms[3], Word: ms[2]}
		}
		if ms := refReCan2.FindStringSubmatch(ps[i]); ms != nil {
			return &Token{Typ: TypCan, Sub: ms[1], Word: ms[2]}
		}
	}
	return nil
}

func refLookTokenize(s string) *Token {
	ps := explode(s)
	for i := len(ps) - 1; i >= 0; i-- {
		if ms := refReLook.FindStringSubmatch(ps[i]); ms != nil {
			return &Token{Typ: TypLook, Obj: ms[2], Word: "看看"}
		}
	}
	return nil
}

func refIsTokenize(s string) *Token {
	ps := explode(s)
	var token *Token
	for i := len(ps) - 1; i >= 0; i-- {
		clause := collapseSpaces(strings.TrimSpace(ps[i]))
		if ms := refReAOrB.FindStringSubmatch(clause); ms != nil {
			token = &Token{Typ: typeOfIs(0, ms[2]), Sub: ms[1], Obj: ms[3], Ind: ms[4], Word: ms[2]}
			break
		}
		if ms := refReYesOrNo.FindStringSubmatch(clause); ms != nil {
			token = &Token{Typ: typeOfIs(1, ms[2]), Sub: ms[1], Obj: ms[3], Word: ms[2]}
			break
		}
		if ms := refReHaveSo.FindStringSubmatch(clause); ms != nil {
			token = &Token{Typ: TypHaveSo, Sub: ms[1], Obj: ms[3], Word: ms[2]}
			break
		}
		if ms := refReYes.FindStringSubmatch(clause); ms != nil {
			openQ := hasAnyPrefix(ms[3], openQuestions[:]) && !strings.ContainsAny(clause, "吗嘛")
			if !openQ && !hasAnyPrefix(ms[1], determiners[:]) && !hasAnyPrefix(ms[3], determiners[:]) {
				token = &Token{Typ: typeOfIs(2, ms[2]), Sub: ms[1], Obj: ms[3], Word: ms[2]}
				break
			}
		}
	}
	if token == nil || strings.HasSuffix(token.Sub, "但") {
		return nil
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

var genFragments = []string{
	"", " ", "  ", "\t", "\n",
	"你", "我", "他", "今天", "明天", "猫猫", "裙子", "笨蛋", "abc", "123",
	"虽然", "但是", "但", "因为", "所以", "如果", "应该", "我猜", "其实", "确实", "大概",
	"什么", "哪个", "啥", "哪", "谁", "怎么", "为什么", "哪里", "什么时候",
	"是", "有", "对", "行", "能", "会", "看", "看看", "看 看",
	"是不是", "是否", "有没有", "有木有", "有无", "要不要", "该不该", "值不值得",
	"这么", "那么", "多么", "还是", "对不对", "行不行", "能不能", "会不会", "可不可以", "好不好",
	"吗", "嘛", "吧", "罢", "啊", "呢", "捏", "呀",
	"?", "？", "!", "！", ".", "。", ",", "，", ";", "；", "：", "(", ")",
}

func randomUtterance(rng *rand.Rand, maxParts int) string {
	n := rng.IntN(maxParts) + 1
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(genFragments[rng.IntN(len(genFragments))])
	}
	return b.String()
}

// Invariant I1: strings.Join(explode(s), "") == s for all s, and continuation
// clauses starting with "是", "有", or "还是" are re-joined without dropping
// subsequent clauses.
func TestPropertyExplodeBytePreservation(t *testing.T) {
	// Explicit counterexamples that broke HEAD 4ee97f0:
	counterexamples := []string{
		"前面，是说明。和之前一样是吧",
		"第一句，有道理。看看小裙子",
		"第一句，还是算了。明天会不会下雨？",
		"line1\nline2",
		"a，b\nc。是d！e",
	}
	for _, s := range counterexamples {
		ps := explode(s)
		if got := strings.Join(ps, ""); got != s {
			t.Fatalf("explode(%q) broke byte preservation: got %q (parts=%#v)", s, got, ps)
		}
		for i := 1; i < len(ps); i++ {
			if strings.HasPrefix(ps[i], "是") || strings.HasPrefix(ps[i], "有") || strings.HasPrefix(ps[i], "还是") {
				t.Fatalf("explode(%q) failed to merge continuation clause %d: %#v", s, i, ps)
			}
		}
	}

	rng := rand.New(rand.NewPCG(101, 202))
	for trial := 0; trial < 500; trial++ {
		s := randomUtterance(rng, 12)
		ps := explode(s)
		if got := strings.Join(ps, ""); got != s {
			t.Fatalf("trial %d: strings.Join(explode(%q), \"\") = %q", trial, s, got)
		}
		for i := 1; i < len(ps); i++ {
			if strings.HasPrefix(ps[i], "是") || strings.HasPrefix(ps[i], "有") || strings.HasPrefix(ps[i], "还是") {
				t.Fatalf("trial %d: explode(%q) left unmerged continuation clause %d: %#v", trial, s, i, ps)
			}
		}
	}
}

// Soundness property of ScanHints: zero false negatives across all tokenizers
// and "还是" detection.
func TestPropertyScanHintsSoundness(t *testing.T) {
	rng := rand.New(rand.NewPCG(303, 404))
	for trial := 0; trial < 3000; trial++ {
		s := randomUtterance(rng, 10)
		hints := ScanHints(s)
		if strings.Contains(s, "还是") && hints&HintOr == 0 {
			t.Fatalf("trial %d: ScanHints(%q) missed HintOr", trial, s)
		}
		if refRightTokenize(s) != nil && hints&HintRight == 0 {
			t.Fatalf("trial %d: ScanHints(%q) missed HintRight", trial, s)
		}
		if refIsTokenize(s) != nil && hints&HintIs == 0 {
			t.Fatalf("trial %d: ScanHints(%q) missed HintIs", trial, s)
		}
		if refCanTokenize(s) != nil && hints&HintCan == 0 {
			t.Fatalf("trial %d: ScanHints(%q) missed HintCan", trial, s)
		}
		if refLookTokenize(s) != nil && hints&HintLook == 0 {
			t.Fatalf("trial %d: ScanHints(%q) missed HintLook", trial, s)
		}
	}
}

// Differential equivalence property tests: prove our zero-regex linear parsers
// agree 100% with the formal RE2 regex specifications across thousands of random inputs.
func TestPropertyDifferentialEquivalenceTokenizers(t *testing.T) {
	rng := rand.New(rand.NewPCG(505, 606))
	for trial := 0; trial < 3000; trial++ {
		s := randomUtterance(rng, 9)

		if got, want := RightTokenize(s), refRightTokenize(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("trial %d RightTokenize(%q) = %#v, ref = %#v", trial, s, got, want)
		}
		if got, want := IsTokenize(s), refIsTokenize(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("trial %d IsTokenize(%q) = %#v, ref = %#v", trial, s, got, want)
		}
		if got, want := CanTokenize(s), refCanTokenize(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("trial %d CanTokenize(%q) = %#v, ref = %#v", trial, s, got, want)
		}
		if got, want := LookTokenize(s), refLookTokenize(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("trial %d LookTokenize(%q) = %#v, ref = %#v", trial, s, got, want)
		}
	}
}

// Historical fix 4ee97f0 + Invariant I2:
// - Open questions ("谁/怎么/为什么/哪里/...") without "吗/嘛" are rejected by IsTokenize.
// - Adding "吗/嘛" allows matching.
// - LookTokenize operates clause-by-clause (trailing "看看..." after prior clause matches).
func TestPropertyFix4ee97f0OpenQuestionsAndLookClauseScope(t *testing.T) {
	rng := rand.New(rand.NewPCG(707, 808))
	subjects := []string{"你", "他", "这个", "明天", "猫猫"}
	verbs := []string{"是", "有"}
	tails := []string{"东西", "人", "问题", "办法", ""}
	qMarks := []string{"?", "？", "吧", "罢"}

	for trial := 0; trial < 300; trial++ {
		sub := subjects[rng.IntN(len(subjects))]
		verb := verbs[rng.IntN(len(verbs))]
		oq := openQuestions[rng.IntN(len(openQuestions))]
		tail := tails[rng.IntN(len(tails))]
		qm := qMarks[rng.IntN(len(qMarks))]

		input := sub + verb + oq + tail + qm
		if got := IsTokenize(input); got != nil {
			t.Fatalf("trial %d: open question %q unexpectedly matched %#v", trial, input, got)
		}

		// Multi-clause LookTokenize (Invariant I2 counterexample family):
		prefix := subjects[rng.IntN(len(subjects))] + "先说说。"
		obj := "小裙子" + tails[rng.IntN(len(tails))]
		lookInput := prefix + "看看" + obj
		tok := LookTokenize(lookInput)
		if tok == nil || tok.Obj != obj || tok.Word != "看看" {
			t.Fatalf("trial %d: LookTokenize(%q) = %#v, want Obj=%q", trial, lookInput, tok, obj)
		}
	}
}

// Historical fix a937d9f: exclamatory "是/有" statements ending with "！"
// (and without ?/？/吗/嘛/吧/罢 or yes-no patterns) must not match IsTokenize.
func TestPropertyFixA937d9fExclamatoryIgnored(t *testing.T) {
	rng := rand.New(rand.NewPCG(909, 1010))
	subs := []string{"我", "他", "这", "今天", "猫猫"}
	verbs := []string{"是", "有"}
	objs := []string{"好人", "猫猫", "道理", "意思", "咖啡", "时间"}
	bangs := []string{"！", "!", "！！", "！!"}

	for trial := 0; trial < 250; trial++ {
		s := subs[rng.IntN(len(subs))] + verbs[rng.IntN(len(verbs))] + objs[rng.IntN(len(objs))] + bangs[rng.IntN(len(bangs))]
		if got := IsTokenize(s); got != nil {
			t.Fatalf("trial %d: exclamatory %q matched %#v, want nil", trial, s, got)
		}
	}
}

// Historical fixes 8fde24c & c3148c3: "但是" subject suffix is ignored by IsTokenize,
// and determiner-prefixed subjects are rejected by RightTokenize.
func TestPropertyFix8fde24cDanshiAndDeterminers(t *testing.T) {
	rng := rand.New(rand.NewPCG(1111, 1212))
	objs := []string{"好人", "猫猫", "真的", "这样"}

	for trial := 0; trial < 200; trial++ {
		obj := objs[rng.IntN(len(objs))]
		danshi := "但是" + obj + "吗？"
		if got := IsTokenize(danshi); got != nil {
			t.Fatalf("trial %d: %q matched %#v, want nil (ignore 但是)", trial, danshi, got)
		}

		det := determiners[rng.IntN(len(determiners))]
		rightDet := det + "对不对？"
		if got := RightTokenize(rightDet); got != nil {
			t.Fatalf("trial %d: %q matched %#v, want nil (determiner subject)", trial, rightDet, got)
		}
	}
}

// Invariant I11: Every Token returned by CanTokenize has a Word within the exact
// 13-element switch domain of commands.YesCan, guaranteeing non-empty output.
func TestPropertyInvariantI11CanWordDomain(t *testing.T) {
	validWords := map[string]bool{
		"能不能": true, "能吗": true, "能嘛": true, "能吧": true, "能罢": true,
		"会不会": true, "会吗": true, "会嘛": true, "会吧": true, "会罢": true,
		"可不可以": true, "行不行": true, "好不好": true,
	}

	rng := rand.New(rand.NewPCG(1313, 1414))
	matched := 0
	for trial := 0; trial < 3000; trial++ {
		s := randomUtterance(rng, 8)
		tok := CanTokenize(s)
		if tok == nil {
			continue
		}
		matched++
		if !validWords[tok.Word] {
			t.Fatalf("trial %d: CanTokenize(%q) returned uncovered Word %q", trial, s, tok.Word)
		}
	}
	if matched == 0 {
		t.Fatal("property test generated zero CanTokenize matches")
	}
}

// Verify zero-alloc StableChoice produces bit-for-bit identical output to sha1(Token.String()).
func TestPropertyStableChoiceMatchesStringHash(t *testing.T) {
	rng := rand.New(rand.NewPCG(1515, 1616))
	for trial := 0; trial < 300; trial++ {
		tok := &Token{
			Sub: randomUtterance(rng, 4),
			Obj: randomUtterance(rng, 4),
			Ind: randomUtterance(rng, 4),
		}
		if rng.IntN(3) == 0 {
			tok.Obj = ""
		}
		if rng.IntN(3) == 0 {
			tok.Ind = ""
		}
		got := StableChoice(tok)
		want := int(sha1.Sum([]byte(tok.String()))[0] & 1)
		if got != want {
			t.Fatalf("trial %d: StableChoice(%#v) = %d, want %d (sha1 of %q)", trial, tok, got, want, tok.String())
		}
	}
}
