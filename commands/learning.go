package commands

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/sxyazi/bendan/learning"
	"github.com/sxyazi/bendan/platform"
)

var learningEngine atomic.Pointer[learning.Engine]

// SetLearningEngine attaches or clears the active group chat learning engine.
func SetLearningEngine(engine *learning.Engine) {
	learningEngine.Store(engine)
}

// LearningEngine returns the active group chat learning engine, if configured.
func LearningEngine() *learning.Engine {
	return learningEngine.Load()
}

func isGroupManager(message *platform.Message) bool {
	if message == nil {
		return false
	}
	if isAdministrator(message) {
		return true
	}
	return message.Sender.Role == "owner" || message.Sender.Role == "admin"
}

func matchesAnyPhrase(text string, phrases []string) bool {
	for _, p := range phrases {
		if strings.Contains(text, p) {
			return true
		}
	}
	return false
}

var (
	learnEnablePhrases  = []string{"开启学习", "学说话", "快学"}
	learnDisablePhrases = []string{"关闭学习", "别学"}
	learnBanPhrases     = []string{"不可以", "达咩", "不能说这"}
)

// LearnCommand handles //learn on|off|status|ban|unban|config as well as optional
// @bot 开启学习 / 关闭学习 / 不可以 / 达咩 management triggers.
func LearnCommand(ctx context.Context, message *platform.Message) bool {
	engine := learningEngine.Load()
	text := strings.TrimSpace(message.Text)

	if strings.HasPrefix(text, "//learn") {
		fields := strings.Fields(text)
		if len(fields) == 0 || fields[0] != "//learn" {
			return false
		}
		if engine == nil {
			replyText(ctx, message, "群聊学习未启用（请配置 BENDAN_DATABASE_URL）")
			return true
		}
		return handleLearnSlashCommand(ctx, engine, message, fields[1:])
	}

	// Optional natural @bot triggers in group chats (deliberately excludes "闭嘴", owned by Hush).
	if engine == nil || message.Chat.Kind != "group" || !targetsBot(message) {
		return false
	}

	switch {
	case matchesAnyPhrase(text, learnEnablePhrases):
		if !isGroupManager(message) {
			replyText(ctx, message, learning.NoPermissionWords[rand.IntN(len(learning.NoPermissionWords))])
			return true
		}
		if err := engine.SetGroupEnable(ctx, message.Chat.ID, true); err != nil {
			replyText(ctx, message, "开启本群学习失败："+err.Error())
		} else {
			replyText(ctx, message, learning.EnableWords[rand.IntN(len(learning.EnableWords))])
		}
		return true

	case matchesAnyPhrase(text, learnDisablePhrases):
		if !isGroupManager(message) {
			replyText(ctx, message, learning.NoPermissionWords[rand.IntN(len(learning.NoPermissionWords))])
			return true
		}
		if err := engine.SetGroupEnable(ctx, message.Chat.ID, false); err != nil {
			replyText(ctx, message, "关闭本群学习失败："+err.Error())
		} else {
			replyText(ctx, message, learning.DisableWords[rand.IntN(len(learning.DisableWords))])
		}
		return true

	case matchesAnyPhrase(text, learnBanPhrases):
		if !isGroupManager(message) {
			replyText(ctx, message, learning.NoPermissionWords[rand.IntN(len(learning.NoPermissionWords))])
			return true
		}
		replyMsgID := ""
		if message.ReplyTo != nil {
			replyMsgID = message.ReplyTo.ID
		}
		keywords, targetMsgID, globalPromoted, found, err := engine.BanFromMessage(ctx, message.Chat.ID, Bot.Identity().ID, replyMsgID)
		if err != nil {
			replyText(ctx, message, "禁用失败："+err.Error())
			return true
		}
		if !found {
			replyText(ctx, message, learning.DoubtWords[rand.IntN(len(learning.DoubtWords))])
			return true
		}
		if targetMsgID != "" {
			if deleter, ok := Bot.(platform.MessageDeleter); ok {
				if err := deleter.DeleteMessage(ctx, targetMsgID); err != nil {
					log.Printf("learning delete_msg failed message_id=%s error=%v", targetMsgID, err)
				}
			}
		}
		scope := "本群"
		if globalPromoted {
			scope = "全局"
		}
		log.Printf("learning banned keywords=%q group=%s scope=%s", keywords, message.Chat.ID, scope)
		replyText(ctx, message, learning.SorryWords[rand.IntN(len(learning.SorryWords))])
		return true
	}

	return false
}

