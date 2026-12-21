package commands

import (
	"context"
	"encoding/hex"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sxyazi/bendan/platform"
)

// Historical fixes 114ef7c & 994a803:
// Mark always returns valid UTF-8 for any non-empty string composed of {?, ？, ¿, ‽},
// sends directly without quoting, and rejects any string containing non-mark runes.
func TestPropertyFix114ef7cAnd994a803MarkUTF8AndDirectSend(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 22))
	markRunes := []rune{'?', '？', '¿', '‽'}
	nonMarkRunes := []rune{'a', '1', ' ', '!', '！', '是', '吗', '。'}

	for trial := 0; trial < 300; trial++ {
		n := rng.IntN(16) + 1
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteRune(markRunes[rng.IntN(len(markRunes))])
		}
		input := b.String()

		bot := &recordingBot{identity: platform.User{ID: "99", DisplayName: "Bendan"}}
		withTestBot(t, bot)
		msg := &platform.Message{
			Chat:   platform.Chat{ID: "123", Kind: "group"},
			Sender: platform.User{ID: "1", DisplayName: "Keigo"},
			Text:   input,
		}
		if !Mark(context.Background(), msg) {
			t.Fatalf("trial %d: Mark(%q) returned false", trial, input)
		}
		if len(bot.replied) != 0 || len(bot.sent) != 1 {
			t.Fatalf("trial %d: sent=%#v replied=%#v, want 1 direct send and 0 quoted replies", trial, bot.sent, bot.replied)
		}
		if bot.sent[0] == "" || !utf8.ValidString(bot.sent[0]) {
			t.Fatalf("trial %d: Mark(%q) produced invalid UTF-8 %q", trial, input, bot.sent[0])
		}

		// Inject a non-mark rune at a random position -> Mark must return false.
		rs := []rune(input)
		pos := rng.IntN(len(rs) + 1)
		bad := make([]rune, 0, len(rs)+1)
		bad = append(bad, rs[:pos]...)
		bad = append(bad, nonMarkRunes[rng.IntN(len(nonMarkRunes))])
		bad = append(bad, rs[pos:]...)
		msg.Text = string(bad)
		if Mark(context.Background(), msg) {
			t.Fatalf("trial %d: Mark(%q) unexpectedly matched string with non-mark rune", trial, msg.Text)
		}
	}
}

// Historical fixes 6b71cf8 & 4eafade + Invariant I14:
// Any message containing "还是" (and not matching a direct command) never triggers an
// automatic reply; automaticReplyDelay is bounded in [500ms, 1200ms]; direct commands
// never invoke automaticReplySleep even when delay is enabled.
func TestPropertyFix6b71cf8And4eafadeChoiceSuppressedAndDelayBounds(t *testing.T) {
	rng := rand.New(rand.NewPCG(33, 44))
	autoTriggers := []string{
		"你是猫还是狗？", "有咖啡还是茶吗", "明天会不会下雨还是晴天？",
		"看看猫还是狗", "对不对还是算了", "能不能吃饭还是睡觉？", "？？？还是算了",
	}
	prefixes := []string{"", "今天", "其实", "话说，"}
	suffixes := []string{"", "？", "吗？", "吧", "！"}

	for trial := 0; trial < 250; trial++ {
		resetMessageGuards(t)
		bot := &recordingBot{identity: platform.User{ID: "99", DisplayName: "Bendan"}}
		withTestBot(t, bot)

		text := prefixes[rng.IntN(len(prefixes))] + autoTriggers[rng.IntN(len(autoTriggers))] + suffixes[rng.IntN(len(suffixes))]
		Handle(context.Background(), &platform.Message{
			Chat:   platform.Chat{ID: "123", Kind: "group"},
			Sender: platform.User{ID: strconv.Itoa(trial), DisplayName: "Keigo"},
			Text:   text,
		})
		if len(bot.sent) != 0 || len(bot.replied) != 0 {
			t.Fatalf("trial %d: choice text %q triggered reply sent=%#v replied=%#v", trial, text, bot.sent, bot.replied)
		}
	}

	// Delay bounds property:
	for trial := 0; trial < 500; trial++ {
		d := automaticReplyDelay()
		if d < 500*time.Millisecond || d > 1200*time.Millisecond {
			t.Fatalf("trial %d: automaticReplyDelay() = %v, want in [500ms, 1200ms]", trial, d)
		}
	}

	// Direct commands never delay even when AUTOMATIC_REPLY_DELAY=true:
	t.Setenv("AUTOMATIC_REPLY_DELAY", "true")
	prevSleep := automaticReplySleep
	slept := false
	automaticReplySleep = func(time.Duration) { slept = true }
	t.Cleanup(func() { automaticReplySleep = prevSleep })

	resetMessageGuards(t)
	bot := &recordingBot{identity: platform.User{ID: "99", DisplayName: "Bendan"}}
	withTestBot(t, bot)
	Handle(context.Background(), &platform.Message{
		ID:     "direct-1",
		Chat:   platform.Chat{ID: "123", Kind: "group"},
		Sender: platform.User{ID: "1", DisplayName: "Keigo"},
		Text:   "/me 喝茶",
	})
	if slept {
		t.Fatal("direct command invoked automaticReplySleep")
	}
}

