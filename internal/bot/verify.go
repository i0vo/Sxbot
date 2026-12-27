package bot

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/i0vo/Sxbot/internal/store"

	"gorm.io/gorm"
)

var errVerifyRequired = errors.New("verification required")

type pollAnswer struct {
	PollID  string         `json:"poll_id"`
	User    *tgbotapi.User `json:"user"`
	Options []int          `json:"option_ids"`
}

var verifyModes = map[string]string{"off": "关闭人机验证", "grid": "九宫格验证", "math": "数学验证", "code": "验证码验证"}
var verifyFailures = map[string]string{"temporary": "失败后拉黑五分钟", "gradient": "失败后梯度封禁", "permanent": "失败后永久封禁"}

func (b *Bot) ensureVerification(ctx context.Context, msg *tgbotapi.Message) error {
	row, c, err := b.prepareVerification(ctx, msg)
	if err != nil {
		if errors.Is(err, errVerifyRequired) {
			if row.Permanent || (row.BlockedUntil != nil && time.Now().Before(*row.BlockedUntil)) {
				if sendErr := b.sendRichMessage(ctx, row.UID, verificationFailureText(row), nil); sendErr != nil {
					b.logFailure("verification_failure_notice", sendErr, "user", row.UID)
				}
			} else if row.State == "pending" {
				b.send(row.UID, "请先完成上方验证。")
			}
		}
		return err
	}
	if c == nil {
		return nil
	}
	if len(c.Image) > 0 {
		row.ImageID, err = b.sendVerificationImage(ctx, row.UID, c.Image, row.Mode)
		if err != nil {
			return b.cancelVerification(ctx, row, err)
		}
		updated, err := b.store.UpdateVerification(ctx, row)
		if err != nil {
			return b.cancelVerification(ctx, row, err)
		}
		if !updated {
			return b.cancelVerification(ctx, row, errVerifyRequired)
		}
	}
	cfg, err := b.store.VerifyConfig(ctx)
	if err != nil {
		return b.cancelVerification(ctx, row, err)
	}
	if cfg.Mode == "off" {
		return b.cancelVerification(ctx, row, errVerifyRequired)
	}
	row.Deadline = time.Unix(time.Now().Unix()+int64(cfg.Timeout), 0)
	options := make([]map[string]string, len(c.Options))
	for i, value := range c.Options {
		options[i] = map[string]string{"text": value}
	}
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			MessageID int `json:"message_id"`
			Poll      struct {
				ID string `json:"id"`
			} `json:"poll"`
		} `json:"result"`
	}
	err = b.callAPI(ctx, "sendPoll", map[string]interface{}{
		"chat_id": row.UID, "question": c.Question, "options": options, "type": "quiz",
		"is_anonymous": false, "allows_multiple_answers": false, "allows_revoting": false,
		"correct_option_ids": []int{c.Correct}, "close_date": row.Deadline.Unix(),
	}, &result)
	if err != nil {
		return b.cancelVerification(ctx, row, err)
	}
	if !result.OK || result.Result.Poll.ID == "" || result.Result.MessageID <= 0 {
		return b.cancelVerification(ctx, row, fmt.Errorf("send verification poll: %s", result.Description))
	}
	row.PollID, row.MessageID, row.Correct, row.State = result.Result.Poll.ID, result.Result.MessageID, c.Correct, "pending"
	updated, err := b.store.UpdateVerification(ctx, row)
	if err != nil {
		return b.cancelVerification(ctx, row, err)
	}
	if !updated {
		return b.cancelVerification(ctx, row, errVerifyRequired)
	}
	return errVerifyRequired
}

