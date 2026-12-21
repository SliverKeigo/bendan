package commands

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sxyazi/bendan/platform"
)

func displayName(user platform.User) string {
	name := strings.Join(strings.Fields(user.DisplayName), " ")
	if name == "" {
		return ""
	}
	if strings.HasPrefix(name, "@") {
		name = "@" + strings.TrimLeft(name, "@")
	}
	return name
}

func senderName(message *platform.Message) string {
	if message != nil {
		if name := displayName(message.Sender); name != "" {
			return name
		}
	}
	return "有人"
}

func targetOfInteraction(message *platform.Message) string {
	if message.ReplyTo == nil || message.ReplyTo.Sender.ID == message.Sender.ID {
		return "自己"
	}
	return senderName(message.ReplyTo)
}

func mentionedTarget(message *platform.Message) string {
	if len(message.Mentions) != 1 {
		return ""
	}
	mention := message.Mentions[0]
	if name := displayName(mention); name != "" {
		return name
	}
	if message.ReplyTo != nil && mention.ID == message.ReplyTo.Sender.ID {
		return senderName(message.ReplyTo)
	}
	if mention.ID == Bot.Identity().ID {
		return senderName(&platform.Message{Sender: Bot.Identity()})
	}
	return "@" + mention.ID
}

func actionTarget(message *platform.Message) string {
	if target := mentionedTarget(message); target != "" {
		return target
	}
	return targetOfInteraction(message)
}

func formatActionSentence(sender, display, target string) string {
	if strings.Contains(display, "{target}") {
		return fmt.Sprintf("%s %s！", sender, strings.ReplaceAll(display, "{target}", target))
	}
	return fmt.Sprintf("%s %s %s！", sender, display, target)
}

// firstTwoFields extracts up to 2 whitespace-delimited tokens without allocating
// a slice. count is 0, 1, 2, or 3 (meaning >2 fields).
func firstTwoFields(s string) (f1, f2 string, count int) {
	i := 0
	skipSpace := func() {
		for i < len(s) {
			b := s[i]
			if b < utf8.RuneSelf {
				if b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f' {
					i++
					continue
				}
				break
			}
			r, sz := utf8.DecodeRuneInString(s[i:])
			if !unicode.IsSpace(r) {
				break
			}
			i += sz
		}
	}
	readToken := func() string {
		start := i
		for i < len(s) {
			b := s[i]
			if b < utf8.RuneSelf {
				if b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f' {
					break
				}
				i++
				continue
			}
			// Non-ASCII Unicode whitespace only occurs with lead bytes 0xC2 or 0xE1..0xE3.
			if b >= 0xE4 && b <= 0xEF && i+2 < len(s) {
				i += 3
				continue
			}
			r, sz := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(r) {
				break
			}
			i += sz
		}
		return s[start:i]
	}

	skipSpace()
	if i >= len(s) {
		return "", "", 0
	}
	f1 = readToken()
	skipSpace()
	if i >= len(s) {
		return f1, "", 1
	}
	f2 = readToken()
	skipSpace()
	if i >= len(s) {
		return f1, f2, 2
	}
	return f1, f2, 3
}

func Call(ctx context.Context, message *platform.Message) bool {
	text := message.Text
	hasSlash := strings.HasPrefix(text, "/")
	if hasSlash {
		if len(text) < 2 || strings.HasPrefix(text, "//") {
			return false
		}
		text = text[1:]
	}

	p0, p1, count := firstTwoFields(text)
	if count == 0 || count > 2 {
		return false
	}
	if !hasSlash && count == 1 && message.ReplyTo == nil && mentionedTarget(message) == "" {
		return false
	}
	if (hasSlash && !isSlashAction(p0)) || (!hasSlash && !isAction(p0)) {
		return false
	}

	var response string
	switch count {
	case 1:
		response = formatActionSentence(senderName(message), actionDisplay(p0), actionTarget(message))
	case 2:
		if message.ReplyTo == nil || message.ReplyTo.Sender.ID == message.Sender.ID {
			response = formatActionSentence(senderName(message), actionDisplay(p0), p1)
		} else {
			target := targetOfInteraction(message)
			display := actionDisplay(p0)
			if strings.Contains(display, "{target}") {
				response = formatActionSentence(senderName(message), display, target+"的"+p1)
			} else {
				response = fmt.Sprintf("%s %s %s的%s！", senderName(message), display, target, p1)
			}
		}
	default:
		return false
	}
	sendText(ctx, message.Chat, response)
	return true
}
