package commands

import (
	"context"
	"io"
	"log"
	"strconv"
	"testing"
	"time"

	"github.com/sxyazi/bendan/platform"
)

type noopBot struct{ id platform.User }

func (b *noopBot) Identity() platform.User                                           { return b.id }
func (*noopBot) SendText(context.Context, platform.Chat, string) (*platform.Message, error) {
	return &platform.Message{ID: "1"}, nil
}
func (*noopBot) ReplyText(context.Context, *platform.Message, string) (*platform.Message, error) {
	return &platform.Message{ID: "2"}, nil
}

func BenchmarkHandleNoMatchCold(b *testing.B) {
	prev := Bot
	Bot = &noopBot{id: platform.User{ID: "99", DisplayName: "Bendan"}}
	b.Cleanup(func() { Bot = prev })
	resetMessageGuards(b)

	ctx := context.Background()
	msg := &platform.Message{
		Chat:   platform.Chat{ID: "123", Kind: "group"},
		Sender: platform.User{ID: "1", DisplayName: "Keigo"},
		Text:   "今天中午吃啥来着，下午还要开会讨论一下需求文档",
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Handle(ctx, msg)
	}
}

func BenchmarkHandleNoMatchWith1000DedupEntries(b *testing.B) {
	prev := Bot
	Bot = &noopBot{id: platform.User{ID: "99", DisplayName: "Bendan"}}
	b.Cleanup(func() { Bot = prev })
	resetMessageGuards(b)

	// Pre-populate 1000 recent messages in the 10-minute dedup window (realistic busy group).
	now := time.Now()
	messageGuards.Lock()
	for i := 0; i < 1000; i++ {
		messageGuards.messages.checkAndMark(ttlKey{a: "123", b: "seed-" + strconv.Itoa(i)}, now, messageDeduplicationWindow)
	}
	messageGuards.Unlock()

	ctx := context.Background()
	ids := make([]string, 4096)
	for i := range ids {
		ids[i] = "m-" + strconv.Itoa(i)
	}
	msg := &platform.Message{
		Chat:   platform.Chat{ID: "123", Kind: "group"},
		Sender: platform.User{ID: "1", DisplayName: "Keigo"},
		Text:   "今天中午吃啥来着，下午还要开会讨论一下需求文档",
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg.ID = ids[i%len(ids)]
		Handle(ctx, msg)
	}
}

func BenchmarkHandleNoMatchUnique1000(b *testing.B) {
	prev := Bot
	Bot = &noopBot{id: platform.User{ID: "99", DisplayName: "Bendan"}}
	b.Cleanup(func() { Bot = prev })
	resetMessageGuards(b)

	now := time.Now()
	messageGuards.Lock()
	for i := 0; i < 1000; i++ {
		messageGuards.messages.checkAndMark(ttlKey{a: "123", b: "seed-" + strconv.Itoa(i)}, now, messageDeduplicationWindow)
	}
	messageGuards.Unlock()

	ctx := context.Background()
	msg := &platform.Message{
		Chat:   platform.Chat{ID: "123", Kind: "group"},
		Sender: platform.User{ID: "1", DisplayName: "Keigo"},
		Text:   "今天中午吃啥来着，下午还要开会讨论一下需求文档",
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg.ID = strconv.Itoa(i)
		Handle(ctx, msg)
	}
}

func BenchmarkHandleAutoReplyMatch(b *testing.B) {
	prev := Bot
	Bot = &noopBot{id: platform.User{ID: "99", DisplayName: "Bendan"}}
	prevLog := log.Writer()
	log.SetOutput(io.Discard)
	b.Cleanup(func() {
		Bot = prev
		log.SetOutput(prevLog)
	})
	resetMessageGuards(b)

	ctx := context.Background()
	msg := &platform.Message{
		Chat:   platform.Chat{ID: "123", Kind: "group"},
		Sender: platform.User{ID: "1", DisplayName: "Keigo"},
		Text:   "明天会不会下雨？",
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg.Sender.ID = strconv.Itoa(i & 1023)
		Handle(ctx, msg)
	}
}

func BenchmarkMark(b *testing.B) {
	prev := Bot
	Bot = &noopBot{id: platform.User{ID: "99", DisplayName: "Bendan"}}
	b.Cleanup(func() { Bot = prev })

	ctx := context.Background()
	msg := &platform.Message{
		Chat:   platform.Chat{ID: "123", Kind: "group"},
		Sender: platform.User{ID: "1", DisplayName: "Keigo"},
		Text:   "？？？",
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Mark(ctx, msg)
	}
}
