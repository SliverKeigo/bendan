// Package platform defines the messaging contract used by command handlers.
package platform

// MediaSegment captures an ordered text, face, or image segment from an incoming message.
type MediaSegment struct {
	Kind       string // "text", "face", "image"
	Text       string // populated for Kind == "text"
	FaceID     string // populated for Kind == "face"
	File       string // populated for Kind == "image"
	FileUnique string // stable image identifier when provided by the platform
	URL        string // downloadable image URL (may expire on QQ/NapCat)
	SubType    int    // OneBot image sub_type (0=normal photo, 1=sticker/meme, 2=flash)
	Summary    string // OneBot summary text (e.g. "[动画表情]")
	IsSticker  bool   // true when classified as a custom meme/sticker rather than a photo/screenshot
}

// Message contains the platform-neutral fields needed by Bendan commands.
// IDs are strings because QQ and other platforms use different identifier formats.
type Message struct {
	ID                  string
	Chat                Chat
	Sender              User
	Text                string
	Caption             string
	Mentions            []User
	ReplyTo             *Message
	Segments            []MediaSegment
	HasUnsupportedMedia bool
	Timestamp           int64 // Unix seconds when provided by the platform
	IsBot               bool
}

// Content returns all text that may contain a command or message body.
func (m *Message) Content() string {
	if m.Caption == "" {
		return m.Text
	}
	if m.Text == "" {
		return m.Caption
	}
	return m.Text + "\n" + m.Caption
}

// Chat identifies a conversation.
type Chat struct {
	ID   string
	Name string
	Kind string
}

// User identifies the author of a message.
type User struct {
	ID          string
	DisplayName string
	Username    string
	Role        string // "owner", "admin", "member", or ""
	IsBot       bool
}
