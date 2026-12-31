package learning

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/sxyazi/bendan/platform"
)

func setupRealisticBenchEngine(b *testing.B, numContexts, numMemes int) (*Engine, *MemoryStore, *MediaStore, []string, int64) {
	b.Helper()
	ctx := context.Background()
	store := NewMemoryStore()
	media, err := NewMediaStore(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	tok, err := NewTokenizer(nil)
	if err != nil {
		b.Fatal(err)
	}

	baseTS := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local).Unix()

	// Seed 50 realistic ~120KB cached stickers on disk (approximating production ~360KB avg).
	memes := make([]string, numMemes)
	payload := makeTestPNG(b, 120, 80, 200)
	// Pad a valid PNG with trailing benign bytes? No, SaveBytes validates PNG header only via DetectContentType
	// and image.DecodeConfig, so appending padding bytes after IEND produces a realistic-sized valid PNG file.
	padded := make([]byte, len(payload)+120*1024)
	copy(padded, payload)
	for i := 0; i < numMemes; i++ {
		padded[len(padded)-1] = byte(i)
		padded[len(padded)-2] = byte(i >> 8)
		id, err := media.SaveBytes(padded, fmt.Sprintf("bench-meme-%d", i))
		if err != nil {
			b.Fatal(err)
		}
		memes[i] = "[meme:" + id + "]"
	}

	// Seed ~10k contexts + 12k answers across 3 groups (mirroring production scale).
	words := []string{
		"战地", "今晚", "一起", "开黑", "显卡", "驱动", "更新", "服务器",
		"挂哥", "管理", "换边", "地图", "亚眠", "西奈", "行动", "征服",
		"午饭", "外卖", "奶茶", "咖啡", "加班", "下班", "摸鱼", "周末",
		"群友", "表情包", "斗图", "雀魂", "立直", "役满", "吃一", "飞了",
		"机器", "部署", "网络", "延迟", "重启", "配置", "内存", "硬盘",
	}
	for i := 0; i < numContexts; i++ {
		w1 := words[i%len(words)]
		w2 := words[(i/len(words)+i*7)%len(words)]
		w3 := words[(i*13+3)%len(words)]
		ck := fmt.Sprintf("%s %s %s_%d", w1, w2, w3, i/40)
		ak := fmt.Sprintf("回复内容_%d", i%500)
		gid := "891343531"
		if i%3 == 1 {
			gid = "492590707"
		} else if i%3 == 2 {
			gid = "687695633"
		}
		_, _ = store.UpsertLearningPair(ctx, ck, ak, gid, ak, baseTS-int64(i), 6, MaxAnswerVariants)
	}

	// Seed one hot context with count=4 answers.
	for i := 0; i < 4; i++ {
		_, _ = store.UpsertLearningPair(ctx, "战地 今晚 开黑", "走起上号！", "891343531", "走起上号！", baseTS-int64(i*10), 6, MaxAnswerVariants)
		_, _ = store.UpsertLearningPair(ctx, "战地 今晚 开黑", "马上来等我五分钟", "891343531", "马上来等我五分钟", baseTS-int64(i*10+1), 6, MaxAnswerVariants)
	}

	// Seed dispersed meme pairs matching production distribution (each meme hit 5-25 times across distinct contexts).
	for i, m := range memes {
		hits := 5 + (i % 20)
		for h := 0; h < hits; h++ {
			ck := fmt.Sprintf("图上文_%d_%d", i, h)
			_, _ = store.UpsertLearningPair(ctx, ck, m, "891343531", m, baseTS-int64(h*60), 6, MaxAnswerVariants)
		}
	}

	// Seed 1,000 daily messages for PlanSpeak activity evaluation.
	for i := 0; i < 1000; i++ {
		_ = store.SaveMessage(ctx, ChatMessage{
			GroupID:    "891343531",
			UserID:     "u" + strconv.Itoa(i%20),
			MessageID:  "bm-" + strconv.Itoa(i),
			Canonical:  "今晚一起打战地一开黑吗",
			PlainText:  "今晚一起打战地一开黑吗",
			Keywords:   "战地 今晚 开黑",
			KeywordSet: []string{"战地", "今晚", "开黑"},
			IsPureText: true,
			Timestamp:  baseTS - int64(1000-i)*5,
		})
	}

	engine, err := NewEngine(ctx, store, media, tok, nil)
	if err != nil {
		b.Fatal(err)
	}
	engine.now = func() time.Time { return time.Unix(baseTS+600, 0) }
	return engine, store, media, memes, baseTS
}

