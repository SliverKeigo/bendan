package learning

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore persists learning-chat data inside Bendan's PostgreSQL database.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore connects to PostgreSQL and auto-migrates all learning tables.
func NewPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("database URL is empty")
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 6
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.MaxConnLifetime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	setupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(setupCtx); err != nil {
		pool.Close()
		return nil, err
	}
	if _, err := pool.Exec(setupCtx, learningSchemaSQL); err != nil {
		pool.Close()
		return nil, err
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func (s *PostgresStore) GetGlobalConfig(ctx context.Context) (GlobalConfig, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT config FROM bendan_lc_global_config WHERE id = 1`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		cfg := DefaultGlobalConfig()
		_ = s.SaveGlobalConfig(ctx, cfg)
		return cfg, nil
	}
	if err != nil {
		return DefaultGlobalConfig(), err
	}
	cfg := DefaultGlobalConfig()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultGlobalConfig(), err
	}
	cfg.Normalize()
	return cfg, nil
}

func (s *PostgresStore) SaveGlobalConfig(ctx context.Context, cfg GlobalConfig) error {
	cfg.Normalize()
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO bendan_lc_global_config (id, config, updated_at)
		VALUES (1, $1::jsonb, $2)
		ON CONFLICT (id) DO UPDATE SET config = EXCLUDED.config, updated_at = EXCLUDED.updated_at`,
		raw, time.Now().Unix(),
	)
	return err
}

func (s *PostgresStore) GetGroupConfig(ctx context.Context, groupID string) (GroupConfig, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT config FROM bendan_lc_group_configs WHERE group_id = $1`, groupID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultGroupConfig(groupID), nil
	}
	if err != nil {
		return DefaultGroupConfig(groupID), err
	}
	cfg := DefaultGroupConfig(groupID)
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultGroupConfig(groupID), err
	}
	cfg.GroupID = groupID
	cfg.Normalize()
	return cfg, nil
}

func (s *PostgresStore) SaveGroupConfig(ctx context.Context, cfg GroupConfig) error {
	cfg.Normalize()
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO bendan_lc_group_configs (group_id, config, updated_at)
		VALUES ($1, $2::jsonb, $3)
		ON CONFLICT (group_id) DO UPDATE SET config = EXCLUDED.config, updated_at = EXCLUDED.updated_at`,
		cfg.GroupID, raw, time.Now().Unix(),
	)
	return err
}

func (s *PostgresStore) ListConfiguredGroups(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT group_id FROM bendan_lc_group_configs
		UNION
		SELECT DISTINCT group_id FROM bendan_lc_messages
		UNION
		SELECT DISTINCT group_id FROM bendan_lc_answers
		ORDER BY group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var groups []string
	for rows.Next() {
		var gid string
		if err := rows.Scan(&gid); err != nil {
			return nil, err
		}
		if gid != "" {
			groups = append(groups, gid)
		}
	}
	return groups, rows.Err()
}

func (s *PostgresStore) SaveMessage(ctx context.Context, msg ChatMessage) error {
	kwJSON, _ := json.Marshal(msg.KeywordSet)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO bendan_lc_messages
		(group_id, user_id, message_id, canonical, plain_text, keywords, keyword_set, is_pure_text, ts)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9)`,
		msg.GroupID, msg.UserID, msg.MessageID, msg.Canonical, msg.PlainText,
		msg.Keywords, kwJSON, msg.IsPureText, msg.Timestamp,
	)
	return err
}

func scanMessage(row pgx.Row) (*ChatMessage, error) {
	var m ChatMessage
	var kwJSON []byte
	err := row.Scan(&m.ID, &m.GroupID, &m.UserID, &m.MessageID, &m.Canonical, &m.PlainText, &m.Keywords, &kwJSON, &m.IsPureText, &m.Timestamp)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(kwJSON, &m.KeywordSet)
	return &m, nil
}

func scanMessageRows(rows pgx.Rows) ([]ChatMessage, error) {
	defer rows.Close()
	var out []ChatMessage
	for rows.Next() {
		var m ChatMessage
		var kwJSON []byte
		if err := rows.Scan(&m.ID, &m.GroupID, &m.UserID, &m.MessageID, &m.Canonical, &m.PlainText, &m.Keywords, &kwJSON, &m.IsPureText, &m.Timestamp); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(kwJSON, &m.KeywordSet)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *PostgresStore) FindMessageByMessageID(ctx context.Context, groupID, messageID string) (*ChatMessage, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, group_id, user_id, message_id, canonical, plain_text, keywords, keyword_set, is_pure_text, ts
		FROM bendan_lc_messages
		WHERE group_id = $1 AND message_id = $2
		ORDER BY id DESC LIMIT 1`, groupID, messageID)
	return scanMessage(row)
}

