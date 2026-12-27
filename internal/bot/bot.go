package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/i0vo/Sxbot/internal/store"
)

type UserStore interface {
	ReleaseVerification(context.Context, int64, string, int64, int) (bool, error)
	UpdateVerification(context.Context, store.Verification) (bool, error)
	CancelVerification(context.Context, store.Verification) error
	QueuePollAnswer(context.Context, store.ProcessedUpdate) error
	PendingPollAnswers(context.Context) ([]store.ProcessedUpdate, error)
	RecoverVerificationJobs(context.Context) (int64, error)
	DueVerificationJobs(context.Context, time.Time) ([]store.VerificationJob, error)
	ClaimVerificationJob(context.Context, string) (bool, error)
	SaveVerificationJob(context.Context, store.VerificationJob) error
	VerifyConfig(context.Context) (store.VerifyConfig, error)
	SetVerifyConfig(context.Context, store.VerifyConfig) error
	Verification(context.Context, int64) (store.Verification, error)
	SaveVerification(context.Context, store.Verification) error
	DueVerifications(context.Context, time.Time) ([]store.Verification, error)
	FinishVerification(context.Context, int64, string, *int, time.Time) (store.Verification, bool, error)
	SaveUser(ctx context.Context, uid int64, name, uname string) error
	UserCount(ctx context.Context) (int64, error)
	Buttons(ctx context.Context) (string, error)
	SetButtons(ctx context.Context, buttons any) error
	Keyboard(ctx context.Context) (string, error)
	SetKeyboard(ctx context.Context, value string) error
	SessionMode(ctx context.Context) (string, error)
	SetSessionMode(ctx context.Context, mode string) error
	Welcomes(ctx context.Context) ([]store.Welcome, error)
	SaveWelcome(ctx context.Context, row *store.Welcome) error
	DeleteWelcome(ctx context.Context, id uint64) error
	ToggleWelcome(ctx context.Context, id uint64) error
	BumpWelcomeWeight(ctx context.Context, id uint64) error
	ActiveWelcome(ctx context.Context) (store.Welcome, error)
	Welcome(ctx context.Context) (string, error)
	SetWelcome(ctx context.Context, value string) error
	WelcomeAsset(ctx context.Context) (store.WelcomeAsset, error)
	SetWelcomeAsset(ctx context.Context, asset store.WelcomeAsset) error
	Session(ctx context.Context, uid, chatID int64) (store.Session, error)
	SessionByThread(ctx context.Context, threadID int, chatID int64) (store.Session, error)
	SaveSession(ctx context.Context, row store.Session) error
	SetSessionActive(ctx context.Context, uid int64, active bool) error
	TouchSession(ctx context.Context, uid int64) error
	ActiveSessions(ctx context.Context) ([]store.Session, error)
	DeleteSession(ctx context.Context, uid int64) error
	SetUserStatus(ctx context.Context, uid int64, status store.UserStatus) error
	UserStatus(ctx context.Context, uid int64) (store.UserStatus, error)
	BeginUpdate(ctx context.Context, id int64) (bool, error)
	CompleteUpdate(ctx context.Context, id int64) error
	CleanupUpdates(ctx context.Context, before time.Time) error
	Admins(ctx context.Context) ([]store.Admin, error)
	SaveAdmin(ctx context.Context, row store.Admin) error
	UpdateAdminProfile(ctx context.Context, uid int64, name, uname string) error
	DeleteAdmin(ctx context.Context, uid int64) error
	ToggleAdmin(ctx context.Context, uid int64) error
	IsAdmin(ctx context.Context, uid int64) (bool, error)
	UserByUID(ctx context.Context, uid int64) (store.User, error)
}

const (
	emojiPanel = `<tg-emoji emoji-id="5771449289972650710">🎛</tg-emoji>`
	emojiUser  = `<tg-emoji emoji-id="5904630315946611415">👤</tg-emoji>`
	emojiName  = `<tg-emoji emoji-id="6032653721853234759">🗣</tg-emoji>`
	emojiLink  = `<tg-emoji emoji-id="5766902139376898645">🔗</tg-emoji>`
	emojiState = `<tg-emoji emoji-id="5924722061288150929">⚙️</tg-emoji>`
	emojiTime  = `<tg-emoji emoji-id="5891211339170326418">⌛️</tg-emoji>`
	emojiOK    = `<tg-emoji emoji-id="5938368005611195877">❤️</tg-emoji>`
	emojiBan   = `<tg-emoji emoji-id="6039505337151655702">🔇</tg-emoji>`
	emojiPlane = `<tg-emoji emoji-id="6028346797368283073">✈️</tg-emoji>`
	emojiStar  = `<tg-emoji emoji-id="6028338546736107668">⭐️</tg-emoji>`
	emojiGift  = `<tg-emoji emoji-id="5773677501825945508">🎁</tg-emoji>`
	emojiGroup = `<tg-emoji emoji-id="6033125983572201397">👥</tg-emoji>`
	emojiBot   = `<tg-emoji emoji-id="5942734685976138521">🖥</tg-emoji>`
	emojiBlock = `<tg-emoji emoji-id="6039505337151655702">🔇</tg-emoji>`
	emojiKey   = `<tg-emoji emoji-id="6035162669948867129">🔣</tg-emoji>`
)

type Bot struct {
	api         *tgbotapi.BotAPI
	client      *http.Client
	apiURL      string
	store       UserStore
	ownerID     int64
	groupID     int64
	proxyOn     bool
	log         *slog.Logger
	mu          sync.Mutex
	waiting     bool
	draft       string
	colorOn     bool
	msgID       int
	panels      map[int64]int
	chatID      int64
	expire      time.Time
	rows        [][]editButton
	row         int
	col         int
	input       string
	media       bool
	page        string
	welcomeID   uint64
	keyboard    bool
	adminIndex  int
	rateMu      sync.Mutex
	rate        map[int64]*messageRate
	keyboardVer map[int64]string
	sessionMu   sync.Mutex
	verifyMu    sync.Mutex
}

type messageRate struct {
	window time.Time
	count  int
}

func (b *Bot) logAction(action string, args ...any) {
	b.log.Info("action", append([]any{"action", action}, args...)...)
}
func (b *Bot) logFailure(action string, err error, args ...any) {
	b.log.Error("action failed", append([]any{"action", action, "err", telegramRequestError(err)}, args...)...)
}

const ownerButtonTTL = 25 * time.Minute
const sessionTestTTL = 10 * time.Minute

type editButton struct {
	Text      string
	URL       string
	Icon      string
	Color     int
	Content   string
	Enabled   bool
	MediaKind string
	MediaID   string
}

type inlineMarkup struct {
	InlineKeyboard [][]inlineButton `json:"inline_keyboard"`
}
type inlineButton struct {
	Text  string `json:"text"`
	Icon  string `json:"icon_custom_emoji_id,omitempty"`
	Style string `json:"style,omitempty"`
	Data  string `json:"callback_data,omitempty"`
	URL   string `json:"url,omitempty"`
}

type bottomKeyboardMarkup struct {
	Keyboard       [][]bottomKeyboardButton `json:"keyboard"`
	ResizeKeyboard bool                     `json:"resize_keyboard,omitempty"`
	IsPersistent   bool                     `json:"is_persistent,omitempty"`
}
type bottomKeyboardButton struct {
	Text  string `json:"text"`
	Icon  string `json:"icon_custom_emoji_id,omitempty"`
	Style string `json:"style,omitempty"`
}

func customButton(text, icon, style, data string) inlineButton {
	return inlineButton{Text: text, Icon: icon, Style: style, Data: data}
}

func buttonIcon(button editButton) string {
	return strings.TrimSpace(button.Icon)
}

func buttonStyle(color int) string {
	switch color % 4 {
	case 1:
		return "primary"
	case 2:
		return "danger"
	case 3:
		return "success"
	default:
		return ""
	}
}

func New(token, endpoint string, client *http.Client, store UserStore, ownerID, groupID int64, proxyOn bool, log *slog.Logger) (*Bot, error) {
	api, err := tgbotapi.NewBotAPIWithClient(token, endpoint+"/bot%s/%s", client)
	if err != nil {
		return nil, telegramRequestError(err)
	}
	return &Bot{
		api:         api,
		client:      client,
		apiURL:      endpoint + "/bot" + token,
		store:       store,
		ownerID:     ownerID,
		groupID:     groupID,
		proxyOn:     proxyOn,
		log:         log,
		rate:        make(map[int64]*messageRate),
		keyboardVer: make(map[int64]string),
		panels:      make(map[int64]int),
	}, nil
}

func (b *Bot) Run(ctx context.Context) error {
	if _, err := b.api.Request(tgbotapi.NewSetMyCommands(tgbotapi.BotCommand{
		Command:     "start",
		Description: "开始使用",
	})); err != nil {
		return err
	}
	b.log.Info("started", "app", "Sxbot", "bot", "@"+b.api.Self.UserName, "proxy", b.proxyOn)
	if err := b.store.CleanupUpdates(ctx, time.Now().Add(-7*24*time.Hour)); err != nil {
		b.log.Error("cleanup update history", "err", err)
	}
	if uncertain, err := b.store.RecoverVerificationJobs(ctx); err != nil {
		return fmt.Errorf("recover verification jobs: %w", err)
	} else if uncertain > 0 {
		b.log.Warn("verification delivery needs review", "uncertain", uncertain)
	}
	cleanupDone := make(chan struct{})
	defer close(cleanupDone)
	go b.updateCleanupLoop(ctx, cleanupDone)
	go b.sessionTimeoutLoop(ctx, cleanupDone)
	go b.verificationLoop(ctx, cleanupDone)
	go b.verificationJobsLoop(ctx, cleanupDone)
	var offset int64
	for {
		updates, err := b.receiveUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			b.log.Error("get updates", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(2 * time.Second):
				continue
			}
		}
		if err := b.queuePollAnswers(ctx, updates, time.Now()); err != nil {
			b.logFailure("persist_poll_answers", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
			}
			continue
		}
		if err := b.processPollAnswers(ctx); err != nil {
			b.logFailure("verification_answers", err)
		}
		for _, update := range updates {
			if update.UpdateID >= offset {
				offset = update.UpdateID + 1
			}
			if update.PollAnswer != nil {
				continue
			}
			accepted, markErr := b.store.BeginUpdate(ctx, update.UpdateID)
			if markErr != nil || !accepted {
				continue
			}
			var entities, captionEntities []richEntity
			if update.Message != nil {
				entities, captionEntities = update.Message.Entities, update.Message.CaptionEntities
			}
			threadID := 0
			if update.Message != nil {
				threadID = update.Message.MessageThreadID
			}
			b.handle(ctx, update.telegramUpdate(), entities, captionEntities, threadID)
			if err := b.store.CompleteUpdate(ctx, update.UpdateID); err != nil {
				b.logFailure("complete_update", err, "update", update.UpdateID)
			}
		}
	}
}

func (b *Bot) sessionTimeoutLoop(ctx context.Context, done <-chan struct{}) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case now := <-ticker.C:
			mode, _ := b.store.SessionMode(ctx)
			if mode != "ten_min" {
				continue
			}
			rows, err := b.store.ActiveSessions(ctx)
			if err != nil {
				b.logFailure("session_timeout_scan", err)
				continue
			}
			for _, s := range rows {
				if s.LastAt != nil && now.Sub(*s.LastAt) >= sessionTestTTL {
					b.expireSession(ctx, s)
				}
			}
		}
	}
}

func (b *Bot) updateCleanupLoop(ctx context.Context, done <-chan struct{}) {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case now := <-ticker.C:
			if err := b.store.CleanupUpdates(ctx, now.Add(-7*24*time.Hour)); err != nil {
				b.log.Error("cleanup update history", "err", err)
			}
		}
	}
}

