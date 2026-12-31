package learning

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxyazi/bendan/platform"
)

func makeTestPNG(t testing.TB, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: r, G: g, B: b, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTokenizerDeterministicAndCustomDict(t *testing.T) {
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatalf("NewTokenizer: %v", err)
	}

	sample := "今天晚上大家一起去吃重庆火锅还是喝珍珠奶茶"
	first := tok.ExtractKeywords(sample, 3)
	if len(first) == 0 || len(first) > 3 {
		t.Fatalf("ExtractKeywords(%q) = %#v, want 1..3 keywords", sample, first)
	}
	for i := 0; i < 20; i++ {
		got := tok.ExtractKeywords(sample, 3)
		if strings.Join(got, "|") != strings.Join(first, "|") {
			t.Fatalf("run %d nondeterministic: %#v vs %#v", i, got, first)
		}
	}

	// Hot-reload custom dictionary term.
	if err := tok.SetCustomDict([]string{"笨蛋群聊神器"}); err != nil {
		t.Fatalf("SetCustomDict: %v", err)
	}
	custom := tok.ExtractKeywords("这个笨蛋群聊神器真的非常好用", 3)
	found := false
	for _, w := range custom {
		if w == "笨蛋群聊神器" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("custom dict word not extracted: %#v", custom)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMediaStoreCacheDedupAndPathSafety(t *testing.T) {
	pngBytes := makeTestPNG(t, 255, 10, 20)
	var hits atomic.Int32

	media, err := NewMediaStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	media.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits.Add(1)
			switch r.URL.Path {
			case "/ok.png":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"image/png"}},
					Body:       io.NopCloser(bytes.NewReader(pngBytes)),
				}, nil
			case "/text":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("not an image")),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     http.Header{},
					Body:       io.NopCloser(strings.NewReader("not found")),
				}, nil
			}
		}),
	})

	ctx := context.Background()
	id1, err := media.CacheImage(ctx, "https://img.example.test/ok.png", "unique-1")
	if err != nil {
		t.Fatalf("CacheImage first: %v", err)
	}
	if !IsValidMediaID(id1) || !strings.HasSuffix(id1, ".png") {
		t.Fatalf("unexpected media id %q", id1)
	}
	// Second call with same fileUnique hits memory+disk cache without HTTP request.
	id2, err := media.CacheImage(ctx, "https://img.example.test/ok.png", "unique-1")
	if err != nil || id2 != id1 {
		t.Fatalf("CacheImage cached = (%q, %v), want %q", id2, err, id1)
	}
	if hits.Load() != 1 {
		t.Fatalf("HTTP hits = %d, want 1 (cached by file_unique)", hits.Load())
	}
	// Different URL/unique with identical bytes deduplicates to exact same SHA-256 ID.
	id3, err := media.CacheImage(ctx, "https://img.example.test/ok.png", "unique-2")
	if err != nil || id3 != id1 {
		t.Fatalf("SHA-256 dedup failed: got %q, want %q (err=%v)", id3, id1, err)
	}
	if media.Count() != 1 {
		t.Fatalf("media.Count() = %d, want 1", media.Count())
	}

	// Reject non-image payloads and bad URL schemes.
	if _, err := media.CacheImage(ctx, "https://img.example.test/text", ""); err == nil {
		t.Fatal("expected non-image payload to be rejected")
	}
	if _, err := media.CacheImage(ctx, "file:///etc/passwd", ""); err == nil {
		t.Fatal("expected file:// URL to be rejected")
	}

	// Reject path traversal IDs.
	for _, bad := range []string{"", "../secret.png", "a/b.png", "0123456789abcdef01234567.exe", "ABCDEF012345678901234567.png"} {
		if IsValidMediaID(bad) {
			t.Fatalf("IsValidMediaID(%q) = true, want false", bad)
		}
		if _, _, err := media.LoadMedia(bad); err == nil {
			t.Fatalf("LoadMedia(%q) succeeded, want error", bad)
		}
	}

	// Ordinary photo/screenshot (IsSticker == false) must be skipped with ZERO HTTP downloads.
	hitsBefore := hits.Load()
	photoMsg := &platform.Message{
		Chat:   platform.Chat{ID: "g1", Kind: "group"},
		Sender: platform.User{ID: "u1"},
		Segments: []platform.MediaSegment{
			{Kind: "image", URL: "https://img.example.test/photo.png", FileUnique: "photo-1", SubType: 0, IsSticker: false},
		},
	}
	if _, _, _, ok := BuildCanonical(ctx, photoMsg, media); ok {
		t.Fatal("ordinary photo (IsSticker=false) should not be learned or cached")
	}
	if hits.Load() != hitsBefore {
		t.Fatalf("ordinary photo triggered HTTP download (hits %d -> %d)", hitsBefore, hits.Load())
	}

	// Oversized static screenshot (1920x1080) must be rejected even if flagged as sticker.
	bigImg := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	var bigBuf bytes.Buffer
	if err := png.Encode(&bigBuf, bigImg); err != nil {
		t.Fatal(err)
	}
	if _, err := media.SaveBytes(bigBuf.Bytes(), "big-shot"); err == nil {
		t.Fatal("expected 1920x1080 static screenshot to be rejected by dimension guard")
	}

	// Round-trip BuildCanonical -> BuildOutgoingSegments with base64:// encoding for actual sticker.
	msg := &platform.Message{
		Chat:   platform.Chat{ID: "g1", Kind: "group"},
		Sender: platform.User{ID: "u1"},
		Segments: []platform.MediaSegment{
			{Kind: "text", Text: "看图 "},
			{Kind: "face", FaceID: "178"},
			{Kind: "image", URL: "https://img.example.test/ok.png", FileUnique: "unique-1", SubType: 1, IsSticker: true},
		},
	}
	canonical, plain, pure, ok := BuildCanonical(ctx, msg, media)
	if !ok || pure || plain != "看图" || !strings.Contains(canonical, "[face:178]") || !strings.Contains(canonical, "[meme:"+id1+"]") {
		t.Fatalf("BuildCanonical unexpected: canonical=%q plain=%q pure=%v ok=%v", canonical, plain, pure, ok)
	}
	segs, err := BuildOutgoingSegments(canonical, media)
	if err != nil || len(segs) != 3 {
		t.Fatalf("BuildOutgoingSegments = (%#v, %v), want 3 segments", segs, err)
	}
	if segs[0].Kind != "text" || segs[1].Kind != "face" || segs[1].FaceID != "178" || segs[2].Kind != "image" || !strings.HasPrefix(segs[2].File, "base64://") {
		t.Fatalf("unexpected outgoing segments: %#v", segs)
	}
}