func (s *PostgresStore) FindLatestBotMessage(ctx context.Context, groupID, botUserID string) (*ChatMessage, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, group_id, user_id, message_id, canonical, plain_text, keywords, keyword_set, is_pure_text, ts
		FROM bendan_lc_messages
		WHERE group_id = $1 AND user_id = $2
		ORDER BY ts DESC, id DESC LIMIT 1`, groupID, botUserID)
	return scanMessage(row)
}

func (s *PostgresStore) ListRecentGroupMessages(ctx context.Context, groupID string, sinceUnix int64, limit int) ([]ChatMessage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, group_id, user_id, message_id, canonical, plain_text, keywords, keyword_set, is_pure_text, ts
		FROM bendan_lc_messages
		WHERE group_id = $1 AND ts >= $2
		ORDER BY ts DESC, id DESC LIMIT $3`, groupID, sinceUnix, limit)
	if err != nil {
		return nil, err
	}
	return scanMessageRows(rows)
}

func (s *PostgresStore) HasBotSentRecently(ctx context.Context, groupID, botUserID, canonical string, sinceUnix int64, limit int) (bool, error) {
	var found bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM (
				SELECT user_id, canonical
				FROM bendan_lc_messages
				WHERE group_id = $1 AND ts >= $2
				ORDER BY ts DESC, id DESC
				LIMIT $3
			) recent
			WHERE recent.user_id = $4 AND recent.canonical = $5
		)`, groupID, sinceUnix, limit, botUserID, canonical).Scan(&found)
	return found, err
}

func (s *PostgresStore) ListMessagesSince(ctx context.Context, sinceUnix int64, minGroupMessages int) (map[string][]ChatMessage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, group_id, user_id, message_id, canonical, plain_text, keywords, keyword_set, is_pure_text, ts
		FROM bendan_lc_messages
		WHERE ts >= $1 AND group_id IN (
			SELECT group_id FROM bendan_lc_messages
			WHERE ts >= $1
			GROUP BY group_id
			HAVING COUNT(*) >= $2
		)
		ORDER BY group_id, ts DESC, id DESC`, sinceUnix, minGroupMessages)
	if err != nil {
		return nil, err
	}
	all, err := scanMessageRows(rows)
	if err != nil {
		return nil, err
	}
	byGroup := make(map[string][]ChatMessage)
	for _, m := range all {
		byGroup[m.GroupID] = append(byGroup[m.GroupID], m)
	}
	return byGroup, nil
}

