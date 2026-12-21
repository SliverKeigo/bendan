package platform

import "context"

// Bot contains the operations that command handlers may perform.
type Bot interface {
	Identity() User
	SendText(context.Context, Chat, string) (*Message, error)
	ReplyText(context.Context, *Message, string) (*Message, error)
}

// RuntimeStatus describes the connection state exposed by a platform client.
type RuntimeStatus struct {
	Connected bool
}

// RuntimeStatusProvider is optional because commands can still run with test
// and third-party platform implementations that do not expose connection state.
type RuntimeStatusProvider interface {
	RuntimeStatus() RuntimeStatus
}

// OutgoingSegment represents a single structured message segment for RichSender.
type OutgoingSegment struct {
	Kind   string // "text", "face", "image"
	Text   string // used when Kind == "text"
	FaceID string // used when Kind == "face"
	File   string // used when Kind == "image" (e.g. "base64://..." or URL)
}

// RichSender is optionally implemented by platform clients that support sending
// structured segments such as QQ faces and cached images.
type RichSender interface {
	SendSegments(context.Context, Chat, []OutgoingSegment) (*Message, error)
}

// MessageDeleter is optionally implemented by platform clients that can withdraw messages.
type MessageDeleter interface {
	DeleteMessage(ctx context.Context, messageID string) error
}

// GroupPoker is optionally implemented by platform clients that support group poke actions.
type GroupPoker interface {
	SendGroupPoke(ctx context.Context, groupID, userID string) error
}

// GroupInfo describes a group visible to the bot (used by admin UIs).
type GroupInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// GroupInfoProvider is optionally implemented by platform clients that can list joined groups.
type GroupInfoProvider interface {
	ListGroups(ctx context.Context) ([]GroupInfo, error)
}