func handleLearnSlashCommand(ctx context.Context, engine *learning.Engine, message *platform.Message, args []string) bool {
	if message.Chat.Kind != "group" && (len(args) == 0 || args[0] != "status") {
		replyText(ctx, message, "群聊学习管理指令请在群聊中使用")
		return true
	}

	sub := "status"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}

	switch sub {
	case "status":
		if !isGroupManager(message) {
			return true
		}
		globalCfg := engine.GlobalConfig()
		stats, _ := engine.Stats(ctx)
		if message.Chat.Kind == "group" {
			grpCfg := engine.GroupConfig(ctx, message.Chat.ID)
			gStats, _ := engine.Store().GroupStats(ctx, message.Chat.ID)
			replyText(ctx, message, fmt.Sprintf(
				"群聊学习状态\n全局开关：%s | 本群开关：%s\n回复阈值：%d | 复读阈值：%d | 主动发言：%s\n本群数据：消息 %d / 已学回复 %d / 禁用词 %d\n全库数据：上文 %d / 回复 %d / 缓存表情包 %d",
				onOffCN(globalCfg.TotalEnable), onOffCN(grpCfg.Enable),
				grpCfg.AnswerThreshold, grpCfg.RepeatThreshold, onOffCN(grpCfg.SpeakEnable),
				gStats.Messages, gStats.Answers, gStats.Blacklist,
				stats.Contexts, stats.Answers, stats.CachedMedia,
			))
		} else {
			replyText(ctx, message, fmt.Sprintf(
				"群聊学习全局状态\n全局开关：%s\n全库数据：消息 %d / 上文 %d / 回复 %d / 禁用词 %d / 缓存表情包 %d",
				onOffCN(globalCfg.TotalEnable),
				stats.Messages, stats.Contexts, stats.Answers, stats.Blacklist, stats.CachedMedia,
			))
		}
		return true

	case "on", "off":
		if !isGroupManager(message) {
			replyText(ctx, message, "仅管理员或群主可开关本群学习功能")
			return true
		}
		enable := sub == "on"
		if err := engine.SetGroupEnable(ctx, message.Chat.ID, enable); err != nil {
			replyText(ctx, message, "保存本群学习开关失败："+err.Error())
			return true
		}
		if enable {
			replyText(ctx, message, "已开启本群聊天学习与自动回复")
		} else {
			replyText(ctx, message, "已关闭本群聊天学习与自动回复")
		}
		return true

	case "ban":
		if !isGroupManager(message) {
			replyText(ctx, message, "仅管理员或群主可禁用学习语录")
			return true
		}
		if len(args) >= 2 {
			kw := strings.TrimSpace(strings.Join(args[1:], " "))
			globalPromoted, err := engine.BanKeyword(ctx, kw, message.Chat.ID, false)
			if err != nil {
				replyText(ctx, message, "禁用失败："+err.Error())
				return true
			}
			if globalPromoted {
				replyText(ctx, message, fmt.Sprintf("已全局禁用关键词「%s」并清理对应学习记录", kw))
			} else {
				replyText(ctx, message, fmt.Sprintf("已在本群禁用关键词「%s」并清理对应学习记录", kw))
			}
			return true
		}
		replyMsgID := ""
		if message.ReplyTo != nil {
			replyMsgID = message.ReplyTo.ID
		}
		keywords, targetMsgID, globalPromoted, found, err := engine.BanFromMessage(ctx, message.Chat.ID, Bot.Identity().ID, replyMsgID)
		if err != nil {
			replyText(ctx, message, "禁用失败："+err.Error())
			return true
		}
		if !found {
			replyText(ctx, message, "未找到可禁用的机器人发言（请回复机器人消息，或使用 //learn ban <关键词>）")
			return true
		}
		if targetMsgID != "" {
			if deleter, ok := Bot.(platform.MessageDeleter); ok {
				_ = deleter.DeleteMessage(ctx, targetMsgID)
			}
		}
		if globalPromoted {
			replyText(ctx, message, fmt.Sprintf("已全局禁用「%s」并尝试撤回原消息", keywords))
		} else {
			replyText(ctx, message, fmt.Sprintf("已在本群禁用「%s」并尝试撤回原消息", keywords))
		}
		return true

	case "unban":
		if !isGroupManager(message) {
			replyText(ctx, message, "仅管理员或群主可解除禁用")
			return true
		}
		if len(args) < 2 {
			replyText(ctx, message, "用法：//learn unban <关键词>")
			return true
		}
		kw := strings.TrimSpace(strings.Join(args[1:], " "))
		removed, err := engine.UnbanKeyword(ctx, kw)
		if err != nil {
			replyText(ctx, message, "解除禁用失败："+err.Error())
			return true
		}
		if !removed {
			replyText(ctx, message, fmt.Sprintf("黑名单中未找到「%s」", kw))
			return true
		}
		replyText(ctx, message, fmt.Sprintf("已解除「%s」的禁用限制", kw))
		return true

	case "config":
		if !isGroupManager(message) {
			replyText(ctx, message, "仅管理员或群主可查看或修改本群学习配置")
			return true
		}
		return handleLearnConfigCommand(ctx, engine, message, args[1:])

	default:
		replyText(ctx, message, "用法：//learn status | on | off | ban [关键词] | unban <关键词> | config [配置项 值]")
		return true
	}
}

