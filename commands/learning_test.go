package commands

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/sxyazi/bendan/learning"
	"github.com/sxyazi/bendan/platform"
)

type richRecordingBot struct {
	mu       sync.Mutex
	identity platform.User
	sent     []string
	replied  []string
	segments [][]platform.OutgoingSegment
	deleted  []string
	nextID   int
}

func (b *richRecordingBot) Identity() platform.User { return b.identity }

func (b *richRecordingBot) SendText(_ context.Context, _ platform.Chat, text string) (*platform.Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	b.sent = append(b.sent, text)
	return &platform.Message{ID: "sent-" + string(rune('0'+b.nextID))}, nil
}

func (b *richRecordingBot) ReplyText(_ context.Context, _ *platform.Message, text string) (*platform.Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	b.replied = append(b.replied, text)
	return &platform.Message{ID: "reply-" + string(rune('0'+b.nextID))}, nil
}

func (b *richRecordingBot) SendSegments(_ context.Context, _ platform.Chat, segs []platform.OutgoingSegment) (*platform.Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	b.segments = append(b.segments, segs)
	return &platform.Message{ID: "seg-" + string(rune('0'+b.nextID))}, nil
}

func (b *richRecordingBot) DeleteMessage(_ context.Context, messageID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deleted = append(b.deleted, messageID)
	return nil
}

func setupTestLearningEngine(t *testing.T) (*learning.Engine, *learning.MemoryStore, *richRecordingBot) {
	t.Helper()
	resetMessageGuards(t)
	withTestAdministrator(t)

	prevDir := hushDir
	hushDir = t.TempDir()
	t.Cleanup(func() { hushDir = prevDir })

	store := learning.NewMemoryStore()
	media, err := learning.NewMediaStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := learning.NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := learning.NewEngine(context.Background(), store, media, tok, IsHushed)
	if err != nil {
		t.Fatal(err)
	}

	prevEngine := LearningEngine()
	SetLearningEngine(engine)
	t.Cleanup(func() { SetLearningEngine(prevEngine) })

	bot := &richRecordingBot{identity: platform.User{ID: "99", DisplayName: "Bendan"}}
	withTestBot(t, bot)
	return engine, store, bot
}

func TestLearnSlashCommandsAndGroupPermissions(t *testing.T) {
	engine, store, bot := setupTestLearningEngine(t)
	ctx := context.Background()
	group := platform.Chat{ID: "g100", Kind: "group"}

	// Non-admin member cannot toggle //learn off.
	Handle(ctx, &platform.Message{
		ID:     "m1",
		Chat:   group,
		Sender: platform.User{ID: "200", DisplayName: "Member", Role: "member"},
		Text:   "//learn off",
	})
	if !engine.GroupConfig(ctx, "g100").Enable {
		t.Fatal("non-admin member should not disable group learning")
	}

	// Group admin can disable, configure, and re-enable via //learn.
	Handle(ctx, &platform.Message{
		ID:     "m2",
		Chat:   group,
		Sender: platform.User{ID: "201", DisplayName: "GroupAdmin", Role: "admin"},
		Text:   "//learn off",
	})
	if engine.GroupConfig(ctx, "g100").Enable {
		t.Fatal("group admin //learn off failed")
	}

	Handle(ctx, &platform.Message{
		ID:     "m3",
		Chat:   group,
		Sender: platform.User{ID: "201", DisplayName: "GroupAdmin", Role: "admin"},
		Text:   "//learn config answer_threshold 5",
	})
	if got := engine.GroupConfig(ctx, "g100").AnswerThreshold; got != 5 {
		t.Fatalf("answer_threshold = %d, want 5", got)
	}

	Handle(ctx, &platform.Message{
		ID:     "m4",
		Chat:   group,
		Sender: platform.User{ID: "201", DisplayName: "GroupAdmin", Role: "admin"},
		Text:   "//learn ban 违禁语录",
	})
	if banned, _ := store.IsBlacklisted(ctx, "违禁语录", "g100"); !banned {
		t.Fatal("//learn ban failed to blacklist keyword")
	}
	Handle(ctx, &platform.Message{
		ID:     "m5",
		Chat:   group,
		Sender: platform.User{ID: "201", DisplayName: "GroupAdmin", Role: "admin"},
		Text:   "//learn unban 违禁语录",
	})
	if banned, _ := store.IsBlacklisted(ctx, "违禁语录", "g100"); banned {
		t.Fatal("//learn unban failed to remove keyword")
	}

	Handle(ctx, &platform.Message{
		ID:     "m6",
		Chat:   group,
		Sender: platform.User{ID: testAdministratorQQ, DisplayName: "SuperAdmin"},
		Text:   "//learn status",
	})
	bot.mu.Lock()
	lastReply := bot.replied[len(bot.replied)-1]
	bot.mu.Unlock()
	if !strings.Contains(lastReply, "群聊学习状态") {
		t.Fatalf("//learn status unexpected reply: %q", lastReply)
	}
}

