// Package learning implements group chat learning, repeat/break-repeat,
// proactive warm-up speaking, meme media caching, and an admin Web UI.
package learning

import (
	"context"
	"time"
)

const (
	// MaxAnswerVariants caps stored phrasing variants per (context, group, answer).
	MaxAnswerVariants = 20
	// DefaultMessageRetentionDays controls automatic cleanup of old chat messages.
	DefaultMessageRetentionDays = 7
)

// GlobalConfig stores settings shared across all groups.
type GlobalConfig struct {
	TotalEnable         bool       `json:"total_enable"`
	BanWords            []string   `json:"ban_words"`
	BanUsers            []string   `json:"ban_users"`
	KeywordsSize        int        `json:"keywords_size"`
	CrossGroupThreshold int        `json:"cross_group_threshold"`
	LearnMaxCount       int        `json:"learn_max_count"`
	Dictionary          []string   `json:"dictionary"`
	Synonyms            [][]string `json:"synonyms,omitempty"`
}

// GroupConfig stores per-group learning, repeat, and proactive speaking settings.
type GroupConfig struct {
	GroupID                      string   `json:"group_id"`
	Enable                       bool     `json:"enable"`
	BanWords                     []string `json:"ban_words"`
	BanUsers                     []string `json:"ban_users"`
	AnswerThreshold              int      `json:"answer_threshold"`
	AnswerThresholdWeights       []int    `json:"answer_threshold_weights"`
	RepeatThreshold              int      `json:"repeat_threshold"`
	BreakProbability             float64  `json:"break_probability"`
	SpeakEnable                  bool     `json:"speak_enable"`
	SpeakThreshold               int      `json:"speak_threshold"`
	SpeakMinInterval             int      `json:"speak_min_interval"`
	SpeakContinuouslyProbability float64  `json:"speak_continuously_probability"`
	SpeakContinuouslyMaxLen      int      `json:"speak_continuously_max_len"`
	SpeakPokeProbability         float64  `json:"speak_poke_probability"`
}

// DefaultGlobalConfig returns upstream-compatible safe defaults.
func DefaultGlobalConfig() GlobalConfig {
	return GlobalConfig{
		TotalEnable:         true,
		BanWords:            []string{},
		BanUsers:            []string{},
		KeywordsSize:        3,
		CrossGroupThreshold: 3,
		LearnMaxCount:       6,
		Dictionary:          []string{},
		Synonyms:            [][]string{},
	}
}

// DefaultGroupConfig returns upstream-compatible safe defaults for a group.
func DefaultGroupConfig(groupID string) GroupConfig {
	return GroupConfig{
		GroupID:                      groupID,
		Enable:                       true,
		BanWords:                     []string{},
		BanUsers:                     []string{},
		AnswerThreshold:              4,
		AnswerThresholdWeights:       []int{10, 30, 60},
		RepeatThreshold:              3,
		BreakProbability:             0.25,
		SpeakEnable:                  true,
		SpeakThreshold:               5,
		SpeakMinInterval:             300,
		SpeakContinuouslyProbability: 0.5,
		SpeakContinuouslyMaxLen:      3,
		SpeakPokeProbability:         0.5,
	}
}

// Normalize ensures valid bounds on all GlobalConfig fields.
func (c *GlobalConfig) Normalize() {
	if c.BanWords == nil {
		c.BanWords = []string{}
	}
	if c.BanUsers == nil {
		c.BanUsers = []string{}
	}
	if c.Dictionary == nil {
		c.Dictionary = []string{}
	}
	if c.Synonyms == nil {
		c.Synonyms = [][]string{}
	}
	if c.KeywordsSize < 1 {
		c.KeywordsSize = 3
	}
	if c.KeywordsSize > 10 {
		c.KeywordsSize = 10
	}
	if c.CrossGroupThreshold < 1 {
		c.CrossGroupThreshold = 1
	}
	if c.LearnMaxCount < 1 {
		c.LearnMaxCount = 6
	}
}