func (b *Bot) receiveUpdates(ctx context.Context, offset int64) ([]incomingUpdate, error) {
	payload, err := json.Marshal(map[string]interface{}{"offset": offset, "timeout": 30, "allowed_updates": []string{"message", "callback_query", "poll_answer"}})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL+"/getUpdates", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, telegramRequestError(err)
	}
	defer resp.Body.Close()
	var result struct {
		OK          bool             `json:"ok"`
		Description string           `json:"description"`
		Result      []incomingUpdate `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode updates: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("telegram get updates: %s", result.Description)
	}
	return result.Result, nil
}

func (b *Bot) handle(ctx context.Context, update tgbotapi.Update, entities, captionEntities []richEntity, threadID int) {
	if update.CallbackQuery != nil {
		b.handleCallback(ctx, update.CallbackQuery)
		return
	}
	msg := update.Message
	if msg == nil || msg.From == nil || !b.allowed(msg) {
		return
	}
	if msg.Chat.ID != b.groupID {
		if status, err := b.store.UserStatus(ctx, int64(msg.From.ID)); err == nil && status == store.StatusBanned {
			return
		}
		if msg.From.ID != b.ownerID {
			row, err := b.store.Verification(ctx, msg.From.ID)
			if err != nil {
				b.logFailure("verification_status", err, "user", msg.From.ID)
				return
			}
			if row.Permanent || (row.BlockedUntil != nil && time.Now().Before(*row.BlockedUntil)) {
				return
			}
		}
		if msg.From.ID != b.ownerID && !b.allowUserMessage(msg.From.ID) {
			b.log.Warn("user message rate limited", "user", msg.From.ID)
			return
		}
	}
	if msg.Chat.ID == b.groupID && threadID > 0 {
		if msg.From.ID != b.ownerID {
			admin, _ := b.store.IsAdmin(ctx, msg.From.ID)
			if !admin {
				_ = b.deleteMessage(ctx, msg.Chat.ID, msg.MessageID)
				return
			}
		}
		b.forwardGroupReply(ctx, msg, threadID, entities)
		return
	}
	if msg.From.ID == b.ownerID && b.takeWelcomeText(ctx, msg, entities, captionEntities) {
		return
	}
	name := strings.TrimSpace(msg.From.FirstName + " " + msg.From.LastName)
	if err := b.store.SaveUser(ctx, msg.From.ID, name, msg.From.UserName); err != nil {
		b.log.Error("save user", "err", err, "user", msg.From.ID)
	}
	_ = b.store.UpdateAdminProfile(ctx, msg.From.ID, name, msg.From.UserName)
	if msg.From.ID != b.ownerID && msg.Text != "/start" {
		if msg.Text != "" {
			if msg.Text == "联系客服" {
				b.logAction("support_button", "user", msg.From.ID, "chat", msg.Chat.ID)
				if err := b.startSupportMessage(ctx, msg); err != nil {
					if !errors.Is(err, errVerifyRequired) {
						b.logFailure("support_button", err, "user", msg.From.ID, "chat", msg.Chat.ID)
						b.send(msg.Chat.ID, "暂时无法接入客服，请稍后重试。")
					}
				} else if ok := b.forwardUserMessage(ctx, msg, entities); !ok {
					b.logAction("support_button_forward_skipped", "user", msg.From.ID, "chat", msg.Chat.ID)
				}
				return
			}
			if b.sendKeyboardContent(ctx, msg.Chat.ID, msg.Text) {
				if b.forwardUserMessage(ctx, msg, entities) {
					return
				}
				return
			}
			if _, err := b.store.Keyboard(ctx); err != nil {
				b.logFailure("keyboard_config_lookup", err, "user", msg.From.ID, "text", msg.Text)
				return
			}
		}
		if b.forwardUserMessage(ctx, msg, entities) {
			return
		}
	}
	if !msg.IsCommand() || msg.Command() != "start" {
		return
	}
	if msg.From.ID == b.ownerID {
		b.mu.Lock()
		b.msgID = 0
		delete(b.panels, msg.Chat.ID)
		b.mu.Unlock()
		b.sendPanel(ctx, msg.Chat.ID)
		return
	}
	if row, err := b.store.ActiveWelcome(ctx); err == nil {
		var welcomeRows [][]editButton
		if row.Buttons != "" {
			_ = json.Unmarshal([]byte(row.Buttons), &welcomeRows)
		}
		b.mu.Lock()
		b.welcomeID = row.ID
		b.mu.Unlock()
		markup, keyboardAttached := b.deliveryMarkupFor(ctx, msg.Chat.ID, publicMarkupRows(welcomeRows))
		if row.Kind != "text" && row.Value != "" {
			b.sendAssetWithMarkup(msg.Chat.ID, store.WelcomeAsset{Kind: row.Kind, ID: row.Value, Caption: row.Caption}, markup)
			if !keyboardAttached && b.bottomKeyboardChanged(ctx, msg.Chat.ID) {
				b.sendBottomKeyboard(ctx, msg.Chat.ID)
			}
			return
		}
		if row.Value != "" {
			if err := b.sendRichMessage(ctx, msg.Chat.ID, row.Value, markup); err != nil {
				b.log.Error("send welcome", "err", err)
			}
			if !keyboardAttached && b.bottomKeyboardChanged(ctx, msg.Chat.ID) {
				b.sendBottomKeyboard(ctx, msg.Chat.ID)
			}
			return
		}
	}
	asset, assetErr := b.store.WelcomeAsset(ctx)
	if assetErr == nil && asset.ID != "" && asset.Kind != "" && asset.Kind != "text" {
		markup, keyboardAttached := b.deliveryMarkupFor(ctx, msg.Chat.ID, b.storedWelcomeMarkup(ctx))
		b.sendAssetWithMarkup(msg.Chat.ID, asset, markup)
		if !keyboardAttached && b.bottomKeyboardChanged(ctx, msg.Chat.ID) {
			b.sendBottomKeyboard(ctx, msg.Chat.ID)
		}
		return
	}
	welcome, err := b.store.Welcome(ctx)
	if err != nil || welcome == "" {
		b.send(msg.Chat.ID, "Hi")
		return
	}
	markup, keyboardAttached := b.deliveryMarkupFor(ctx, msg.Chat.ID, b.storedWelcomeMarkup(ctx))
	if err := b.sendRichMessage(ctx, msg.Chat.ID, welcome, markup); err != nil {
		b.log.Error("send welcome", "err", err)
	}
	if !keyboardAttached && b.bottomKeyboardChanged(ctx, msg.Chat.ID) {
		b.sendBottomKeyboard(ctx, msg.Chat.ID)
	}
}

func (b *Bot) allowUserMessage(uid int64) bool {
	now := time.Now()
	b.rateMu.Lock()
	defer b.rateMu.Unlock()
	for id, item := range b.rate {
		if now.Sub(item.window) >= 10*time.Minute {
			delete(b.rate, id)
		}
	}
	r := b.rate[uid]
	if r == nil || now.Sub(r.window) >= time.Minute {
		b.rate[uid] = &messageRate{window: now, count: 1}
		return true
	}
	if r.count >= 30 {
		return false
	}
	r.count++
	return true
}

func (b *Bot) sendKeyboardContent(ctx context.Context, chatID int64, text string) bool {
	raw, err := b.store.Keyboard(ctx)
	if err != nil || raw == "" {
		b.log.Info("keyboard content not loaded", "err", err, "text", text)
		return false
	}
	var rows [][]editButton
	if json.Unmarshal([]byte(raw), &rows) != nil {
		b.log.Error("keyboard content decode failed", "text", text)
		return false
	}
	for _, line := range rows {
		for _, item := range line {
			b.log.Info("keyboard content inspect", "button", item.Text, "enabled", item.Enabled, "content", len(item.Content))
			if item.Text == text && item.Content != "" && item.Enabled {
				// Attach the reply keyboard only when its persisted layout changed.
				// Telegram keeps an unchanged reply keyboard on the client.
				markup := b.changedBottomKeyboard(ctx, chatID)
				if item.MediaKind != "" && item.MediaID != "" {
					asset := store.WelcomeAsset{Kind: item.MediaKind, ID: item.MediaID, Caption: item.Content}
					if mediaErr := b.sendMediaHTML(ctx, chatID, asset, markup); mediaErr != nil {
						// A stale/invalid Telegram file id must not suppress the configured
						// button response. Fall back to the stored rich text immediately.
						b.log.Error("send keyboard media, fallback to content", "kind", item.MediaKind, "err", mediaErr)
						if textErr := b.sendRichMessage(ctx, chatID, item.Content, markup); textErr != nil {
							b.log.Error("send keyboard content", "err", textErr)
						}
					}
					return true
				}
				content := item.Content
				if err := b.sendRichMessage(ctx, chatID, content, markup); err != nil {
					b.log.Error("send keyboard content", "err", err)
				}
				return true
			}
		}
	}
	return false
}

func (b *Bot) sendBottomKeyboard(ctx context.Context, chatID int64) {
	markup := b.publicKeyboardMarkup(ctx)
	if markup == nil {
		b.log.Info("bottom keyboard unavailable", "chat", chatID)
		return
	}
	payload := map[string]interface{}{"chat_id": chatID, "text": "<tg-emoji emoji-id=\"5424605254614262924\">⭐️</tg-emoji>", "parse_mode": "HTML", "reply_markup": markup}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		b.log.Error("send bottom keyboard request", "chat", chatID, "err", telegramRequestError(err))
		return
	}
	defer resp.Body.Close()
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		b.log.Error("decode bottom keyboard response", "chat", chatID, "status", resp.StatusCode, "err", err)
		return
	}
	if !result.OK {
		b.log.Error("telegram rejected bottom keyboard", "chat", chatID, "status", resp.StatusCode, "err", result.Description)
		return
	}
	if raw, err := json.Marshal(markup); err == nil {
		b.mu.Lock()
		b.keyboardVer[chatID] = string(raw)
		b.mu.Unlock()
	}
	b.log.Info("bottom keyboard sent", "chat", chatID)
}

// deliveryMarkup chooses the interaction that can travel with the message.
// Inline buttons take precedence; when none exist, the configured reply
// keyboard is attached directly instead of sending a separate trigger.
func (b *Bot) deliveryMarkupFor(ctx context.Context, chatID int64, inline *inlineMarkup) (interface{}, bool) {
	if inline != nil {
		return inline, false
	}
	if keyboard := b.publicKeyboardMarkup(ctx); keyboard != nil {
		if raw, err := json.Marshal(keyboard); err == nil {
			b.mu.Lock()
			b.keyboardVer[chatID] = string(raw)
			b.mu.Unlock()
		}
		return keyboard, true
	}
	return nil, false
}

func (b *Bot) storedWelcomeMarkup(ctx context.Context) *inlineMarkup {
	raw, err := b.store.Buttons(ctx)
	if err != nil || raw == "" {
		return nil
	}
	var rows [][]editButton
	if json.Unmarshal([]byte(raw), &rows) != nil {
		return nil
	}
	return publicMarkupRows(rows)
}

func (b *Bot) bottomKeyboardChanged(ctx context.Context, chatID int64) bool {
	markup := b.publicKeyboardMarkup(ctx)
	if markup == nil {
		return false
	}
	raw, err := json.Marshal(markup)
	if err != nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.keyboardVer[chatID] != string(raw)
}

func (b *Bot) changedBottomKeyboard(ctx context.Context, chatID int64) interface{} {
	markup := b.publicKeyboardMarkup(ctx)
	if markup == nil {
		return nil
	}
	raw, err := json.Marshal(markup)
	if err != nil {
		return nil
	}
	version := string(raw)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.keyboardVer[chatID] == version {
		return nil
	}
	b.keyboardVer[chatID] = version
	return markup
}

func (b *Bot) sendAsset(chatID int64, asset store.WelcomeAsset) {
	b.sendAssetWithMarkup(chatID, asset, b.publicMarkup())
}

func (b *Bot) sendAssetWithMarkup(chatID int64, asset store.WelcomeAsset, markup interface{}) {
	b.mu.Lock()
	b.media = true
	b.mu.Unlock()
	if asset.Kind != "video_note" {
		if err := b.sendMediaHTML(context.Background(), chatID, asset, markup); err != nil {
			b.log.Error("send rich media", "kind", asset.Kind, "err", err)
		}
		return
	}
	var item tgbotapi.Chattable
	switch asset.Kind {
	case "photo":
		c := tgbotapi.NewPhoto(chatID, tgbotapi.FileID(asset.ID))
		c.Caption = asset.Caption
		c.ReplyMarkup = markup
		item = c
	case "video":
		c := tgbotapi.NewVideo(chatID, tgbotapi.FileID(asset.ID))
		c.Caption = asset.Caption
		c.ReplyMarkup = markup
		item = c
	case "animation":
		c := tgbotapi.NewAnimation(chatID, tgbotapi.FileID(asset.ID))
		c.Caption = asset.Caption
		c.ReplyMarkup = markup
		item = c
	case "document":
		c := tgbotapi.NewDocument(chatID, tgbotapi.FileID(asset.ID))
		c.Caption = asset.Caption
		c.ReplyMarkup = markup
		item = c
	case "audio":
		c := tgbotapi.NewAudio(chatID, tgbotapi.FileID(asset.ID))
		c.Caption = asset.Caption
		c.ReplyMarkup = markup
		item = c
	case "voice":
		c := tgbotapi.NewVoice(chatID, tgbotapi.FileID(asset.ID))
		c.Caption = asset.Caption
		c.ReplyMarkup = markup
		item = c
	case "video_note":
		c := tgbotapi.NewVideoNote(chatID, 0, tgbotapi.FileID(asset.ID))
		c.ReplyMarkup = markup
		item = c
	default:
		b.send(chatID, "Hi")
		return
	}
	if _, err := b.api.Send(item); err != nil {
		b.log.Error("send asset", "err", err)
	}
}

func (b *Bot) sendMediaHTML(ctx context.Context, chatID int64, asset store.WelcomeAsset, markup interface{}) error {
	method, field := mediaMethod(asset.Kind)
	if method == "" {
		return fmt.Errorf("unsupported media kind %q", asset.Kind)
	}
	if method == "video_note" {
		return fmt.Errorf("video note captions are unsupported")
	}
	payload := map[string]interface{}{"chat_id": chatID, field: asset.ID, "parse_mode": "HTML"}
	if asset.Caption != "" {
		payload["caption"] = asset.Caption
	}
	if normalized := normalizeMarkup(markup); normalized != nil {
		payload["reply_markup"] = normalized
	}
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
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return err
	}
	if !result.OK {
		return fmt.Errorf("send media: %s", result.Description)
	}
	if chatID == b.ownerID {
		b.mu.Lock()
		b.msgID, b.chatID = result.Result.MessageID, chatID
		b.panels[chatID] = result.Result.MessageID
		b.mu.Unlock()
	}
	return nil
}

func mediaMethod(kind string) (method, field string) {
	switch kind {
	case "photo":
		return "sendPhoto", "photo"
	case "video":
		return "sendVideo", "video"
	case "animation":
		return "sendAnimation", "animation"
	case "document":
		return "sendDocument", "document"
	case "audio":
		return "sendAudio", "audio"
	case "voice":
		return "sendVoice", "voice"
	default:
		return "", ""
	}
}

func (b *Bot) currentMarkup() *inlineMarkup {
	b.mu.Lock()
	defer b.mu.Unlock()
	rows := make([][]inlineButton, 0, len(b.rows)+2)
	exp := time.Now().Add(ownerButtonTTL).Unix()
	rows = append(rows, []inlineButton{
		customButton("新增一行", "6035162669948867129", "primary", fmt.Sprintf("welcome:line:%d", exp)),
		customButton("删除一行", "6039505337151655702", "danger", fmt.Sprintf("welcome:rowdelete:%d:%d", b.row, exp)),
	})
	for r, line := range b.rows {
		row := make([]inlineButton, 0, len(line))
		for c, button := range line {
			if button.Text == "" || button.Text == "按钮" && button.URL == "" {
				continue
			}
			label := button.Text
			if label == "" {
				label = "按钮"
			}
			row = append(row, customButton(label, buttonIcon(button), buttonStyle(button.Color), fmt.Sprintf("welcome:button:%d:%d:%d", r, c, exp)))
		}
		if len(row) > 0 {
			if len(row) < 4 {
				row = append(row, customButton("新增按钮", "5773677501825945508", "primary", fmt.Sprintf("welcome:add:%d:%d", r, exp)))
			}
			row = append(row, customButton("删除按钮", "6039505337151655702", "danger", fmt.Sprintf("welcome:buttondelete:%d:%d", r, exp)))
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return &inlineMarkup{InlineKeyboard: nil}
	}
	return &inlineMarkup{InlineKeyboard: rows}
}

func (b *Bot) publicMarkup() *inlineMarkup {
	b.mu.Lock()
	rows := make([][]editButton, len(b.rows))
	for i := range b.rows {
		rows[i] = append([]editButton(nil), b.rows[i]...)
	}
	b.mu.Unlock()
	return publicMarkupRows(rows)
}

func publicMarkupRows(buttonRows [][]editButton) *inlineMarkup {
	exp := time.Now().Add(ownerButtonTTL).Unix()
	rows := make([][]inlineButton, 0, len(buttonRows))
	for r, line := range buttonRows {
		row := make([]inlineButton, 0, len(line))
		for c, button := range line {
			if button.Text == "" || (button.Text == "按钮" && button.URL == "") {
				continue
			}
			label := button.Text
			if label == "" {
				label = "按钮"
			}
			item := customButton(label, buttonIcon(button), buttonStyle(button.Color), fmt.Sprintf("welcome:public:%d:%d:%d", r, c, exp))
			if button.URL != "" {
				item.Data = ""
				item.URL = button.URL
			}
			row = append(row, item)
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return &inlineMarkup{InlineKeyboard: rows}
}

func (b *Bot) publicKeyboardMarkup(ctx context.Context) interface{} {
	raw, err := b.store.Keyboard(ctx)
	if err != nil || raw == "" {
		b.log.Info("bottom keyboard config unavailable", "err", err)
		return nil
	}
	var rows [][]editButton
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		b.log.Error("decode bottom keyboard config", "err", err)
		return nil
	}
	keyboard := [][]bottomKeyboardButton{{{Text: "联系客服", Icon: "5224552373820614183"}}}
	for rowIndex, line := range rows {
		out := make([]bottomKeyboardButton, 0, len(line))
		for _, item := range line {
			if item.Text == "" || (item.Text == "按钮" && item.Content == "") || !item.Enabled {
				continue
			}
			out = append(out, bottomKeyboardButton{Text: item.Text, Icon: buttonIcon(item), Style: buttonStyle(item.Color)})
		}
		if len(out) > 0 {
			if rowIndex == 0 && len(keyboard) == 1 && len(keyboard[0]) == 1 {
				keyboard[0] = append(keyboard[0], out...)
			} else {
				keyboard = append(keyboard, out)
			}
		}
	}
	b.log.Info("bottom keyboard rendered", "configured_rows", len(rows), "visible_rows", len(keyboard), "first_row_buttons", len(keyboard[0]))
	return bottomKeyboardMarkup{Keyboard: keyboard, ResizeKeyboard: true, IsPersistent: true}
}

// userWelcomeMarkup chooses the single Telegram reply markup that can be
// attached to a welcome message. Inline buttons take precedence; otherwise
// the configured reply keyboard is attached directly to that message.
func (b *Bot) userWelcomeMarkup(ctx context.Context) interface{} {
	if markup := b.publicMarkup(); markup != nil {
		return markup
	}
	return b.publicKeyboardMarkup(ctx)
}

func (b *Bot) restoreButtons(ctx context.Context) {
	raw, err := b.store.Buttons(ctx)
	if err != nil || raw == "" {
		return
	}
	var rows [][]editButton
	if json.Unmarshal([]byte(raw), &rows) == nil {
		b.mu.Lock()
		// The owner may be editing the independent bottom-keyboard draft while
		// public users open /start. Never replace that draft with welcome rows.
		if b.keyboard {
			b.mu.Unlock()
			return
		}
		b.rows = rows
		b.mu.Unlock()
	}
}

func (b *Bot) ensureKeyboardDraft(ctx context.Context) {
	b.mu.Lock()
	if b.keyboard {
		b.mu.Unlock()
		return
	}
	b.mu.Unlock()
	raw, err := b.store.Keyboard(ctx)
	if err != nil {
		return
	}
	var rows [][]editButton
	if raw != "" && json.Unmarshal([]byte(raw), &rows) != nil {
		return
	}
	if len(rows) == 0 {
		rows = [][]editButton{{}}
	}
	b.mu.Lock()
	b.keyboard = true
	b.page = "keyboard"
	b.rows = rows
	b.mu.Unlock()
}

func (b *Bot) sendPanel(ctx context.Context, chatID int64) {
	b.mu.Lock()
	b.page = "panel"
	b.mu.Unlock()
	count, err := b.store.UserCount(ctx)
	if err != nil {
		b.log.Error("count users", "err", err)
		b.send(chatID, "控制面板加载失败")
		return
	}
	var table strings.Builder
	fmt.Fprintf(&table, "<b>%s 配置页面</b>", emojiPanel)
	fmt.Fprintf(&table, "<blockquote expandable>%s 欢迎回来</blockquote><table compact>", emojiPlane)
	table.WriteString("<tr><th>项目</th><th>当前值</th></tr>")
	welcomeState := "否"
	if rows, err := b.store.Welcomes(ctx); err == nil && len(rows) > 0 {
		welcomeState = "是"
	}
	fmt.Fprintf(&table, "<tr><td>%s 欢迎配置</td><td>%s</td></tr>", emojiStar, welcomeState)
	fmt.Fprintf(&table, "<tr><td>%s 工作区群组</td><td>%d</td></tr>", emojiGroup, b.groupID)
	fmt.Fprintf(&table, "<tr><td>%s 机器人用户名</td><td>@%s</td></tr>", emojiBot, html.EscapeString(b.api.Self.UserName))
	fmt.Fprintf(&table, "<tr><td>%s 拉黑数量</td><td>0</td></tr>", emojiBlock)
	keyboardCount := 0
	if raw, err := b.store.Keyboard(ctx); err == nil && raw != "" {
		var rows [][]editButton
		if json.Unmarshal([]byte(raw), &rows) == nil {
			for _, row := range rows {
				for _, item := range row {
					if item.Text != "" && item.Enabled {
						keyboardCount++
					}
				}
			}
		}
	}
	fmt.Fprintf(&table, "<tr><td>%s 底部键盘数量</td><td>%d</td></tr>", emojiKey, keyboardCount)
	fmt.Fprintf(&table, "<tr><td>%s 总用户数量</td><td>%d</td></tr>", emojiGift, count)
	table.WriteString("</table>")

	expires := time.Now().Add(ownerButtonTTL).Unix()
	mode, _ := b.store.SessionMode(ctx)
	modeText := map[string]string{"permanent": "会话模式:永久不结束", "ten_min": "会话模式:有效期十分钟", "manual": "会话模式:手动结束"}[mode]
	markup := inlineMarkup{InlineKeyboard: [][]inlineButton{{
		customButton("欢迎配置", "6028338546736107668", "success", fmt.Sprintf("welcome:list:%d", expires)),
		customButton("底部键盘", "6035162669948867129", "primary", fmt.Sprintf("keyboard:list:%d", expires)),
	}, {
		customButton("管理员配置", "6033125983572201397", "danger", fmt.Sprintf("admin:list:%d", expires)),
	}, {
		customButton(modeText, "5904258298764334001", map[string]string{"permanent": "success", "ten_min": "danger", "manual": "primary"}[mode], fmt.Sprintf("session:mode:%d", expires)),
	}}}
	verify, err := b.store.VerifyConfig(ctx)
	if err != nil {
		b.logFailure("load_verification_config", err)
		b.send(chatID, "验证配置加载失败")
		return
	}
	markup.InlineKeyboard = append(markup.InlineKeyboard, []inlineButton{customButton("人机模式 · "+verifyModes[verify.Mode], "", "", fmt.Sprintf("verify:mode:%d", expires))})
	if verify.Mode != "off" {
		markup.InlineKeyboard = append(markup.InlineKeyboard, []inlineButton{customButton("验证配置", "", "", fmt.Sprintf("verify:config:%d", expires))})
	}
	if err := b.renderPanel(ctx, chatID, table.String(), markup); err != nil {
		b.log.Error("send panel", "err", err, "chat", chatID)
	}
}

func (b *Bot) sendAdminList(ctx context.Context, chatID int64) {
	admins, err := b.store.Admins(ctx)
	if err != nil {
		b.log.Error("list admins", "err", err)
		return
	}
	var body strings.Builder
	body.WriteString("<b>管理员配置</b><table compact><tr><th>" + emojiPanel + " 操作</th><th>" + emojiName + " 名称</th><th>" + emojiLink + " 用户名</th><th>" + emojiState + " 状态</th><th>" + emojiUser + " 角色</th></tr>")
	exp := time.Now().Add(ownerButtonTTL).Unix()
	if b.adminIndex < 0 {
		b.adminIndex = 0
	}
	if b.adminIndex > len(admins) {
		b.adminIndex = len(admins)
	}
	selectedMark := `<tg-emoji emoji-id="5215720576735255650">➡️</tg-emoji>`
	unselectedMark := `<tg-emoji emoji-id="6014742290889712155">🐈</tg-emoji>`
	ownerMark := unselectedMark
	if b.adminIndex == 0 {
		ownerMark = selectedMark
	}
	ownerName, ownerUname := "资料未获取", "-"
	if owner, lookupErr := b.store.UserByUID(ctx, b.ownerID); lookupErr == nil {
		if owner.Name != "" {
			ownerName = owner.Name
		}
		if owner.Uname != "" {
			ownerUname = "@" + strings.TrimPrefix(owner.Uname, "@")
		}
	}
	if ownerName == "资料未获取" {
		var profile struct {
			OK     bool `json:"ok"`
			Result struct {
				FirstName string `json:"first_name"`
				LastName  string `json:"last_name"`
				UserName  string `json:"username"`
			} `json:"result"`
		}
		if callErr := b.callAPI(ctx, "getChat", map[string]interface{}{"chat_id": b.ownerID}, &profile); callErr == nil && profile.OK {
			ownerName = strings.TrimSpace(profile.Result.FirstName + " " + profile.Result.LastName)
			if ownerName == "" {
				ownerName = "资料未获取"
			}
			if profile.Result.UserName != "" {
				ownerUname = "@" + strings.TrimPrefix(profile.Result.UserName, "@")
			}
		}
	}
	fmt.Fprintf(&body, "<tr><td>%s</td><td>%s</td><td>%s</td><td>启用</td><td>主人</td></tr>", ownerMark, html.EscapeString(ownerName), html.EscapeString(ownerUname))
	keyboard := [][]inlineButton{}
	for i, row := range admins {
		state := "停用"
		if row.Enabled {
			state = "启用"
		}
		uname := "-"
		if row.Uname != "" {
			uname = "@" + strings.TrimPrefix(row.Uname, "@")
		}
		name := strings.TrimSpace(row.Name)
		if name == "" {
			name = "资料未获取"
		}
		mark := unselectedMark
		if b.adminIndex == i+1 {
			mark = selectedMark
		}
		fmt.Fprintf(&body, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>管理员</td></tr>", mark, html.EscapeString(name), html.EscapeString(uname), state)
	}
	body.WriteString("</table>")
	keyboard = append(keyboard, []inlineButton{customButton("上一个", "5794164805065514131", "primary", fmt.Sprintf("admin:prev:%d", exp)), customButton("下一个", "5794085322400733645", "primary", fmt.Sprintf("admin:next:%d", exp))})
	if b.adminIndex > 0 && b.adminIndex <= len(admins) {
		row := admins[b.adminIndex-1]
		keyboard = append(keyboard, []inlineButton{customButton("停用/启用", "6039505337151655702", "primary", fmt.Sprintf("admin:toggle:%d:%d", row.UID, exp)), customButton("删除", "6039505337151655702", "danger", fmt.Sprintf("admin:delete:%d:%d", row.UID, exp))})
	}
	keyboard = append(keyboard, []inlineButton{customButton("新增管理员", "5773677501825945508", "primary", fmt.Sprintf("admin:add:%d", exp))}, []inlineButton{customButton("返回", "5766902139376898645", "success", fmt.Sprintf("admin:back:%d", exp))})
	b.renderPanel(ctx, chatID, body.String(), inlineMarkup{InlineKeyboard: keyboard})
}

func (b *Bot) deleteMessage(ctx context.Context, chatID int64, messageID int) error {
	var out struct {
		OK bool `json:"ok"`
	}
	err := b.callAPI(ctx, "deleteMessage", map[string]interface{}{"chat_id": chatID, "message_id": messageID}, &out)
	if err != nil {
		return err
	}
	if !out.OK {
		return fmt.Errorf("delete message failed")
	}
	return nil
}

func (b *Bot) renderPanel(ctx context.Context, chatID int64, content string, markup inlineMarkup) error {
	b.mu.Lock()
	messageID := b.panels[chatID]
	b.mu.Unlock()
	if messageID > 0 {
		return b.editRichMessage(ctx, chatID, messageID, content, markup)
	}
	return b.sendPanelMessage(ctx, chatID, content, markup)
}

func (b *Bot) sendWelcomeList(ctx context.Context, chatID int64) {
	b.mu.Lock()
	b.waiting = false
	b.input = ""
	b.mu.Unlock()
	rows, err := b.store.Welcomes(ctx)
	if err != nil {
		b.log.Error("list welcome", "err", err)
		return
	}
	content, markup := welcomeListPanel(rows, time.Now().Add(ownerButtonTTL).Unix())
	if err := b.renderPanel(ctx, chatID, content, markup); err != nil {
		b.log.Error("render welcome list", "err", err)
	}
}

func (b *Bot) takeWelcomeText(ctx context.Context, msg *tgbotapi.Message, entities, captionEntities []richEntity) bool {
	b.mu.Lock()
	waiting := b.waiting
	input := b.input
	r, c := b.row, b.col
	b.mu.Unlock()
	if !waiting || msg.IsCommand() {
		return false
	}
	if b.takeVerifyInput(ctx, msg, input) {
		return true
	}
	if msg.Text == "" {
		if asset, ok := mediaAsset(msg); ok {
			b.mu.Lock()
			if b.input == "content" && r >= 0 && r < len(b.rows) && c >= 0 && c < len(b.rows[r]) {
				b.rows[r][c].Content = cloneRichText(asset.Caption, captionEntities)
				b.rows[r][c].MediaKind = asset.Kind
				b.rows[r][c].MediaID = asset.ID
				b.rows[r][c].Enabled = true
				b.waiting = false
				b.mu.Unlock()
				b.sendButtonEditor(msg.Chat.ID)
				return true
			}
			b.mu.Unlock()
			asset.Caption = cloneRichText(msg.Caption, captionEntities)
			if err := b.store.SetWelcomeAsset(ctx, asset); err != nil {
				b.log.Error("save welcome asset", "err", err)
				return true
			}
			b.mu.Lock()
			b.waiting = false
			b.media = false
			b.draft = "【媒体已挂载】"
			b.mu.Unlock()
			text := "【媒体已挂载】"
			if asset.Caption != "" {
				text += "\n" + asset.Caption
			}
			b.sendWelcomeEditor(msg.Chat.ID, text)
			return true
		}
		return false
	}
	if input == "admin" {
		value := strings.TrimSpace(msg.Text)
		uid, name, uname, err := b.resolveAdmin(ctx, value)
		if err != nil {
			b.send(msg.Chat.ID, "管理员 ID 或用户名无效")
			return true
		}
		if err := b.store.SaveAdmin(ctx, store.Admin{UID: uid, Name: name, Uname: uname, Enabled: true}); err != nil {
			b.log.Error("save admin", "err", err)
			return true
		}
		b.mu.Lock()
		b.waiting = false
		b.input = ""
		b.mu.Unlock()
		b.sendAdminList(ctx, msg.Chat.ID)
		return true
	}
	b.mu.Lock()
	if input == "text" && b.keyboard && r >= 0 && r < len(b.rows) && c >= 0 && c < len(b.rows[r]) {
		key := keyboardNameKey(cloneRichText(msg.Text, entities))
		if key == keyboardNameKey("联系客服") {
			b.mu.Unlock()
			b.send(msg.Chat.ID, "按钮名称已存在,请使用唯一名称")
			return true
		}
		for row := range b.rows {
			for col := range b.rows[row] {
				if row == r && col == c {
					continue
				}
				if key != "" && keyboardNameKey(b.rows[row][col].Text) == key {
					b.mu.Unlock()
					b.send(msg.Chat.ID, "按钮名称已存在,请使用唯一名称")
					return true
				}
			}
		}
	}
	b.waiting = false
	if input == "text" && r >= 0 && r < len(b.rows) && c >= 0 && c < len(b.rows[r]) {
		b.rows[r][c].Text = cloneRichText(msg.Text, entities)
		if b.keyboard {
			b.rows[r][c].Enabled = true
		}
		b.mu.Unlock()
		b.sendButtonEditor(msg.Chat.ID)
		return true
	}
	if input == "url" && r >= 0 && r < len(b.rows) && c >= 0 && c < len(b.rows[r]) {
		b.rows[r][c].URL = msg.Text
		b.mu.Unlock()
		b.sendButtonEditor(msg.Chat.ID)
		return true
	}
	if input == "icon" && r >= 0 && r < len(b.rows) && c >= 0 && c < len(b.rows[r]) {
		b.rows[r][c].Icon = strings.TrimSpace(msg.Text)
		b.mu.Unlock()
		b.sendButtonEditor(msg.Chat.ID)
		return true
	}
	if input == "content" && r >= 0 && r < len(b.rows) && c >= 0 && c < len(b.rows[r]) {
		b.rows[r][c].Content = cloneRichText(msg.Text, entities)
		b.rows[r][c].Enabled = true
		b.mu.Unlock()
		b.sendButtonEditor(msg.Chat.ID)
		return true
	}
	draft := cloneRichText(msg.Text, entities)
	b.draft = draft
	b.mu.Unlock()
	b.sendWelcomeEditor(msg.Chat.ID, draft)
	return true
}

func (b *Bot) resolveAdmin(ctx context.Context, value string) (int64, string, string, error) {
	if uid, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil {
		if user, lookupErr := b.store.UserByUID(ctx, uid); lookupErr == nil {
			name := strings.TrimSpace(user.Name)
			uname := strings.TrimPrefix(strings.TrimSpace(user.Uname), "@")
			if name != "" || uname != "" {
				return uid, name, uname, nil
			}
		}
		var out struct {
			OK     bool `json:"ok"`
			Result struct {
				ID        int64  `json:"id"`
				FirstName string `json:"first_name"`
				LastName  string `json:"last_name"`
				UserName  string `json:"username"`
			} `json:"result"`
		}
		if callErr := b.callAPI(ctx, "getChat", map[string]interface{}{"chat_id": uid}, &out); callErr == nil && out.OK {
			return out.Result.ID, strings.TrimSpace(out.Result.FirstName + " " + out.Result.LastName), out.Result.UserName, nil
		}
		return 0, "", "", fmt.Errorf("找不到该用户的 Telegram 资料")
	}
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "@") {
		value = "@" + value
	}
	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			ID        int64  `json:"id"`
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
			UserName  string `json:"username"`
		} `json:"result"`
	}
	if err := b.callAPI(ctx, "getChat", map[string]interface{}{"chat_id": value}, &out); err != nil || !out.OK {
		return 0, "", "", fmt.Errorf("resolve admin")
	}
	name := strings.TrimSpace(out.Result.FirstName + " " + out.Result.LastName)
	return out.Result.ID, name, out.Result.UserName, nil
}

func mediaAsset(msg *tgbotapi.Message) (store.WelcomeAsset, bool) {
	if msg.Photo != nil && len(msg.Photo) > 0 {
		return store.WelcomeAsset{Kind: "photo", ID: msg.Photo[len(msg.Photo)-1].FileID, Caption: msg.Caption}, true
	}
	if msg.Video != nil {
		return store.WelcomeAsset{Kind: "video", ID: msg.Video.FileID, Caption: msg.Caption}, true
	}
	if msg.Animation != nil {
		return store.WelcomeAsset{Kind: "animation", ID: msg.Animation.FileID, Caption: msg.Caption}, true
	}
	if msg.Document != nil {
		return store.WelcomeAsset{Kind: "document", ID: msg.Document.FileID, Caption: msg.Caption}, true
	}
	if msg.Audio != nil {
		return store.WelcomeAsset{Kind: "audio", ID: msg.Audio.FileID, Caption: msg.Caption}, true
	}
	if msg.Voice != nil {
		return store.WelcomeAsset{Kind: "voice", ID: msg.Voice.FileID, Caption: msg.Caption}, true
	}
	if msg.VideoNote != nil {
		return store.WelcomeAsset{Kind: "video_note", ID: msg.VideoNote.FileID, Caption: msg.Caption}, true
	}
	return store.WelcomeAsset{}, false
}

func (b *Bot) sendWelcomeEditor(chatID int64, text string) {
	b.mu.Lock()
	b.page = "welcome"
	messageID := b.msgID
	isMedia := b.media
	welcomeID := b.welcomeID
	keyboardPage := b.keyboard
	selectedRow := b.row
	expires := time.Now().Add(ownerButtonTTL).Unix()
	b.expire = time.Unix(expires, 0)
	rows := make([][]editButton, len(b.rows))
	for i := range b.rows {
		rows[i] = append([]editButton(nil), b.rows[i]...)
	}
	b.mu.Unlock()
	if !keyboardPage {
		content, markup := welcomeEditorPanel(welcomeID, text, rows, expires)
		if isMedia {
			b.mu.Lock()
			b.media = false
			b.msgID = 0
			delete(b.panels, chatID)
			b.mu.Unlock()
		}
		if err := b.renderPanel(context.Background(), chatID, content, markup); err != nil {
			b.log.Error("render welcome editor", "err", err)
		}
		return
	}
	b.log.Info("render keyboard editor", "keyboard", b.keyboard, "message", messageID, "rows", len(rows))
	prefix := "welcome"
	if b.keyboard {
		prefix = "keyboard"
	}
	content := text
	var markup inlineMarkup
	if b.keyboard {
		content, markup = keyboardEditorPanel(rows, selectedRow, expires)
	} else {
		if strings.TrimSpace(content) == "" {
			content = "<b>欢迎文案配置</b>"
		}
		markup = inlineMarkup{InlineKeyboard: [][]inlineButton{{
			customButton("返回", "5766902139376898645", "primary", fmt.Sprintf("%s:back:%d", prefix, expires)),
		}}}
	}
	if isMedia {
		b.mu.Lock()
		b.media = false
		b.mu.Unlock()
		_ = b.sendPanelMessage(context.Background(), chatID, content, markup)
		return
	}
	if err := b.editRichMessage(context.Background(), chatID, messageID, content, markup); err != nil {
		b.log.Error("render keyboard editor", "message", messageID, "err", err)
		if sendErr := b.sendPanelMessage(context.Background(), chatID, content, markup); sendErr != nil {
			b.log.Error("render keyboard editor fallback", "err", sendErr)
		}
	}
}

func (b *Bot) previewEditor(ctx context.Context, chatID int64) {
	b.mu.Lock()
	rows := make([][]editButton, len(b.rows))
	for i := range b.rows {
		rows[i] = append([]editButton(nil), b.rows[i]...)
	}
	draft, keyboardPage := b.draft, b.keyboard
	welcomeID := b.welcomeID
	selectedRow, selectedCol := b.row, b.col
	b.mu.Unlock()
	if keyboardPage {
		var selected editButton
		if selectedRow >= 0 && selectedRow < len(rows) && selectedCol >= 0 && selectedCol < len(rows[selectedRow]) {
			selected = rows[selectedRow][selectedCol]
		}
		if selected.Content == "" {
			if err := b.sendPanelMessage(ctx, chatID, "<b>此按钮尚未配置返回文案</b>", nil); err != nil {
				b.log.Error("preview keyboard content", "err", err)
			}
			return
		}
		if selected.MediaKind != "" && selected.MediaID != "" {
			asset := store.WelcomeAsset{Kind: selected.MediaKind, ID: selected.MediaID, Caption: selected.Content}
			if err := b.sendMediaHTML(ctx, chatID, asset, nil); err == nil {
				return
			} else {
				b.log.Error("preview keyboard media, fallback to content", "err", err)
			}
		}
		if err := b.sendPanelMessage(ctx, chatID, selected.Content, nil); err != nil {
			b.log.Error("preview keyboard content", "err", err)
		}
		return
	}
	exp := time.Now().Add(ownerButtonTTL).Unix()
	buttons := make([][]inlineButton, 0, len(rows)+1)
	for r, line := range rows {
		row := make([]inlineButton, 0, len(line))
		for c, item := range line {
			if item.Text == "" || (item.Text == "按钮" && item.URL == "") {
				continue
			}
			dataPrefix := "welcome"
			if keyboardPage {
				dataPrefix = "keyboard"
			}
			btn := customButton(item.Text, buttonIcon(item), buttonStyle(item.Color), fmt.Sprintf("%s:public:%d:%d:%d", dataPrefix, r, c, exp))
			if item.URL != "" {
				btn.Data = ""
				btn.URL = item.URL
			}
			row = append(row, btn)
		}
		if len(row) > 0 {
			buttons = append(buttons, row)
		}
	}
	markup := inlineMarkup{InlineKeyboard: buttons}
	if keyboardPage {
		if draft == "" {
			draft = "<b>底部键盘预览</b>"
		}
		if err := b.sendPanelMessage(ctx, chatID, draft, markup); err != nil {
			b.log.Error("preview keyboard", "err", err)
		}
		return
	}
	if strings.HasPrefix(draft, "【媒体已挂载】") {
		asset, err := b.store.WelcomeAsset(ctx)
		if err != nil {
			b.log.Error("load draft media", "err", err)
			return
		}
		b.sendAssetWithMarkup(chatID, asset, markup)
		return
	}
	if welcomeID != 0 {
		items, err := b.store.Welcomes(ctx)
		if err != nil {
			b.log.Error("load preview welcome", "err", err)
			return
		}
		for _, item := range items {
			if item.ID == welcomeID && item.Kind != "text" && item.Value == draft {
				b.sendAssetWithMarkup(chatID, store.WelcomeAsset{Kind: item.Kind, ID: item.Value, Caption: item.Caption}, markup)
				return
			}
		}
	}
	if draft == "" {
		if row, err := b.store.ActiveWelcome(ctx); err == nil {
			draft = row.Value
		}
	}
	if draft == "" {
		draft = "Hi"
	}
	if err := b.sendPanelMessage(ctx, chatID, draft, markup); err != nil {
		b.log.Error("preview welcome", "err", err)
	}
}

func (b *Bot) previewWelcome(ctx context.Context, chatID int64, id uint64) {
	items, err := b.store.Welcomes(ctx)
	if err != nil {
		b.log.Error("preview welcome load", "err", err)
		return
	}
	var row store.Welcome
	for _, item := range items {
		if item.ID == id {
			row = item
			break
		}
	}
	if row.ID == 0 {
		b.log.Error("preview welcome load", "err", "not found")
		return
	}
	var rows [][]editButton
	_ = json.Unmarshal([]byte(row.Buttons), &rows)
	exp := time.Now().Add(ownerButtonTTL).Unix()
	markupRows := make([][]inlineButton, 0, len(rows)+1)
	for r, line := range rows {
		out := make([]inlineButton, 0, len(line))
		for c, item := range line {
			if item.Text == "" || (item.Text == "按钮" && item.URL == "") {
				continue
			}
			btn := customButton(item.Text, buttonIcon(item), buttonStyle(item.Color), fmt.Sprintf("welcome:public:%d:%d:%d", r, c, exp))
			if item.URL != "" {
				btn.Data = ""
				btn.URL = item.URL
			}
			out = append(out, btn)
		}
		if len(out) > 0 {
			markupRows = append(markupRows, out)
		}
	}
	markup := inlineMarkup{InlineKeyboard: markupRows}
	if row.Kind != "text" && row.Value != "" {
		asset := store.WelcomeAsset{Kind: row.Kind, ID: row.Value, Caption: row.Caption}
		if err := b.sendMediaHTML(ctx, chatID, asset, markup); err != nil {
			b.log.Error("preview welcome media, fallback to caption", "err", err)
			if row.Caption != "" {
				_ = b.sendPanelMessage(ctx, chatID, row.Caption, markup)
			}
		}
		return
	}
	if row.Value == "" {
		row.Value = "Hi"
	}
	if err := b.sendPanelMessage(ctx, chatID, row.Value, markup); err != nil {
		b.log.Error("preview welcome", "err", err)
	}
}

func (b *Bot) sendButtonEditor(chatID int64) {
	b.mu.Lock()
	b.page = "button"
	selectedColor := 0
	selectedText := "按钮"
	selectedURL := ""
	if b.row >= 0 && b.row < len(b.rows) && b.col >= 0 && b.col < len(b.rows[b.row]) {
		selectedColor = b.rows[b.row][b.col].Color
		if b.rows[b.row][b.col].Text != "" {
			selectedText = b.rows[b.row][b.col].Text
		}
		selectedURL = b.rows[b.row][b.col].URL
	}
	b.mu.Unlock()
	prefix := "welcome"
	if b.keyboard {
		prefix = "keyboard"
	}
	colorText := []string{"默认色", "蓝色", "红色", "绿色"}[selectedColor%4]
	contentState, enabledState := "未配置", "停用"
	if b.row >= 0 && b.row < len(b.rows) && b.col >= 0 && b.col < len(b.rows[b.row]) {
		if b.rows[b.row][b.col].Content != "" {
			contentState = "已配置"
		}
		if b.rows[b.row][b.col].Enabled {
			enabledState = "启用"
		}
	}
	expires := time.Now().Add(ownerButtonTTL).Unix()
	b.mu.Lock()
	messageID := b.msgID
	isMedia := b.media
	b.expire = time.Unix(expires, 0)
	b.mu.Unlock()
	linkText := "未设置"
	if selectedURL != "" {
		linkText = html.EscapeString(selectedURL)
	}
	content := fmt.Sprintf("<b>按钮设置</b>\n\n名称：%s\n链接：%s\n颜色：%s\n\n设置完成后返回，最后在欢迎消息页保存。", html.EscapeString(selectedText), linkText, colorText)
	if b.keyboard {
		content = fmt.Sprintf("<b>底部按钮设置</b>\n\n名称：%s\n回复内容：%s\n状态：%s\n颜色：%s", html.EscapeString(selectedText), contentState, enabledState, colorText)
	}
	selectedIcon := ""
	if b.row >= 0 && b.row < len(b.rows) && b.col >= 0 && b.col < len(b.rows[b.row]) && b.rows[b.row][b.col].Icon != "" {
		selectedIcon = b.rows[b.row][b.col].Icon
	}
	preview := customButton(selectedText, selectedIcon, buttonStyle(selectedColor), fmt.Sprintf("welcome:button:%d:%d:%d", b.row, b.col, expires))
	preview.URL = selectedURL
	rows := [][]inlineButton{{preview}}
	if b.keyboard {
		rows[0] = append(rows[0], customButton("预览", "", "primary", fmt.Sprintf("keyboard:preview:%d", expires)))
	}
	if b.keyboard {
		rows = append(rows,
			[]inlineButton{customButton("按钮名称", "6032653721853234759", "primary", fmt.Sprintf("keyboard:text:%d", expires)), customButton("设置按钮图标", "5891211339170326418", "primary", fmt.Sprintf("keyboard:icon:%d", expires)), customButton("文案:"+contentState, "6037286673010660132", "primary", fmt.Sprintf("keyboard:content:%d", expires)), customButton("状态:"+enabledState, "6039505337151655702", "primary", fmt.Sprintf("keyboard:toggle:%d", expires))},
			[]inlineButton{customButton("按钮配色("+colorText+")", "5924722061288150929", buttonStyle(selectedColor), fmt.Sprintf("keyboard:color:%d", expires)), customButton("删除", "6039505337151655702", "danger", fmt.Sprintf("keyboard:delete:%d", expires)), customButton("保存并返回", "5938368005611195877", "success", fmt.Sprintf("keyboard:home:%d", expires)), customButton("返回", "5766902139376898645", "primary", fmt.Sprintf("keyboard:backbutton:%d", expires))},
		)
	} else {
		rows = append(rows,
			[]inlineButton{customButton("修改按钮名称", "6032653721853234759", "primary", fmt.Sprintf("welcome:text:%d", expires)), customButton("设置按钮图标", "5891211339170326418", "primary", fmt.Sprintf("welcome:icon:%d", expires)), customButton("设置跳转链接", "5766902139376898645", "primary", fmt.Sprintf("welcome:url:%d", expires))},
			[]inlineButton{customButton("按钮颜色("+colorText+")", "5924722061288150929", buttonStyle(selectedColor), fmt.Sprintf("welcome:color:%d", expires)), customButton("完成按钮设置", "5938368005611195877", "success", fmt.Sprintf("welcome:backbutton:%d", expires))},
		)
	}
	markup := inlineMarkup{InlineKeyboard: rows}
	if isMedia {
		if err := b.sendPanelMessage(context.Background(), chatID, content, markup); err != nil {
			b.log.Error("render editor", "page", prefix, "err", err)
		}
		b.mu.Lock()
		b.media = false
		b.mu.Unlock()
		return
	}
	if err := b.editRichMessage(context.Background(), chatID, messageID, content, markup); err != nil {
		b.log.Error("render editor", "page", prefix, "message", messageID, "err", err)
		if sendErr := b.sendPanelMessage(context.Background(), chatID, content, markup); sendErr != nil {
			b.log.Error("render editor fallback", "page", prefix, "err", sendErr)
		}
	}
}

func inlineKeyboard(rows [][]tgbotapi.InlineKeyboardButton) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(rows...)
}

func (b *Bot) colorOnIndex() int {
	if b.colorOn {
		return 2
	}
	return 0
}

func (b *Bot) handleCallback(ctx context.Context, query *tgbotapi.CallbackQuery) {
	if query != nil {
		from := int64(0)
		if query.From != nil {
			from = query.From.ID
		}
		b.log.Info("callback received", "data", query.Data, "from", from)
	}
	if query.From == nil {
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮状态异常,请重新使用"))
		return
	}
	if strings.HasPrefix(query.Data, "keyboard:fixed") {
		b.startSupport(ctx, query)
		return
	}
	if strings.HasPrefix(query.Data, "support:end:") {
		b.endSupport(ctx, query)
		return
	}
	if query.From.ID != b.ownerID {
		_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "已更新"))
		return
	}
	if query.Message == nil {
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮状态异常,请重新使用"))
		return
	}
	if strings.HasPrefix(query.Data, "vunlock:") {
		b.releaseVerification(ctx, query)
		return
	}
	chatID := query.Message.Chat.ID
	b.mu.Lock()
	b.msgID = query.Message.MessageID
	b.panels[query.Message.Chat.ID] = query.Message.MessageID
	b.chatID = chatID
	b.expire = time.Now().Add(ownerButtonTTL)
	b.mu.Unlock()
	parts := strings.Split(query.Data, ":")
	if len(parts) >= 3 {
		if expiry, err := strconv.ParseInt(parts[len(parts)-1], 10, 64); err == nil && time.Now().Unix() > expiry {
			_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮过期,请重新/Start"))
			return
		}
	}
	action := strings.Join(parts[:min(2, len(parts))], ":")
	if strings.HasPrefix(action, "verify:") {
		b.handleVerifyCallback(ctx, query, action)
		return
	}
	b.mu.Lock()
	keyboardEditing := b.keyboard
	b.mu.Unlock()
	if keyboardEditing && isWelcomeEditorAction(action) {
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "欢迎配置页面已失效,请重新打开"))
		return
	}
	if strings.HasPrefix(query.Data, "keyboard:") && !strings.HasPrefix(query.Data, "keyboard:list") && !strings.HasPrefix(query.Data, "keyboard:fixed") {
		b.ensureKeyboardDraft(ctx)
	}
	switch action {
	case "session:mode":
		mode, _ := b.store.SessionMode(ctx)
		next := map[string]string{"manual": "ten_min", "ten_min": "permanent", "permanent": "manual"}[mode]
		if err := b.store.SetSessionMode(ctx, next); err != nil {
			b.log.Error("set session mode", "err", err)
		}
		b.sendPanel(ctx, chatID)
		return
	case "welcome:preview":
		if len(parts) >= 4 {
			if id, err := strconv.ParseUint(parts[2], 10, 64); err == nil {
				b.previewWelcome(ctx, chatID, id)
			}
		}
		b.mu.Lock()
		b.msgID = query.Message.MessageID
		b.panels[query.Message.Chat.ID] = query.Message.MessageID
		b.chatID = chatID
		b.mu.Unlock()
		_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "已发送预览"))
		return
	case "keyboard:preview":
		b.previewEditor(ctx, chatID)
		_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "已发送预览"))
		return
	case "keyboard:list":
		b.log.Info("open keyboard editor", "chat", chatID)
		raw, _ := b.store.Keyboard(ctx)
		b.mu.Lock()
		b.keyboard = true
		b.rows = nil
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &b.rows)
		}
		active := false
		for _, line := range b.rows {
			for _, item := range line {
				if item.Enabled {
					active = true
				}
			}
		}
		if !active {
			for r := range b.rows {
				for c := range b.rows[r] {
					if b.rows[r][c].Text != "" {
						b.rows[r][c].Enabled = true
					}
				}
			}
		}
		if len(b.rows) == 0 {
			b.rows = [][]editButton{{}}
		}
		b.page = "keyboard"
		b.media = false
		b.msgID = query.Message.MessageID
		b.panels[query.Message.Chat.ID] = query.Message.MessageID
		b.chatID = chatID
		b.mu.Unlock()
		b.sendWelcomeEditor(chatID, "<b>底部键盘配置</b>")
	case "keyboard:home":
		b.log.Info("save keyboard", "chat", chatID)
		b.mu.Lock()
		rows := append([][]editButton(nil), b.rows...)
		if duplicate := duplicateKeyboardName(rows); duplicate != "" {
			b.mu.Unlock()
			_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮名称重复,请设置唯一名称"))
			return
		}
		b.keyboard = false
		b.page = "panel"
		b.mu.Unlock()
		raw, _ := json.Marshal(rows)
		if err := b.store.SetKeyboard(ctx, string(raw)); err != nil {
			b.log.Error("save keyboard", "err", err)
		}
		b.sendPanel(ctx, chatID)
	case "welcome:list":
		b.sendWelcomeList(ctx, chatID)
	case "admin:list":
		b.adminIndex = 0
		b.sendAdminList(ctx, chatID)
	case "admin:back":
		b.sendPanel(ctx, chatID)
	case "admin:prev", "admin:next":
		admins, _ := b.store.Admins(ctx)
		if strings.HasPrefix(query.Data, "admin:prev") {
			if b.adminIndex > 0 {
				b.adminIndex--
			}
		} else if b.adminIndex < len(admins) {
			b.adminIndex++
		}
		b.sendAdminList(ctx, chatID)
	case "admin:add":
		b.mu.Lock()
		b.waiting = true
		b.input = "admin"
		b.mu.Unlock()
		expires := time.Now().Add(ownerButtonTTL).Unix()
		b.editRichMessage(ctx, chatID, query.Message.MessageID, "<b>请发送管理员 ID 或 @用户名</b>", inlineKeyboard([][]tgbotapi.InlineKeyboardButton{{tgbotapi.NewInlineKeyboardButtonData("返回", fmt.Sprintf("admin:list:%d", expires))}}))
	case "admin:toggle", "admin:delete", "admin:take":
		if len(parts) < 3 {
			return
		}
		uid, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			return
		}
		if strings.HasPrefix(query.Data, "admin:toggle") {
			_ = b.store.ToggleAdmin(ctx, uid)
		}
		if strings.HasPrefix(query.Data, "admin:delete") {
			_ = b.store.DeleteAdmin(ctx, uid)
		}
		if strings.HasPrefix(query.Data, "admin:take") {
			_ = b.store.SetSessionActive(ctx, uid, true)
		}
		b.sendAdminList(ctx, chatID)
	case "welcome:panel":
		b.sendPanel(ctx, chatID)
	case "welcome:create":
		b.mu.Lock()
		b.keyboard = false
		b.welcomeID = 0
		b.rows = [][]editButton{{{Text: "按钮"}}}
		b.draft = ""
		b.page = "welcome"
		b.mu.Unlock()
		expires := time.Now().Add(ownerButtonTTL).Unix()
		b.mu.Lock()
		b.waiting = true
		b.input = ""
		b.mu.Unlock()
		b.editRichMessage(ctx, chatID, query.Message.MessageID, `<b>新建欢迎消息</b>
发送文字或媒体。`, inlineKeyboard([][]tgbotapi.InlineKeyboardButton{{tgbotapi.NewInlineKeyboardButtonData("返回", fmt.Sprintf("welcome:list:%d", expires))}}))
	case "welcome:toggle":
		if len(parts) >= 3 {
			if id, err := strconv.ParseUint(parts[2], 10, 64); err == nil {
				_ = b.store.ToggleWelcome(ctx, id)
			}
		}
		b.sendWelcomeList(ctx, chatID)
	case "welcome:weight":
		if len(parts) >= 3 {
			if id, err := strconv.ParseUint(parts[2], 10, 64); err == nil {
				_ = b.store.BumpWelcomeWeight(ctx, id)
			}
		}
		b.sendWelcomeList(ctx, chatID)
	case "welcome:draft":
		b.previewEditor(ctx, chatID)
		b.mu.Lock()
		b.msgID = query.Message.MessageID
		b.panels[query.Message.Chat.ID] = query.Message.MessageID
		b.chatID = chatID
		b.mu.Unlock()
	case "welcome:body":
		b.mu.Lock()
		b.waiting = true
		b.input = ""
		b.mu.Unlock()
		expires := time.Now().Add(ownerButtonTTL).Unix()
		b.editRichMessage(ctx, chatID, query.Message.MessageID, `<b>修改消息</b>
发送新内容，原生格式和自定义 Emoji 会保留。`, inlineMarkup{InlineKeyboard: [][]inlineButton{{customButton("取消", "", "", fmt.Sprintf("welcome:resume:%d", expires))}}})
	case "welcome:resume":
		b.mu.Lock()
		b.waiting = false
		draft := b.draft
		b.mu.Unlock()
		b.sendWelcomeEditor(chatID, draft)
	case "welcome:remove":
		if len(parts) < 4 {
			return
		}
		id, err := strconv.ParseUint(parts[2], 10, 64)
		if err != nil {
			return
		}
		expires := time.Now().Add(ownerButtonTTL).Unix()
		b.editRichMessage(ctx, chatID, query.Message.MessageID, fmt.Sprintf("<b>删除欢迎消息 #%d？</b>\n删除后无法恢复。", id), inlineMarkup{InlineKeyboard: [][]inlineButton{{customButton("确认删除", "", "danger", fmt.Sprintf("welcome:delete:%d:%d", id, expires)), customButton("取消", "", "", fmt.Sprintf("welcome:open:%d:%d", id, expires))}}})
	case "welcome:delete":
		if len(parts) >= 3 {
			if id, err := strconv.ParseUint(parts[2], 10, 64); err == nil {
				_ = b.store.DeleteWelcome(ctx, id)
			}
		}
		b.sendWelcomeList(ctx, chatID)
	case "welcome:open":
		b.mu.Lock()
		b.keyboard = false
		b.mu.Unlock()
		if len(parts) >= 3 {
			if id, err := strconv.ParseUint(parts[2], 10, 64); err == nil {
				if list, e := b.store.Welcomes(ctx); e == nil {
					for _, row := range list {
						if row.ID == id {
							var rows [][]editButton
							_ = json.Unmarshal([]byte(row.Buttons), &rows)
							b.mu.Lock()
							b.welcomeID = id
							b.draft = row.Value
							b.rows = rows
							b.row, b.col = 0, 0
							b.mu.Unlock()
							b.sendWelcomeEditor(chatID, row.Value)
							break
						}
					}
				}
			}
		}
	case "welcome:edit":
		b.mu.Lock()
		b.keyboard = false
		b.mu.Unlock()
		b.restoreButtons(ctx)
		b.mu.Lock()
		b.waiting = true
		b.input = ""
		b.draft = ""
		if len(b.rows) == 0 {
			b.rows = [][]editButton{{{Text: "按钮"}}}
		}
		b.row, b.col = 0, 0
		b.mu.Unlock()
		expires := time.Now().Add(ownerButtonTTL).Unix()
		markup := inlineKeyboard([][]tgbotapi.InlineKeyboardButton{{tgbotapi.NewInlineKeyboardButtonData("返回首页", fmt.Sprintf("welcome:home:%d", expires))}})
		b.editRichMessage(ctx, chatID, query.Message.MessageID, `<b>修改消息</b>
发送新内容，原生格式和自定义 Emoji 会保留。`, markup)
	case "welcome:home":
		b.mu.Lock()
		draft := b.draft
		page := b.page
		b.mu.Unlock()
		if page == "button" {
			b.sendWelcomeEditor(chatID, draft)
			break
		}
		if draft != "" {
			if err := b.saveWelcome(ctx); err != nil {
				b.log.Error("save welcome", "err", err)
				return
			}
		}
		b.sendWelcomeList(ctx, chatID)
	case "welcome:back", "keyboard:back":
		b.mu.Lock()
		b.waiting = false
		keyboardPage := b.keyboard
		b.mu.Unlock()
		if keyboardPage || strings.HasPrefix(query.Data, "keyboard:") {
			b.sendPanel(ctx, chatID)
		} else {
			b.sendWelcomeList(ctx, chatID)
		}
	case "welcome:backbutton", "keyboard:backbutton":
		b.mu.Lock()
		b.waiting = false
		draft := b.draft
		keyboardPage := b.keyboard
		b.mu.Unlock()
		if keyboardPage || strings.HasPrefix(query.Data, "keyboard:") {
			b.sendWelcomeEditor(chatID, "<b>底部键盘配置</b>")
		} else {
			b.sendWelcomeEditor(chatID, draft)
		}
	case "welcome:button", "keyboard:button":
		if strings.HasPrefix(query.Data, "keyboard:") {
			b.mu.Lock()
			b.keyboard = true
			b.page = "button"
			b.mu.Unlock()
		}
		if len(parts) >= 5 {
			r, rowErr := strconv.Atoi(parts[2])
			c, colErr := strconv.Atoi(parts[3])
			b.mu.Lock()
			if rowErr == nil && colErr == nil && r >= 0 && r < len(b.rows) && c >= 0 && c < len(b.rows[r]) {
				b.row, b.col = r, c
			}
			b.waiting = false
			b.input = ""
			b.mu.Unlock()
		}
		b.sendButtonEditor(chatID)
	case "support:clear":
		if len(parts) >= 4 {
			if expiry, err := strconv.ParseInt(parts[3], 10, 64); err != nil || time.Now().Unix() > expiry {
				_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮状态异常,请重新使用"))
				return
			}
			if uid, err := strconv.ParseInt(parts[2], 10, 64); err == nil {
				b.clearSupport(ctx, uid)
			}
		}
		_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "消息已清空"))
		return
	case "support:ban":
		if len(parts) >= 4 {
			if expiry, err := strconv.ParseInt(parts[3], 10, 64); err != nil || time.Now().Unix() > expiry {
				_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮状态异常,请重新使用"))
				return
			}
			if uid, err := strconv.ParseInt(parts[2], 10, 64); err == nil {
				if err := b.store.SetUserStatus(ctx, uid, store.StatusBanned); err == nil {
					_ = b.store.SetSessionActive(ctx, uid, false)
					b.updateSupportMarkup(ctx, query.Message.Chat.ID, query.Message.MessageID, uid, true)
				}
			}
		}
		_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "用户已拉黑"))
		return
	case "support:banned":
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "用户已拉黑"))
		return
	case "welcome:color", "keyboard:color":
		b.mu.Lock()
		b.colorOn = !b.colorOn
		if b.row >= 0 && b.row < len(b.rows) && b.col >= 0 && b.col < len(b.rows[b.row]) {
			b.rows[b.row][b.col].Color++
			if b.rows[b.row][b.col].Color > 3 {
				b.rows[b.row][b.col].Color = 0
			}
		}
		b.mu.Unlock()
		b.sendButtonEditor(chatID)
	case "welcome:text", "keyboard:text":
		b.mu.Lock()
		b.waiting = true
		b.input = "text"
		row, col := b.row, b.col
		b.mu.Unlock()
		b.log.Info("button text edit", "row", row, "col", col, "chat", chatID)
		expires := time.Now().Add(ownerButtonTTL).Unix()
		backPrefix := "welcome"
		b.mu.Lock()
		if b.keyboard {
			backPrefix = "keyboard"
		}
		b.mu.Unlock()
		markup := inlineKeyboard([][]tgbotapi.InlineKeyboardButton{{tgbotapi.NewInlineKeyboardButtonData("返回按钮编辑", fmt.Sprintf("%s:button:%d", backPrefix, expires))}})
		if err := b.editRichMessage(ctx, chatID, query.Message.MessageID, `<b>修改按钮名称</b>
发送按钮文字。`, markup); err != nil {
			b.log.Error("open button text edit", "err", err)
			b.send(chatID, "请发送按钮名称")
		}
	case "welcome:url", "keyboard:url":
		b.mu.Lock()
		b.waiting = true
		b.input = "url"
		row, col := b.row, b.col
		b.mu.Unlock()
		b.log.Info("button url edit", "row", row, "col", col, "chat", chatID)
		expires := time.Now().Add(ownerButtonTTL).Unix()
		backPrefix := "welcome"
		b.mu.Lock()
		if b.keyboard {
			backPrefix = "keyboard"
		}
		b.mu.Unlock()
		markup := inlineKeyboard([][]tgbotapi.InlineKeyboardButton{{tgbotapi.NewInlineKeyboardButtonData("返回按钮编辑", fmt.Sprintf("%s:button:%d", backPrefix, expires))}})
		if err := b.editRichMessage(ctx, chatID, query.Message.MessageID, `<b>请发送按钮链接！</b>`, markup); err != nil {
			b.log.Error("open button url edit", "err", err)
			b.send(chatID, "请发送按钮链接")
		}
	case "welcome:icon", "keyboard:icon":
		b.mu.Lock()
		b.waiting = true
		b.input = "icon"
		row, col := b.row, b.col
		b.mu.Unlock()
		b.log.Info("button icon edit", "row", row, "col", col, "chat", chatID)
		expires := time.Now().Add(ownerButtonTTL).Unix()
		backPrefix := "welcome"
		b.mu.Lock()
		if b.keyboard {
			backPrefix = "keyboard"
		}
		b.mu.Unlock()
		markup := inlineKeyboard([][]tgbotapi.InlineKeyboardButton{{tgbotapi.NewInlineKeyboardButtonData("返回按钮编辑", fmt.Sprintf("%s:button:%d", backPrefix, expires))}})
		if err := b.editRichMessage(ctx, chatID, query.Message.MessageID, `<b>请发送图标ID！</b>`, markup); err != nil {
			b.log.Error("open button icon edit", "err", err)
		}
	case "keyboard:content":
		b.mu.Lock()
		b.keyboard = true
		b.page = "button"
		b.waiting = true
		b.input = "content"
		b.mu.Unlock()
		expires := time.Now().Add(ownerButtonTTL).Unix()
		b.editRichMessage(ctx, chatID, query.Message.MessageID, `<b>请发送此键盘按钮返回文案！</b>`, inlineKeyboard([][]tgbotapi.InlineKeyboardButton{{tgbotapi.NewInlineKeyboardButtonData("取消并返回上一步", fmt.Sprintf("keyboard:button:%d:%d:%d", b.row, b.col, expires))}}))
	case "keyboard:toggle":
		b.mu.Lock()
		if b.row >= 0 && b.row < len(b.rows) && b.col >= 0 && b.col < len(b.rows[b.row]) {
			b.rows[b.row][b.col].Enabled = !b.rows[b.row][b.col].Enabled
		}
		b.mu.Unlock()
		b.sendButtonEditor(chatID)
	case "keyboard:delete":
		b.mu.Lock()
		if b.row >= 0 && b.row < len(b.rows) && b.col >= 0 && b.col < len(b.rows[b.row]) {
			b.rows[b.row] = append(b.rows[b.row][:b.col], b.rows[b.row][b.col+1:]...)
			if len(b.rows[b.row]) == 0 && b.row > 0 && len(b.rows) > 1 {
				b.rows = append(b.rows[:b.row], b.rows[b.row+1:]...)
				if b.row >= len(b.rows) {
					b.row = len(b.rows) - 1
				}
				b.col = 0
			}
		}
		b.mu.Unlock()
		b.sendWelcomeEditor(chatID, "<b>底部键盘配置</b>")
	case "welcome:rowdelete", "keyboard:rowdelete":
		b.mu.Lock()
		if len(parts) < 3 {
			b.mu.Unlock()
			return
		}
		row, err := strconv.Atoi(parts[2])
		if err != nil || row < 0 || row >= len(b.rows) {
			b.mu.Unlock()
			_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮行不存在，请重新打开配置"))
			return
		}
		if b.keyboard && (len(b.rows) <= 1 || row == 0) {
			b.mu.Unlock()
			_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "至少保留一行，联系客服所在行不可删除"))
			return
		}
		b.rows = append(b.rows[:row], b.rows[row+1:]...)
		if b.row > row {
			b.row--
		}
		if b.row >= len(b.rows) {
			b.row = max(0, len(b.rows)-1)
		}
		b.col = 0
		draft := b.draft
		keyboardPage := b.keyboard
		b.mu.Unlock()
		if keyboardPage {
			b.sendWelcomeEditor(chatID, "<b>底部键盘配置</b>")
		} else {
			b.sendWelcomeEditor(chatID, draft)
		}
		_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "已删除一行"))
		return
	case "welcome:buttondelete", "keyboard:buttondelete":
		b.mu.Lock()
		if len(parts) < 3 {
			b.mu.Unlock()
			return
		}
		row, err := strconv.Atoi(parts[2])
		if err != nil || row < 0 || row >= len(b.rows) || len(b.rows[row]) == 0 {
			b.mu.Unlock()
			_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "没有可删除的按钮"))
			return
		}
		if b.keyboard && row == 0 && len(b.rows[row]) == 0 {
			b.mu.Unlock()
			_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "联系客服为固定按钮"))
			return
		}
		b.rows[row] = b.rows[row][:len(b.rows[row])-1]
		if len(b.rows[row]) == 0 && (!b.keyboard || (len(b.rows) > 1 && row != 0)) {
			b.rows = append(b.rows[:row], b.rows[row+1:]...)
			if b.row > row {
				b.row--
			} else if b.row == row {
				if b.row >= len(b.rows) {
					b.row = max(0, len(b.rows)-1)
				}
				b.col = 0
			}
		}
		if b.row == row && row < len(b.rows) && b.col >= len(b.rows[row]) {
			b.col = len(b.rows[row]) - 1
		}
		draft := b.draft
		keyboardPage := b.keyboard
		b.mu.Unlock()
		if keyboardPage {
			b.sendWelcomeEditor(chatID, "<b>底部键盘配置</b>")
		} else {
			b.sendWelcomeEditor(chatID, draft)
		}
		_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "已删除按钮"))
		return
	case "welcome:line", "keyboard:line":
		b.mu.Lock()
		if strings.HasPrefix(query.Data, "keyboard:") {
			b.keyboard = true
			b.media = false
			b.msgID = query.Message.MessageID
			b.panels[query.Message.Chat.ID] = query.Message.MessageID
		}
		if len(b.rows) >= 5 {
			b.mu.Unlock()
			_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "最多添加 5 行按钮"))
			return
		}
		b.rows = append(b.rows, []editButton{{Text: "按钮"}})
		b.row, b.col = len(b.rows)-1, 0
		b.log.Info("add keyboard row", "rows", len(b.rows), "message", query.Message.MessageID)
		draft := b.draft
		b.mu.Unlock()
		b.sendWelcomeEditor(chatID, draft)
	case "welcome:add", "keyboard:add":
		b.mu.Lock()
		if strings.HasPrefix(query.Data, "keyboard:") {
			b.keyboard = true
			b.page = "keyboard"
			b.media = false
			b.msgID = query.Message.MessageID
			b.panels[query.Message.Chat.ID] = query.Message.MessageID
		}
		if len(parts) >= 4 {
			if r, err := strconv.Atoi(parts[2]); err == nil {
				b.row = r
			}
		}
		if len(b.rows) == 0 {
			b.rows = append(b.rows, []editButton{{Text: "按钮", Enabled: true}})
			b.row, b.col = 0, 0
		} else {
			r := b.row
			if r < 0 || r >= len(b.rows) {
				r = len(b.rows) - 1
			}
			if len(b.rows[r]) >= 4 {
				b.mu.Unlock()
				_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "每行最多 4 个按钮"))
				return
			}
			b.rows[r] = append(b.rows[r], editButton{Text: "按钮", Enabled: true})
			b.row, b.col = r, len(b.rows[r])-1
		}
		b.log.Info("add keyboard button", "row", b.row, "columns", len(b.rows[b.row]), "message", query.Message.MessageID)
		draft := b.draft
		b.mu.Unlock()
		b.sendWelcomeEditor(chatID, draft)
		_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "已新增按钮"))
		return
	default:
		b.log.Error("unknown callback", "data", query.Data)
		_, _ = b.api.Request(tgbotapi.NewCallbackWithAlert(query.ID, "按钮状态异常,请重新使用"))
		return
	}
	_, _ = b.api.Request(tgbotapi.NewCallback(query.ID, "已更新"))
}

func (b *Bot) persistButtons(ctx context.Context) {
	b.mu.Lock()
	rows := append([][]editButton(nil), b.rows...)
	b.mu.Unlock()
	if err := b.store.SetButtons(ctx, rows); err != nil {
		b.log.Error("save buttons", "err", err)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func isWelcomeEditorAction(action string) bool {
	switch action {
	case "welcome:draft", "welcome:body", "welcome:resume", "welcome:remove",
		"welcome:home", "welcome:back", "welcome:backbutton", "welcome:button",
		"welcome:color", "welcome:text", "welcome:url", "welcome:icon",
		"welcome:rowdelete", "welcome:buttondelete", "welcome:line", "welcome:add":
		return true
	default:
		return false
	}
}

func keyboardNameKey(value string) string {
	plain := htmlTagPattern.ReplaceAllString(value, "")
	return strings.ToLower(strings.TrimSpace(html.UnescapeString(plain)))
}

func duplicateKeyboardName(rows [][]editButton) string {
	seen := map[string]struct{}{keyboardNameKey("联系客服"): {}}
	for _, row := range rows {
		for _, button := range row {
			key := keyboardNameKey(button.Text)
			if key == "" || key == "按钮" {
				continue
			}
			if _, exists := seen[key]; exists {
				return button.Text
			}
			seen[key] = struct{}{}
		}
	}
	return ""
}

func (b *Bot) editRichMessage(ctx context.Context, chatID int64, messageID int, content string, markup interface{}) error {
	markup = normalizeMarkup(markup)
	payload := struct {
		ChatID      int64 `json:"chat_id"`
		MessageID   int   `json:"message_id"`
		RichMessage struct {
			HTML string `json:"html"`
		} `json:"rich_message"`
		ReplyMarkup interface{} `json:"reply_markup,omitempty"`
	}{ChatID: chatID, MessageID: messageID, ReplyMarkup: markup}
	payload.RichMessage.HTML = content
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode edit message: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL+"/editMessageText", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create edit message request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("edit rich message: %w", telegramRequestError(err))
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
		return fmt.Errorf("decode edit response: %w", err)
	}
	if !result.OK {
		if strings.Contains(strings.ToLower(result.Description), "message is not modified") {
			return nil
		}
		return fmt.Errorf("telegram edit message: %s", result.Description)
	}
	b.mu.Lock()
	b.msgID = result.Result.MessageID
	b.panels[chatID] = result.Result.MessageID
	b.chatID = chatID
	b.expire = time.Now().Add(ownerButtonTTL)
	b.mu.Unlock()
	return nil
}

func (b *Bot) editRichTable(ctx context.Context, chatID int64, messageID int, content string, markup interface{}) error {
	payload := struct {
		ChatID      int64 `json:"chat_id"`
		MessageID   int   `json:"message_id"`
		RichMessage struct {
			HTML string `json:"html"`
		} `json:"rich_message"`
		ReplyMarkup interface{} `json:"reply_markup,omitempty"`
	}{ChatID: chatID, MessageID: messageID, ReplyMarkup: normalizeMarkup(markup)}
	payload.RichMessage.HTML = content
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL+"/editMessageText", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return telegramRequestError(err)
	}
	defer resp.Body.Close()
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return err
	}
	if !result.OK {
		return fmt.Errorf("edit rich message: %s", result.Description)
	}
	return nil
}

func (b *Bot) sendRichMessage(ctx context.Context, chatID int64, content string, markup interface{}) error {
	_, err := b.sendRichMessageID(ctx, chatID, content, markup)
	return err
}

func (b *Bot) sendPanelMessage(ctx context.Context, chatID int64, content string, markup interface{}) error {
	id, err := b.sendRichMessageID(ctx, chatID, content, markup)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.msgID, b.chatID = id, chatID
	b.panels[chatID] = id
	b.expire = time.Now().Add(ownerButtonTTL)
	b.mu.Unlock()
	return nil
}

func (b *Bot) sendRichMessageID(ctx context.Context, chatID int64, content string, markup interface{}) (int, error) {
	markup = normalizeMarkup(markup)
	if strings.Contains(content, "<table") {
		return b.sendRichTable(ctx, chatID, content, markup)
	}
	payload := struct {
		ChatID      int64       `json:"chat_id"`
		Text        string      `json:"text"`
		ParseMode   string      `json:"parse_mode"`
		ReplyMarkup interface{} `json:"reply_markup,omitempty"`
	}{ChatID: chatID, Text: content, ParseMode: "HTML"}
	payload.ReplyMarkup = markup

	body, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("encode rich message: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("create rich message request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := b.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("send rich message: %w", telegramRequestError(err))
	}
	defer resp.Body.Close()

	var result struct {
		OK         bool `json:"ok"`
		Code       int  `json:"error_code"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
		Description string `json:"description"`
		Result      struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return 0, fmt.Errorf("decode rich message response: %w", err)
	}
	if !result.OK {
		return 0, &telegramAPIError{Code: result.Code, Description: result.Description, RetryAfter: result.Parameters.RetryAfter}
	}
	if result.Result.MessageID <= 0 {
		return 0, fmt.Errorf("Telegram response has no message ID")
	}
	return result.Result.MessageID, nil
}

