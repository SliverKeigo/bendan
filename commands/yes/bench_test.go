package yes

import "testing"

func BenchmarkTokenizersNoMatch(b *testing.B) {
	input := "今天中午吃啥来着，下午还要开会讨论一下需求文档，顺便把昨天的日志看一下"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RightTokenize(input)
		_ = IsTokenize(input)
		_ = CanTokenize(input)
		_ = LookTokenize(input)
	}
}

func BenchmarkIsTokenizeMatch(b *testing.B) {
	input := "前面是说明。你是不是觉得明天要不要吃饭？"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = IsTokenize(input)
	}
}