func handleLearnConfigCommand(ctx context.Context, engine *learning.Engine, message *platform.Message, args []string) bool {
	cfg := engine.GroupConfig(ctx, message.Chat.ID)
	if len(args) == 0 {
		replyText(ctx, message, fmt.Sprintf(
			"本群学习配置\n开关：%s\n回复阈值：%d | 复读阈值：%d | 打断复读概率：%.0f%%\n主动发言：%s | 主动发言阈值：%d | 最小间隔：%d秒\n本群屏蔽词：%d 个 | 本群屏蔽用户：%d 人\n修改示例：//learn config answer_threshold 4",
			onOffCN(cfg.Enable), cfg.AnswerThreshold, cfg.RepeatThreshold, cfg.BreakProbability*100,
			onOffCN(cfg.SpeakEnable), cfg.SpeakThreshold, cfg.SpeakMinInterval,
			len(cfg.BanWords), len(cfg.BanUsers),
		))
		return true
	}
	if len(args) < 2 {
		replyText(ctx, message, "用法：//learn config <answer_threshold|repeat_threshold|break_probability|speak|speak_threshold|speak_min_interval|add_ban_word|del_ban_word|add_ban_user|del_ban_user> <值>")
		return true
	}

	key := strings.ToLower(args[0])
	val := strings.TrimSpace(strings.Join(args[1:], " "))
	switch key {
	case "answer_threshold":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 || n > 20 {
			replyText(ctx, message, "回复阈值必须是 1~20 的整数")
			return true
		}
		cfg.AnswerThreshold = n
	case "repeat_threshold":
		n, err := strconv.Atoi(val)
		if err != nil || n < 2 || n > 20 {
			replyText(ctx, message, "复读阈值必须是 2~20 的整数")
			return true
		}
		cfg.RepeatThreshold = n
	case "break_probability":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil || f < 0 || f > 1 {
			replyText(ctx, message, "打断复读概率必须是 0~1 的小数（如 0.25）")
			return true
		}
		cfg.BreakProbability = f
	case "speak":
		b, err := parseToggle(val)
		if err != nil {
			replyText(ctx, message, "主动发言开关请填 on 或 off")
			return true
		}
		cfg.SpeakEnable = b
	case "speak_threshold":
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 || n > 100 {
			replyText(ctx, message, "主动发言阈值必须是 1~100 的整数")
			return true
		}
		cfg.SpeakThreshold = n
	case "speak_min_interval":
		n, err := strconv.Atoi(val)
		if err != nil || n < 60 || n > 86400 {
			replyText(ctx, message, "主动发言最小间隔必须是 60~86400 秒")
			return true
		}
		cfg.SpeakMinInterval = n
	case "add_ban_word":
		if !slices.Contains(cfg.BanWords, val) {
			cfg.BanWords = append(cfg.BanWords, val)
		}
	case "del_ban_word":
		cfg.BanWords = slices.DeleteFunc(cfg.BanWords, func(s string) bool { return s == val })
	case "add_ban_user":
		if !slices.Contains(cfg.BanUsers, val) {
			cfg.BanUsers = append(cfg.BanUsers, val)
		}
	case "del_ban_user":
		cfg.BanUsers = slices.DeleteFunc(cfg.BanUsers, func(s string) bool { return s == val })
	default:
		replyText(ctx, message, "未知配置项："+key)
		return true
	}

	if err := engine.UpdateGroupConfig(ctx, cfg); err != nil {
		replyText(ctx, message, "保存配置失败："+err.Error())
		return true
	}
	replyText(ctx, message, fmt.Sprintf("已更新本群配置 %s = %s 并立即生效", key, val))
	return true
}

