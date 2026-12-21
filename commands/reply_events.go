package commands

import (
	"crypto/sha256"
	"encoding/hex"
	"sync/atomic"
)

// AutomaticReplyEvent is the privacy-preserving record written after an
// automatic reply has been sent successfully.
type AutomaticReplyEvent struct {
	Handler    string
	ChatKind   string
	ChatHash   string
	SenderHash string
	InputText  string
	ReplyText  string
	Delivery   string
}

// AutomaticReplyRecorder accepts automatic reply events without blocking the
// message path. Implementations must be safe for concurrent use.
type AutomaticReplyRecorder interface {
	Record(AutomaticReplyEvent)
}

type replyRecorderConfig struct {
	recorder AutomaticReplyRecorder
	salt     string
}

var automaticReplyConfig atomic.Pointer[replyRecorderConfig]

// SetAutomaticReplyRecorder configures automatic-reply persistence safely across
// goroutines. Passing nil disables it. Raw chat and sender IDs are never handed
// to the recorder.
func SetAutomaticReplyRecorder(recorder AutomaticReplyRecorder, hashSalt string) {
	if recorder == nil {
		automaticReplyConfig.Store(nil)
		return
	}
	automaticReplyConfig.Store(&replyRecorderConfig{recorder: recorder, salt: hashSalt})
}

func recordAutomaticReply(state *automaticReplyContext, replyText, delivery string) {
	cfg := automaticReplyConfig.Load()
	if state == nil || state.handler == "" || state.message == nil || cfg == nil || cfg.recorder == nil {
		return
	}

	input := state.message
	cfg.recorder.Record(AutomaticReplyEvent{
		Handler:    state.handler,
		ChatKind:   input.Chat.Kind,
		ChatHash:   hashIdentifier(cfg.salt, "chat", input.Chat.ID),
		SenderHash: hashIdentifier(cfg.salt, "sender", input.Sender.ID),
		InputText:  input.Content(),
		ReplyText:  replyText,
		Delivery:   delivery,
	})
}

func hashIdentifier(salt, kind, value string) string {
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(salt + "\x00" + kind + "\x00" + value))
	return hex.EncodeToString(sum[:])
}