func (s *PostgresStore) ListActiveGroupSummaries(ctx context.Context, sinceUnix int64, minGroupMessages, recentSpeakerLimit int) ([]GroupActivitySummary, error) {
	if recentSpeakerLimit < 1 {
		recentSpeakerLimit = 5
	}
	rows, err := s.pool.Query(ctx, `
		WITH active AS (
			SELECT group_id,
			       COUNT(*)::int AS msg_count,
			       MIN(ts) AS oldest_ts,
			       MAX(ts) AS newest_ts
			FROM bendan_lc_messages
			WHERE ts >= $1
			GROUP BY group_id
			HAVING COUNT(*) >= $2
		)
		SELECT a.group_id,
		       a.msg_count,
		       a.oldest_ts,
		       a.newest_ts,
		       COALESCE((
		           SELECT ARRAY(
		               SELECT m.user_id
		               FROM bendan_lc_messages m
		               WHERE m.group_id = a.group_id AND m.ts >= $1
		               ORDER BY m.ts DESC, m.id DESC
		               LIMIT $3
		           )
		       ), '{}'::text[]) AS recent_speakers
		FROM active a`, sinceUnix, minGroupMessages, recentSpeakerLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GroupActivitySummary
	for rows.Next() {
		var g GroupActivitySummary
		if err := rows.Scan(&g.GroupID, &g.MessageCount, &g.OldestTS, &g.NewestTS, &g.RecentSpeakers); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *PostgresStore) PruneMessagesBefore(ctx context.Context, beforeUnix int64) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM bendan_lc_messages WHERE ts < $1`, beforeUnix)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *PostgresStore) UpsertLearningPair(ctx context.Context, contextKeywords, answerKeywords, groupID, answerCanonical string, nowUnix int64, maxCount, maxVariants int) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var contextID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO bendan_lc_contexts (keywords, count, updated_at)
		VALUES ($1, 1, $2)
		ON CONFLICT (keywords) DO UPDATE
		SET count = LEAST(bendan_lc_contexts.count + 1, $3),
		    updated_at = EXCLUDED.updated_at
		RETURNING id`, contextKeywords, nowUnix, maxCount).Scan(&contextID)
	if err != nil {
		return 0, err
	}

	var existingID int64
	var existingCount int
	var rawMsgs []byte
	err = tx.QueryRow(ctx, `
		SELECT id, count, messages
		FROM bendan_lc_answers
		WHERE context_id = $1 AND group_id = $2 AND keywords = $3
		FOR UPDATE`, contextID, groupID, answerKeywords).Scan(&existingID, &existingCount, &rawMsgs)
	if errors.Is(err, pgx.ErrNoRows) {
		msgsJSON, _ := json.Marshal([]string{answerCanonical})
		_, err = tx.Exec(ctx, `
			INSERT INTO bendan_lc_answers (context_id, group_id, keywords, count, updated_at, messages)
			VALUES ($1, $2, $3, 1, $4, $5::jsonb)`,
			contextID, groupID, answerKeywords, nowUnix, msgsJSON)
		if err != nil {
			return 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return 1, nil
	}
	if err != nil {
		return 0, err
	}

	var msgs []string
	_ = json.Unmarshal(rawMsgs, &msgs)
	if !slices.Contains(msgs, answerCanonical) {
		msgs = append(msgs, answerCanonical)
		if maxVariants > 0 && len(msgs) > maxVariants {
			msgs = msgs[len(msgs)-maxVariants:]
		}
	}
	newCount := existingCount + 1
	if maxCount > 0 && newCount > maxCount {
		newCount = maxCount
	}
	msgsJSON, _ := json.Marshal(msgs)
	_, err = tx.Exec(ctx, `
		UPDATE bendan_lc_answers
		SET count = $1, updated_at = $2, messages = $3::jsonb
		WHERE id = $4`, newCount, nowUnix, msgsJSON, existingID)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return newCount, nil
}

func (s *PostgresStore) CapLearnCounts(ctx context.Context, maxCount int) error {
	if maxCount < 1 {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `UPDATE bendan_lc_contexts SET count = $1 WHERE count > $1`, maxCount); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE bendan_lc_answers SET count = $1 WHERE count > $1`, maxCount)
	return err
}

func (s *PostgresStore) FindContext(ctx context.Context, keywords string) (*ChatContext, error) {
	var c ChatContext
	err := s.pool.QueryRow(ctx, `
		SELECT id, keywords, count, updated_at
		FROM bendan_lc_contexts WHERE keywords = $1`, keywords).Scan(&c.ID, &c.Keywords, &c.Count, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *PostgresStore) ListAllContexts(ctx context.Context) ([]ChatContext, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, keywords, count, updated_at FROM bendan_lc_contexts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatContext
	for rows.Next() {
		var c ChatContext
		if err := rows.Scan(&c.ID, &c.Keywords, &c.Count, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanAnswerRows(rows pgx.Rows, withContextKeywords bool) ([]ChatAnswer, error) {
	defer rows.Close()
	var out []ChatAnswer
	for rows.Next() {
		var a ChatAnswer
		var rawMsgs []byte
		var err error
		if withContextKeywords {
			err = rows.Scan(&a.ID, &a.ContextID, &a.ContextKeywords, &a.GroupID, &a.Keywords, &a.Count, &a.PosFeedback, &a.NegFeedback, &a.UpdatedAt, &rawMsgs)
		} else {
			err = rows.Scan(&a.ID, &a.ContextID, &a.GroupID, &a.Keywords, &a.Count, &a.PosFeedback, &a.NegFeedback, &a.UpdatedAt, &rawMsgs)
		}
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal(rawMsgs, &a.Messages)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListCandidateAnswers(ctx context.Context, contextID int64, groupID string, minCount, crossGroupThreshold int) ([]ChatAnswer, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.context_id, a.group_id, a.keywords, a.count, a.pos_feedback, a.neg_feedback, a.updated_at, a.messages
		FROM bendan_lc_answers a
		WHERE a.context_id = $1 AND a.count >= $2 AND (
			a.group_id = $3 OR (
				SELECT COUNT(DISTINCT a2.group_id)
				FROM bendan_lc_answers a2
				WHERE a2.keywords = a.keywords
			) >= $4
		)
		ORDER BY a.count DESC, a.updated_at DESC`, contextID, minCount, groupID, crossGroupThreshold)
	if err != nil {
		return nil, err
	}
	return scanAnswerRows(rows, false)
}

