package onebot

import (
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/sxyazi/bendan/platform"
)

// Historical fixes aae999e, c3286d3, c551a8c, c2b12a6, 4ee97f0 + Invariants I9 & I10:
// - Sender ID falls back to nested sender.user_id when top-level user_id == 0.
// - IsBot == (SelfID != 0 && resolvedUserID == SelfID), never falsely true when both are 0 (I9).
// - Private reply segments preserve the private chat ID instead of "0" (I10).
// - "at" with qq="all" is excluded; "at" fallback strips leading "@".
// - Segmented messages never fall back to raw CQ codes in raw_message.
// - normalizeGetMessageEvent converts get_msg payloads missing post_type.
func TestPropertyOneBotEventConversionInvariants(t *testing.T) {
	// Explicit counterexample for I9: get_msg payload with UserID=0, SelfID=0, Sender.UserID=12345.
	var getMsg Event
	if err := json.Unmarshal([]byte(`{
		"message_id":10,
		"message_type":"group",
		"group_id":200,
		"sender":{"user_id":12345,"nickname":"Alice"},
		"message":[{"type":"text","data":{"text":"hi"}}]
	}`), &getMsg); err != nil {
		t.Fatal(err)
	}
	normalizeGetMessageEvent(&getMsg, platform.Chat{ID: "200", Kind: "group"})
	converted := getMsg.ToPlatformMessage()
	if converted == nil {
		t.Fatal("expected normalized get_msg to convert")
	}
	if converted.IsBot {
		t.Fatal("I9 violated: get_msg with SelfID=0 falsely marked IsBot=true")
	}
	if converted.Sender.ID != "12345" {
		t.Fatalf("Sender.ID = %q, want 12345", converted.Sender.ID)
	}

	// Explicit counterexample for I10: private message with reply segment must preserve chat ID = userID.
	var privReply Event
	if err := json.Unmarshal([]byte(`{
		"post_type":"message",
		"message_type":"private",
		"self_id":999,
		"message_id":55,
		"user_id":4242,
		"sender":{"user_id":4242,"nickname":"Keigo"},
		"message":[
			{"type":"reply","data":{"id":"54"}},
			{"type":"text","data":{"text":"摸"}}
		]
	}`), &privReply); err != nil {
		t.Fatal(err)
	}
	privMsg := privReply.ToPlatformMessage()
	if privMsg == nil || privMsg.ReplyTo == nil {
		t.Fatalf("expected private message with ReplyTo, got %#v", privMsg)
	}
	if privMsg.ReplyTo.Chat.ID != "4242" || privMsg.ReplyTo.Chat.Kind != "private" {
		t.Fatalf("I10 violated: private ReplyTo.Chat = %#v, want ID=4242 Kind=private", privMsg.ReplyTo.Chat)
	}

	// Randomized property suite across 300 generated OneBot events.
	rng := rand.New(rand.NewPCG(201, 202))
	for trial := 0; trial < 300; trial++ {
		isGroup := rng.IntN(2) == 0
		msgType := "private"
		var groupID int64
		if isGroup {
			msgType = "group"
			groupID = rng.Int64N(900000) + 100000
		}

		selfID := int64(0)
		if rng.IntN(5) != 0 {
			selfID = rng.Int64N(900000) + 100000
		}
		resolvedUID := rng.Int64N(900000) + 100000
		if selfID != 0 && rng.IntN(4) == 0 {
			resolvedUID = selfID
		}
		topUID := resolvedUID
		senderUID := resolvedUID
		if rng.IntN(2) == 0 {
			topUID = 0 // exercise aae999e fallback
		}

		cleanText := "hello-" + strconv.Itoa(trial)
		segments := []map[string]any{
			{"type": "reply", "data": map[string]string{"id": strconv.Itoa(trial + 1)}},
			{"type": "at", "data": map[string]string{"qq": "all"}},
			{"type": "at", "data": map[string]string{"qq": "777", "name": "", "text": "@TargetName"}},
			{"type": "text", "data": map[string]string{"text": "  " + cleanText + "  "}},
		}
		payload := map[string]any{
			"post_type":    "message",
			"message_type": msgType,
			"self_id":      selfID,
			"message_id":   int64(trial + 100),
			"user_id":      topUID,
			"group_id":     groupID,
			"raw_message":  "[CQ:reply,id=1][CQ:at,qq=777] " + cleanText,
			"sender":       map[string]any{"user_id": senderUID, "nickname": "Nick"},
			"message":      segments,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		var ev Event
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Fatalf("trial %d unmarshal: %v", trial, err)
		}
		msg := ev.ToPlatformMessage()
		if msg == nil {
			t.Fatalf("trial %d: ToPlatformMessage returned nil", trial)
		}

		// aae999e:
		if msg.Sender.ID != strconv.FormatInt(resolvedUID, 10) {
			t.Fatalf("trial %d: Sender.ID = %q, want %d", trial, msg.Sender.ID, resolvedUID)
		}
		// I9:
		wantBot := selfID != 0 && resolvedUID == selfID
		if msg.IsBot != wantBot {
			t.Fatalf("trial %d: IsBot = %v, want %v (self=%d uid=%d)", trial, msg.IsBot, wantBot, selfID, resolvedUID)
		}
		// I10:
		wantChatID := strconv.FormatInt(resolvedUID, 10)
		if isGroup {
			wantChatID = strconv.FormatInt(groupID, 10)
		}
		if msg.Chat.ID != wantChatID || msg.ReplyTo == nil || msg.ReplyTo.Chat.ID != wantChatID {
			t.Fatalf("trial %d: Chat=%#v ReplyTo.Chat=%#v wantChatID=%q", trial, msg.Chat, msg.ReplyTo.Chat, wantChatID)
		}
		// c551a8c & c2b12a6:
		if len(msg.Mentions) != 1 || msg.Mentions[0].ID != "777" || msg.Mentions[0].DisplayName != "TargetName" {
			t.Fatalf("trial %d: Mentions = %#v, want single mention 777/TargetName", trial, msg.Mentions)
		}
		// c3286d3:
		if msg.Text != cleanText || strings.Contains(msg.Text, "[CQ:") {
			t.Fatalf("trial %d: Text = %q, want %q without CQ codes", trial, msg.Text, cleanText)
		}
	}
}

