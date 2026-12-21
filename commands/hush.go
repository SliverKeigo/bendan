package commands

import (
	"context"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxyazi/bendan/platform"
)

const hushDuration = 30 * time.Minute

var hushDir = filepath.Join(os.TempDir(), "bendan", "hush")

var hushKeywords = [...]string{
	"别说话", "不要说话", "别讲话", "不要讲话", "闭嘴", "住嘴", "安静", "别吵", "消停",
}

type hushSnapshot struct {
	dir       string
	lastSync  int64
	expiresAt map[string]time.Time
}

var (
	hushSnap atomic.Pointer[hushSnapshot]
	hushMu   sync.Mutex
)

func init() {
	if err := os.MkdirAll(hushDir, 0755); err != nil {
		log.Printf("create hush directory: %v", err)
	}
}

// isSafeChatID prevents empty IDs (which would resolve to hushDir itself) and
// path traversal components from escaping hushDir.
func isSafeChatID(chatID string) bool {
	if chatID == "" || chatID == "." || chatID == ".." {
		return false
	}
	for i := 0; i < len(chatID); i++ {
		c := chatID[i]
		if c == '/' || c == '\\' {
			return false
		}
		if c == '.' && i+1 < len(chatID) && chatID[i+1] == '.' {
			return false
		}
	}
	return true
}

func loadHushSnapshotLocked(dir string, now time.Time) *hushSnapshot {
	entries, err := os.ReadDir(dir)
	next := make(map[string]time.Time, len(entries))
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !isSafeChatID(entry.Name()) {
				continue
			}
			if info, statErr := entry.Info(); statErr == nil {
				until := info.ModTime().Add(hushDuration)
				if now.Before(until) {
					next[entry.Name()] = until
				}
			}
		}
	}
	snap := &hushSnapshot{dir: dir, lastSync: now.UnixNano(), expiresAt: next}
	hushSnap.Store(snap)
	return snap
}

func hushUntil(chatID string) (time.Time, bool) {
	if !isSafeChatID(chatID) {
		return time.Time{}, false
	}
	dir := hushDir
	now := time.Now()
	nowNano := now.UnixNano()

	snap := hushSnap.Load()
	if snap == nil || snap.dir != dir || nowNano-snap.lastSync >= int64(time.Second) {
		hushMu.Lock()
		snap = hushSnap.Load()
		if snap == nil || snap.dir != dir || nowNano-snap.lastSync >= int64(time.Second) {
			snap = loadHushSnapshotLocked(dir, now)
		}
		hushMu.Unlock()
	}
	if len(snap.expiresAt) == 0 {
		return time.Time{}, false
	}
	until, ok := snap.expiresAt[chatID]
	if !ok || !now.Before(until) {
		return time.Time{}, false
	}
	return until, true
}

func matchesHushPhrase(text string) bool {
	for _, kw := range hushKeywords {
		if strings.Contains(text, kw) {
			return true
		}
	}
	return false
}

func targetsBot(message *platform.Message) bool {
	if message == nil {
		return false
	}
	if message.ReplyTo == nil && len(message.Mentions) == 0 {
		return false
	}
	botID := Bot.Identity().ID
	if message.ReplyTo != nil && message.ReplyTo.Sender.ID == botID {
		return true
	}
	for _, mention := range message.Mentions {
		if mention.ID == botID {
			return true
		}
	}
	return false
}

// IsHushed reports whether chatID is currently silenced by @bot 闭嘴.
func IsHushed(chatID string) bool {
	_, hushed := hushUntil(chatID)
	return hushed
}

// handleHush processes @bot hush/unhush commands and reports (hushed, toggled).
// When toggled is true, the message itself was a hush/unhush command and should
// not be learned. When hushed is true and toggled is false, outgoing replies are
// suppressed while learning may still silently observe the message.
func handleHush(ctx context.Context, message *platform.Message) (hushed bool, toggled bool) {
	if !isSafeChatID(message.Chat.ID) {
		return false, false
	}
	if targetsBot(message) {
		dir := hushDir
		path := filepath.Join(dir, message.Chat.ID)
		if matchesHushPhrase(message.Text) {
			if err := os.WriteFile(path, nil, 0644); err == nil {
				now := time.Now()
				hushMu.Lock()
				snap := hushSnap.Load()
				var next map[string]time.Time
				if snap != nil && snap.dir == dir {
					next = maps.Clone(snap.expiresAt)
				} else {
					next = loadHushSnapshotLocked(dir, now).expiresAt
				}
				if next == nil {
					next = make(map[string]time.Time)
				}
				next[message.Chat.ID] = now.Add(hushDuration)
				hushSnap.Store(&hushSnapshot{dir: dir, lastSync: now.UnixNano(), expiresAt: next})
				hushMu.Unlock()
				replyText(ctx, message, "😭")
			} else {
				log.Printf("hush: %v", err)
				replyText(ctx, message, "不要！")
			}
			return true, true
		}

		if strings.Contains(message.Text, "说话") {
			if err := os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
				now := time.Now()
				hushMu.Lock()
				if snap := hushSnap.Load(); snap != nil && snap.dir == dir {
					next := maps.Clone(snap.expiresAt)
					delete(next, message.Chat.ID)
					hushSnap.Store(&hushSnapshot{dir: dir, lastSync: now.UnixNano(), expiresAt: next})
				}
				hushMu.Unlock()
				replyText(ctx, message, "好耶！")
			} else {
				log.Printf("unhush: %v", err)
				replyText(ctx, message, "不要！")
			}
			return true, true
		}
	}

	_, active := hushUntil(message.Chat.ID)
	return active, false
}

func Hush(ctx context.Context, message *platform.Message) bool {
	hushed, _ := handleHush(ctx, message)
	return hushed
}
