// Package onebot adapts OneBot v11 events and actions to Bendan's platform contract.
package onebot

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/sxyazi/bendan/platform"
)

// Event is the subset of OneBot v11 message events needed by Bendan.
type Event struct {
	PostType    string  `json:"post_type"`
	MessageType string  `json:"message_type"`
	SubType     string  `json:"sub_type"`
	Time        int64   `json:"time"`
	SelfID      int64   `json:"self_id"`
	MessageID   int64   `json:"message_id"`
	UserID      int64   `json:"user_id"`
	GroupID     int64   `json:"group_id"`
	Message     Message `json:"message"`
	RawMessage  string  `json:"raw_message"`
	Sender      Sender  `json:"sender"`
	Anonymous   any     `json:"anonymous"`
	Reply       *Event  `json:"reply"`
	ReplyTo     *Event  `json:"reply_to"`
}

// Message preserves text and media segments while tolerating NapCat's string or array wire format.
type Message struct {
	Text                string
	Mentions            []platform.User
	ReplyID             string
	Segments            []platform.MediaSegment
	HasUnsupportedMedia bool
	Segmented           bool
}

func hasUnsupportedCQ(s string) bool {
	if !strings.Contains(s, "[CQ:") {
		return false
	}
	for _, prefix := range [...]string{"[CQ:xml", "[CQ:json", "[CQ:video", "[CQ:record", "[CQ:share", "[CQ:forward", "[CQ:file"} {
		if strings.Contains(s, prefix) {
			return true
		}
	}
	return false
}

// flexInt tolerates NapCat/OneBot fields sent as either a JSON number (1) or string ("1").
type flexInt struct {
	value int
	set   bool
}

func (f *flexInt) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	f.value = n
	f.set = true
	return nil
}