func BenchmarkTokenizerExtractKeywords(b *testing.B) {
	tok, err := NewTokenizer(nil)
	if err != nil {
		b.Fatal(err)
	}
	samples := []string{
		"今晚一起打战地一开黑吗，亚眠地图行动模式走起",
		"显卡驱动更新之后帧数直接掉了一半，重装有用吗",
		"今天中午吃啥外卖，感觉奶茶配烧烤不错",
		"哈哈哈哈哈哈确实如此",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = tok.ExtractKeywords(samples[i%len(samples)], 3)
	}
}

func BenchmarkDecideReplyExact10k(b *testing.B) {
	engine, _, _, _, baseTS := setupRealisticBenchEngine(b, 10000, 50)
	ctx := context.Background()
	obs := &Observation{
		Message: ChatMessage{
			GroupID:    "891343531",
			UserID:     "u1",
			Canonical:  "今晚战地开黑吗",
			PlainText:  "今晚战地开黑吗",
			Keywords:   "战地 今晚 开黑",
			KeywordSet: []string{"战地", "今晚", "开黑"},
			IsPureText: true,
			Timestamp:  baseTS + 10,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "891343531"),
		TargetsBot: false,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = engine.DecideReply(ctx, obs)
	}
}

func BenchmarkDecideReplyFuzzy10k(b *testing.B) {
	engine, store, _, _, baseTS := setupRealisticBenchEngine(b, 10000, 50)
	ctx := context.Background()
	// Seed 3 distinct fuzzy-overlapping contexts with rare tokens so fuzzy fusion hits.
	_, _ = store.UpsertLearningPair(ctx, "量子 计算 芯片", "太强了", "891343531", "太强了", baseTS, 6, MaxAnswerVariants)
	_, _ = store.UpsertLearningPair(ctx, "量子 计算 架构", "太强了", "891343531", "太强了", baseTS, 6, MaxAnswerVariants)
	_, _ = store.UpsertLearningPair(ctx, "量子 计算 算法", "太强了", "891343531", "太强了", baseTS, 6, MaxAnswerVariants)
	engine.InvalidateCaches()
	engine.ensureContextIndex(ctx)

	obs := &Observation{
		Message: ChatMessage{
			GroupID:    "891343531",
			UserID:     "u1",
			Canonical:  "量子计算未来发展",
			PlainText:  "量子计算未来发展",
			Keywords:   "量子 计算 发展",
			KeywordSet: []string{"量子", "计算", "发展"},
			IsPureText: true,
			Timestamp:  baseTS + 10,
		},
		GlobalCfg:  engine.GlobalConfig(),
		GroupCfg:   engine.GroupConfig(ctx, "891343531"),
		TargetsBot: false,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = engine.DecideReply(ctx, obs)
	}
}

func BenchmarkPickPopularMeme50Cached(b *testing.B) {
	engine, _, _, memes, _ := setupRealisticBenchEngine(b, 10000, 50)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = engine.pickPopularMeme(ctx, "891343531", memes[0], nil, nil, minPopularMemePool, true)
	}
}

func BenchmarkPlanSpeak1000DailyMsgs(b *testing.B) {
	engine, _, _, _, _ := setupRealisticBenchEngine(b, 10000, 50)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, _ = engine.PlanSpeak(ctx, "bot")
	}
}

func BenchmarkObserveText10k(b *testing.B) {
	engine, _, _, _, baseTS := setupRealisticBenchEngine(b, 2000, 10)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = engine.Observe(ctx, &platform.Message{
			ID:        "obs-" + strconv.Itoa(i),
			Chat:      platform.Chat{ID: "891343531", Kind: "group"},
			Sender:    platform.User{ID: "u" + strconv.Itoa(i%5)},
			Text:      "今晚战地一亚眠服务器延迟怎么突然高起来了",
			Timestamp: baseTS + int64(i),
		}, "bot", false)
	}
}

func BenchmarkVectorIndexSearch10k512d(b *testing.B) {
	idx := newVectorIndex[int64]()
	vec := make([]float32, 512)
	for i := 0; i < 10000; i++ {
		for d := range vec {
			vec[d] = float32(((i*31+d*17)%100)-50) / 50.0
		}
		idx.Upsert(int64(i+1), vec)
	}
	query := make([]float32, 512)
	for d := range query {
		query[d] = float32(((d*23 + 7) % 100)) / 100.0
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = idx.Search(query, 0.75, 5)
	}
}