// Historical fix eeb6190 + Invariant I3:
// Hush only acts when targeting the bot, ignores non-bot targets, and strictly rejects
// empty or path-traversal chat IDs without mutating hushDir.
func TestPropertyFixEeb6190AndInvariantI3HushTargetingAndPathContainment(t *testing.T) {
	dir := t.TempDir()
	prevDir := hushDir
	hushDir = dir
	t.Cleanup(func() { hushDir = prevDir })

	// Invariant I3 counterexamples: empty chatID and traversal paths must never hush or delete hushDir.
	unsafeIDs := []string{"", ".", "..", "../escape", "a/b", `a\b`, "chat..1", "/tmp/x"}
	bot := &recordingBot{identity: platform.User{ID: "99", DisplayName: "Bendan"}}
	withTestBot(t, bot)

	for _, badID := range unsafeIDs {
		for _, phrase := range []string{"闭嘴", "说话", "普通消息"} {
			msg := &platform.Message{
				Chat:    platform.Chat{ID: badID, Kind: "group"},
				Sender:  platform.User{ID: "1", DisplayName: "Keigo"},
				ReplyTo: &platform.Message{Sender: platform.User{ID: "99", DisplayName: "Bendan"}},
				Text:    phrase,
			}
			if Hush(context.Background(), msg) {
				t.Fatalf("Hush accepted unsafe chatID %q with phrase %q", badID, phrase)
			}
		}
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("hushDir %q was damaged by unsafe chat IDs: err=%v", dir, err)
	}

	// Historical fix eeb6190: non-bot targets must never hush or unhush.
	rng := rand.New(rand.NewPCG(55, 66))
	for trial := 0; trial < 200; trial++ {
		chatID := "chat-" + strconv.Itoa(trial)
		kw := hushKeywords[rng.IntN(len(hushKeywords))]
		otherID := strconv.Itoa(1000 + rng.IntN(9000))
		bot.mu.Lock()
		bot.sent = nil
		bot.replied = nil
		bot.mu.Unlock()

		var msg *platform.Message
		if rng.IntN(2) == 0 {
			msg = &platform.Message{
				Chat:    platform.Chat{ID: chatID, Kind: "group"},
				Sender:  platform.User{ID: "1"},
				ReplyTo: &platform.Message{Sender: platform.User{ID: otherID}},
				Text:    kw,
			}
		} else {
			msg = &platform.Message{
				Chat:     platform.Chat{ID: chatID, Kind: "group"},
				Sender:   platform.User{ID: "1"},
				Mentions: []platform.User{{ID: otherID, DisplayName: "Other"}},
				Text:     kw,
			}
		}
		if Hush(context.Background(), msg) {
			t.Fatalf("trial %d: Hush triggered on non-bot target %q", trial, otherID)
		}
		if _, err := os.Stat(filepath.Join(dir, chatID)); !os.IsNotExist(err) {
			t.Fatalf("trial %d: hush file created for non-bot target", trial)
		}
	}

	// Positive round-trip property: targeting bot hushes then unhushes cleanly.
	for _, kw := range hushKeywords {
		chatID := "rt-" + kw
		hushMsg := &platform.Message{
			Chat:     platform.Chat{ID: chatID, Kind: "group"},
			Sender:   platform.User{ID: "1"},
			Mentions: []platform.User{{ID: "99", DisplayName: "Bendan"}},
			Text:     kw,
		}
		if !Hush(context.Background(), hushMsg) {
			t.Fatalf("Hush failed to silence bot for keyword %q", kw)
		}
		if _, hushed := hushUntil(chatID); !hushed {
			t.Fatalf("hushUntil(%q) = false after hush", chatID)
		}
		unhushMsg := &platform.Message{
			Chat:    platform.Chat{ID: chatID, Kind: "group"},
			Sender:  platform.User{ID: "1"},
			ReplyTo: &platform.Message{Sender: platform.User{ID: "99"}},
			Text:    "可以说话了",
		}
		if !Hush(context.Background(), unhushMsg) {
			t.Fatalf("Hush failed to unhush for keyword %q", kw)
		}
		if _, hushed := hushUntil(chatID); hushed {
			t.Fatalf("hushUntil(%q) = true after unhush", chatID)
		}
	}
}