func onOffCN(b bool) string {
	if b {
		return "开启"
	}
	return "关闭"
}

func parseToggle(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "true", "1", "开启", "开":
		return true, nil
	case "off", "false", "0", "关闭", "关":
		return false, nil
	default:
		return false, fmt.Errorf("invalid toggle %q", v)
	}
}

// observeLearningSilently records and learns from group messages even while the
// chat is hushed, without emitting any outgoing message.
func observeLearningSilently(ctx context.Context, message *platform.Message) {
	engine := learningEngine.Load()
	if engine == nil || message == nil || message.Chat.Kind != "group" {
		return
	}
	if _, err := engine.Observe(ctx, message, Bot.Identity().ID, false); err != nil {
		log.Printf("learning silent observe failed chat=%q error=%v", message.Chat.ID, err)
	}
}

func observeAndMaybeRepeatLearning(ctx context.Context, message *platform.Message) (*learning.Observation, bool) {
	engine := learningEngine.Load()
	if engine == nil || message == nil || message.Chat.Kind != "group" {
		return nil, false
	}
	botID := Bot.Identity().ID
	obs, err := engine.Observe(ctx, message, botID, targetsBot(message))
	if err != nil {
		log.Printf("learning observe failed chat=%q error=%v", message.Chat.ID, err)
		return nil, false
	}
	if obs == nil || !obs.IsRepeat {
		return obs, false
	}
	reply, handlerName, ok := engine.DecideRepeat(ctx, obs, botID)
	if !ok {
		return obs, false
	}
	return obs, sendLearningCanonical(ctx, engine, message, handlerName, reply)
}

func replyLearningFallback(ctx context.Context, message *platform.Message, obs *learning.Observation) bool {
	engine := learningEngine.Load()
	if engine == nil || obs == nil {
		return false
	}
	reply, ok := engine.DecideReply(ctx, obs)
	if !ok {
		return false
	}
	return sendLearningCanonical(ctx, engine, message, "learning_reply", reply)
}

func sendLearningCanonical(ctx context.Context, engine *learning.Engine, input *platform.Message, handlerName, canonical string) bool {
	autoCtx := &automaticReplyContext{Context: ctx, message: input, handler: handlerName}
	if !prepareSend(autoCtx, input.Chat, input.Sender) {
		return false
	}
	if _, err := engine.SendCanonical(autoCtx, Bot, input.Chat, canonical); err != nil {
		log.Printf("learning send failed chat=%q handler=%s error=%v", input.Chat.ID, handlerName, err)
		return false
	}
	recordAutomaticReply(autoCtx, canonical, "send")
	log.Printf("automatic reply handled sender=%q chat=%q handler=%s", input.Sender.ID, input.Chat.ID, handlerName)
	return true
}
