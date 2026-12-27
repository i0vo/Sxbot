package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/i0vo/Sxbot/internal/store"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func (b *Bot) expireSession(ctx context.Context, s store.Session) {
	if err := b.store.SetSessionActive(ctx, s.UID, false); err != nil {
		return
	}
	notice := `<b>会话有效期到期已结束！谢谢</b>`
	if err := b.sendRichMessage(ctx, s.UID, notice, nil); err != nil {
		b.logFailure("support_timeout_user_notice", err, "user", s.UID)
	}
	if err := b.sendGroupHTML(ctx, s.ThreadID, notice); err != nil {
		b.logFailure("support_timeout_workspace_notice", err, "user", s.UID, "thread", s.ThreadID)
	}
	b.logAction("support_timeout_closed", "user", s.UID, "thread", s.ThreadID)
}

func (b *Bot) forwardUserMessage(ctx context.Context, msg *tgbotapi.Message, entities []richEntity) bool {
	if msg == nil || msg.From == nil || msg.Chat == nil || msg.From.ID == b.ownerID {
		return false
	}
	if err := b.ensureVerification(ctx, msg); err != nil {
		if !errors.Is(err, errVerifyRequired) {
			b.logFailure("verify_before_forward", err, "user", msg.From.ID)
			b.send(msg.Chat.ID, "暂时无法接入客服，请稍后重试。")
		}
		return false
	}
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	session, err := b.store.Session(ctx, int64(msg.From.ID), b.groupID)
	if err == nil && session.Active {
		mode, _ := b.store.SessionMode(ctx)
		if mode == "ten_min" && session.LastAt != nil && time.Since(*session.LastAt) >= sessionTestTTL {
			_ = b.store.SetSessionActive(ctx, int64(msg.From.ID), false)
			session.Active = false
			b.logAction("support_timeout", "user", msg.From.ID, "thread", session.ThreadID)
			notice := `<b>会话有效期到期已结束！谢谢</b>`
			if err := b.sendRichMessage(ctx, msg.Chat.ID, notice, nil); err != nil {
				b.logFailure("support_timeout_user_notice", err, "user", msg.From.ID)
			}
			if err := b.sendGroupHTML(ctx, session.ThreadID, notice); err != nil {
				b.logFailure("support_timeout_workspace_notice", err, "user", msg.From.ID, "thread", session.ThreadID)
			}
		}
	}
	if err == nil && !session.Active {
		mode, _ := b.store.SessionMode(ctx)
		if mode == "permanent" {
			if resumeErr := b.store.SetSessionActive(ctx, int64(msg.From.ID), true); resumeErr != nil {
				return false
			}
			session.Active = true
			b.logAction("support_session_resume", "user", msg.From.ID, "thread", session.ThreadID, "mode", mode)
			_ = b.sendGroupHTML(ctx, session.ThreadID, `<tg-emoji emoji-id="6028346797368283073">✈️</tg-emoji> <b>叮咚！会话已续接！</b>`)
		} else {
			return false
		}
	}
	if err != nil {
		session, err = b.createSupportTopic(ctx, msg.From)
		if err != nil {
			b.log.Error("create support topic", "err", err, "user", msg.From.ID)
			return false
		}
		if err := b.store.SaveSession(ctx, session); err != nil {
			return false
		}
	}
	markup := b.endMarkup(ctx, int64(msg.From.ID))
	if msg.Text != "" {
		if err := b.sendGroupHTMLMarkup(ctx, session.ThreadID, cloneRichText(msg.Text, entities), markup); err != nil {
			b.logFailure("support_forward_user", err, "user", msg.From.ID, "thread", session.ThreadID)
			return false
		}
		b.logAction("support_forward_user", "user", msg.From.ID, "thread", session.ThreadID)
		_ = b.store.TouchSession(ctx, int64(msg.From.ID))
		return true
	}
	ok := b.forwardMessage(ctx, b.groupID, session.ThreadID, msg.Chat.ID, msg.MessageID, markup)
	if !ok {
		b.logAction("support_forward_user_failed", "user", msg.From.ID, "thread", session.ThreadID)
	} else {
		_ = b.store.TouchSession(ctx, int64(msg.From.ID))
	}
	return ok
}