// Historical fixes c2b12a6, c95ddc5, c1257b3, c551a8c, 793dc4e + Invariant I15:
// displayName normalization/idempotence, formatActionSentence template expansion,
// Call slash/bare/reply/mention rules.
func TestPropertyActionsDisplayNameAndCallInvariants(t *testing.T) {
	rng := rand.New(rand.NewPCG(77, 88))
	nameParts := []string{"", " ", "  ", "\t", "\n", "@", "@@", "@@@", "Keigo", "战地1", "小电视", "foo"}

	// c2b12a6 + I15: displayName idempotence, whitespace collapse, no leading "@@".
	for trial := 0; trial < 300; trial++ {
		var b strings.Builder
		for i := 0; i < rng.IntN(6)+1; i++ {
			b.WriteString(nameParts[rng.IntN(len(nameParts))])
		}
		raw := b.String()
		got := displayName(platform.User{DisplayName: raw})
		if strings.HasPrefix(got, "@@") {
			t.Fatalf("trial %d: displayName(%q) = %q starts with @@", trial, raw, got)
		}
		if strings.ContainsAny(got, "\n\r\t") || strings.Contains(got, "  ") {
			t.Fatalf("trial %d: displayName(%q) = %q has unnormalized whitespace", trial, raw, got)
		}
		if again := displayName(platform.User{DisplayName: got}); again != got {
			t.Fatalf("trial %d: displayName not idempotent: %q -> %q", trial, got, again)
		}
	}

	// c95ddc5 + I15: formatActionSentence never leaves raw "{target}" (when target itself lacks it).
	displays := []string{"摸了摸{target}", "和{target}贴了贴", "拍了拍{target}的肩", "戳了戳"}
	names := []string{"Keigo", "Bendan", "自己", "战地1小电视"}
	for trial := 0; trial < 200; trial++ {
		sender := names[rng.IntN(len(names))]
		display := displays[rng.IntN(len(displays))]
		target := names[rng.IntN(len(names))]
		out := formatActionSentence(sender, display, target)
		if strings.Contains(out, "{target}") {
			t.Fatalf("trial %d: formatActionSentence(%q,%q,%q) leaked {target}: %q", trial, sender, display, target, out)
		}
		if !strings.HasPrefix(out, sender+" ") || !strings.Contains(out, target) {
			t.Fatalf("trial %d: formatActionSentence(%q,%q,%q) = %q missing sender or target", trial, sender, display, target, out)
		}
	}

	// c1257b3: "//..." never handled by Call; bare 1-word action without reply/mention never handled.
	bot := &recordingBot{identity: platform.User{ID: "99", DisplayName: "Bendan"}}
	withTestBot(t, bot)
	for trial := 0; trial < 150; trial++ {
		cmd := "//" + nameParts[rng.IntN(len(nameParts))] + "摸"
		if Call(context.Background(), &platform.Message{
			Chat:   platform.Chat{ID: "123", Kind: "group"},
			Sender: platform.User{ID: "1", DisplayName: "Keigo"},
			Text:   cmd,
		}) {
			t.Fatalf("trial %d: Call unexpectedly matched double-slash command %q", trial, cmd)
		}
	}

	// 793dc4e & c551a8c: reply/self-reply/mention targeting precedence.
	for _, action := range []string{"摸", "抱", "pat", "hug"} {
		// Bare without reply or mention -> rejected.
		if Call(context.Background(), &platform.Message{
			Chat:   platform.Chat{ID: "123", Kind: "group"},
			Sender: platform.User{ID: "1", DisplayName: "Keigo"},
			Text:   action,
		}) {
			t.Fatalf("bare action %q without reply/mention should not trigger Call", action)
		}
		// Self-reply -> targets "自己".
		bot.sent = nil
		if !Call(context.Background(), &platform.Message{
			Chat:    platform.Chat{ID: "123", Kind: "group"},
			Sender:  platform.User{ID: "1", DisplayName: "Keigo"},
			ReplyTo: &platform.Message{Sender: platform.User{ID: "1", DisplayName: "Keigo"}},
			Text:    action,
		}) || len(bot.sent) != 1 || !strings.Contains(bot.sent[0], "自己") {
			t.Fatalf("self-reply action %q got sent=%#v, want 自己", action, bot.sent)
		}
		// Mention overrides reply target.
		bot.sent = nil
		if !Call(context.Background(), &platform.Message{
			Chat:     platform.Chat{ID: "123", Kind: "group"},
			Sender:   platform.User{ID: "1", DisplayName: "Keigo"},
			ReplyTo:  &platform.Message{Sender: platform.User{ID: "2", DisplayName: "Bob"}},
			Mentions: []platform.User{{ID: "3", DisplayName: "Alice"}},
			Text:     action,
		}) || len(bot.sent) != 1 || !strings.Contains(bot.sent[0], "Alice") {
			t.Fatalf("mention action %q got sent=%#v, want Alice", action, bot.sent)
		}
	}
}