// Invariant I5: concurrent RPC action echoes are strictly unique (no timestamp collisions).
func TestPropertyInvariantI5EchoUniqueness(t *testing.T) {
	c := NewClient("ws://127.0.0.1:0", "")
	const goroutines = 16
	const perGoroutine = 500
	results := make(chan string, goroutines*perGoroutine)

	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				results <- c.nextActionEcho()
			}
		}()
	}
	wg.Wait()
	close(results)

	seen := make(map[string]struct{}, goroutines*perGoroutine)
	for echo := range results {
		if echo == "" {
			t.Fatal("generated empty echo")
		}
		if _, dup := seen[echo]; dup {
			t.Fatalf("I5 violated: duplicate RPC echo %q", echo)
		}
		seen[echo] = struct{}{}
	}
	if len(seen) != goroutines*perGoroutine {
		t.Fatalf("unique echoes = %d, want %d", len(seen), goroutines*perGoroutine)
	}
}

// Invariant I6: clearConnection closes pending waiters cleanly, distinguishing disconnect from RPC error.
func TestPropertyInvariantI6ClearConnectionSignalsClose(t *testing.T) {
	c := NewClient("ws://127.0.0.1:0", "")
	ch := make(chan response, 1)
	c.mu.Lock()
	c.pending["42"] = ch
	c.mu.Unlock()

	c.clearConnection(nil)

	resp, ok := <-ch
	if ok {
		t.Fatalf("expected pending channel to be closed on disconnect, got %#v", resp)
	}
	c.mu.RLock()
	remaining := len(c.pending)
	c.mu.RUnlock()
	if remaining != 0 {
		t.Fatalf("pending map still has %d entries after clearConnection", remaining)
	}
}