// Normalize ensures valid bounds on all GroupConfig fields.
func (c *GroupConfig) Normalize() {
	if c.BanWords == nil {
		c.BanWords = []string{}
	}
	if c.BanUsers == nil {
		c.BanUsers = []string{}
	}
	if c.AnswerThreshold < 1 {
		c.AnswerThreshold = 1
	}
	if len(c.AnswerThresholdWeights) == 0 {
		c.AnswerThresholdWeights = []int{10, 30, 60}
	}
	if c.RepeatThreshold < 2 {
		c.RepeatThreshold = 2
	}
	c.BreakProbability = clampFloat(c.BreakProbability, 0, 1)
	if c.SpeakThreshold < 1 {
		c.SpeakThreshold = 1
	}
	if c.SpeakMinInterval < 60 {
		c.SpeakMinInterval = 60
	}
	c.SpeakContinuouslyProbability = clampFloat(c.SpeakContinuouslyProbability, 0, 1)
	if c.SpeakContinuouslyMaxLen < 1 {
		c.SpeakContinuouslyMaxLen = 1
	}
	if c.SpeakContinuouslyMaxLen > 5 {
		c.SpeakContinuouslyMaxLen = 5
	}
	c.SpeakPokeProbability = clampFloat(c.SpeakPokeProbability, 0, 1)
}

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// ChatMessage is a recorded group message used for context linking, repeat detection,
// popularity ranking, and admin browsing.
type ChatMessage struct {
	ID         int64    `json:"id"`
	GroupID    string   `json:"group_id"`
	UserID     string   `json:"user_id"`
	MessageID  string   `json:"message_id"`
	Canonical  string   `json:"canonical"`
	PlainText  string   `json:"plain_text"`
	Keywords   string   `json:"keywords"`
	KeywordSet []string `json:"keyword_set"`
	IsPureText bool     `json:"is_pure_text"`
	Timestamp  int64    `json:"timestamp"`
}

// ChatContext is a trigger key (keywords or normalized meme/phrase).
type ChatContext struct {
	ID        int64  `json:"id"`
	Keywords  string `json:"keywords"`
	Count     int    `json:"count"`
	UpdatedAt int64  `json:"updated_at"`
}

// ChatAnswer is a learned reply candidate associated with a ChatContext in a group.
type ChatAnswer struct {
	ID              int64    `json:"id"`
	ContextID       int64    `json:"context_id"`
	ContextKeywords string   `json:"context_keywords,omitempty"`
	GroupID         string   `json:"group_id"`
	Keywords        string   `json:"keywords"`
	Count           int      `json:"count"`
	PosFeedback     float64  `json:"pos_feedback,omitempty"`
	NegFeedback     float64  `json:"neg_feedback,omitempty"`
	UpdatedAt       int64    `json:"updated_at"`
	Messages        []string `json:"messages"`
}

// BlacklistEntry blocks a keyword/meme per-group or globally.
type BlacklistEntry struct {
	ID          int64    `json:"id"`
	Keywords    string   `json:"keywords"`
	GlobalBan   bool     `json:"global_ban"`
	BanGroupIDs []string `json:"ban_group_ids"`
	UpdatedAt   int64    `json:"updated_at"`
}

// Stats summarizes current stored learning data for status commands and Web UI.
type Stats struct {
	Messages   int64 `json:"messages"`
	Contexts   int64 `json:"contexts"`
	Answers    int64 `json:"answers"`
	Blacklist  int64 `json:"blacklist"`
	CachedMedia int  `json:"cached_media"`
}

// GroupStats summarizes learning data for a single group.
type GroupStats struct {
	Messages  int64 `json:"messages"`
	Answers   int64 `json:"answers"`
	Blacklist int64 `json:"blacklist"`
}

// PopularMeme summarizes a group's recurring pure-meme answer aggregated across contexts.
type PopularMeme struct {
	GroupID     string
	Keywords    string
	Count       int
	PosFeedback float64
	NegFeedback float64
	UpdatedAt   int64
}

// ContextEmbedding stores a precomputed dense semantic vector for a ChatContext.
type ContextEmbedding struct {
	ContextID int64
	Embedding []float32
}

// MediaTag stores OCR text, optional VLM description/tags, and dense semantic
// embedding for a cached sticker file so text messages can trigger relevant memes.
type MediaTag struct {
	MediaID   string    `json:"media_id"`
	OCRText   string    `json:"ocr_text"`
	VLMDesc   string    `json:"vlm_desc"`
	Tags      []string  `json:"tags"`
	Embedding []float32 `json:"-"`
	UpdatedAt int64     `json:"updated_at"`
}

// GroupActivitySummary summarizes a group's recent daily chat volume and speakers
// for proactive warm-up evaluation without loading full message rows.
type GroupActivitySummary struct {
	GroupID        string
	MessageCount   int
	OldestTS       int64
	NewestTS       int64
	RecentSpeakers []string
}

// PageResult wraps paginated query results for the Web UI.
type PageResult[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}