// Invariant I7: ttlSet matches naive reference oracle exactly, keeps queue bounded,
// and never suffers delimiter collisions between (a, b) key pairs.
func TestPropertyInvariantI7TTLSetSoundnessAndBounds(t *testing.T) {
	rng := rand.New(rand.NewPCG(99, 100))
	const window = 5 * time.Second
	set := newTTLSet()
	oracle := make(map[ttlKey]time.Time)
	base := time.Unix(1_700_000_000, 0)
	now := base

	// Collision freedom check: ("1:2", "3") vs ("1", "2:3").
	k1 := ttlKey{a: "1:2", b: "3"}
	k2 := ttlKey{a: "1", b: "2:3"}
	if !set.checkAndMark(k1, now, window) || !set.checkAndMark(k2, now, window) {
		t.Fatal("ttlSet suffered delimiter collision between distinct (a,b) pairs")
	}
	set = newTTLSet()

	for step := 0; step < 2000; step++ {
		now = now.Add(time.Duration(rng.IntN(400)) * time.Millisecond)
		key := ttlKey{
			a: "chat-" + strconv.Itoa(rng.IntN(4)),
			b: "id-" + strconv.Itoa(rng.IntN(40)),
		}

		// Reference oracle eviction + check.
		for k, ts := range oracle {
			if now.Sub(ts) >= window {
				delete(oracle, k)
			}
		}
		_, seen := oracle[key]
		want := !seen
		if want {
			oracle[key] = now
		}

		got := set.checkAndMark(key, now, window)
		if got != want {
			t.Fatalf("step %d: checkAndMark(%v) = %v, oracle = %v", step, key, got, want)
		}
		if len(set.entries) != len(oracle) {
			t.Fatalf("step %d: live entries = %d, oracle = %d", step, len(set.entries), len(oracle))
		}
		// Queue compaction bound: len(queue) <= 2*live + 65 (with head <= max(64, len/2)).
		if maxAllowed := 2*len(set.entries) + 65; len(set.queue) > maxAllowed && set.head > 64 {
			t.Fatalf("step %d: queue unbounded len=%d head=%d live=%d", step, len(set.queue), set.head, len(set.entries))
		}
	}
}

