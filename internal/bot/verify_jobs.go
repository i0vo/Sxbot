package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/i0vo/Sxbot/internal/store"
)

type telegramAPIError struct {
	Code        int
	Description string
	RetryAfter  int
}

func (e *telegramAPIError) Error() string {
	return fmt.Sprintf("telegram %d: %s", e.Code, e.Description)
}

func (b *Bot) verificationJobsLoop(ctx context.Context, done <-chan struct{}) {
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
		if err := b.processVerificationJobs(ctx); err != nil {
			b.logFailure("verification_jobs", err)
		}
	}
}

func (b *Bot) processVerificationJobs(ctx context.Context) error {
	jobs, err := b.store.DueVerificationJobs(ctx, time.Now())
	if err != nil {
		return err
	}
	var failures []error
	for _, job := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		claimed, err := b.store.ClaimVerificationJob(ctx, job.Key)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !claimed {
			continue
		}
		job.Attempts++
		requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		attempted, err := b.executeVerificationJob(requestCtx, &job)
		cancel()
		job.State, job.LastError = "done", ""
		if err != nil {
			job.LastError = telegramRequestError(err).Error()
			var apiErr *telegramAPIError
			explicit := errors.As(err, &apiErr)
			safeRetry := !attempted || (!explicit && job.Kind == "delete") || (explicit && (apiErr.Code == 429 || apiErr.Code >= 500))
			job.State = "uncertain"
			if explicit {
				job.State = "failed"
			}
			if safeRetry {
				job.State = "failed"
				if job.Attempts < 8 {
					job.State = "pending"
					delay := 5 * time.Second << min(job.Attempts-1, 7)
					if explicit {
						delay = max(delay, time.Duration(apiErr.RetryAfter)*time.Second)
					}
					job.NextAt = time.Now().Add(delay)
				}
			}
			b.logFailure("verification_job", err, "job", job.Key, "state", job.State, "attempt", job.Attempts)
		}
		// 结果写回失败时不重放发信；重启后 running 会标成 uncertain。
		if err := b.store.SaveVerificationJob(ctx, job); err != nil {
			failures = append(failures, fmt.Errorf("save verification job %s: %w", job.Key, err))
		}
	}
	return errors.Join(failures...)
}

func (b *Bot) executeVerificationJob(ctx context.Context, job *store.VerificationJob) (bool, error) {
	if job.Kind == "delete" {
		var result struct {
			OK          bool   `json:"ok"`
			Code        int    `json:"error_code"`
			Description string `json:"description"`
			Parameters  struct {
				RetryAfter int `json:"retry_after"`
			} `json:"parameters"`
		}
		err := b.callAPI(ctx, "deleteMessage", map[string]interface{}{"chat_id": job.ChatID, "message_id": job.MessageID}, &result)
		if err != nil {
			return true, err
		}
		if result.OK || strings.Contains(strings.ToLower(result.Description), "message to delete not found") {
			return true, nil
		}
		return true, &telegramAPIError{Code: result.Code, Description: result.Description, RetryAfter: result.Parameters.RetryAfter}
	}
	var row store.Verification
	if err := json.Unmarshal([]byte(job.Data), &row); err != nil {
		return false, err
	}
	current, err := b.store.Verification(ctx, row.UID)
	if err != nil {
		return false, err
	}
	if current.PollID != row.PollID || current.Generation != row.Generation {
		return false, nil
	}
	content, chatID := "", row.UID
	var markup interface{}
	switch job.Kind {
	case "failure_user", "failure_owner":
		if current.State != "blocked" {
			return false, nil
		}
		if !current.Permanent && current.BlockedUntil != nil && !time.Now().Before(*current.BlockedUntil) {
			return false, nil
		}
		content = verificationFailureText(row)
		if job.Kind == "failure_owner" {
			text, buttons, err := b.verificationOwnerNotice(ctx, row)
			if err != nil {
				return false, err
			}
			content, markup, chatID = text, buttons, b.ownerID
		}
	case "released":
		if current.State == "blocked" || current.Permanent {
			return false, nil
		}
		content = emojiOK + " <b>你的封禁已批准解除！</b>\n请继续使用。"
	case "support":
		if current.State != "passed" {
			return false, nil
		}
		user, err := b.store.UserByUID(ctx, row.UID)
		if err != nil {
			return false, err
		}
		name := user.Name
		if name == "" {
			name = strconv.FormatInt(row.UID, 10)
		}
		msg := &tgbotapi.Message{From: &tgbotapi.User{ID: row.UID, FirstName: name, UserName: user.Uname}, Chat: &tgbotapi.Chat{ID: row.UID, Type: "private"}}
		err = b.startSupportMessage(ctx, msg)
		if errors.Is(err, errVerifyRequired) {
			return true, nil
		}
		return true, err
	default:
		return false, fmt.Errorf("unknown verification job kind %q", job.Kind)
	}
	job.MessageID, err = b.sendRichMessageID(ctx, chatID, content, markup)
	return true, err
}