// Store abstracts persistence for the learning engine (PostgreSQL in production,
// in-memory in offline tests).
type Store interface {
	GetGlobalConfig(ctx context.Context) (GlobalConfig, error)
	SaveGlobalConfig(ctx context.Context, cfg GlobalConfig) error
	GetGroupConfig(ctx context.Context, groupID string) (GroupConfig, error)
	SaveGroupConfig(ctx context.Context, cfg GroupConfig) error
	ListConfiguredGroups(ctx context.Context) ([]string, error)

	SaveMessage(ctx context.Context, msg ChatMessage) error
	FindMessageByMessageID(ctx context.Context, groupID, messageID string) (*ChatMessage, error)
	FindLatestBotMessage(ctx context.Context, groupID, botUserID string) (*ChatMessage, error)
	ListRecentGroupMessages(ctx context.Context, groupID string, sinceUnix int64, limit int) ([]ChatMessage, error)
	HasBotSentRecently(ctx context.Context, groupID, botUserID, canonical string, sinceUnix int64, limit int) (bool, error)
	ListMessagesSince(ctx context.Context, sinceUnix int64, minGroupMessages int) (map[string][]ChatMessage, error)
	ListActiveGroupSummaries(ctx context.Context, sinceUnix int64, minGroupMessages, recentSpeakerLimit int) ([]GroupActivitySummary, error)
	PruneMessagesBefore(ctx context.Context, beforeUnix int64) (int64, error)

	UpsertLearningPair(ctx context.Context, contextKeywords, answerKeywords, groupID, answerCanonical string, nowUnix int64, maxCount, maxVariants int) (int, error)
	CapLearnCounts(ctx context.Context, maxCount int) error
	FindContext(ctx context.Context, keywords string) (*ChatContext, error)
	ListAllContexts(ctx context.Context) ([]ChatContext, error)
	ListCandidateAnswers(ctx context.Context, contextID int64, groupID string, minCount, crossGroupThreshold int) ([]ChatAnswer, error)
	ListCandidateAnswersBatch(ctx context.Context, contextIDs []int64, groupID string, minCount, crossGroupThreshold int) ([]ChatAnswer, error)
	ListSpeakContexts(ctx context.Context, minCount, limit int) ([]ChatContext, error)
	ListGroupAnswersForContext(ctx context.Context, contextID int64, groupID string, minCount int) ([]ChatAnswer, error)
	ListPopularMemes(ctx context.Context, groupID string, minTotalHits, limit int) ([]PopularMeme, error)
	RecordAnswerFeedback(ctx context.Context, groupID, answerKeywords, answerCanonical string, posDelta, negDelta float64) error

	UpsertContextEmbedding(ctx context.Context, contextID int64, embedding []float32, nowUnix int64) error
	ListAllContextEmbeddings(ctx context.Context) ([]ContextEmbedding, error)
	UpsertMediaTag(ctx context.Context, tag MediaTag) error
	ListAllMediaTags(ctx context.Context) ([]MediaTag, error)

	IsBlacklisted(ctx context.Context, keywords, groupID string) (bool, error)
	ListAllBlacklist(ctx context.Context) ([]BlacklistEntry, error)
	BanKeywords(ctx context.Context, keywords, groupID string, forceGlobal bool, nowUnix int64) (globalPromoted bool, err error)
	UnbanKeywords(ctx context.Context, keywords string) (bool, error)

	// Admin browsing & maintenance queries.
	QueryMessages(ctx context.Context, groupID, userID, query string, page, perPage int) (PageResult[ChatMessage], error)
	QueryContexts(ctx context.Context, query string, page, perPage int) (PageResult[ChatContext], error)
	QueryAnswers(ctx context.Context, contextID int64, groupID, query string, page, perPage int) (PageResult[ChatAnswer], error)
	QueryBlacklist(ctx context.Context, query string, page, perPage int) (PageResult[BlacklistEntry], error)

	DeleteMessageByID(ctx context.Context, id int64) error
	DeleteContextByID(ctx context.Context, id int64) error
	DeleteAnswerByID(ctx context.Context, id int64) error
	DeleteBlacklistByID(ctx context.Context, id int64) error
	GetMessageByID(ctx context.Context, id int64) (*ChatMessage, error)
	GetContextByID(ctx context.Context, id int64) (*ChatContext, error)
	GetAnswerByID(ctx context.Context, id int64) (*ChatAnswer, error)

	Stats(ctx context.Context) (Stats, error)
	GroupStats(ctx context.Context, groupID string) (GroupStats, error)
	Close()
}

// Helper for computing start of local day.
func startOfDayUnix(now time.Time) int64 {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix()
}