func TestEventParsesRoleMediaAndUnsupportedSegments(t *testing.T) {
	const raw = `{
		"post_type":"message",
		"message_type":"group",
		"time":1700000123,
		"self_id":999,
		"message_id":701,
		"user_id":1001,
		"group_id":2002,
		"sender":{"user_id":1001,"nickname":"Admin","role":"admin"},
		"message":[
			{"type":"text","data":{"text":"哈哈"}},
			{"type":"face","data":{"id":"178"}},
			{"type":"image","data":{"file":"photo.png","file_unique":"uniq-photo","url":"https://example.com/photo.png","sub_type":0,"summary":""}},
			{"type":"image","data":{"file":"sticker.gif","file_unique":"uniq-sticker","url":"https://example.com/sticker.gif","sub_type":1,"summary":"[动画表情]"}},
			{"type":"image","data":{"file":"sticker2.jpg","file_unique":"uniq-sticker2","url":"https://example.com/s2.jpg","subType":"1"}},
			{"type":"image","data":{"file":"flash.jpg","file_unique":"uniq-flash","url":"https://example.com/flash.jpg","sub_type":2,"summary":"[动画表情]"}},
			{"type":"mface","data":{"emoji_id":"em1","url":"https://example.com/mface.gif","summary":"[商城表情]"}}
		]
	}`
	var ev Event
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatal(err)
	}
	msg := ev.ToPlatformMessage()
	if msg == nil || msg.Sender.Role != "admin" || msg.Timestamp != 1700000123 || msg.HasUnsupportedMedia {
		t.Fatalf("unexpected converted message: %#v", msg)
	}
	if len(msg.Segments) != 7 || msg.Segments[1].Kind != "face" || msg.Segments[1].FaceID != "178" {
		t.Fatalf("unexpected segments: %#v", msg.Segments)
	}
	// photo (sub_type=0) -> IsSticker=false
	if msg.Segments[2].IsSticker || msg.Segments[2].SubType != 0 {
		t.Fatalf("ordinary photo misclassified as sticker: %#v", msg.Segments[2])
	}
	// sticker (sub_type=1) -> IsSticker=true
	if !msg.Segments[3].IsSticker || msg.Segments[3].SubType != 1 {
		t.Fatalf("sticker sub_type=1 not classified as sticker: %#v", msg.Segments[3])
	}
	// sticker (subType="1") -> IsSticker=true
	if !msg.Segments[4].IsSticker || msg.Segments[4].SubType != 1 {
		t.Fatalf("sticker subType=\"1\" not classified as sticker: %#v", msg.Segments[4])
	}
	// flash photo (sub_type=2) -> IsSticker=false even with summary
	if msg.Segments[5].IsSticker {
		t.Fatalf("flash photo sub_type=2 misclassified as sticker: %#v", msg.Segments[5])
	}
	// mface -> IsSticker=true
	if !msg.Segments[6].IsSticker || msg.Segments[6].Kind != "image" || msg.Segments[6].FileUnique != "em1" {
		t.Fatalf("mface not converted to sticker image: %#v", msg.Segments[6])
	}

	const rawUnsupported = `{
		"post_type":"message",
		"message_type":"group",
		"self_id":999,
		"message_id":702,
		"user_id":1001,
		"group_id":2002,
		"sender":{"user_id":1001,"nickname":"User","role":"member"},
		"message":[{"type":"json","data":{"data":"{}"}}]
	}`
	var ev2 Event
	if err := json.Unmarshal([]byte(rawUnsupported), &ev2); err != nil {
		t.Fatal(err)
	}
	msg2 := ev2.ToPlatformMessage()
	if msg2 == nil || !msg2.HasUnsupportedMedia {
		t.Fatalf("expected HasUnsupportedMedia=true for json card segment, got %#v", msg2)
	}
}