func isStickerSummary(summary string) bool {
	s := strings.TrimSpace(summary)
	if s == "" {
		return false
	}
	for _, marker := range [...]string{"[动画表情]", "[表情]", "[表情包]", "[商城表情]"} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

func (m *Message) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		m.Text = text
		m.HasUnsupportedMedia = hasUnsupportedCQ(text)
		return nil
	}

	var segments []struct {
		Type string `json:"type"`
		Data struct {
			Text       string  `json:"text"`
			QQ         string  `json:"qq"`
			Name       string  `json:"name"`
			ID         string  `json:"id"`
			File       string  `json:"file"`
			FileUnique string  `json:"file_unique"`
			URL        string  `json:"url"`
			SubType    flexInt `json:"sub_type"`
			SubTypeAlt flexInt `json:"subType"`
			Summary    string  `json:"summary"`
			EmojiID    string  `json:"emoji_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &segments); err != nil {
		return fmt.Errorf("decode OneBot message: %w", err)
	}

	m.Segmented = true
	m.Text = ""
	m.Mentions = nil
	m.ReplyID = ""
	m.Segments = nil
	m.HasUnsupportedMedia = false
	var textBuilder strings.Builder
	for _, segment := range segments {
		switch segment.Type {
		case "text":
			textBuilder.WriteString(segment.Data.Text)
			if segment.Data.Text != "" {
				m.Segments = append(m.Segments, platform.MediaSegment{
					Kind: "text",
					Text: segment.Data.Text,
				})
			}
		case "at":
			if segment.Data.QQ == "all" {
				continue
			}
			name := strings.TrimSpace(segment.Data.Name)
			if name == "" {
				name = strings.TrimSpace(segment.Data.Text)
				name = strings.TrimPrefix(name, "@")
			}
			m.Mentions = append(m.Mentions, platform.User{ID: segment.Data.QQ, DisplayName: name})
		case "reply":
			m.ReplyID = segment.Data.ID
		case "face":
			if id := strings.TrimSpace(segment.Data.ID); id != "" {
				m.Segments = append(m.Segments, platform.MediaSegment{
					Kind:   "face",
					FaceID: id,
				})
			}
		case "image":
			subType := 0
			if segment.Data.SubType.set {
				subType = segment.Data.SubType.value
			} else if segment.Data.SubTypeAlt.set {
				subType = segment.Data.SubTypeAlt.value
			}
			summary := strings.TrimSpace(segment.Data.Summary)
			isSticker := subType != 2 && (subType == 1 || strings.TrimSpace(segment.Data.EmojiID) != "" || isStickerSummary(summary))
			m.Segments = append(m.Segments, platform.MediaSegment{
				Kind:       "image",
				File:       strings.TrimSpace(segment.Data.File),
				FileUnique: strings.TrimSpace(segment.Data.FileUnique),
				URL:        strings.TrimSpace(segment.Data.URL),
				SubType:    subType,
				Summary:    summary,
				IsSticker:  isSticker,
			})
		case "mface":
			if url := strings.TrimSpace(segment.Data.URL); url != "" {
				m.Segments = append(m.Segments, platform.MediaSegment{
					Kind:       "image",
					FileUnique: strings.TrimSpace(segment.Data.EmojiID),
					URL:        url,
					SubType:    1,
					Summary:    strings.TrimSpace(segment.Data.Summary),
					IsSticker:  true,
				})
			} else {
				m.HasUnsupportedMedia = true
			}
		case "xml", "json", "video", "record", "share", "forward", "file", "music", "node":
			m.HasUnsupportedMedia = true
		}
	}
	m.Text = strings.TrimSpace(textBuilder.String())
	return nil
}

// Sender identifies a OneBot event sender.
type Sender struct {
	UserID   int64  `json:"user_id"`
	Nickname string `json:"nickname"`
	Card     string `json:"card"`
	Role     string `json:"role"`
}

// IsMessage reports whether this is a message event handled by Bendan.
func (e Event) IsMessage() bool {
	return e.PostType == "message" && (e.MessageType == "group" || e.MessageType == "private")
}

// ToPlatformMessage converts the OneBot event into Bendan's domain model.
func (e Event) ToPlatformMessage() *platform.Message {
	if !e.IsMessage() {
		return nil
	}

	userID := e.UserID
	if userID == 0 {
		userID = e.Sender.UserID
	}
	chatID := userID
	chatName := e.Sender.Nickname
	chatKind := "private"
	if e.MessageType == "group" {
		chatID = e.GroupID
		chatName = ""
		chatKind = "group"
	}

	text := e.Message.Text
	unsupported := e.Message.HasUnsupportedMedia
	if !e.Message.Segmented && text == "" {
		text = e.RawMessage
		unsupported = unsupported || hasUnsupportedCQ(text)
	}

	return &platform.Message{
		ID:                  strconv.FormatInt(e.MessageID, 10),
		Chat:                platform.Chat{ID: strconv.FormatInt(chatID, 10), Name: chatName, Kind: chatKind},
		Sender:              e.Sender.toPlatformUser(userID),
		Text:                text,
		Mentions:            e.Message.Mentions,
		ReplyTo:             e.replyMessage(chatID),
		Segments:            e.Message.Segments,
		HasUnsupportedMedia: unsupported,
		Timestamp:           e.Time,
		IsBot:               e.SelfID != 0 && userID == e.SelfID,
	}
}

func (e Event) replyMessage(chatID int64) *platform.Message {
	if e.Reply != nil {
		return e.Reply.ToPlatformMessage()
	}
	if e.ReplyTo != nil {
		return e.ReplyTo.ToPlatformMessage()
	}
	if e.Message.ReplyID != "" {
		return &platform.Message{
			ID:     e.Message.ReplyID,
			Chat:   platform.Chat{ID: strconv.FormatInt(chatID, 10), Kind: e.MessageType},
			Sender: platform.User{},
		}
	}
	return nil
}

func (s Sender) toPlatformUser(userID int64) platform.User {
	name := s.Card
	if name == "" {
		name = s.Nickname
	}
	return platform.User{
		ID:          strconv.FormatInt(userID, 10),
		DisplayName: name,
		Role:        s.Role,
	}
}