func TestEngineLearnRepeatReplyAndBanInvariants(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	media, err := NewMediaStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, media, tok, nil)
	if err != nil {
		t.Fatal(err)
	}

	baseTS := int64(1_700_000_000)
	engine.now = func() time.Time { return time.Unix(baseTS, 0) }

	// Learn "诶嘿" -> "诶嘿是什么意思啊" 4 times (with varied non-repeat cadence).
	for i := 0; i < 4; i++ {
		ts := baseTS + int64(i*20)
		if _, err := engine.Observe(ctx, &platform.Message{
			ID:        "q-" + strconv.Itoa(i),
			Chat:      platform.Chat{ID: "g1", Kind: "group"},
			Sender:    platform.User{ID: "u1"},
			Text:      "诶嘿",
			Timestamp: ts,
		}, "bot", false); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.Observe(ctx, &platform.Message{
			ID:        "a-" + strconv.Itoa(i),
			Chat:      platform.Chat{ID: "g1", Kind: "group"},
			Sender:    platform.User{ID: "u2"},
			Text:      "诶嘿是什么意思啊",
			Timestamp: ts + 1,
		}, "bot", false); err != nil {
			t.Fatal(err)
		}
	}

	// Verify context->answer learned up to count=4.
	cNode, err := store.FindContext(ctx, "诶嘿")
	if err != nil || cNode == nil || cNode.Count < 4 {
		t.Fatalf("expected learned context 诶嘿 count>=4, got %#v (err=%v)", cNode, err)
	}

	// Verify @bot count==1 fix: teach a fresh single-count pair and verify DecideReply can fire when TargetsBot==true.
	_, _ = store.UpsertLearningPair(ctx, "单个测试词", "单次回复内容", "g1", "单次回复内容", baseTS, 6, 20)
	singleObs := &Observation{
		Message:    ChatMessage{GroupID: "g1", Canonical: "单个测试词", PlainText: "单个测试词", Keywords: "单个测试词", IsPureText: true, Timestamp: baseTS + 100},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g1"),
		TargetsBot: true,
	}
	repliedOnce := false
	for i := 0; i < 40; i++ {
		if reply, ok := engine.DecideReply(ctx, singleObs); ok && reply == "单次回复内容" {
			repliedOnce = true
			break
		}
	}
	if !repliedOnce {
		t.Fatal("upstream count==1 bug regressed: DecideReply never fired on TargetsBot=true for count=1 answer")
	}

	// Verify repeat detection: same user 3x must NOT trigger repeat; 3 messages from >=2 users MUST trigger repeat.
	grpCfg := engine.GroupConfig(ctx, "g2")
	grpCfg.BreakProbability = 0 // deterministic pure repeat
	_ = engine.UpdateGroupConfig(ctx, grpCfg)

	var lastObs *Observation
	for i := 0; i < 3; i++ {
		lastObs, err = engine.Observe(ctx, &platform.Message{
			ID:        "same-" + strconv.Itoa(i),
			Chat:      platform.Chat{ID: "g2", Kind: "group"},
			Sender:    platform.User{ID: "u1"},
			Text:      "复读测试",
			Timestamp: baseTS + int64(i),
		}, "bot", false)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, _, ok := engine.DecideRepeat(ctx, lastObs, "bot"); ok {
		t.Fatal("same single user repeating 3x should NOT trigger bot repeat")
	}

	// Another user joins the repeat -> now triggers!
	lastObs, err = engine.Observe(ctx, &platform.Message{
		ID:        "other-1",
		Chat:      platform.Chat{ID: "g2", Kind: "group"},
		Sender:    platform.User{ID: "u2"},
		Text:      "复读测试",
		Timestamp: baseTS + 10,
	}, "bot", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, kind, ok := engine.DecideRepeat(ctx, lastObs, "bot")
	if !ok || rep != "复读测试" || kind != "learning_repeat" {
		t.Fatalf("DecideRepeat = (%q, %q, %v), want (复读测试, learning_repeat, true)", rep, kind, ok)
	}
	// After bot records repeating it, bot must NOT repeat again immediately.
	engine.RecordBotSent(ctx, "g2", "bot", "bot-rep-1", rep)
	if _, _, ok := engine.DecideRepeat(ctx, lastObs, "bot"); ok {
		t.Fatal("bot repeated the same message twice within cooldown window")
	}

	// Verify ban & 2-group promotion to global_ban.
	engine.RecordBotSent(ctx, "g1", "bot", "bot-m1", "诶嘿是什么意思啊")
	kw, msgID, globalPromoted, found, err := engine.BanFromMessage(ctx, "g1", "bot", "bot-m1")
	if err != nil || !found || msgID != "bot-m1" || globalPromoted {
		t.Fatalf("first ban = (%q, %q, %v, %v, %v), want group-scoped ban", kw, msgID, globalPromoted, found, err)
	}
	if banned, _ := store.IsBlacklisted(ctx, kw, "g1"); !banned {
		t.Fatal("expected keyword blacklisted in g1")
	}
	if banned, _ := store.IsBlacklisted(ctx, kw, "g2"); banned {
		t.Fatal("single-group ban should not block g2 yet")
	}
	// Second group bans same keyword -> promotes to global_ban!
	globalPromoted, err = engine.BanKeyword(ctx, kw, "g2", false)
	if err != nil || !globalPromoted {
		t.Fatalf("second group ban did not promote to global_ban: %v, err=%v", globalPromoted, err)
	}
	if banned, _ := store.IsBlacklisted(ctx, kw, "g3"); !banned {
		t.Fatal("expected global ban to block g3")
	}
}

func TestEnginePlanSpeakUpstreamBugFixesAndHushRespect(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	hushed := false
	engine, err := NewEngine(ctx, store, nil, tok, func(gid string) bool { return hushed && gid == "g1" })
	if err != nil {
		t.Fatal(err)
	}

	dayStart := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	// Upstream Bug 1: 30 messages all at exact same timestamp (duration == 0) must NOT divide by zero!
	for i := 0; i < 30; i++ {
		_ = store.SaveMessage(ctx, ChatMessage{
			GroupID:    "g1",
			UserID:     "u1",
			MessageID:  "m-" + strconv.Itoa(i),
			Canonical:  "今天天气真不错呀",
			PlainText:  "今天天气真不错呀",
			Keywords:   "今天天气真不错呀",
			IsPureText: true,
			Timestamp:  dayStart.Unix(),
		})
	}
	// Seed a learned context->answer pair meeting threshold=4.
	for i := 0; i < 4; i++ {
		_, _ = store.UpsertLearningPair(ctx, "暖场上文", "暖场回复内容", "g1", "暖场回复内容", dayStart.Unix(), 6, 20)
	}

	// Advance clock 10 minutes after last message -> silent long enough.
	engine.now = func() time.Time { return dayStart.Add(10 * time.Minute) }

	// When hushed, PlanSpeak must skip g1.
	hushed = true
	if gid, _, _, ok := engine.PlanSpeak(ctx, "bot"); ok {
		t.Fatalf("PlanSpeak fired on hushed group %q", gid)
	}

	// When unhushed, PlanSpeak succeeds without division-by-zero or empty-poke panic.
	hushed = false
	cfg := engine.GroupConfig(ctx, "g1")
	cfg.SpeakPokeProbability = 1.0
	_ = engine.UpdateGroupConfig(ctx, cfg)

	gid, msgs, poke, ok := engine.PlanSpeak(ctx, "bot")
	if !ok || gid != "g1" || len(msgs) == 0 || poke != "u1" {
		t.Fatalf("PlanSpeak = (%q, %#v, %q, %v), want g1 + non-empty msgs + poke u1", gid, msgs, poke, ok)
	}

	// Upstream Bug 2: even if recent messages have empty UserID, SpeakPokeProbability=1 must not panic.
	_ = store.SaveMessage(ctx, ChatMessage{
		GroupID: "g1", UserID: "", Canonical: "系统测试消息", PlainText: "系统测试消息", Keywords: "系统测试消息", IsPureText: true, Timestamp: dayStart.Unix() + 1,
	})
	for i := 0; i < 5; i++ {
		_ = store.SaveMessage(ctx, ChatMessage{
			GroupID: "g1", UserID: "", Canonical: "无用户消息", PlainText: "无用户消息", Keywords: "无用户消息", IsPureText: true, Timestamp: dayStart.Unix() + 2,
		})
	}
	if _, _, poke2, ok2 := engine.PlanSpeak(ctx, "bot"); !ok2 || poke2 != "" {
		t.Fatalf("PlanSpeak with no non-bot speakers = (poke=%q, ok=%v), want empty poke and ok=true", poke2, ok2)
	}

	// Verify variant cap & retention pruning.
	for i := 0; i < 30; i++ {
		_, _ = store.UpsertLearningPair(ctx, "变体测试", "变体键", "g1", "回复变体-"+strconv.Itoa(i), dayStart.Unix(), 6, MaxAnswerVariants)
	}
	ansPage, err := store.QueryAnswers(ctx, 0, "g1", "变体键", 1, 10)
	if err != nil || len(ansPage.Items) != 1 || len(ansPage.Items[0].Messages) != MaxAnswerVariants {
		t.Fatalf("answer variants not capped at %d: %#v", MaxAnswerVariants, ansPage)
	}
	removed, err := store.PruneMessagesBefore(ctx, dayStart.Unix()+100)
	if err != nil || removed == 0 {
		t.Fatalf("PruneMessagesBefore removed=%d err=%v, want >0", removed, err)
	}
}

func TestWebUIAuthConfigBanMediaAndSecurity(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	media, err := NewMediaStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, media, tok, nil)
	if err != nil {
		t.Fatal(err)
	}

	pngBytes := makeTestPNG(t, 12, 34, 56)
	mediaID, err := media.SaveBytes(pngBytes, "u-meme")
	if err != nil {
		t.Fatal(err)
	}

	handler := NewWebHandler(engine, nil, WebConfig{
		Username: "admin",
		Password: "secret-password-123",
		Secret:   "test-hmac-secret",
	})

	// 1. Index HTML loads without auth (renders SolidJS mount point).
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/learning/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Bendan 语料学习台") || !strings.Contains(rec.Body.String(), `<div id="root"></div>`) {
		t.Fatalf("GET /learning/ status=%d body=%q", rec.Code, rec.Body.String())
	}

	// 2. Unauthenticated API & media requests return 401.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/learning/api/overview", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated overview status=%d, want 401", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/learning/api/media/"+mediaID, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated media status=%d, want 401", rec.Code)
	}

	// 3. Wrong password rejected.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/learning/api/login", strings.NewReader(`{"username":"admin","password":"wrong"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status=%d, want 401", rec.Code)
	}

	// 4. Correct login issues HttpOnly session cookie.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/learning/api/login", strings.NewReader(`{"username":"admin","password":"secret-password-123"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %#v", cookies)
	}
	sessionCookie := cookies[0]

	authedReq := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.AddCookie(sessionCookie)
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// 5. Overview works & reports cached media count.
	rr := authedReq(http.MethodGet, "/learning/api/overview", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"cached_media":1`) {
		t.Fatalf("overview status=%d body=%s", rr.Code, rr.Body.String())
	}

	// 6. Save group config & read it back.
	rr = authedReq(http.MethodPost, "/learning/api/config/group", `{"group_id":"888","enable":false,"answer_threshold":5,"answer_threshold_weights":[10,20],"repeat_threshold":4,"break_probability":0.5,"speak_enable":false,"speak_threshold":6,"speak_min_interval":600,"speak_continuously_probability":0.3,"speak_continuously_max_len":2,"speak_poke_probability":0.1}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("save group config status=%d body=%s", rr.Code, rr.Body.String())
	}
	rr = authedReq(http.MethodGet, "/learning/api/config/group?group_id=888", "")
	var grp GroupConfig
	if err := json.Unmarshal(rr.Body.Bytes(), &grp); err != nil || grp.Enable || grp.AnswerThreshold != 5 {
		t.Fatalf("read back group config failed: %#v err=%v", grp, err)
	}

	// 7. Ban & unban via API.
	rr = authedReq(http.MethodPost, "/learning/api/ban", `{"type":"keyword","keywords":"坏词","force_global":true}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("ban API status=%d body=%s", rr.Code, rr.Body.String())
	}
	rr = authedReq(http.MethodGet, "/learning/api/blacklist?q=坏词", "")
	var bl PageResult[BlacklistEntry]
	if err := json.Unmarshal(rr.Body.Bytes(), &bl); err != nil || len(bl.Items) != 1 || !bl.Items[0].GlobalBan {
		t.Fatalf("blacklist query unexpected: %#v err=%v", bl, err)
	}
	rr = authedReq(http.MethodDelete, "/learning/api/item?type=blacklist&id="+strconv.FormatInt(bl.Items[0].ID, 10), "")
	if rr.Code != http.StatusOK {
		t.Fatalf("delete blacklist status=%d", rr.Code)
	}

	// Authenticated media endpoint serves exact cached PNG and rejects invalid IDs.
	rr = authedReq(http.MethodGet, "/learning/api/media/"+mediaID, "")
	if rr.Code != http.StatusOK || !bytes.Equal(rr.Body.Bytes(), pngBytes) {
		t.Fatalf("GET media status=%d len=%d", rr.Code, rr.Body.Len())
	}
	rr = authedReq(http.MethodGet, "/learning/api/media/invalid_id", "")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid media id status=%d, want 400", rr.Code)
	}
}

func TestNoiseAndMentionPollutionFilters(t *testing.T) {
	// 1. Mention stripping removes leading/repeated @/@@ tokens but keeps real text & emails.
	mentionCases := []struct {
		in   string
		want string
	}{
		{"@@WuWa_MT9985.skill @@WuWa_MT9985.skill 看过了", "看过了"},
		{"@@WuWa_MT9985.skill @", ""},
		{"@Alice 你好呀", "你好呀"},
		{"联系 dev@example.com 看看", "联系 dev@example.com 看看"},
		{"正常消息无艾特", "正常消息无艾特"},
	}
	for _, tc := range mentionCases {
		if got := stripMentionText(tc.in); got != tc.want {
			t.Fatalf("stripMentionText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 2. Bot command prefixes are blocked while normal human punctuation ("...", "!!!") stays allowed.
	for _, cmd := range []string{"/status", "%status a", "*info 1", "#help", "!kick 123", ".ping"} {
		if !isBotCommandText(cmd) {
			t.Fatalf("isBotCommandText(%q) = false, want true", cmd)
		}
	}
	for _, human := range []string{"...", "!!!", "！哈哈", "今天吃啥", "100%好喝"} {
		if isBotCommandText(human) {
			t.Fatalf("isBotCommandText(%q) = true, want false", human)
		}
	}

	// 3. Long reports, >4 lines, and "-----" server banners are rejected by Observe.
	ctx := context.Background()
	store := NewMemoryStore()
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, nil, tok, nil)
	if err != nil {
		t.Fatal(err)
	}
	noiseInputs := []string{
		"%status a",
		"*info 1",
		"-------换边成功-------\n序号1：abc 换边成功",
		"第1行\n第2行\n第3行\n第4行\n第5行",
		strings.Repeat("很长的服务器日志内容", 20),
		"@@WuWa_MT9985.skill @",
	}
	for i, text := range noiseInputs {
		obs, err := engine.Observe(ctx, &platform.Message{
			ID:     "noise-" + strconv.Itoa(i),
			Chat:   platform.Chat{ID: "g1", Kind: "group"},
			Sender: platform.User{ID: "u1"},
			Text:   text,
		}, "bot", false)
		if err != nil || obs != nil {
			t.Fatalf("noise input %q should be ignored, got obs=%#v err=%v", text, obs, err)
		}
	}

	// 4. Mention-prefixed human message keeps only the clean body without leaking @@ into keywords!
	obs, err := engine.Observe(ctx, &platform.Message{
		ID:     "clean-mention-1",
		Chat:   platform.Chat{ID: "g1", Kind: "group"},
		Sender: platform.User{ID: "u2"},
		Text:   "@@WuWa_MT9985.skill @@WuWa_MT9985.skill 这个饰品强度咋样",
	}, "bot", false)
	if err != nil || obs == nil {
		t.Fatalf("expected clean body to be observed, got obs=%#v err=%v", obs, err)
	}
	if strings.Contains(obs.Message.Canonical, "WuWa") || strings.Contains(obs.Message.Keywords, "wuwa") || strings.Contains(obs.Message.Canonical, "@") {
		t.Fatalf("mention leaked into observed message: %#v", obs.Message)
	}
}

func TestProactiveMemeBattleSpeakAndRepeat(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	media, err := NewMediaStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, media, tok, nil)
	if err != nil {
		t.Fatal(err)
	}

	saveMeme := func(r, g, b uint8, tag string) string {
		id, err := media.SaveBytes(makeTestPNG(t, r, g, b), tag)
		if err != nil {
			t.Fatal(err)
		}
		return "[meme:" + id + "]"
	}
	memeA := saveMeme(10, 20, 30, "m-a")
	memeB := saveMeme(40, 50, 60, "m-b")
	memeC := saveMeme(70, 80, 90, "m-c")
	memeD := saveMeme(100, 110, 120, "m-d")

	baseTime := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	now := baseTime
	engine.now = func() time.Time { return now }

	// 1. Pure meme repeat triggers after 2 distinct users (while text still requires 3).
	gRepeat := "g-repeat"
	rcfg := engine.GroupConfig(ctx, gRepeat)
	rcfg.BreakProbability = 0
	_ = engine.UpdateGroupConfig(ctx, rcfg)

	saveChat := func(gid, uid, msgID, canonical string, isPureText bool, ts int64) *Observation {
		plain := ""
		if isPureText {
			plain = canonical
		}
		_ = store.SaveMessage(ctx, ChatMessage{
			GroupID: gid, UserID: uid, MessageID: msgID,
			Canonical: canonical, PlainText: plain, Keywords: canonical,
			IsPureText: isPureText, Timestamp: ts,
		})
		return &Observation{
			Message: ChatMessage{
				GroupID: gid, UserID: uid, MessageID: msgID,
				Canonical: canonical, PlainText: plain, Keywords: canonical,
				IsPureText: isPureText, Timestamp: ts,
			},
			GlobalCfg: engine.GlobalConfig(),
			GroupCfg:  engine.GroupConfig(ctx, gid),
			IsRepeat:  true,
		}
	}

	// Same user twice -> must NOT repeat.
	saveChat(gRepeat, "u1", "mr1", memeA, false, baseTime.Unix())
	obsSame := saveChat(gRepeat, "u1", "mr2", memeA, false, baseTime.Unix()+1)
	if _, _, ok := engine.DecideRepeat(ctx, obsSame, "bot"); ok {
		t.Fatal("same user sending same meme twice must not trigger repeat")
	}
	// Second distinct user -> MUST repeat memeA at threshold=2.
	obsOther := saveChat(gRepeat, "u2", "mr3", memeA, false, baseTime.Unix()+2)
	rep, handler, ok := engine.DecideRepeat(ctx, obsOther, "bot")
	if !ok || rep != memeA || handler != "learning_repeat" {
		t.Fatalf("pure meme 2-user repeat = (%q, %q, %v), want (%q, learning_repeat, true)", rep, handler, ok, memeA)
	}
	// Pure text with only 2 distinct users must NOT repeat under default RepeatThreshold=3.
	saveChat(gRepeat, "u1", "tr1", "文字复读测试", true, baseTime.Unix()+10)
	obsText2 := saveChat(gRepeat, "u2", "tr2", "文字复读测试", true, baseTime.Unix()+11)
	if _, _, ok := engine.DecideRepeat(ctx, obsText2, "bot"); ok {
		t.Fatal("pure text with 2 messages must still respect RepeatThreshold=3")
	}

	// 2. Meme battle fallback in DecideReply without @bot (requires >= minPopularMemePool distinct popular memes).
	gBattle := "g-battle"
	seedPopular := func(gid, meme string, tagPrefix string) {
		for i := 0; i < memePopularMinHits; i++ {
			_, _ = store.UpsertLearningPair(ctx, tagPrefix+"-"+strconv.Itoa(i), meme, gid, meme, baseTime.Unix()+int64(i), 6, MaxAnswerVariants)
		}
	}
	seedPopular(gBattle, memeB, "上文B")
	// Low-frequency memeC (only 1 hit total) must not enter popular pool.
	_, _ = store.UpsertLearningPair(ctx, "偶发上文", memeC, gBattle, memeC, baseTime.Unix(), 6, MaxAnswerVariants)

	memeObs := &Observation{
		Message: ChatMessage{
			GroupID: gBattle, UserID: "u1", Canonical: memeA, Keywords: memeA,
			IsPureText: false, Timestamp: baseTime.Unix() + 20,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, gBattle),
		TargetsBot: false,
	}

	// Pool has only 1 popular meme (< minPopularMemePool=5) -> must stay silent to avoid spamming one sticker.
	for i := 0; i < 60; i++ {
		if reply, ok := engine.DecideReply(ctx, memeObs); ok {
			t.Fatalf("small meme pool (< %d) should not trigger unprompted meme battle, got %q", minPopularMemePool, reply)
		}
	}

	// Seed 4 more distinct popular memes to satisfy minPopularMemePool=5.
	memeE := saveMeme(130, 140, 150, "m-e")
	memeF := saveMeme(160, 170, 180, "m-f")
	memeG := saveMeme(190, 200, 210, "m-g")
	memeH := saveMeme(220, 230, 240, "m-h")
	seedPopular(gBattle, memeE, "上文E")
	seedPopular(gBattle, memeF, "上文F")
	seedPopular(gBattle, memeG, "上文G")
	seedPopular(gBattle, memeH, "上文H")

	gotReply := ""
	for i := 0; i < 200; i++ {
		if reply, ok := engine.DecideReply(ctx, memeObs); ok {
			gotReply = reply
			break
		}
	}
	if gotReply == "" || gotReply == memeA || gotReply == memeC {
		t.Fatalf("meme battle reply = %q, want one of the 5 popular memes", gotReply)
	}

	// Immediately calling again within 300s cooldown must NOT reply.
	for i := 0; i < 80; i++ {
		if reply, ok := engine.DecideReply(ctx, memeObs); ok {
			t.Fatalf("meme battle replied during cooldown: %q", reply)
		}
	}

	// Teach memeD as popular AND paired with memeA -> paired popular meme must be preferred.
	_, _ = store.UpsertLearningPair(ctx, memeA, memeD, gBattle, memeD, baseTime.Unix()+30, 6, MaxAnswerVariants)
	for i := 0; i < memePopularMinHits-1; i++ {
		_, _ = store.UpsertLearningPair(ctx, "其他上文-"+strconv.Itoa(i), memeD, gBattle, memeD, baseTime.Unix()+31+int64(i), 6, MaxAnswerVariants)
	}
	now = baseTime.Add((memeReplyCooldownSec + 5) * time.Second)

	gotPaired := ""
	for i := 0; i < 200; i++ {
		if reply, ok := engine.DecideReply(ctx, memeObs); ok {
			gotPaired = reply
			break
		}
	}
	if gotPaired != memeD {
		t.Fatalf("paired popular meme reply = %q, want %q", gotPaired, memeD)
	}

	// Recording memeD as recently sent must skip repeating memeD on next unprompted trigger!
	engine.RecordBotSent(ctx, gBattle, "bot", "bot-meme-d", memeD)
	now = now.Add((memeReplyCooldownSec + 5) * time.Second)
	for i := 0; i < 200; i++ {
		if reply, ok := engine.DecideReply(ctx, memeObs); ok {
			if reply == memeD {
				t.Fatalf("meme battle repeated recently-sent sticker %q", memeD)
			}
			break
		}
	}

	// Banning memeD must block it completely.
	_, _ = engine.BanKeyword(ctx, memeD, gBattle, false)
	now = now.Add((memeReplyCooldownSec + 5) * time.Second)
	gotAfterBan := ""
	for i := 0; i < 200; i++ {
		if reply, ok := engine.DecideReply(ctx, memeObs); ok {
			gotAfterBan = reply
			break
		}
	}
	if gotAfterBan == "" || gotAfterBan == memeD {
		t.Fatalf("post-ban meme reply = %q, want non-banned popular meme", gotAfterBan)
	}

	// Meta text "发表情包" must NOT falsely match a sticker whose VLM description contains "表情包".
	metaID := strings.TrimSuffix(strings.TrimPrefix(memeB, "[meme:"), "]")
	_ = store.UpsertMediaTag(ctx, MediaTag{
		MediaID: metaID, VLMDesc: "大笑表情包", Tags: []string{"表情包", "搞笑"}, UpdatedAt: baseTime.Unix(),
	})
	engine.loadVectorsAndMediaTags(ctx)
	metaObs := &Observation{
		Message: ChatMessage{
			GroupID: "g-meta", UserID: "u1", Canonical: "发表情包", PlainText: "发表情包",
			Keywords: "发表情包", IsPureText: true, Timestamp: baseTime.Unix() + 10,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g-meta"),
		TargetsBot: true,
	}
	if reply, ok := engine.DecideReply(ctx, metaObs); ok {
		t.Fatalf("meta query 发表情包 falsely triggered sticker %q", reply)
	}

	// 3. Proactive PlanSpeak can warm up with popular memes once pool >= minPopularMemePool.
	gSpeak := "g-speak"
	for i := 0; i < minSpeakDayMessages; i++ {
		_ = store.SaveMessage(ctx, ChatMessage{
			GroupID: gSpeak, UserID: "u1", MessageID: "sm-" + strconv.Itoa(i),
			Canonical: "聊天消息测试", PlainText: "聊天消息测试", Keywords: "聊天消息测试",
			IsPureText: true, Timestamp: baseTime.Unix() + int64(i),
		})
	}
	for idx, m := range []string{memeB, memeE, memeF, memeG, memeH} {
		seedPopular(gSpeak, m, "暖场图上文-"+strconv.Itoa(idx))
	}
	now = baseTime.Add(10 * time.Minute)

	sawMemeOnly := false
	for i := 0; i < 60; i++ {
		if gid, msgs, _, ok := engine.PlanSpeak(ctx, "bot"); ok && gid == gSpeak && len(msgs) == 1 && isPureMemeCanonical(msgs[0]) {
			sawMemeOnly = true
			break
		}
	}
	if !sawMemeOnly {
		t.Fatal("meme-only PlanSpeak never fired with >= 5 popular memes")
	}

	// When text warm-up pairs also exist, PlanSpeak produces both text and meme warm-ups.
	for i := 0; i < 4; i++ {
		_, _ = store.UpsertLearningPair(ctx, "文字暖场上文", "大家下午好呀", gSpeak, "大家下午好呀", baseTime.Unix(), 6, MaxAnswerVariants)
	}
	sawMeme, sawText := false, false
	for i := 0; i < 100; i++ {
		_, planMsgs, _, ok := engine.PlanSpeak(ctx, "bot")
		if !ok {
			t.Fatal("PlanSpeak unexpectedly returned ok=false")
		}
		for _, m := range planMsgs {
			if isPureMemeCanonical(m) {
				sawMeme = true
			}
			if m == "大家下午好呀" {
				sawText = true
			}
		}
		if sawMeme && sawText {
			break
		}
	}
	if !sawMeme || !sawText {
		t.Fatalf("PlanSpeak diversity failed: sawMeme=%v sawText=%v", sawMeme, sawText)
	}
}

func TestSmartContextLinkingAndMonologueFilter(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, nil, tok, nil)
	if err != nil {
		t.Fatal(err)
	}

	baseTS := int64(1_798_000_000)
	// 1. Same user monologue across consecutive lines must NOT create a learned pair.
	_, _ = engine.Observe(ctx, &platform.Message{
		ID: "mono-1", Chat: platform.Chat{ID: "g1", Kind: "group"},
		Sender: platform.User{ID: "u1"}, Text: "我刚才打开电脑", Timestamp: baseTS,
	}, "bot", false)
	_, _ = engine.Observe(ctx, &platform.Message{
		ID: "mono-2", Chat: platform.Chat{ID: "g1", Kind: "group"},
		Sender: platform.User{ID: "u1"}, Text: "发现显卡驱动崩了", Timestamp: baseTS + 2,
	}, "bot", false)
	if st, _ := store.Stats(ctx); st.Answers != 0 {
		t.Fatalf("same-user monologue created %d bogus answer pairs, want 0", st.Answers)
	}

	// 2. Stale cross-topic gap (> 180s) must NOT link implicitly.
	_, _ = engine.Observe(ctx, &platform.Message{
		ID: "stale-1", Chat: platform.Chat{ID: "g1", Kind: "group"},
		Sender: platform.User{ID: "u2"}, Text: "大家早上好呀", Timestamp: baseTS + 300,
	}, "bot", false)
	if st, _ := store.Stats(ctx); st.Answers != 0 {
		t.Fatalf("stale >180s message created %d bogus answer pairs, want 0", st.Answers)
	}

	// 3. Interleaved two-thread conversation links by topic continuity rather than blindly picking recent[0].
	ts2 := baseTS + 1000
	obsBF, _ := engine.Observe(ctx, &platform.Message{
		ID: "bf-1", Chat: platform.Chat{ID: "g2", Kind: "group"},
		Sender: platform.User{ID: "u1"}, Text: "今晚战地亚眠服务器走起吗", Timestamp: ts2,
	}, "bot", false)
	obsFood, _ := engine.Observe(ctx, &platform.Message{
		ID: "food-1", Chat: platform.Chat{ID: "g2", Kind: "group"},
		Sender: platform.User{ID: "u2"}, Text: "今天外卖奶茶打折真便宜", Timestamp: ts2 + 5,
	}, "bot", false)
	_, _ = engine.Observe(ctx, &platform.Message{
		ID: "bf-2", Chat: platform.Chat{ID: "g2", Kind: "group"},
		Sender: platform.User{ID: "u3"}, Text: "战地亚眠服务器延迟挺低的我来了", Timestamp: ts2 + 8,
	}, "bot", false)

	cNode, err := store.FindContext(ctx, obsBF.Message.Keywords)
	if err != nil || cNode == nil {
		t.Fatalf("expected interleaved BF reply to link to %q, context not found", obsBF.Message.Keywords)
	}
	ans, err := store.ListGroupAnswersForContext(ctx, cNode.ID, "g2", 1)
	foundUnderBF := false
	for _, a := range ans {
		if len(a.Messages) > 0 && strings.Contains(a.Messages[0], "延迟挺低的") {
			foundUnderBF = true
		}
	}
	if err != nil || !foundUnderBF {
		t.Fatalf("interleaved reply did not link under BF context: %#v (err=%v)", ans, err)
	}
	if foodCtx, _ := store.FindContext(ctx, obsFood.Message.Keywords); foodCtx != nil {
		if foodAns, _ := store.ListGroupAnswersForContext(ctx, foodCtx.ID, "g2", 1); len(foodAns) > 0 {
			t.Fatalf("interleaved BF reply wrongly linked under unrelated food context: %#v", foodAns)
		}
	}
}

func TestFuzzyInvertedIndexAndAnswerFusion(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, nil, tok, nil)
	if err != nil {
		t.Fatal(err)
	}
	baseTS := int64(1_798_000_000)
	engine.now = func() time.Time { return time.Unix(baseTS+60, 0) }

	// Seed 4 overlapping contexts, each ONLY count=1 (would NEVER trigger exact match without @bot).
	for i, ck := range []string{"战地 今晚 一起", "战地 今晚 走起", "战地 今晚 有空", "战地 今晚 行动"} {
		_, _ = store.UpsertLearningPair(ctx, ck, "上号开黑！", "g1", "上号开黑！", baseTS+int64(i), 6, MaxAnswerVariants)
	}
	engine.InvalidateCaches()

	// Unseen wording "战地 今晚 开黑" should fuse the 4 overlapping count=1 contexts and reply!
	obs := &Observation{
		Message: ChatMessage{
			GroupID: "g1", UserID: "u1",
			Canonical: "今晚战地开黑吗", PlainText: "今晚战地开黑吗",
			Keywords: "战地 今晚 开黑", KeywordSet: []string{"战地", "今晚", "开黑"},
			IsPureText: true, Timestamp: baseTS + 60,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g1"),
		TargetsBot: false,
	}
	replied := false
	for i := 0; i < 60; i++ {
		if msg, ok := engine.DecideReply(ctx, obs); ok && msg == "上号开黑！" {
			replied = true
			break
		}
	}
	if !replied {
		t.Fatal("fuzzy inverted-index fusion failed to match corroborating overlapping contexts")
	}

	// Single shared keyword must NOT trigger fuzzy match (preserves high precision).
	singleOverlapObs := &Observation{
		Message: ChatMessage{
			GroupID: "g1", UserID: "u1",
			Canonical: "战地显卡驱动崩溃", PlainText: "战地显卡驱动崩溃",
			Keywords: "战地 显卡 驱动", KeywordSet: []string{"战地", "显卡", "驱动"},
			IsPureText: true, Timestamp: baseTS + 61,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g1"),
		TargetsBot: true,
	}
	for i := 0; i < 30; i++ {
		if msg, ok := engine.DecideReply(ctx, singleOverlapObs); ok {
			t.Fatalf("single-token overlap falsely triggered fuzzy reply: %q", msg)
		}
	}

	// Banning the answer must immediately block it via in-memory blacklist cache.
	_, _ = engine.BanKeyword(ctx, "上号开黑！", "g1", false)
	for i := 0; i < 30; i++ {
		if msg, ok := engine.DecideReply(ctx, obs); ok {
			t.Fatalf("banned answer still returned after BanKeyword: %q", msg)
		}
	}
}

func TestFreshnessAndAntiRepetitionDiversity(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, nil, tok, nil)
	if err != nil {
		t.Fatal(err)
	}

	nowTS := int64(1_798_000_000)
	staleTS := nowTS - 30*86400
	engine.now = func() time.Time { return time.Unix(nowTS, 0) }

	// Seed two equal-count answers under the same context: one fresh, one 30 days stale.
	for i := 0; i < 5; i++ {
		_, _ = store.UpsertLearningPair(ctx, "新鲜度测试", "新鲜回复", "g1", "新鲜回复", nowTS, 6, MaxAnswerVariants)
		_, _ = store.UpsertLearningPair(ctx, "新鲜度测试", "陈旧回复", "g1", "陈旧回复", staleTS, 6, MaxAnswerVariants)
	}
	obs := &Observation{
		Message: ChatMessage{
			GroupID: "g1", UserID: "u1", Canonical: "新鲜度测试", PlainText: "新鲜度测试",
			Keywords: "新鲜度测试", IsPureText: true, Timestamp: nowTS,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g1"),
		TargetsBot: true,
	}

	freshHits, staleHits := 0, 0
	for i := 0; i < 300; i++ {
		if msg, ok := engine.DecideReply(ctx, obs); ok {
			if msg == "新鲜回复" {
				freshHits++
			} else if msg == "陈旧回复" {
				staleHits++
			}
		}
	}
	if freshHits <= staleHits {
		t.Fatalf("expected fresh answer to outrank stale answer: fresh=%d stale=%d", freshHits, staleHits)
	}

	// Now seed two equally fresh answers and record bot just sent ansA -> ansB must dominate.
	for i := 0; i < 5; i++ {
		_, _ = store.UpsertLearningPair(ctx, "多样性测试", "答案甲", "g1", "答案甲", nowTS, 6, MaxAnswerVariants)
		_, _ = store.UpsertLearningPair(ctx, "多样性测试", "答案乙", "g1", "答案乙", nowTS, 6, MaxAnswerVariants)
	}
	engine.RecordBotSent(ctx, "g1", "bot", "b-1", "答案甲")
	divObs := &Observation{
		Message: ChatMessage{
			GroupID: "g1", UserID: "u1", Canonical: "多样性测试", PlainText: "多样性测试",
			Keywords: "多样性测试", IsPureText: true, Timestamp: nowTS + 1,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g1"),
		TargetsBot: true,
	}
	hitsA, hitsB := 0, 0
	for i := 0; i < 300; i++ {
		if msg, ok := engine.DecideReply(ctx, divObs); ok {
			if msg == "答案甲" {
				hitsA++
			} else if msg == "答案乙" {
				hitsB++
			}
		}
	}
	if hitsB < hitsA*3 {
		t.Fatalf("anti-repetition penalty too weak: recent(甲)=%d fresh(乙)=%d", hitsA, hitsB)
	}
}

func TestBanditThompsonSamplingAndImplicitFeedback(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, nil, tok, nil)
	if err != nil {
		t.Fatal(err)
	}
	baseTS := int64(1_798_100_000)
	engine.now = func() time.Time { return time.Unix(baseTS, 0) }

	// Seed two equal-count answers under the same context.
	for i := 0; i < 4; i++ {
		_, _ = store.UpsertLearningPair(ctx, "整活测试", "好笑接梗", "g1", "好笑接梗", baseTS, 6, MaxAnswerVariants)
		_, _ = store.UpsertLearningPair(ctx, "整活测试", "冷场废话", "g1", "冷场废话", baseTS, 6, MaxAnswerVariants)
	}

	// Simulate bot saying "好笑接梗" -> group laughs within 10s (4 times) -> positive Bandit reward!
	for i := 0; i < 4; i++ {
		ts := baseTS + int64(i*200)
		engine.now = func() time.Time { return time.Unix(ts, 0) }
		engine.RecordBotSent(ctx, "g1", "bot", "bot-pos-"+strconv.Itoa(i), "好笑接梗")
		_, _ = engine.Observe(ctx, &platform.Message{
			ID: "u-laugh-" + strconv.Itoa(i), Chat: platform.Chat{ID: "g1", Kind: "group"},
			Sender: platform.User{ID: "u1"}, Text: "哈哈哈哈笑死我了", Timestamp: ts + 8,
		}, "bot", false)
	}

	// Simulate bot saying "冷场废话" -> silence > 200s (8 times) -> weak negative Bandit penalty!
	for i := 0; i < 8; i++ {
		ts := baseTS + 1000 + int64(i*300)
		engine.now = func() time.Time { return time.Unix(ts, 0) }
		engine.RecordBotSent(ctx, "g1", "bot", "bot-neg-"+strconv.Itoa(i), "冷场废话")
		_, _ = engine.Observe(ctx, &platform.Message{
			ID: "u-cold-" + strconv.Itoa(i), Chat: platform.Chat{ID: "g1", Kind: "group"},
			Sender: platform.User{ID: "u2"}, Text: "换个话题吧", Timestamp: ts + 220,
		}, "bot", false)
	}

	// Clear recent bot replies so only Bandit posterior differentiates the two answers.
	engine.recentMu.Lock()
	delete(engine.recentBotReplies, "g1")
	engine.recentMu.Unlock()

	obs := &Observation{
		Message: ChatMessage{
			GroupID: "g1", UserID: "u3", Canonical: "整活测试", PlainText: "整活测试",
			Keywords: "整活测试", IsPureText: true, Timestamp: baseTS + 5000,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g1"),
		TargetsBot: true,
	}
	goodHits, badHits := 0, 0
	for i := 0; i < 300; i++ {
		if msg, ok := engine.DecideReply(ctx, obs); ok {
			if msg == "好笑接梗" {
				goodHits++
			} else if msg == "冷场废话" {
				badHits++
			}
		}
	}
	if goodHits < badHits*2 {
		t.Fatalf("Thompson Sampling failed to favor positively rewarded answer: good=%d bad=%d", goodHits, badHits)
	}
}

func TestShortBigramSlidingTopicSynonymsAndSemanticMemeTags(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	media, err := NewMediaStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tok, err := NewTokenizer(nil)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := NewEngine(ctx, store, media, tok, nil)
	if err != nil {
		t.Fatal(err)
	}
	baseTS := int64(1_798_200_000)
	engine.now = func() time.Time { return time.Unix(baseTS+20, 0) }

	// 1. Synonym normalization: "bf1" and "战地一" map to canonical "战地1".
	gcfg := engine.GlobalConfig()
	gcfg.Synonyms = [][]string{{"战地1", "战地一", "bf1"}}
	if err := engine.UpdateGlobalConfig(ctx, gcfg); err != nil {
		t.Fatal(err)
	}
	kw1, _ := ComputeKeywords("今晚一起打BF1吗", "今晚一起打BF1吗", true, tok, 3)
	kw2, _ := ComputeKeywords("今晚一起打战地一吗", "今晚一起打战地一吗", true, tok, 3)
	if kw1 != kw2 {
		t.Fatalf("synonym normalization mismatch: %q vs %q", kw1, kw2)
	}

	// 2. Short-phrase character 2-gram matching ("服务器炸了" <-> "又炸服了" / "土豆炸了").
	for i := 0; i < 4; i++ {
		_, _ = store.UpsertLearningPair(ctx, "服务器炸了", "日常土豆服务器", "g1", "日常土豆服务器", baseTS, 6, MaxAnswerVariants)
	}
	engine.InvalidateCaches()
	shortObs := &Observation{
		Message: ChatMessage{
			GroupID: "g1", UserID: "u1", Canonical: "服务器又炸了", PlainText: "服务器又炸了",
			Keywords: "服务器又炸了", IsPureText: true, Timestamp: baseTS + 20,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g1"),
		TargetsBot: false,
	}
	matchedShort := false
	for i := 0; i < 60; i++ {
		if msg, ok := engine.DecideReply(ctx, shortObs); ok && msg == "日常土豆服务器" {
			matchedShort = true
			break
		}
	}
	if !matchedShort {
		t.Fatal("short-phrase char 2-gram failed to match 服务器又炸了 -> 服务器炸了")
	}

	// 3. Sliding-window 45s multi-turn topic fusion: prior chat sets topic, short reaction triggers reply!
	for i := 0; i < 4; i++ {
		_, _ = store.UpsertLearningPair(ctx, "显卡 涨价 离谱", "等下一代吧", "g2", "等下一代吧", baseTS, 6, MaxAnswerVariants)
	}
	engine.InvalidateCaches()
	engine.recordGroupTopic("g2", []string{"显卡", "涨价"}, baseTS+10)
	reactiveObs := &Observation{
		Message: ChatMessage{
			GroupID: "g2", UserID: "u2", Canonical: "离谱", PlainText: "离谱",
			Keywords: "离谱", KeywordSet: []string{"离谱"}, IsPureText: true, Timestamp: baseTS + 20,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g2"),
		TargetsBot: false,
	}
	matchedTopic := false
	for i := 0; i < 60; i++ {
		if msg, ok := engine.DecideReply(ctx, reactiveObs); ok && msg == "等下一代吧" {
			matchedTopic = true
			break
		}
	}
	if !matchedTopic {
		t.Fatal("45s sliding-window topic fusion failed to match reactive message")
	}

	// 4. Semantic vector retrieval + OCR/VLM text->meme matching via mock AI sidecar.
	memeID, err := media.SaveBytes(makeTestPNG(t, 200, 120, 40), "sleepy-cat")
	if err != nil {
		t.Fatal(err)
	}
	vecSleep := []float32{0.9, 0.4, 0.1, 0.0}
	vecGame := []float32{0.0, 0.1, 0.9, 0.4}
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Texts []string `json:"texts"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		embs := make([][]float32, len(req.Texts))
		for i, text := range req.Texts {
			if strings.Contains(text, "困") || strings.Contains(text, "睡") {
				embs[i] = vecSleep
			} else {
				embs[i] = vecGame
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": embs})
	}))
	defer mockSrv.Close()

	engine.SetAIClient(NewAIClient(AIConfig{SidecarURL: mockSrv.URL}))
	_ = store.UpsertMediaTag(ctx, MediaTag{
		MediaID: memeID, VLMDesc: "困死了想睡觉的猫", Tags: []string{"好困", "睡觉"},
		Embedding: vecSleep, UpdatedAt: baseTS,
	})
	engine.loadVectorsAndMediaTags(ctx)

	// Pure text "困死了" triggers the matching sleepy sticker!
	sleepObs := &Observation{
		Message: ChatMessage{
			GroupID: "g3", UserID: "u1", Canonical: "今天好困啊", PlainText: "今天好困啊",
			Keywords: "今天好困啊", IsPureText: true, Timestamp: baseTS + 20,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "g3"),
		TargetsBot: true,
	}
	replyMeme, ok := engine.DecideReply(ctx, sleepObs)
	if !ok || replyMeme != "[meme:"+memeID+"]" {
		t.Fatalf("text->meme semantic/tag match = (%q, %v), want [meme:%s]", replyMeme, ok, memeID)
	}
}
