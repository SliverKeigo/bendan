package commands

import (
	"context"
	"log"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxyazi/bendan/commands/yes"
	"github.com/sxyazi/bendan/platform"
	"github.com/sxyazi/bendan/utils"
)

var Bot platform.Bot
var startedAt = time.Now()

const automaticReplyCooldown = 5 * time.Second
const messageDeduplicationWindow = 10 * time.Minute

var automaticReplySleep = time.Sleep
var automaticReplyDelay = func() time.Duration {
	return 500*time.Millisecond + time.Duration(rand.IntN(701))*time.Millisecond
}

func automaticReplyDelayEnabled() bool {
	enabled, err := strconv.ParseBool(utils.Config("automatic_reply_delay"))
	return err == nil && enabled
}

type automaticReplyStateKey struct{}

type automaticReplyContext struct {
	context.Context
	message *platform.Message
	handler string
}

func (c *automaticReplyContext) Value(key any) any {
	if _, ok := key.(automaticReplyStateKey); ok {
		return c
	}
	return c.Context.Value(key)
}

func automaticReplyState(ctx context.Context) *automaticReplyContext {
	state, _ := ctx.Value(automaticReplyStateKey{}).(*automaticReplyContext)
	return state
}

type ttlKey struct {
	a, b string
}

type ttlEntry struct {
	key    ttlKey
	seenAt time.Time
}

// ttlSet maintains a bounded, O(1)-amortized FIFO-expiring set of timestamped keys.
type ttlSet struct {
	entries map[ttlKey]time.Time
	queue   []ttlEntry
	head    int
}

func newTTLSet() ttlSet {
	return ttlSet{entries: make(map[ttlKey]time.Time)}
}

func (s *ttlSet) evict(now time.Time, window time.Duration) {
	for s.head < len(s.queue) && now.Sub(s.queue[s.head].seenAt) >= window {
		item := s.queue[s.head]
		s.head++
		if current, ok := s.entries[item.key]; ok && current.Equal(item.seenAt) {
			delete(s.entries, item.key)
		}
	}
	if s.head > 64 && s.head*2 >= len(s.queue) {
		n := copy(s.queue, s.queue[s.head:])
		clear(s.queue[n:])
		s.queue = s.queue[:n]
		s.head = 0
	}
}

func (s *ttlSet) checkAndMark(key ttlKey, now time.Time, window time.Duration) bool {
	s.evict(now, window)
	if seenAt, ok := s.entries[key]; ok && now.Sub(seenAt) < window {
		return false
	}
	s.entries[key] = now
	s.queue = append(s.queue, ttlEntry{key: key, seenAt: now})
	return true
}

var messageGuards = struct {
	sync.Mutex
	automaticReplies ttlSet
	messages         ttlSet
}{
	automaticReplies: newTTLSet(),
	messages:         newTTLSet(),
}

type namedHandler struct {
	name   string
	handle func(context.Context, *platform.Message) bool
}

var directHandlers = []namedHandler{
	{name: "whoami", handle: Whoami},
	{name: "status", handle: Status},
	{name: "actions", handle: Actions},
	{name: "learn", handle: LearnCommand},
	{name: "eval", handle: Eval},
	{name: "me", handle: Me},
	{name: "dontworry", handle: Dontworry},
	{name: "call", handle: Call},
}

var automaticHandlers = []namedHandler{
	{name: "mark", handle: Mark},
	{name: "yes_right", handle: YesRight},
	{name: "yes_is", handle: YesIs},
	{name: "yes_can", handle: YesCan},
	{name: "yes_look", handle: YesLook},
}