func (s *PostgresStore) ListCandidateAnswersBatch(ctx context.Context, contextIDs []int64, groupID string, minCount, crossGroupThreshold int) ([]ChatAnswer, error) {
	if len(contextIDs) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.context_id, a.group_id, a.keywords, a.count, a.pos_feedback, a.neg_feedback, a.updated_at, a.messages
		FROM bendan_lc_answers a
		WHERE a.context_id = ANY($1) AND a.count >= $2 AND (
			a.group_id = $3 OR (
				SELECT COUNT(DISTINCT a2.group_id)
				FROM bendan_lc_answers a2
				WHERE a2.keywords = a.keywords
			) >= $4
		)
		ORDER BY a.count DESC, a.updated_at DESC`, contextIDs, minCount, groupID, crossGroupThreshold)
	if err != nil {
		return nil, err
	}
	return scanAnswerRows(rows, false)
}

func (s *PostgresStore) ListSpeakContexts(ctx context.Context, minCount, limit int) ([]ChatContext, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, keywords, count, updated_at
		FROM bendan_lc_contexts
		WHERE count >= $1
		ORDER BY updated_at DESC LIMIT $2`, minCount, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatContext
	for rows.Next() {
		var c ChatContext
		if err := rows.Scan(&c.ID, &c.Keywords, &c.Count, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListGroupAnswersForContext(ctx context.Context, contextID int64, groupID string, minCount int) ([]ChatAnswer, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, context_id, group_id, keywords, count, pos_feedback, neg_feedback, updated_at, messages
		FROM bendan_lc_answers
		WHERE context_id = $1 AND group_id = $2 AND count >= $3
		ORDER BY count DESC, updated_at DESC`, contextID, groupID, minCount)
	if err != nil {
		return nil, err
	}
	return scanAnswerRows(rows, false)
}

func (s *PostgresStore) ListPopularMemes(ctx context.Context, groupID string, minTotalHits, limit int) ([]PopularMeme, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT keywords, SUM(count)::int AS total_hits,
		       COALESCE(SUM(pos_feedback), 0)::double precision AS pos_fb,
		       COALESCE(SUM(neg_feedback), 0)::double precision AS neg_fb,
		       MAX(updated_at) AS last_updated
		FROM bendan_lc_answers
		WHERE group_id = $1 AND keywords LIKE '[meme:%]'
		GROUP BY keywords
		HAVING SUM(count) >= $2
		ORDER BY total_hits DESC, last_updated DESC, keywords ASC
		LIMIT $3`, groupID, minTotalHits, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PopularMeme
	for rows.Next() {
		var kw string
		var totalHits int
		var posFB, negFB float64
		var updatedAt int64
		if err := rows.Scan(&kw, &totalHits, &posFB, &negFB, &updatedAt); err != nil {
			return nil, err
		}
		if !isPureMemeCanonical(kw) {
			continue
		}
		out = append(out, PopularMeme{
			GroupID:     groupID,
			Keywords:    kw,
			Count:       totalHits,
			PosFeedback: posFB,
			NegFeedback: negFB,
			UpdatedAt:   updatedAt,
		})
	}
	return out, rows.Err()
}

func (s *PostgresStore) RecordAnswerFeedback(ctx context.Context, groupID, answerKeywords, answerCanonical string, posDelta, negDelta float64) error {
	if groupID == "" || (answerKeywords == "" && answerCanonical == "") || (posDelta == 0 && negDelta == 0) {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE bendan_lc_answers
		SET pos_feedback = pos_feedback + $4,
		    neg_feedback = neg_feedback + $5
		WHERE group_id = $1 AND (keywords = $2 OR ($3 <> '' AND messages ? $3))`,
		groupID, answerKeywords, answerCanonical, posDelta, negDelta)
	return err
}

func (s *PostgresStore) UpsertContextEmbedding(ctx context.Context, contextID int64, embedding []float32, nowUnix int64) error {
	if contextID <= 0 || len(embedding) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO bendan_lc_context_embeddings (context_id, embedding, updated_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (context_id) DO UPDATE
		SET embedding = EXCLUDED.embedding,
		    updated_at = EXCLUDED.updated_at`,
		contextID, PackFloat32(embedding), nowUnix)
	return err
}

func (s *PostgresStore) ListAllContextEmbeddings(ctx context.Context) ([]ContextEmbedding, error) {
	rows, err := s.pool.Query(ctx, `SELECT context_id, embedding FROM bendan_lc_context_embeddings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContextEmbedding
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if vec := UnpackFloat32(raw); len(vec) > 0 {
			out = append(out, ContextEmbedding{ContextID: id, Embedding: vec})
		}
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertMediaTag(ctx context.Context, tag MediaTag) error {
	if tag.MediaID == "" {
		return nil
	}
	tags := tag.Tags
	if tags == nil {
		tags = []string{}
	}
	tagsJSON, _ := json.Marshal(tags)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO bendan_lc_media_tags (media_id, ocr_text, vlm_desc, tags, embedding, updated_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6)
		ON CONFLICT (media_id) DO UPDATE
		SET ocr_text   = CASE WHEN EXCLUDED.ocr_text <> '' THEN EXCLUDED.ocr_text ELSE bendan_lc_media_tags.ocr_text END,
		    vlm_desc   = CASE WHEN EXCLUDED.vlm_desc <> '' THEN EXCLUDED.vlm_desc ELSE bendan_lc_media_tags.vlm_desc END,
		    tags       = CASE WHEN jsonb_array_length(EXCLUDED.tags) > 0 THEN EXCLUDED.tags ELSE bendan_lc_media_tags.tags END,
		    embedding  = CASE WHEN octet_length(EXCLUDED.embedding) > 0 THEN EXCLUDED.embedding ELSE bendan_lc_media_tags.embedding END,
		    updated_at = EXCLUDED.updated_at`,
		tag.MediaID, tag.OCRText, tag.VLMDesc, tagsJSON, PackFloat32(tag.Embedding), tag.UpdatedAt)
	return err
}

func (s *PostgresStore) ListAllMediaTags(ctx context.Context) ([]MediaTag, error) {
	rows, err := s.pool.Query(ctx, `SELECT media_id, ocr_text, vlm_desc, tags, embedding, updated_at FROM bendan_lc_media_tags`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaTag
	for rows.Next() {
		var t MediaTag
		var rawTags, rawEmb []byte
		if err := rows.Scan(&t.MediaID, &t.OCRText, &t.VLMDesc, &rawTags, &rawEmb, &t.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(rawTags, &t.Tags)
		t.Embedding = UnpackFloat32(rawEmb)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PostgresStore) IsBlacklisted(ctx context.Context, keywords, groupID string) (bool, error) {
	var globalBan bool
	var rawGroups []byte
	err := s.pool.QueryRow(ctx, `
		SELECT global_ban, ban_group_ids
		FROM bendan_lc_blacklist WHERE keywords = $1`, keywords).Scan(&globalBan, &rawGroups)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if globalBan {
		return true, nil
	}
	var groups []string
	_ = json.Unmarshal(rawGroups, &groups)
	return slices.Contains(groups, groupID), nil
}

func (s *PostgresStore) ListAllBlacklist(ctx context.Context) ([]BlacklistEntry, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, keywords, global_ban, ban_group_ids, updated_at FROM bendan_lc_blacklist`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BlacklistEntry
	for rows.Next() {
		var b BlacklistEntry
		var rawGroups []byte
		if err := rows.Scan(&b.ID, &b.Keywords, &b.GlobalBan, &rawGroups, &b.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(rawGroups, &b.BanGroupIDs)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *PostgresStore) BanKeywords(ctx context.Context, keywords, groupID string, forceGlobal bool, nowUnix int64) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var globalBan bool
	var rawGroups []byte
	err = tx.QueryRow(ctx, `
		SELECT global_ban, ban_group_ids
		FROM bendan_lc_blacklist WHERE keywords = $1 FOR UPDATE`, keywords).Scan(&globalBan, &rawGroups)

	var groups []string
	if errors.Is(err, pgx.ErrNoRows) {
		globalBan = forceGlobal
		if groupID != "" {
			groups = []string{groupID}
		}
	} else if err != nil {
		return false, err
	} else {
		_ = json.Unmarshal(rawGroups, &groups)
		if groupID != "" && !slices.Contains(groups, groupID) {
			groups = append(groups, groupID)
		}
		if forceGlobal || len(groups) >= 2 {
			globalBan = true
		}
	}

	if groups == nil {
		groups = []string{}
	}
	groupsJSON, _ := json.Marshal(groups)
	_, err = tx.Exec(ctx, `
		INSERT INTO bendan_lc_blacklist (keywords, global_ban, ban_group_ids, updated_at)
		VALUES ($1, $2, $3::jsonb, $4)
		ON CONFLICT (keywords) DO UPDATE
		SET global_ban = EXCLUDED.global_ban,
		    ban_group_ids = EXCLUDED.ban_group_ids,
		    updated_at = EXCLUDED.updated_at`,
		keywords, globalBan, groupsJSON, nowUnix)
	if err != nil {
		return false, err
	}

	if globalBan || groupID == "" {
		if _, err := tx.Exec(ctx, `DELETE FROM bendan_lc_answers WHERE keywords = $1`, keywords); err != nil {
			return false, err
		}
	} else {
		if _, err := tx.Exec(ctx, `DELETE FROM bendan_lc_answers WHERE keywords = $1 AND group_id = $2`, keywords, groupID); err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM bendan_lc_contexts WHERE keywords = $1`, keywords); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return globalBan, nil
}

func (s *PostgresStore) UnbanKeywords(ctx context.Context, keywords string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM bendan_lc_blacklist WHERE keywords = $1`, keywords)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func clampPage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}
	return page, perPage
}

func (s *PostgresStore) QueryMessages(ctx context.Context, groupID, userID, query string, page, perPage int) (PageResult[ChatMessage], error) {
	page, perPage = clampPage(page, perPage)
	offset := (page - 1) * perPage
	like := "%" + query + "%"

	var total int64
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM bendan_lc_messages
		WHERE ($1 = '' OR group_id = $1)
		  AND ($2 = '' OR user_id = $2)
		  AND ($3 = '' OR canonical ILIKE $4 OR plain_text ILIKE $4)`,
		groupID, userID, query, like).Scan(&total)
	if err != nil {
		return PageResult[ChatMessage]{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, group_id, user_id, message_id, canonical, plain_text, keywords, keyword_set, is_pure_text, ts
		FROM bendan_lc_messages
		WHERE ($1 = '' OR group_id = $1)
		  AND ($2 = '' OR user_id = $2)
		  AND ($3 = '' OR canonical ILIKE $4 OR plain_text ILIKE $4)
		ORDER BY ts DESC, id DESC LIMIT $5 OFFSET $6`,
		groupID, userID, query, like, perPage, offset)
	if err != nil {
		return PageResult[ChatMessage]{}, err
	}
	items, err := scanMessageRows(rows)
	if err != nil {
		return PageResult[ChatMessage]{}, err
	}
	if items == nil {
		items = []ChatMessage{}
	}
	return PageResult[ChatMessage]{Items: items, Total: total}, nil
}

func (s *PostgresStore) QueryContexts(ctx context.Context, query string, page, perPage int) (PageResult[ChatContext], error) {
	page, perPage = clampPage(page, perPage)
	offset := (page - 1) * perPage
	like := "%" + query + "%"

	var total int64
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM bendan_lc_contexts
		WHERE ($1 = '' OR keywords ILIKE $2)`, query, like).Scan(&total)
	if err != nil {
		return PageResult[ChatContext]{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, keywords, count, updated_at
		FROM bendan_lc_contexts
		WHERE ($1 = '' OR keywords ILIKE $2)
		ORDER BY count DESC, updated_at DESC LIMIT $3 OFFSET $4`, query, like, perPage, offset)
	if err != nil {
		return PageResult[ChatContext]{}, err
	}
	defer rows.Close()
	items := make([]ChatContext, 0)
	for rows.Next() {
		var c ChatContext
		if err := rows.Scan(&c.ID, &c.Keywords, &c.Count, &c.UpdatedAt); err != nil {
			return PageResult[ChatContext]{}, err
		}
		items = append(items, c)
	}
	return PageResult[ChatContext]{Items: items, Total: total}, rows.Err()
}

func (s *PostgresStore) QueryAnswers(ctx context.Context, contextID int64, groupID, query string, page, perPage int) (PageResult[ChatAnswer], error) {
	page, perPage = clampPage(page, perPage)
	offset := (page - 1) * perPage
	like := "%" + query + "%"

	var total int64
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM bendan_lc_answers a
		JOIN bendan_lc_contexts c ON c.id = a.context_id
		WHERE ($1 = 0 OR a.context_id = $1)
		  AND ($2 = '' OR a.group_id = $2)
		  AND ($3 = '' OR a.keywords ILIKE $4 OR c.keywords ILIKE $4 OR a.messages::text ILIKE $4)`,
		contextID, groupID, query, like).Scan(&total)
	if err != nil {
		return PageResult[ChatAnswer]{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.context_id, c.keywords, a.group_id, a.keywords, a.count, a.pos_feedback, a.neg_feedback, a.updated_at, a.messages
		FROM bendan_lc_answers a
		JOIN bendan_lc_contexts c ON c.id = a.context_id
		WHERE ($1 = 0 OR a.context_id = $1)
		  AND ($2 = '' OR a.group_id = $2)
		  AND ($3 = '' OR a.keywords ILIKE $4 OR c.keywords ILIKE $4 OR a.messages::text ILIKE $4)
		ORDER BY a.count DESC, a.updated_at DESC LIMIT $5 OFFSET $6`,
		contextID, groupID, query, like, perPage, offset)
	if err != nil {
		return PageResult[ChatAnswer]{}, err
	}
	items, err := scanAnswerRows(rows, true)
	if err != nil {
		return PageResult[ChatAnswer]{}, err
	}
	if items == nil {
		items = []ChatAnswer{}
	}
	return PageResult[ChatAnswer]{Items: items, Total: total}, nil
}

func (s *PostgresStore) QueryBlacklist(ctx context.Context, query string, page, perPage int) (PageResult[BlacklistEntry], error) {
	page, perPage = clampPage(page, perPage)
	offset := (page - 1) * perPage
	like := "%" + query + "%"

	var total int64
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM bendan_lc_blacklist
		WHERE ($1 = '' OR keywords ILIKE $2)`, query, like).Scan(&total)
	if err != nil {
		return PageResult[BlacklistEntry]{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, keywords, global_ban, ban_group_ids, updated_at
		FROM bendan_lc_blacklist
		WHERE ($1 = '' OR keywords ILIKE $2)
		ORDER BY updated_at DESC, id DESC LIMIT $3 OFFSET $4`, query, like, perPage, offset)
	if err != nil {
		return PageResult[BlacklistEntry]{}, err
	}
	defer rows.Close()
	items := make([]BlacklistEntry, 0)
	for rows.Next() {
		var b BlacklistEntry
		var rawGroups []byte
		if err := rows.Scan(&b.ID, &b.Keywords, &b.GlobalBan, &rawGroups, &b.UpdatedAt); err != nil {
			return PageResult[BlacklistEntry]{}, err
		}
		_ = json.Unmarshal(rawGroups, &b.BanGroupIDs)
		if b.BanGroupIDs == nil {
			b.BanGroupIDs = []string{}
		}
		items = append(items, b)
	}
	return PageResult[BlacklistEntry]{Items: items, Total: total}, rows.Err()
}

func (s *PostgresStore) DeleteMessageByID(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM bendan_lc_messages WHERE id = $1`, id)
	return err
}

func (s *PostgresStore) DeleteContextByID(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM bendan_lc_contexts WHERE id = $1`, id)
	return err
}

func (s *PostgresStore) DeleteAnswerByID(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM bendan_lc_answers WHERE id = $1`, id)
	return err
}

func (s *PostgresStore) DeleteBlacklistByID(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM bendan_lc_blacklist WHERE id = $1`, id)
	return err
}

func (s *PostgresStore) GetMessageByID(ctx context.Context, id int64) (*ChatMessage, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, group_id, user_id, message_id, canonical, plain_text, keywords, keyword_set, is_pure_text, ts
		FROM bendan_lc_messages WHERE id = $1`, id)
	return scanMessage(row)
}

func (s *PostgresStore) GetContextByID(ctx context.Context, id int64) (*ChatContext, error) {
	var c ChatContext
	err := s.pool.QueryRow(ctx, `
		SELECT id, keywords, count, updated_at
		FROM bendan_lc_contexts WHERE id = $1`, id).Scan(&c.ID, &c.Keywords, &c.Count, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *PostgresStore) GetAnswerByID(ctx context.Context, id int64) (*ChatAnswer, error) {
	var a ChatAnswer
	var rawMsgs []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, context_id, group_id, keywords, count, pos_feedback, neg_feedback, updated_at, messages
		FROM bendan_lc_answers WHERE id = $1`, id).Scan(&a.ID, &a.ContextID, &a.GroupID, &a.Keywords, &a.Count, &a.PosFeedback, &a.NegFeedback, &a.UpdatedAt, &rawMsgs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(rawMsgs, &a.Messages)
	return &a, nil
}

func (s *PostgresStore) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM bendan_lc_messages),
			(SELECT COUNT(*) FROM bendan_lc_contexts),
			(SELECT COUNT(*) FROM bendan_lc_answers),
			(SELECT COUNT(*) FROM bendan_lc_blacklist)`).
		Scan(&st.Messages, &st.Contexts, &st.Answers, &st.Blacklist)
	return st, err
}

func (s *PostgresStore) GroupStats(ctx context.Context, groupID string) (GroupStats, error) {
	var st GroupStats
	err := s.pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM bendan_lc_messages WHERE group_id = $1),
			(SELECT COUNT(*) FROM bendan_lc_answers WHERE group_id = $1),
			(SELECT COUNT(*) FROM bendan_lc_blacklist WHERE global_ban OR ban_group_ids ? $1)`, groupID).
		Scan(&st.Messages, &st.Answers, &st.Blacklist)
	return st, err
}

const learningSchemaSQL = `
CREATE TABLE IF NOT EXISTS bendan_lc_global_config (
    id         SMALLINT PRIMARY KEY CHECK (id = 1),
    config     JSONB NOT NULL,
    updated_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS bendan_lc_group_configs (
    group_id   TEXT PRIMARY KEY,
    config     JSONB NOT NULL,
    updated_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS bendan_lc_messages (
    id           BIGSERIAL PRIMARY KEY,
    group_id     TEXT NOT NULL,
    user_id      TEXT NOT NULL,
    message_id   TEXT NOT NULL DEFAULT '',
    canonical    TEXT NOT NULL,
    plain_text   TEXT NOT NULL DEFAULT '',
    keywords     TEXT NOT NULL,
    keyword_set  JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_pure_text BOOLEAN NOT NULL DEFAULT TRUE,
    ts           BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bendan_lc_messages_group_ts
    ON bendan_lc_messages (group_id, ts DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_bendan_lc_messages_group_msgid
    ON bendan_lc_messages (group_id, message_id);
CREATE INDEX IF NOT EXISTS idx_bendan_lc_messages_ts
    ON bendan_lc_messages (ts DESC);

CREATE TABLE IF NOT EXISTS bendan_lc_contexts (
    id         BIGSERIAL PRIMARY KEY,
    keywords   TEXT NOT NULL UNIQUE,
    count      INT NOT NULL DEFAULT 1,
    updated_at BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bendan_lc_contexts_count_updated
    ON bendan_lc_contexts (count DESC, updated_at DESC);

CREATE TABLE IF NOT EXISTS bendan_lc_answers (
    id           BIGSERIAL PRIMARY KEY,
    context_id   BIGINT NOT NULL REFERENCES bendan_lc_contexts(id) ON DELETE CASCADE,
    group_id     TEXT NOT NULL,
    keywords     TEXT NOT NULL,
    count        INT NOT NULL DEFAULT 1,
    pos_feedback DOUBLE PRECISION NOT NULL DEFAULT 0,
    neg_feedback DOUBLE PRECISION NOT NULL DEFAULT 0,
    updated_at   BIGINT NOT NULL,
    messages     JSONB NOT NULL DEFAULT '[]'::jsonb,
    UNIQUE (context_id, group_id, keywords)
);
ALTER TABLE bendan_lc_answers ADD COLUMN IF NOT EXISTS pos_feedback DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE bendan_lc_answers ADD COLUMN IF NOT EXISTS neg_feedback DOUBLE PRECISION NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_bendan_lc_answers_ctx_group
    ON bendan_lc_answers (context_id, group_id, count DESC);
CREATE INDEX IF NOT EXISTS idx_bendan_lc_answers_keywords_group
    ON bendan_lc_answers (keywords, group_id);

CREATE TABLE IF NOT EXISTS bendan_lc_context_embeddings (
    context_id BIGINT PRIMARY KEY REFERENCES bendan_lc_contexts(id) ON DELETE CASCADE,
    embedding  BYTEA NOT NULL,
    updated_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS bendan_lc_media_tags (
    media_id   TEXT PRIMARY KEY,
    ocr_text   TEXT NOT NULL DEFAULT '',
    vlm_desc   TEXT NOT NULL DEFAULT '',
    tags       JSONB NOT NULL DEFAULT '[]'::jsonb,
    embedding  BYTEA NOT NULL DEFAULT ''::bytea,
    updated_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS bendan_lc_blacklist (
    id            BIGSERIAL PRIMARY KEY,
    keywords      TEXT NOT NULL UNIQUE,
    global_ban    BOOLEAN NOT NULL DEFAULT FALSE,
    ban_group_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at    BIGINT NOT NULL
);
`