func (b *Bot) startSupport(ctx context.Context, query *tgbotapi.CallbackQuery) {
	if query == nil || query.From == nil || query.Message == nil {
		b.logAction("support_start_invalid")
		return
	}
	msg := &tgbotapi.Message{From: query.From, Chat: query.Message.Chat}
	if err := b.startSupportMessage(ctx, msg); err != nil {
		if errors.Is(err, errVerifyRequired) {
			_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "请先完成验证"))
			return
		}
		b.logFailure("support_start", err, "user", query.From.ID, "chat", query.Message.Chat.ID)
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "客服暂时无法接入,请稍后重试"))
		return
	}
	_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "客服会话已创建"))
}

func (b *Bot) startSupportMessage(ctx context.Context, msg *tgbotapi.Message) error {
	if msg == nil || msg.From == nil {
		return fmt.Errorf("invalid support message")
	}
	if status, err := b.store.UserStatus(ctx, int64(msg.From.ID)); err == nil && status == store.StatusBanned {
		b.logAction("support_blocked", "user", msg.From.ID, "reason", "banned")
		return fmt.Errorf("user banned")
	} else if err != nil {
		b.logFailure("support_status_lookup", err, "user", msg.From.ID)
		return err
	}
	if err := b.ensureVerification(ctx, msg); err != nil {
		return err
	}
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	session, err := b.store.Session(ctx, int64(msg.From.ID), b.groupID)
	b.logAction("support_session_lookup", "user", msg.From.ID, "chat", msg.Chat.ID, "found", err == nil, "err", err)
	resumed := err == nil && session.ThreadID > 0 && !session.Active
	if err != nil || session.ThreadID == 0 {
		b.logAction("support_topic_create", "user", msg.From.ID, "group", b.groupID)
		session, err = b.createSupportTopic(ctx, msg.From)
		if err != nil {
			b.log.Error("create support topic", "err", err)
			_ = b.sendRichMessage(ctx, msg.Chat.ID, `<b>客服暂时无法接入,请稍后重试</b>`, nil)
			return err
		}
		if err := b.store.SaveSession(ctx, session); err != nil {
			b.log.Error("save support session", "err", err)
			var result struct {
				OK bool `json:"ok"`
			}
			_ = b.callAPI(ctx, "deleteForumTopic", map[string]interface{}{"chat_id": session.ChatID, "message_thread_id": session.ThreadID}, &result)
			return err
		}
	} else if resumed {
		b.logAction("support_resume", "user", msg.From.ID, "thread", session.ThreadID)
		if err := b.store.SetSessionActive(ctx, int64(msg.From.ID), true); err != nil {
			b.log.Error("resume support session", "err", err)
			return err
		}
		notice := `<tg-emoji emoji-id="6028346797368283073">✈️</tg-emoji> <b>叮咚！会话已续接！</b>`
		_ = b.sendGroupHTML(ctx, session.ThreadID, notice)
	} else {
		b.logAction("support_session_active", "user", msg.From.ID, "thread", session.ThreadID, "active", session.Active)
		if err := b.sendGroupHTML(ctx, session.ThreadID, `<tg-emoji emoji-id="6028346797368283073">✈️</tg-emoji> <b>叮咚！会话已续接！</b>`); err != nil {
			b.logFailure("support_workspace_notice", err, "user", msg.From.ID, "chat", b.groupID, "thread", session.ThreadID)
			return err
		}
		b.logAction("support_workspace_notice_sent", "user", msg.From.ID, "chat", b.groupID, "thread", session.ThreadID)
	}
	name := msg.From.FirstName
	if msg.From.LastName != "" {
		name += " " + msg.From.LastName
	}
	if name == "" {
		name = strconv.FormatInt(int64(msg.From.ID), 10)
	}
	content := fmt.Sprintf(`<b>你好，%s。</b>
请描述你的问题，客服会尽快回复。`, html.EscapeString(name))
	if err := b.sendRichMessage(ctx, msg.Chat.ID, content, nil); err != nil {
		b.log.Error("send support notice", "err", err)
		return err
	}
	b.logAction("support_notice_sent", "user", msg.From.ID, "thread", session.ThreadID)
	_ = b.store.TouchSession(ctx, int64(msg.From.ID))
	return nil
}