func TestLearnNaturalAtBotBanAndEnableDisable(t *testing.T) {
	engine, store, bot := setupTestLearningEngine(t)
	ctx := context.Background()
	group := platform.Chat{ID: "g200", Kind: "group"}

	// @bot 关闭学习 by group owner disables learning.
	Handle(ctx, &platform.Message{
		ID:       "n1",
		Chat:     group,
		Sender:   platform.User{ID: "300", Role: "owner"},
		Mentions: []platform.User{{ID: "99", DisplayName: "Bendan"}},
		Text:     "关闭学习",
	})
	if engine.GroupConfig(ctx, "g200").Enable {
		t.Fatal("@bot 关闭学习 should disable group learning")
	}

	// @bot 开启学习 re-enables learning.
	Handle(ctx, &platform.Message{
		ID:       "n2",
		Chat:     group,
		Sender:   platform.User{ID: "300", Role: "owner"},
		Mentions: []platform.User{{ID: "99", DisplayName: "Bendan"}},
		Text:     "开启学习",
	})
	if !engine.GroupConfig(ctx, "g200").Enable {
		t.Fatal("@bot 开启学习 should re-enable group learning")
	}

	// Simulate bot having said a learned line, then admin replies "@bot 达咩".
	engine.RecordBotSent(ctx, "g200", "99", "bot-say-77", "不该说的怪话")
	Handle(ctx, &platform.Message{
		ID:       "n3",
		Chat:     group,
		Sender:   platform.User{ID: "301", Role: "admin"},
		Mentions: []platform.User{{ID: "99", DisplayName: "Bendan"}},
		ReplyTo:  &platform.Message{ID: "bot-say-77", Chat: group, Sender: platform.User{ID: "99"}},
		Text:     "达咩",
	})

	blPage, err := store.QueryBlacklist(ctx, "", 1, 10)
	if err != nil || blPage.Total != 1 {
		t.Fatalf("@bot 达咩 failed to blacklist replied bot message: %#v (err=%v)", blPage, err)
	}
	if obs, err := engine.Observe(ctx, &platform.Message{
		ID:     "n4",
		Chat:   group,
		Sender: platform.User{ID: "302"},
		Text:   "不该说的怪话",
	}, "99", false); err != nil || obs != nil {
		t.Fatalf("banned phrase was still observed after @bot 达咩: obs=%#v err=%v", obs, err)
	}
	bot.mu.Lock()
	deleted := append([]string(nil), bot.deleted...)
	bot.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "bot-say-77" {
		t.Fatalf("deleted = %#v, want [bot-say-77]", deleted)
	}
}

type testRoundTripFunc func(*http.Request) (*http.Response, error)