func (b *Bot) prepareVerification(ctx context.Context, msg *tgbotapi.Message) (store.Verification, *challenge, error) {
	row := store.Verification{UID: msg.From.ID}
	if msg.From.ID == b.ownerID {
		return row, nil, nil
	}
	if !msg.Chat.IsPrivate() || msg.Chat.ID != msg.From.ID {
		return row, nil, fmt.Errorf("support verification requires private chat")
	}
	b.verifyMu.Lock()
	defer b.verifyMu.Unlock()
	row, err := b.store.Verification(ctx, msg.From.ID)
	if err != nil {
		return row, nil, err
	}
	now := time.Now()
	if row.Permanent || (row.BlockedUntil != nil && now.Before(*row.BlockedUntil)) {
		return row, nil, errVerifyRequired
	}
	cfg, err := b.store.VerifyConfig(ctx)
	if err != nil {
		return row, nil, err
	}
	if cfg.Mode == "off" {
		if row.State == "pending" || row.State == "creating" {
			return row, nil, b.store.CancelVerification(ctx, row)
		}
		return row, nil, nil
	}
	if row.State == "pending" {
		if !now.Before(row.Deadline) {
			_, _, err = b.store.FinishVerification(ctx, row.UID, row.PollID, nil, now)
			if err != nil {
				return row, nil, err
			}
		}
		return row, nil, errVerifyRequired
	}
	if row.State == "creating" && now.Before(row.Deadline) {
		return row, nil, errVerifyRequired
	}
	if row.State == "creating" {
		if err := b.store.CancelVerification(ctx, row); err != nil {
			return row, nil, err
		}
	}
	if row.State == "passed" {
		return row, nil, nil
	}
	session, err := b.store.Session(ctx, row.UID, b.groupID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return row, nil, err
	}
	if err == nil && session.Active {
		mode, err := b.store.SessionMode(ctx)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return row, nil, err
		}
		if mode != "ten_min" || session.LastAt == nil || now.Sub(*session.LastAt) < sessionTestTTL {
			return row, nil, nil
		}
	}
	random, err := verifyRandom()
	if err != nil {
		return row, nil, err
	}
	if random.IntN(100) >= cfg.Probability {
		row.State = "passed"
		return row, nil, b.store.SaveVerification(ctx, row)
	}
	c, err := newChallenge(cfg.Mode, random)
	if err != nil {
		return row, nil, err
	}
	row.State, row.Generation, row.Mode = "creating", crand.Text(), cfg.Mode
	row.PollID, row.MessageID, row.ImageID = "", 0, 0
	row.Deadline, row.Failure, row.Permanent, row.BlockedUntil = now.Add(2*time.Minute), cfg.Failure, false, nil
	if err := b.store.SaveVerification(ctx, row); err != nil {
		return row, nil, err
	}
	return row, &c, nil
}

func (b *Bot) cancelVerification(ctx context.Context, row store.Verification, cause error) error {
	return errors.Join(cause, b.store.CancelVerification(ctx, row))
}

func (b *Bot) sendVerificationImage(ctx context.Context, uid int64, data []byte, mode string) (int, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("chat_id", strconv.FormatInt(uid, 10)); err != nil {
		return 0, err
	}
	caption := "请完成下方投票验证"
	if mode == "grid" {
		caption += "\n表情来源：Twemoji · CC BY 4.0 · github.com/twitter/twemoji"
	}
	if err := writer.WriteField("caption", caption); err != nil {
		return 0, err
	}
	file, err := writer.CreateFormFile("photo", "verify.png")
	if err != nil {
		return 0, err
	}
	if _, err = file.Write(data); err != nil {
		return 0, err
	}
	if err = writer.Close(); err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL+"/sendPhoto", &body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, telegramRequestError(err)
	}
	defer resp.Body.Close()
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return 0, err
	}
	if !result.OK || result.Result.MessageID <= 0 {
		return 0, fmt.Errorf("send verification image: %s", result.Description)
	}
	return result.Result.MessageID, nil
}

func verificationFailureText(row store.Verification) string {
	if row.Permanent {
		return emojiBan + " <b>验证失败 · 永久封禁</b>\n<blockquote>如有疑问，请联系管理员。</blockquote>"
	}
	if row.BlockedUntil != nil {
		return fmt.Sprintf("%s <b>验证失败 · 暂时封禁</b>\n<blockquote>%s 解封时间：<b>%s</b></blockquote>", emojiBan, emojiTime, row.BlockedUntil.Local().Format("2006-01-02 15:04:05 MST"))
	}
	return emojiBan + " <b>验证失败</b>\n请稍后重试。"
}

func (b *Bot) verificationOwnerNotice(ctx context.Context, row store.Verification) (string, inlineMarkup, error) {
	user, err := b.store.UserByUID(ctx, row.UID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", inlineMarkup{}, err
	}
	name := user.Name
	if name == "" {
		name = strconv.FormatInt(row.UID, 10)
	}
	reason := row.Reason
	if reason == "" {
		reason = "验证未通过"
	}
	action := "永久封禁"
	if !row.Permanent && row.BlockedUntil != nil {
		action = "暂时封禁至 <b>" + row.BlockedUntil.Local().Format("2006-01-02 15:04:05 MST") + "</b>"
	}
	content := fmt.Sprintf(`%s <b>叮！用户：<a href="tg://user?id=%d">%s</a></b>
<blockquote>在验证时因<b>%s</b>，被%s。</blockquote>`, emojiPlane, row.UID, html.EscapeString(name), html.EscapeString(reason), action)
	token := row.Generation
	if token == "" {
		token = strconv.FormatInt(row.Deadline.Unix(), 10)
	}
	markup := inlineMarkup{InlineKeyboard: [][]inlineButton{{customButton("批准解除", "5938368005611195877", "success", fmt.Sprintf("vunlock:%d:%s", row.UID, token))}}}
	return content, markup, nil
}