func (b *Bot) clearSupport(ctx context.Context, uid int64) {
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	s, err := b.store.Session(ctx, uid, b.groupID)
	if err != nil {
		return
	}
	var result struct {
		OK bool `json:"ok"`
	}
	if err := b.callAPI(ctx, "deleteForumTopic", map[string]interface{}{"chat_id": s.ChatID, "message_thread_id": s.ThreadID}, &result); err != nil || !result.OK {
		b.logFailure("support_delete_topic", err, "user", uid, "thread", s.ThreadID)
	}
	_ = b.store.DeleteSession(ctx, uid)
}

func (b *Bot) updateSupportMarkup(ctx context.Context, chatID int64, messageID int, uid int64, banned bool) {
	exp := time.Now().Add(ownerButtonTTL).Unix()
	banText, banStyle, banData := "拉黑用户", "danger", fmt.Sprintf("support:ban:%d:%d", uid, exp)
	if banned {
		banText, banStyle, banData = "已拉黑用户", "danger", fmt.Sprintf("support:banned:%d:%d", uid, exp)
	}
	markup := inlineMarkup{InlineKeyboard: [][]inlineButton{{
		customButton("清空消息", "6035162669948867129", "danger", fmt.Sprintf("support:clear:%d:%d", uid, exp)),
		customButton(banText, "6039505337151655702", banStyle, banData),
	}}}
	payload := map[string]interface{}{"chat_id": chatID, "message_id": messageID, "reply_markup": markup}
	var result struct {
		OK bool `json:"ok"`
	}
	if err := b.callAPI(ctx, "editMessageReplyMarkup", payload, &result); err != nil {
		b.log.Error("update support actions", "err", err)
	}
}

func (b *Bot) endSupport(ctx context.Context, query *tgbotapi.CallbackQuery) {
	if query == nil || query.From == nil {
		return
	}
	parts := strings.Split(query.Data, ":")
	if len(parts) < 4 {
		return
	}
	uid, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return
	}
	expiry, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || time.Now().Unix() > expiry {
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮状态异常,请重新使用"))
		return
	}
	if query.From.ID != b.ownerID && query.From.ID != uid {
		return
	}
	b.sessionMu.Lock()
	defer b.sessionMu.Unlock()
	session, err := b.store.Session(ctx, uid, b.groupID)
	if err != nil || !session.Active {
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "会话已结束"))
		return
	}
	_ = b.store.SetSessionActive(ctx, uid, false)
	notice := `<tg-emoji emoji-id="5938368005611195877">❤️</tg-emoji> <b>会话结束,谢谢！</b>`
	if query.From.ID == b.ownerID {
		_ = b.sendRichMessage(ctx, uid, notice, nil)
	} else {
		_ = b.sendGroupHTML(ctx, session.ThreadID, notice)
	}
	_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "会话已结束"))
}

func (b *Bot) createSupportTopic(ctx context.Context, user *tgbotapi.User) (store.Session, error) {
	name := user.FirstName
	if user.LastName != "" {
		name += " " + user.LastName
	}
	if name == "" {
		name = strconv.FormatInt(int64(user.ID), 10)
	}
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			MessageThreadID int `json:"message_thread_id"`
		} `json:"result"`
	}
	if err := b.callAPI(ctx, "createForumTopic", map[string]interface{}{"chat_id": b.groupID, "name": name}, &result); err != nil || !result.OK {
		if err == nil {
			err = fmt.Errorf("telegram: %s", result.Description)
		}
		return store.Session{}, err
	}
	s := store.Session{UID: int64(user.ID), ChatID: b.groupID, ThreadID: result.Result.MessageThreadID, Active: true}
	uname := "-"
	if user.UserName != "" {
		uname = "@" + user.UserName
	}
	text := fmt.Sprintf("%s <b>用户名称:</b> %s\n%s <b>用户名:</b> %s\n%s <b>ID:</b> <code>%d</code>\n%s <b>创建时间:</b> %s", emojiName, html.EscapeString(name), emojiLink, html.EscapeString(uname), emojiUser, user.ID, emojiTime, time.Now().Format("2006-01-02 15:04:05"))
	exp := time.Now().Add(ownerButtonTTL).Unix()
	markup := inlineMarkup{InlineKeyboard: [][]inlineButton{{customButton("清空消息", "6035162669948867129", "danger", fmt.Sprintf("support:clear:%d:%d", user.ID, exp)), customButton("拉黑用户", "6039505337151655702", "danger", fmt.Sprintf("support:ban:%d:%d", user.ID, exp))}}}
	_ = b.sendGroupHTMLMarkup(ctx, s.ThreadID, text, markup)
	return s, nil
}