func (b *Bot) sendRichTable(ctx context.Context, chatID int64, content string, markup interface{}) (int, error) {
	payload := struct {
		ChatID      int64 `json:"chat_id"`
		RichMessage struct {
			HTML string `json:"html"`
		} `json:"rich_message"`
		ReplyMarkup interface{} `json:"reply_markup,omitempty"`
	}{ChatID: chatID, ReplyMarkup: normalizeMarkup(markup)}
	payload.RichMessage.HTML = content
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.apiURL+"/sendRichMessage", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, telegramRequestError(err)
	}
	defer resp.Body.Close()
	var result struct {
		OK         bool `json:"ok"`
		Code       int  `json:"error_code"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
		Description string `json:"description"`
		Result      struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return 0, err
	}
	if !result.OK {
		return 0, &telegramAPIError{Code: result.Code, Description: result.Description, RetryAfter: result.Parameters.RetryAfter}
	}
	if result.Result.MessageID <= 0 {
		return 0, fmt.Errorf("Telegram response has no message ID")
	}
	return result.Result.MessageID, nil
}

func normalizeMarkup(markup interface{}) interface{} {
	if value, ok := markup.(*inlineMarkup); ok && value == nil {
		return nil
	}
	return markup
}

func username(value string) string {
	if value == "" {
		return "-"
	}
	return "@" + value
}

func short(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}

func (b *Bot) allowed(msg *tgbotapi.Message) bool {
	return msg.Chat.IsPrivate() || msg.Chat.ID == b.groupID || msg.From.ID == b.ownerID
}

func (b *Bot) send(chatID int64, text string) {
	if _, err := b.api.Send(tgbotapi.NewMessage(chatID, text)); err != nil {
		b.log.Error("send message", "err", telegramRequestError(err), "chat", chatID)
	}
}