func (b *Bot) releaseVerification(ctx context.Context, query *tgbotapi.CallbackQuery) {
	if query.From.ID != b.ownerID || query.Message.Chat.ID != b.ownerID {
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "仅主人可解除"))
		return
	}
	parts := strings.Split(query.Data, ":")
	if len(parts) != 3 {
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮无效"))
		return
	}
	uid, err := strconv.ParseInt(parts[1], 10, 64)
	token := parts[2]
	if err != nil || token == "" || uid <= 0 {
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮无效"))
		return
	}
	b.verifyMu.Lock()
	changed, err := b.store.ReleaseVerification(ctx, uid, token, b.ownerID, query.Message.MessageID)
	b.verifyMu.Unlock()
	if err != nil {
		b.logFailure("release_verification", err, "user", uid)
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "解除失败，请重试"))
		return
	}
	text := "已解除封禁"
	if !changed {
		text = "已处理或封禁记录已变化"
	}
	_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, text))
}

func (b *Bot) queuePollAnswers(ctx context.Context, updates []incomingUpdate, receivedAt time.Time) error {
	b.verifyMu.Lock()
	defer b.verifyMu.Unlock()
	for _, update := range updates {
		answer := update.PollAnswer
		if answer == nil || answer.User == nil || len(answer.Options) != 1 {
			continue
		}
		data, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		row := store.ProcessedUpdate{ID: update.UpdateID, PollID: answer.PollID, PollUID: answer.User.ID, Payload: string(data), ReceivedAt: &receivedAt}
		if err := b.store.QueuePollAnswer(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) processPollAnswers(ctx context.Context) error {
	rows, err := b.store.PendingPollAnswers(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, row := range rows {
		var answer pollAnswer
		if err := json.Unmarshal([]byte(row.Payload), &answer); err != nil {
			failures = append(failures, fmt.Errorf("poll update %d: %w", row.ID, err))
			continue
		}
		if row.ReceivedAt == nil {
			failures = append(failures, fmt.Errorf("poll update %d has no receive time", row.ID))
			continue
		}
		if err := b.handlePollAnswer(ctx, &answer, *row.ReceivedAt); err != nil {
			failures = append(failures, err)
			continue
		}
		if err := b.store.CompleteUpdate(ctx, row.ID); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (b *Bot) handlePollAnswer(ctx context.Context, answer *pollAnswer, receivedAt time.Time) error {
	if answer.User == nil || len(answer.Options) != 1 {
		return nil
	}
	b.verifyMu.Lock()
	defer b.verifyMu.Unlock()
	row, err := b.store.Verification(ctx, answer.User.ID)
	if err != nil {
		return err
	}
	if row.State != "pending" || row.PollID != answer.PollID {
		return nil
	}
	cfg, err := b.store.VerifyConfig(ctx)
	if err != nil {
		return err
	}
	if cfg.Mode == "off" {
		return b.store.CancelVerification(ctx, row)
	}
	_, _, err = b.store.FinishVerification(ctx, answer.User.ID, answer.PollID, &answer.Options[0], receivedAt)
	return err
}

func (b *Bot) verificationLoop(ctx context.Context, done <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
		}
		if err := b.processPollAnswers(ctx); err != nil {
			b.logFailure("verification_answers", err)
		}
		if err := b.expireVerifications(ctx, time.Now()); err != nil {
			b.logFailure("verification_timeout", err)
		}
	}
}

func (b *Bot) expireVerifications(ctx context.Context, now time.Time) error {
	b.verifyMu.Lock()
	defer b.verifyMu.Unlock()
	cfg, err := b.store.VerifyConfig(ctx)
	if err != nil {
		return err
	}
	rows, err := b.store.DueVerifications(ctx, now)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.State == "creating" || cfg.Mode == "off" {
			if err := b.store.CancelVerification(ctx, row); err != nil {
				return err
			}
			continue
		}
		if _, _, err := b.store.FinishVerification(ctx, row.UID, row.PollID, nil, now); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) sendVerifyPanel(ctx context.Context, chatID int64) {
	cfg, err := b.store.VerifyConfig(ctx)
	if err != nil {
		b.logFailure("load_verification_config", err)
		b.send(chatID, "验证配置加载失败")
		return
	}
	b.mu.Lock()
	b.waiting = false
	b.input = ""
	b.mu.Unlock()
	expires := time.Now().Add(ownerButtonTTL).Unix()
	timeout := fmt.Sprintf("%d 秒", cfg.Timeout)
	if cfg.Timeout%60 == 0 {
		timeout = fmt.Sprintf("%d 分钟", cfg.Timeout/60)
	}
	content := fmt.Sprintf(`<table compact>
<tr><td colspan="2" align="center" valign="middle"><b>%s 验证码配置</b></td></tr>
<tr><td align="center" valign="middle">%s 验证模式</td><td align="center" valign="middle">%s</td></tr>
<tr><td align="center" valign="middle">%s 触发概率</td><td align="center" valign="middle">%d%%</td></tr>
<tr><td align="center" valign="middle">%s 失败处理</td><td align="center" valign="middle">%s</td></tr>
<tr><td align="center" valign="middle">%s 验证超时</td><td align="center" valign="middle">%s</td></tr>
</table>
<blockquote expandable>接入客服前抽查，通过后本次会话免验证。梯度封禁：5 分钟起，每次翻倍，最长 24 小时。</blockquote>`, emojiPanel, emojiKey, verifyModes[cfg.Mode], emojiStar, cfg.Probability, emojiBan, verifyFailures[cfg.Failure], emojiTime, timeout)
	markup := inlineMarkup{InlineKeyboard: [][]inlineButton{
		{
			customButton("触发概率", "6028338546736107668", "", fmt.Sprintf("verify:probability:%d", expires)),
			customButton("验证超时", "5891211339170326418", "", fmt.Sprintf("verify:timeout:%d", expires)),
		},
		{
			customButton("失败处理", "6039505337151655702", "", fmt.Sprintf("verify:failure:%d", expires)),
			customButton("返回配置", "5771449289972650710", "", fmt.Sprintf("verify:back:%d", expires)),
		},
	}}
	if err := b.renderPanel(ctx, chatID, content, markup); err != nil {
		b.logFailure("render_verification_config", err)
	}
}

func (b *Bot) handleVerifyCallback(ctx context.Context, query *tgbotapi.CallbackQuery, action string) {
	b.verifyMu.Lock()
	cfg, err := b.store.VerifyConfig(ctx)
	b.verifyMu.Unlock()
	if err != nil {
		b.logFailure("load_verification_config", err)
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "配置读取失败"))
		return
	}
	switch action {
	case "verify:mode":
		b.mu.Lock()
		b.waiting = false
		b.input = ""
		b.mu.Unlock()
		cfg.Mode = map[string]string{"off": "grid", "grid": "math", "math": "code", "code": "off"}[cfg.Mode]
		b.verifyMu.Lock()
		err = b.store.SetVerifyConfig(ctx, cfg)
		b.verifyMu.Unlock()
	case "verify:failure":
		cfg.Failure = map[string]string{"temporary": "gradient", "gradient": "permanent", "permanent": "temporary"}[cfg.Failure]
		b.verifyMu.Lock()
		err = b.store.SetVerifyConfig(ctx, cfg)
		b.verifyMu.Unlock()
	case "verify:back":
		b.mu.Lock()
		b.waiting = false
		b.input = ""
		b.mu.Unlock()
	case "verify:probability", "verify:timeout":
		field, prompt := "verify_probability", "请输入触发概率，范围 0–100（不带 %）。"
		if action == "verify:timeout" {
			field, prompt = "verify_timeout", "请输入超时秒数，范围 10–2628000，默认 300（五分钟）。"
		}
		b.mu.Lock()
		b.waiting = true
		b.input = field
		b.mu.Unlock()
		expires := time.Now().Add(ownerButtonTTL).Unix()
		err = b.editRichMessage(ctx, query.Message.Chat.ID, query.Message.MessageID, prompt, inlineMarkup{InlineKeyboard: [][]inlineButton{{customButton("取消", "", "", fmt.Sprintf("verify:config:%d", expires))}}})
	}
	if err != nil {
		b.logFailure("update_verification_config", err)
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "保存失败，请重试"))
		return
	}
	_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, ""))
	switch action {
	case "verify:mode", "verify:back":
		b.sendPanel(ctx, query.Message.Chat.ID)
	case "verify:config", "verify:failure":
		b.sendVerifyPanel(ctx, query.Message.Chat.ID)
	}
}

func (b *Bot) takeVerifyInput(ctx context.Context, msg *tgbotapi.Message, input string) bool {
	if input != "verify_probability" && input != "verify_timeout" {
		return false
	}
	n, err := strconv.Atoi(strings.TrimSpace(msg.Text))
	if err != nil || (input == "verify_probability" && (n < 0 || n > 100)) || (input == "verify_timeout" && (n < 10 || n > 2628000)) {
		b.send(msg.Chat.ID, "数值无效，请按提示范围重新输入。")
		return true
	}
	b.verifyMu.Lock()
	cfg, err := b.store.VerifyConfig(ctx)
	if err == nil {
		if input == "verify_probability" {
			cfg.Probability = n
		} else {
			cfg.Timeout = n
		}
		err = b.store.SetVerifyConfig(ctx, cfg)
	}
	b.verifyMu.Unlock()
	if err != nil {
		b.logFailure("save_verification_config", err)
		b.send(msg.Chat.ID, "保存失败，请重试。")
		return true
	}
	b.sendVerifyPanel(ctx, msg.Chat.ID)
	return true
}