// Handle dispatches a platform-neutral message to the first matching command.
func Handle(ctx context.Context, message *platform.Message) {
	if message == nil || message.IsBot || !acceptMessage(message) {
		return
	}
	if HushStatus(ctx, message) {
		log.Printf("command handled sender=%q chat=%q handler=hush_status", message.Sender.ID, message.Chat.ID)
		return
	}
	if hushed, toggled := handleHush(ctx, message); hushed {
		if toggled {
			log.Printf("command handled sender=%q chat=%q handler=hush", message.Sender.ID, message.Chat.ID)
			return
		}
		// While hushed, Bendan stays silent but keeps learning from normal group chat.
		observeLearningSilently(ctx, message)
		return
	}
	for _, handler := range directHandlers {
		if handler.handle(ctx, message) {
			log.Printf("command handled sender=%q chat=%q handler=%s", message.Sender.ID, message.Chat.ID, handler.name)
			return
		}
	}

	learningObs, repeated := observeAndMaybeRepeatLearning(ctx, message)
	if repeated {
		return
	}

	hints := yes.ScanHints(message.Text)
	hasChoice := hints&yes.HintOr != 0 && strings.Contains(message.Text, "还是")
	markCandidate := isMarkLead(message.Text)

	if !hasChoice && (markCandidate || hints&(yes.HintRight|yes.HintIs|yes.HintCan|yes.HintLook) != 0) {
		autoCtx := &automaticReplyContext{Context: ctx, message: message}
		for _, handler := range automaticHandlers {
			switch handler.name {
			case "mark":
				if !markCandidate {
					continue
				}
			case "yes_right":
				if hints&yes.HintRight == 0 {
					continue
				}
			case "yes_is":
				if hints&yes.HintIs == 0 {
					continue
				}
			case "yes_can":
				if hints&yes.HintCan == 0 {
					continue
				}
			case "yes_look":
				if hints&yes.HintLook == 0 {
					continue
				}
			}
			autoCtx.handler = handler.name
			if handler.handle(autoCtx, message) {
				log.Printf("automatic reply handled sender=%q chat=%q handler=%s", message.Sender.ID, message.Chat.ID, handler.name)
				return
			}
		}
	}

	if learningObs != nil {
		replyLearningFallback(ctx, message, learningObs)
	}
}

func acceptMessage(message *platform.Message) bool {
	if message.ID == "" {
		return true
	}
	now := time.Now()
	key := ttlKey{a: message.Chat.ID, b: message.ID}
	messageGuards.Lock()
	accepted := messageGuards.messages.checkAndMark(key, now, messageDeduplicationWindow)
	messageGuards.Unlock()
	return accepted
}

func canSend(ctx context.Context, chat platform.Chat, sender platform.User) bool {
	if automaticReplyState(ctx) == nil {
		return true
	}
	now := time.Now()
	key := ttlKey{a: chat.ID, b: sender.ID}
	messageGuards.Lock()
	allowed := messageGuards.automaticReplies.checkAndMark(key, now, automaticReplyCooldown)
	messageGuards.Unlock()
	return allowed
}

func prepareSend(ctx context.Context, chat platform.Chat, sender platform.User) bool {
	if !canSend(ctx, chat, sender) {
		return false
	}
	if automaticReplyState(ctx) != nil && automaticReplyDelayEnabled() {
		automaticReplySleep(automaticReplyDelay())
	}
	return true
}

func resetMessageGuards(t interface{ Cleanup(func()) }) {
	messageGuards.Lock()
	previousAutomaticReplies := messageGuards.automaticReplies
	previousMessages := messageGuards.messages
	messageGuards.automaticReplies = newTTLSet()
	messageGuards.messages = newTTLSet()
	messageGuards.Unlock()
	t.Cleanup(func() {
		messageGuards.Lock()
		messageGuards.automaticReplies = previousAutomaticReplies
		messageGuards.messages = previousMessages
		messageGuards.Unlock()
	})
}

func sendText(ctx context.Context, chat platform.Chat, text string) *platform.Message {
	state := automaticReplyState(ctx)
	if state != nil && state.message != nil && !prepareSend(ctx, chat, state.message.Sender) {
		return nil
	}
	message, err := Bot.SendText(ctx, chat, text)
	if err != nil {
		log.Printf("send text: %v", err)
		return nil
	}
	if state != nil && state.message != nil {
		recordAutomaticReply(state, text, "send")
	}
	return message
}

func replyText(ctx context.Context, message *platform.Message, text string) *platform.Message {
	chat := message.Chat
	sender := message.Sender
	state := automaticReplyState(ctx)
	if state != nil && state.message != nil {
		chat = state.message.Chat
		sender = state.message.Sender
	}
	if !prepareSend(ctx, chat, sender) {
		return nil
	}
	sent, err := Bot.ReplyText(ctx, message, text)
	if err != nil {
		log.Printf("reply text: %v", err)
		return nil
	}
	if state != nil && state.message != nil {
		recordAutomaticReply(state, text, "reply")
	}
	return sent
}
