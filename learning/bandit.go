package learning

import (
	"math"
	"math/rand/v2"
	"strings"
	"sync"
)

const (
	feedbackPositiveWindowSec = 60  // human reaction within 60s counts as engagement
	feedbackColdRoomSec       = 180 // silence > 3 min after bot spoke counts as weak negative
	feedbackPositiveQuote     = 1.5
	feedbackPositiveLaugh     = 2.0
	feedbackPositiveRepeat    = 2.0
	feedbackPositiveReply     = 1.0
	feedbackNegativeCold      = 0.35
)

// sampleGamma draws from Gamma(shape, 1) using Marsaglia & Tsang's method (shape >= 1)
// with Ahrens-Dieter boost for 0 < shape < 1. Pure Go, ~80 ns, zero allocations.
func sampleGamma(shape float64) float64 {
	if shape <= 0 {
		return 0
	}
	if shape < 1.0 {
		u := rand.Float64()
		for u <= 0 {
			u = rand.Float64()
		}
		return sampleGamma(shape+1.0) * math.Pow(u, 1.0/shape)
	}
	d := shape - 1.0/3.0
	c := 1.0 / math.Sqrt(9.0*d)
	for {
		x := rand.NormFloat64()
		v := 1.0 + c*x
		if v <= 0 {
			continue
		}
		v = v * v * v
		u := rand.Float64()
		x2 := x * x
		if u < 1.0-0.0331*x2*x2 {
			return d * v
		}
		if math.Log(u) < 0.5*x2+d*(1.0-v+math.Log(v)) {
			return d * v
		}
	}
}

// sampleBeta draws from Beta(alpha, beta) for Thompson Sampling exploration-exploitation.
func sampleBeta(alpha, beta float64) float64 {
	if alpha <= 0 {
		alpha = 1.0
	}
	if beta <= 0 {
		beta = 1.0
	}
	x := sampleGamma(alpha)
	y := sampleGamma(beta)
	if x+y <= 0 {
		return 0.5
	}
	return x / (x + y)
}

// thompsonMultiplier draws directly from Beta(alpha, beta) with a small exploration
// floor (0.05), rewarding answers that trigger group engagement and naturally
// down-ranking answers that repeatedly stall the chat.
func thompsonMultiplier(support, posFeedback, negFeedback float64) float64 {
	alpha := 1.5 + 0.35*math.Log1p(max(support, 0)) + max(posFeedback, 0)
	beta := 1.5 + max(negFeedback, 0)
	return max(sampleBeta(alpha, beta), 0.05)
}

// lastBotTurn tracks the bot's most recent non-command utterance in a group so
// subsequent group reactions can feed implicit reward signals back into the Bandit.
type lastBotTurn struct {
	groupID   string
	messageID string
	keywords  string
	canonical string
	sentAt    int64
	resolved  bool
}

type feedbackTracker struct {
	mu    sync.Mutex
	turns map[string]*lastBotTurn
}

func newFeedbackTracker() *feedbackTracker {
	return &feedbackTracker{turns: make(map[string]*lastBotTurn)}
}

func (f *feedbackTracker) RecordBotTurn(groupID, messageID, keywords, canonical string, nowUnix int64) {
	if groupID == "" || keywords == "" {
		return
	}
	f.mu.Lock()
	f.turns[groupID] = &lastBotTurn{
		groupID:   groupID,
		messageID: messageID,
		keywords:  keywords,
		canonical: canonical,
		sentAt:    nowUnix,
	}
	f.mu.Unlock()
}

var positiveReactionMarkers = [...]string{
	"哈哈", "笑死", "牛逼", "好图", "典", "绷", "确实", "666", "乐", "草", "绝了", "哈哈哈", "nb", "NB", "离谱", "太强", "对味", "好活",
}

func isPositiveReactionText(plain string) bool {
	s := strings.TrimSpace(plain)
	if s == "" {
		return false
	}
	if s == "?" || s == "？" || s == "？？" || s == "??" {
		return true
	}
	for _, marker := range positiveReactionMarkers {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// EvaluateHumanMessage evaluates an incoming human message against the bot's most
// recent turn in groupID, returning (answerKeywords, answerCanonical, posDelta, negDelta, ok).
// Each bot turn is scored at most once to avoid double-counting burst chats.
func (f *feedbackTracker) EvaluateHumanMessage(groupID, replyToMsgID, canonical, plainText string, nowUnix int64) (answerKeywords, answerCanonical string, posDelta, negDelta float64, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	turn, exists := f.turns[groupID]
	if !exists || turn == nil || turn.resolved {
		return "", "", 0, 0, false
	}

	dt := nowUnix - turn.sentAt
	if dt < 0 {
		dt = 0
	}

	// Explicit quote-reply directly to the bot's message (non-ban) is strong engagement.
	if replyToMsgID != "" && turn.messageID != "" && replyToMsgID == turn.messageID {
		turn.resolved = true
		if isPositiveReactionText(plainText) {
			return turn.keywords, turn.canonical, feedbackPositiveLaugh, 0, true
		}
		return turn.keywords, turn.canonical, feedbackPositiveQuote, 0, true
	}

	// Human repeated the exact message/meme the bot just sent within 60s -> hit!
	if dt <= feedbackPositiveWindowSec && canonical == turn.canonical {
		turn.resolved = true
		return turn.keywords, turn.canonical, feedbackPositiveRepeat, 0, true
	}

	// Human laughed, reacted positively, or followed up quickly with a meme battle within 60s.
	if dt <= feedbackPositiveWindowSec {
		if isPositiveReactionText(plainText) {
			turn.resolved = true
			return turn.keywords, turn.canonical, feedbackPositiveLaugh, 0, true
		}
		if strings.Contains(canonical, "[meme:") && strings.Contains(turn.canonical, "[meme:") {
			turn.resolved = true
			return turn.keywords, turn.canonical, feedbackPositiveReply, 0, true
		}
		// Normal human chat continuing quickly within 25s also counts as mild engagement.
		if dt <= 25 {
			turn.resolved = true
			return turn.keywords, turn.canonical, feedbackPositiveReply * 0.5, 0, true
		}
		return "", "", 0, 0, false
	}

	// Silence > 3 minutes after bot spoke -> weak negative signal (conversation stalled).
	if dt >= feedbackColdRoomSec {
		turn.resolved = true
		return turn.keywords, turn.canonical, 0, feedbackNegativeCold, true
	}

	// Between 60s and 180s: neutral window, resolve without penalty.
	turn.resolved = true
	return "", "", 0, 0, false
}