func (f testRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Verifies the user's core requirement:
// @bot 闭嘴 silences outgoing replies without disabling learning, and the bot
// continues recording chat messages, learning context->answer pairs, and caching
// custom memes while silenced.
func TestHushSilencesRepliesWhileContinuingToLearnAndCacheMemes(t *testing.T) {
	engine, store, bot := setupTestLearningEngine(t)
	ctx := context.Background()
	group := platform.Chat{ID: "g300", Kind: "group"}

	// In-memory HTTP transport hosting a valid PNG meme (no TCP sockets needed).
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 99, G: 88, B: 77, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()
	engine.Media().SetHTTPClient(&http.Client{
		Transport: testRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"image/png"}},
				Body:       io.NopCloser(bytes.NewReader(pngBytes)),
			}, nil
		}),
	})

	// 1. Trigger @bot 闭嘴 -> bot replies 😭, chat is hushed, learning config remains enabled.
	Handle(ctx, &platform.Message{
		ID:       "h0",
		Chat:     group,
		Sender:   platform.User{ID: "1", DisplayName: "Keigo"},
		Mentions: []platform.User{{ID: "99", DisplayName: "Bendan"}},
		Text:     "闭嘴",
	})
	if !IsHushed("g300") {
		t.Fatal("chat g300 should be hushed after @bot 闭嘴")
	}
	if !engine.GroupConfig(ctx, "g300").Enable {
		t.Fatal("@bot 闭嘴 must NOT disable group learning switch")
	}
	// Reset recorded outputs after the hush acknowledgement.
	bot.mu.Lock()
	bot.sent = nil
	bot.replied = nil
	bot.segments = nil
	bot.mu.Unlock()

	// 2. While hushed, group members send messages (including repeat trigger, Q&A pair, and a meme).
	Handle(ctx, &platform.Message{
		ID:     "h1",
		Chat:   group,
		Sender: platform.User{ID: "10"},
		Text:   "晚安玛卡巴卡",
	})
	Handle(ctx, &platform.Message{
		ID:     "h2",
		Chat:   group,
		Sender: platform.User{ID: "11"},
		Text:   "玛卡巴卡晚安",
	})
	// Custom sticker/meme sent while hushed -> cached; ordinary screenshot -> skipped!
	Handle(ctx, &platform.Message{
		ID:     "h3",
		Chat:   group,
		Sender: platform.User{ID: "12"},
		Segments: []platform.MediaSegment{
			{Kind: "image", URL: "https://meme.example.test/meme.png", FileUnique: "hush-meme-1", SubType: 1, IsSticker: true},
		},
	})
	Handle(ctx, &platform.Message{
		ID:     "h3-photo",
		Chat:   group,
		Sender: platform.User{ID: "12"},
		Segments: []platform.MediaSegment{
			{Kind: "image", URL: "https://meme.example.test/screenshot.png", FileUnique: "hush-photo-1", SubType: 0, IsSticker: false},
		},
	})
	// 3x repeat from different users while hushed -> must NOT trigger repeat reply!
	for i, uid := range []string{"21", "22", "23"} {
		Handle(ctx, &platform.Message{
			ID:     "hrep-" + string(rune('a'+i)),
			Chat:   group,
			Sender: platform.User{ID: uid},
			Text:   "静默期间不要复读我",
		})
	}
	// Standard yes/mark trigger while hushed -> must NOT reply!
	Handle(ctx, &platform.Message{
		ID:     "h4",
		Chat:   group,
		Sender: platform.User{ID: "13"},
		Text:   "明天会不会下雨？",
	})

	// Assert ZERO outgoing messages were sent while hushed.
	bot.mu.Lock()
	sentCount := len(bot.sent) + len(bot.replied) + len(bot.segments)
	bot.mu.Unlock()
	if sentCount != 0 {
		t.Fatalf("bot sent %d messages while hushed (sent=%#v replied=%#v segs=%#v)", sentCount, bot.sent, bot.replied, bot.segments)
	}

	// Assert messages WERE recorded, context->answer WAS learned, meme WAS cached, and "闭嘴" was NOT saved!
	stats, err := engine.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Messages < 6 {
		t.Fatalf("expected hushed messages to be recorded, got stats.Messages=%d", stats.Messages)
	}
	if stats.CachedMedia != 1 {
		t.Fatalf("expected meme sent while hushed to be cached locally, got CachedMedia=%d", stats.CachedMedia)
	}
	if stats.Contexts == 0 || stats.Answers == 0 {
		t.Fatalf("expected contexts/answers learned silently while hushed, got %+v", stats)
	}
	firstPage, err := store.QueryMessages(ctx, "g300", "", "晚安玛卡巴卡", 1, 10)
	if err != nil || len(firstPage.Items) != 1 {
		t.Fatalf("expected message 晚安玛卡巴卡 saved while hushed, got %#v (err=%v)", firstPage, err)
	}
	if cNode, err := store.FindContext(ctx, firstPage.Items[0].Keywords); err != nil || cNode == nil {
		t.Fatalf("expected context %q learned silently while hushed, got %#v (err=%v)", firstPage.Items[0].Keywords, cNode, err)
	}
	hushPage, err := store.QueryMessages(ctx, "g300", "", "闭嘴", 1, 10)
	if err != nil || hushPage.Total != 0 {
		t.Fatalf("@bot 闭嘴 command should NOT be saved into chat messages: %#v", hushPage)
	}
}