func (b *Bot) forwardGroupReply(ctx context.Context, msg *tgbotapi.Message, threadID int, entities []richEntity) {
	s, err := b.store.SessionByThread(ctx, threadID, b.groupID)
	if err != nil {
		b.logFailure("support_lookup_thread", err, "thread", threadID, "chat", b.groupID)
		return
	}
	if !s.Active {
		b.logAction("support_reply_ignored", "thread", threadID, "uid", s.UID, "reason", "inactive")
		return
	}
	markup := b.endMarkup(ctx, s.UID)
	if msg.Text != "" {
		if err := b.sendRichMessage(ctx, s.UID, cloneRichText(msg.Text, entities), markup); err != nil {
			b.logFailure("support_forward_staff", err, "uid", s.UID, "thread", threadID)
		} else {
			b.logAction("support_forward_staff", "uid", s.UID, "thread", threadID)
		}
		return
	}
	if !b.forwardMessage(ctx, s.UID, 0, msg.Chat.ID, msg.MessageID, markup) {
		b.logAction("support_forward_staff_failed", "uid", s.UID, "thread", threadID)
	}
}

func (b *Bot) endMarkup(ctx context.Context, uid int64) interface{} {
	mode, _ := b.store.SessionMode(ctx)
	if mode != "manual" {
		return nil
	}
	exp := time.Now().Add(ownerButtonTTL).Unix()
	return inlineMarkup{InlineKeyboard: [][]inlineButton{{customButton("结束会话", "5938368005611195877", "danger", fmt.Sprintf("support:end:%d:%d", uid, exp))}}}
}

func (b *Bot) forwardMessage(ctx context.Context, to int64, thread int, from int64, messageID int, markup interface{}) bool {
	params := map[string]interface{}{"chat_id": to, "from_chat_id": from, "message_id": messageID}
	if thread > 0 {
		params["message_thread_id"] = thread
	}
	if markup != nil {
		params["reply_markup"] = markup
	}
	var result struct {
		OK bool `json:"ok"`
	}
	return b.callAPI(ctx, "copyMessage", params, &result) == nil && result.OK
}

func (b *Bot) sendGroupHTML(ctx context.Context, thread int, text string) error {
	return b.sendGroupHTMLMarkup(ctx, thread, text, nil)
}

func (b *Bot) sendGroupHTMLMarkup(ctx context.Context, thread int, text string, markup interface{}) error {
	p := map[string]interface{}{"chat_id": b.groupID, "message_thread_id": thread, "text": text, "parse_mode": "HTML"}
	if markup != nil {
		p["reply_markup"] = markup
	}
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := b.callAPI(ctx, "sendMessage", p, &result); err != nil {
		return err
	}
	if !result.OK {
		return fmt.Errorf("telegram: %s", result.Description)
	}
	return nil
}

func (b *Bot) callAPI(ctx context.Context, method string, payload map[string]interface{}, out interface{}) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL+"/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return telegramRequestError(err)
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func telegramRequestError(err error) error {
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		inner := telegramRequestError(requestErr.Err)
		text := strings.ReplaceAll(err.Error(), requestErr.Error(), "telegram request: "+inner.Error())
		return &telegramSafeError{cause: err, text: text}
	}
	return err
}

type telegramSafeError struct {
	cause error
	text  string
}

func (e *telegramSafeError) Error() string { return e.text }
func (e *telegramSafeError) Unwrap() error { return e.cause }
