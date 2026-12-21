package commands

import (
	"context"
	"math/rand/v2"
	"unicode/utf8"

	"github.com/sxyazi/bendan/commands/yes"
	"github.com/sxyazi/bendan/platform"
)

var markStandardReplies = []string{"?", "？", "¿"}

func isMarkRune(r rune) bool {
	return r == '?' || r == '？' || r == '¿' || r == '‽'
}

func isMarkLead(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return isMarkRune(r)
}

func countMarksIfMarkOnly(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	count := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !isMarkRune(r) {
			return 0, false
		}
		count++
		i += size
	}
	return count, true
}

func runePrefix(s string, n int) string {
	i := 0
	for k := 0; k < n && i < len(s); k++ {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i]
}

func Mark(ctx context.Context, message *platform.Message) bool {
	count, ok := countMarksIfMarkOnly(message.Text)
	if !ok {
		return false
	}

	var text string
	if rand.Float64() > .9 {
		text = [2]string{"啊？", "嗯？"}[rand.IntN(2)]
	} else {
		var alt [1]string
		alt[0] = runePrefix(message.Text, rand.IntN(count)+1)
		text = yesSel([2][]string{markStandardReplies, alt[:]}, &yes.Token{Sub: message.Text})
	}
	sendText(ctx, message.Chat, text)
	return true
}
