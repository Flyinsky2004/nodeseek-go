package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Telegram Bot API 响应结构
type tgUpdatesResp struct {
	OK          bool       `json:"ok"`
	Result      []tgUpdate `json:"result"`
	Description string     `json:"description"`
}

type tgUpdate struct {
	UpdateID      int              `json:"update_id"`
	Message       *tgMessage       `json:"message"`
	CallbackQuery *tgCallbackQuery `json:"callback_query"`
}

type tgMessage struct {
	MessageID int     `json:"message_id"`
	Chat      tgChat  `json:"chat"`
	From      *tgUser `json:"from"`
	Text      string  `json:"text"`
}

type tgChat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

type tgUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	From    tgUser     `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type tgAPIResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
	ErrorCode   int             `json:"error_code"`
}

type telegramAPIError struct {
	Code        int
	Description string
}

func (e *telegramAPIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("Telegram API 错误 %d: %s", e.Code, e.Description)
	}
	return "Telegram API 错误: " + e.Description
}

var (
	// Overridable in tests so no real Telegram API is contacted.
	telegramAPIBase    = "https://api.telegram.org"
	telegramCallClient = &http.Client{Timeout: 15 * time.Second}
	telegramPollClient = &http.Client{Timeout: 35 * time.Second}
)

var htmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
)

// escapeHTML escapes dynamic text before embedding it in Telegram HTML.
func escapeHTML(s string) string {
	return htmlEscaper.Replace(s)
}

func telegramAPIURL(method string) string {
	configMu.RLock()
	token := config.Telegram.Token
	configMu.RUnlock()
	return telegramAPIBase + "/bot" + token + "/" + method
}

// callTelegram performs a Bot API call and returns the raw result.
func callTelegram(method string, payload any) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化 Telegram 请求失败: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, telegramAPIURL(method), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("创建 Telegram 请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := telegramCallClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 Telegram API 失败: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 Telegram API 响应失败: %w", err)
	}
	var envelope tgAPIResponse
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("解析 Telegram API 响应失败 (HTTP %d): %w", resp.StatusCode, err)
	}
	if !envelope.OK {
		return nil, &telegramAPIError{Code: envelope.ErrorCode, Description: envelope.Description}
	}
	return envelope.Result, nil
}

// sendTelegramMessage 向指定 chat 发送 Telegram 消息
func sendTelegramMessage(chatID int64, text string) error {
	_, err := callTelegram("sendMessage", telegramMessagePayload(chatID, text, nil))
	return err
}

func telegramMessagePayload(chatID int64, text string, kb *inlineKeyboardMarkup) map[string]any {
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if kb != nil {
		payload["reply_markup"] = kb
	}
	return payload
}

// sendTelegramMenuMessage sends a message with an inline keyboard and returns
// its message_id so subsequent interactions can edit the same bubble.
func sendTelegramMenuMessage(chatID int64, text string, kb *inlineKeyboardMarkup) (int, error) {
	raw, err := callTelegram("sendMessage", telegramMessagePayload(chatID, text, kb))
	if err != nil {
		return 0, err
	}
	var msg tgMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return 0, fmt.Errorf("解析 sendMessage 响应失败: %w", err)
	}
	if msg.MessageID == 0 {
		return 0, fmt.Errorf("Telegram 未返回 message_id")
	}
	return msg.MessageID, nil
}

// editTelegramMessage edits an existing menu bubble in place.
func editTelegramMessage(chatID int64, messageID int, text string, kb *inlineKeyboardMarkup) error {
	payload := telegramMessagePayload(chatID, text, kb)
	payload["message_id"] = messageID
	_, err := callTelegram("editMessageText", payload)
	return err
}

// answerCallbackQuery must be called for every callback button press.
func answerCallbackQuery(id, text string, alert bool) error {
	payload := map[string]any{"callback_query_id": id}
	if text != "" {
		payload["text"] = text
	}
	if alert {
		payload["show_alert"] = true
	}
	_, err := callTelegram("answerCallbackQuery", payload)
	return err
}

func telegramErrorDescription(err error) string {
	var apiErr *telegramAPIError
	if errors.As(err, &apiErr) {
		return strings.ToLower(apiErr.Description)
	}
	return ""
}

func isMessageNotModified(err error) bool {
	return strings.Contains(telegramErrorDescription(err), "message is not modified")
}

func isMessageNotFound(err error) bool {
	d := telegramErrorDescription(err)
	return strings.Contains(d, "message to edit not found") ||
		strings.Contains(d, "message can't be edited") ||
		strings.Contains(d, "message is not found")
}

// sendTelegramToAll 向所有配置的 chat 发送消息
func sendTelegramToAll(text string) error {
	configMu.RLock()
	chatIDs := append([]int64(nil), config.Telegram.ChatIDs...)
	configMu.RUnlock()

	var lastErr error
	for _, chatID := range chatIDs {
		if err := sendTelegramMessage(chatID, text); err != nil {
			log.Printf("发送 Telegram 消息到 chat %d 失败: %v", chatID, err)
			lastErr = err
		}
	}
	return lastErr
}

// startTelegramPolling 启动 Telegram 长轮询，接收 Bot 命令和按钮回调
func startTelegramPolling() {
	log.Println("Telegram Bot 命令监听已启动")
	offset := 0

	for {
		updates, newOffset, err := getTelegramUpdates(offset)
		if err != nil {
			log.Printf("获取 Telegram 更新失败: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}
		offset = newOffset
		for _, u := range updates {
			if u.Message != nil {
				handleTelegramMessage(u.Message)
			}
			if u.CallbackQuery != nil {
				handleTelegramCallback(u.CallbackQuery)
			}
		}
	}
}

// getTelegramUpdates 通过长轮询获取新消息
func getTelegramUpdates(offset int) ([]tgUpdate, int, error) {
	q := url.Values{}
	q.Set("offset", strconv.Itoa(offset))
	q.Set("timeout", "30")
	q.Set("allowed_updates", `["message","callback_query"]`)
	apiURL := telegramAPIURL("getUpdates") + "?" + q.Encode()

	resp, err := telegramPollClient.Get(apiURL)
	if err != nil {
		return nil, offset, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, offset, fmt.Errorf("读取响应失败: %w", err)
	}
	var result tgUpdatesResp
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, offset, fmt.Errorf("解析响应失败: %w", err)
	}
	if !result.OK {
		return nil, offset, fmt.Errorf("Telegram API 返回 ok=false: %s", result.Description)
	}

	newOffset := offset
	for _, u := range result.Result {
		newOffset = max(newOffset, u.UpdateID+1)
	}
	return result.Result, newOffset, nil
}

// splitCommand splits "/add@bot ns foo" into ("/add", "ns foo").
func splitCommand(text string) (cmd, rest string) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return "", ""
	}
	first := fields[0]
	if i := strings.IndexByte(first, '@'); i >= 0 {
		first = first[:i]
	}
	rest = strings.TrimSpace(text[len(fields[0]):])
	return first, rest
}

// handleTelegramMessage 处理来自 Bot 的普通消息（命令或关键词输入）。
func handleTelegramMessage(msg *tgMessage) {
	if msg == nil {
		return
	}
	if !isAllowedChat(msg.Chat.ID) {
		log.Printf("忽略来自未授权 chat %d 的消息", msg.Chat.ID)
		return
	}
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return
	}

	if !strings.HasPrefix(text, "/") {
		handlePendingInput(msg)
		return
	}

	cmd, rest := splitCommand(text)
	switch cmd {
	case "/start", "/menu":
		clearPendingInput(msg.Chat.ID)
		text, kb := renderHomePage()
		editMenuByID(msg.Chat.ID, 0, text, kb)
		return
	case "/cancel":
		if p := peekPendingInput(msg.Chat.ID); p != nil && msg.From != nil && msg.From.ID == p.userID {
			clearPendingInput(msg.Chat.ID)
			editMenuByID(msg.Chat.ID, p.messageID, "已取消操作。", backKeyboard())
			return
		}
	}

	// State-changing legacy commands must pass the same sender check as the
	// menu buttons; read-only commands keep the original chat whitelist.
	userID := int64(0)
	if msg.From != nil {
		userID = msg.From.ID
	}
	if commandRequiresManage(cmd, rest) && !canManageBot(msg.Chat.ID, msg.Chat.Type, userID) {
		if err := sendTelegramMessage(msg.Chat.ID, "⛔ 无权限执行此操作。群聊中请由管理员在私聊或通过 <code>telegram.admin_user_ids</code> 操作。"); err != nil {
			log.Printf("发送 Telegram 权限提示失败: %v", err)
		}
		return
	}

	clearPendingInput(msg.Chat.ID)
	reply := dispatchCommand(text)
	if reply == "" {
		return
	}
	if err := sendTelegramMessage(msg.Chat.ID, reply); err != nil {
		log.Printf("发送 Telegram 回复失败: %v", err)
	}
}

// commandRequiresManage reports whether a legacy command mutates config.
func commandRequiresManage(cmd, rest string) bool {
	switch cmd {
	case "/add", "/del", "/remove":
		return true
	case "/email":
		switch strings.ToLower(strings.TrimSpace(rest)) {
		case "on", "off":
			return true
		}
	}
	return false
}

// handleTelegramCommand 保留旧入口名称，便于兼容。
func handleTelegramCommand(msg *tgMessage) {
	handleTelegramMessage(msg)
}

// dispatchCommand 解析并执行命令，返回回复文本
func dispatchCommand(text string) string {
	cmd, rest := splitCommand(text)

	switch cmd {
	case "/help", "/start", "/menu":
		return helpText()

	case "/keywords":
		kws := keywordSnapshot()
		if len(kws) == 0 {
			return "📋 当前没有设置任何关键词"
		}
		lines := make([]string, len(kws))
		for i, kw := range kws {
			lines[i] = fmt.Sprintf("%d. [%s] %s", i+1, escapeHTML(sourceLabel(kw.Source)), escapeHTML(kw.Text))
		}
		return "📋 <b>当前关键词列表:</b>\n" + strings.Join(lines, "\n")

	case "/add":
		source, keyword := parseKeywordArgs(rest, getFeeds())
		if keyword == "" {
			return "❌ 请提供关键词，例如: /add ns 搬瓦工 或 /add 关键词(监听所有)"
		}
		return addKeywordReply(source, keyword, keyword, "命令")

	case "/del", "/remove":
		source, keyword := parseKeywordArgs(rest, getFeeds())
		if keyword == "" {
			return "❌ 请提供关键词，例如: /del ns 搬瓦工 或 /del 关键词"
		}
		removed, err := deleteKeyword(source, keyword)
		if err != nil {
			return fmt.Sprintf("❌ 删除关键词失败: %s", escapeHTML(err.Error()))
		}
		if !removed {
			return fmt.Sprintf("⚠️ 关键词 <b>%s</b> 不存在", escapeHTML(keyword))
		}
		log.Printf("Telegram 命令: 删除关键词 [%s] %s", source, keyword)
		return fmt.Sprintf("✅ 已删除关键词: <b>%s</b>", escapeHTML(keyword))

	case "/email":
		action := strings.ToLower(strings.TrimSpace(rest))
		switch action {
		case "on", "off":
			disabled := action == "off"
			label, icon := "开启", "✅"
			if disabled {
				label, icon = "关闭", "🔕"
			}
			if err := setEmailDisabled(disabled); err != nil {
				return "✅ 邮件通知已" + label + "，但保存配置失败: " + escapeHTML(err.Error())
			}
			log.Printf("Telegram 命令: %s邮件通知", label)
			return icon + " 邮件通知已" + label
		case "":
			configMu.RLock()
			disabled := config.Email.Disabled
			configMu.RUnlock()
			if disabled {
				return "🔕 邮件通知当前已关闭\n\n使用 /email on 开启"
			}
			return "✅ 邮件通知当前已开启\n\n使用 /email off 关闭"
		default:
			return "❌ 用法: /email on 或 /email off"
		}

	case "/status":
		feeds := getFeeds()
		configMu.RLock()
		kwCount := len(config.Keywords)
		emailDisabled := config.Email.Disabled
		configMu.RUnlock()
		return statusText(feeds, kwCount, emailDisabled, "")

	case "/version":
		return versionText()

	case "/update":
		return "🔄 请使用 /menu → <b>检查更新</b>。\n安装新版本前需要在菜单中再次确认。"

	case "/cancel":
		return "没有待取消的操作。"

	default:
		return ""
	}
}

func keywordSnapshot() KeywordList {
	configMu.RLock()
	defer configMu.RUnlock()
	return slices.Clone(config.Keywords)
}

func addKeywordReply(source, keyword, display, origin string) string {
	added, err := addKeyword(source, keyword)
	srcLabel := sourceLabel(source)
	entry := fmt.Sprintf("[%s] <b>%s</b>", escapeHTML(srcLabel), escapeHTML(display))
	switch {
	case err != nil && added:
		return "✅ 已添加关键词 " + entry + "，但保存配置失败: " + escapeHTML(err.Error())
	case err != nil:
		return "❌ 添加关键词失败: " + escapeHTML(err.Error())
	case !added:
		return "⚠️ 关键词 " + entry + " 已存在"
	default:
		log.Printf("Telegram %s: 添加关键词 [%s] %s", origin, srcLabel, keyword)
		return "✅ 已添加关键词: " + entry
	}
}

// parseKeywordArgs parses "ns keyword" / "all keyword" / "keyword".
func parseKeywordArgs(rest string, feeds []RSSFeed) (source, keyword string) {
	args := strings.Fields(rest)
	if len(args) == 0 {
		return "", ""
	}
	if len(args) >= 2 {
		for _, f := range feeds {
			if args[0] == f.ID {
				return f.ID, strings.Join(args[1:], " ")
			}
		}
		if args[0] == "all" {
			return "", strings.Join(args[1:], " ")
		}
	}
	return "", strings.Join(args, " ")
}

// addKeyword adds a keyword and persists the config. It returns added=false
// when the keyword already exists.
func addKeyword(source, keyword string) (bool, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return false, fmt.Errorf("关键词为空")
	}
	kw := Keyword{Text: keyword, Source: source}
	configMu.Lock()
	if slices.Contains(config.Keywords, kw) {
		configMu.Unlock()
		return false, nil
	}
	config.Keywords = append(config.Keywords, kw)
	configMu.Unlock()
	return true, saveConfig()
}

// deleteKeyword removes an exact keyword/source pair.
func deleteKeyword(source, keyword string) (bool, error) {
	_, removed, err := removeKeyword(func(kw Keyword) bool {
		return kw.Text == keyword && kw.Source == source
	})
	return removed, err
}

// removeKeyword deletes the first match and persists the new list.
func removeKeyword(match func(Keyword) bool) (Keyword, bool, error) {
	configMu.Lock()
	for i, kw := range config.Keywords {
		if match(kw) {
			newKws := make(KeywordList, 0, len(config.Keywords)-1)
			newKws = append(newKws, config.Keywords[:i]...)
			config.Keywords = append(newKws, config.Keywords[i+1:]...)
			configMu.Unlock()
			return kw, true, saveConfig()
		}
	}
	configMu.Unlock()
	return Keyword{}, false, nil
}

// setEmailDisabled toggles the email notification switch and persists it.
func setEmailDisabled(disabled bool) error {
	configMu.Lock()
	config.Email.Disabled = disabled
	configMu.Unlock()
	return saveConfig()
}

func helpText() string {
	return "🤖 <b>可用命令:</b>\n\n" +
		"/start 或 /menu — 打开按钮菜单\n" +
		"/keywords — 查看关键词列表\n" +
		"/add [ns|ld|all] &lt;关键词&gt; — 添加关键词\n" +
		"/del [ns|ld|all] &lt;关键词&gt; — 删除关键词\n" +
		"/email on|off — 开启/关闭邮件通知\n" +
		"/status — 查看运行状态\n" +
		"/version — 查看版本\n" +
		"/update — 查看更新入口\n" +
		"/help — 显示帮助\n\n" +
		"💡 菜单中的状态、关键词、邮件开关、版本和更新都可以在同一个气泡内操作。"
}

func versionText() string {
	return fmt.Sprintf(
		"🏷 <b>版本信息</b>\n\n"+
			"版本: <code>%s</code>\n"+
			"提交: <code>%s</code>\n"+
			"构建时间: <code>%s</code>\n"+
			"更新仓库: <code>%s</code>",
		escapeHTML(version),
		escapeHTML(shortCommit()),
		escapeHTML(buildTime),
		escapeHTML(updateRepo),
	)
}