// Invariant I12: hashIdentifier never exposes raw non-empty IDs, is domain-separated,
// and concurrent SetAutomaticReplyRecorder + Handle is race-free.
func TestPropertyInvariantI12PrivacyAndConcurrency(t *testing.T) {
	rng := rand.New(rand.NewPCG(121, 131))
	for trial := 0; trial < 250; trial++ {
		salt := strconv.FormatUint(rng.Uint64(), 36)
		rawID := strconv.FormatInt(rng.Int64N(1_000_000_000)+1, 10)
		ch := hashIdentifier(salt, "chat", rawID)
		sh := hashIdentifier(salt, "sender", rawID)
		if ch == rawID || sh == rawID {
			t.Fatalf("trial %d: raw ID %q leaked into hash", trial, rawID)
		}
		if ch == sh {
			t.Fatalf("trial %d: chat and sender hashes collided for %q", trial, rawID)
		}
		if len(ch) != 64 {
			t.Fatalf("trial %d: unexpected SHA-256 hex length %d", trial, len(ch))
		}
		if _, err := hex.DecodeString(ch); err != nil {
			t.Fatalf("trial %d: invalid hex hash %q: %v", trial, ch, err)
		}
	}

	// Concurrency safety under -race:
	resetMessageGuards(t)
	prevBot := Bot
	prevCfg := automaticReplyConfig.Load()
	t.Cleanup(func() {
		Bot = prevBot
		automaticReplyConfig.Store(prevCfg)
	})
	Bot = &recordingBot{identity: platform.User{ID: "99", DisplayName: "Bendan"}}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			if i%2 == 0 {
				SetAutomaticReplyRecorder(noopRecorder{}, "salt-"+strconv.Itoa(i))
			} else {
				SetAutomaticReplyRecorder(nil, "")
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			Handle(context.Background(), &platform.Message{
				Chat:   platform.Chat{ID: "123", Kind: "group"},
				Sender: platform.User{ID: strconv.Itoa(i), DisplayName: "Keigo"},
				Text:   "能不能吃饭？",
			})
		}
	}()
	wg.Wait()
}

type noopRecorder struct{}

func (noopRecorder) Record(AutomaticReplyEvent) {}

// Invariant I13: concurrent updateActionLexicon mutations are serialized and never lose updates.
func TestPropertyInvariantI13ConcurrentLexiconUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "actions.json")
	if err := os.WriteFile(path, []byte(`{"zh":{"摸":"摸了摸{target}"},"latin":{}}`), 0644); err != nil {
		t.Fatal(err)
	}
	prevSnap := actionCurrent.Load()
	t.Cleanup(func() { actionCurrent.Store(prevSnap) })
	if err := LoadActionLexicon(path); err != nil {
		t.Fatal(err)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := "act" + strconv.Itoa(id)
			if err := updateActionLexicon("latin", key, "did "+key+" to {target}"); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent updateActionLexicon failed: %v", err)
	}

	// Verify both in-memory snapshot and persisted JSON contain all 16 actions.
	snap := actionLexiconSnapshot()
	disk, err := readActionLexicon(path)
	if err != nil {
		t.Fatalf("read persisted lexicon: %v", err)
	}
	for i := 0; i < workers; i++ {
		key := "act" + strconv.Itoa(i)
		if _, ok := snap.Latin[key]; !ok {
			t.Fatalf("lost concurrent update in memory for %q", key)
		}
		if _, ok := disk.Latin[key]; !ok {
			t.Fatalf("lost concurrent update on disk for %q", key)
		}
	}
}

// Invariant I11 (end-to-end): YesCan always sends a non-empty direct message whenever it returns true.
func TestPropertyInvariantI11YesCanAlwaysNonEmpty(t *testing.T) {
	rng := rand.New(rand.NewPCG(141, 151))
	triggers := []string{"能不能", "会不会", "可不可以", "行不行", "好不好", "能吗", "能嘛", "能吧", "能罢", "会吗", "会嘛", "会吧", "会罢"}
	subs := []string{"", "明天", "我", "我们"}
	objs := []string{"", "吃饭", "下雨", "去玩"}

	for trial := 0; trial < 250; trial++ {
		bot := &recordingBot{identity: platform.User{ID: "99", DisplayName: "Bendan"}}
		withTestBot(t, bot)
		kw := triggers[rng.IntN(len(triggers))]
		var text string
		if len([]rune(kw)) == 2 {
			text = subs[rng.IntN(len(subs))] + kw + "？"
		} else {
			text = subs[rng.IntN(len(subs))] + kw + objs[rng.IntN(len(objs))] + "？"
		}
		if !YesCan(context.Background(), &platform.Message{
			Chat:   platform.Chat{ID: "123", Kind: "group"},
			Sender: platform.User{ID: "1"},
			Text:   text,
		}) {
			t.Fatalf("trial %d: YesCan(%q) returned false", trial, text)
		}
		if len(bot.replied) != 0 || len(bot.sent) != 1 || bot.sent[0] == "" {
			t.Fatalf("trial %d: YesCan(%q) sent=%#v replied=%#v", trial, text, bot.sent, bot.replied)
		}
	}
}
