package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type VerificationJob struct {
	Key       string `gorm:"primaryKey"`
	UID       int64
	Kind      string
	Data      string `gorm:"type:text"`
	ChatID    int64
	MessageID int
	State     string `gorm:"index"`
	Attempts  int
	NextAt    time.Time `gorm:"index"`
	LastError string    `gorm:"type:text"`
}

func (VerificationJob) TableName() string { return "vfy_jobs" }

func queueVerificationJob(tx *gorm.DB, row Verification, kind string) error {
	data, err := json.Marshal(row)
	if err != nil {
		return err
	}
	job := VerificationJob{Key: fmt.Sprintf("%s:%d:%s:%s", kind, row.UID, row.PollID, row.Generation), UID: row.UID, Kind: kind, Data: string(data), State: "pending", NextAt: time.Now()}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&job).Error
}

func queueDeleteVerificationMessage(tx *gorm.DB, chatID int64, messageID int) error {
	if messageID <= 0 {
		return nil
	}
	job := VerificationJob{Key: fmt.Sprintf("delete:%d:%d", chatID, messageID), Kind: "delete", ChatID: chatID, MessageID: messageID, State: "pending", NextAt: time.Now()}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&job).Error
}

func queueVerificationCleanup(tx *gorm.DB, row Verification) error {
	for _, id := range []int{row.MessageID, row.ImageID} {
		if err := queueDeleteVerificationMessage(tx, row.UID, id); err != nil {
			return err
		}
	}
	return nil
}

// 创建期间关闭验证时，迟到的 Telegram 响应不能把题目重新启用。
func (s *Store) UpdateVerification(ctx context.Context, row Verification) (bool, error) {
	result := s.db.WithContext(ctx).Model(&Verification{}).Where("uid = ? AND generation = ? AND state = ?", row.UID, row.Generation, "creating").Select("poll_id", "message_id", "image_id", "deadline", "correct", "state").Updates(&row)
	return result.RowsAffected != 0, result.Error
}

func (s *Store) CancelVerification(ctx context.Context, row Verification) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := queueVerificationCleanup(tx, row); err != nil {
			return err
		}
		return tx.Model(&Verification{}).Where("uid = ? AND generation = ? AND state IN ?", row.UID, row.Generation, []string{"creating", "pending"}).Update("state", "idle").Error
	})
}

func (s *Store) QueuePollAnswer(ctx context.Context, row ProcessedUpdate) error {
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

func (s *Store) PendingPollAnswers(ctx context.Context) ([]ProcessedUpdate, error) {
	var rows []ProcessedUpdate
	err := s.db.WithContext(ctx).Where("done = ? AND payload <> ?", false, "").Order("id asc").Limit(100).Find(&rows).Error
	return rows, err
}

// 删除可重复执行；发信结果不明时保留记录，避免重启后重复发送。
func (s *Store) RecoverVerificationJobs(ctx context.Context) (int64, error) {
	var uncertain int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&VerificationJob{}).Where("state = ? AND kind = ?", "running", "delete").Update("state", "pending").Error; err != nil {
			return err
		}
		result := tx.Model(&VerificationJob{}).Where("state = ?", "running").Updates(map[string]interface{}{"state": "uncertain", "last_error": "process stopped before delivery was confirmed"})
		uncertain = result.RowsAffected
		return result.Error
	})
	return uncertain, err
}

func (s *Store) DueVerificationJobs(ctx context.Context, now time.Time) ([]VerificationJob, error) {
	var rows []VerificationJob
	err := s.db.WithContext(ctx).Where("state = ? AND next_at <= ?", "pending", now).Order("next_at asc, key asc").Limit(20).Find(&rows).Error
	return rows, err
}

func (s *Store) ClaimVerificationJob(ctx context.Context, key string) (bool, error) {
	result := s.db.WithContext(ctx).Model(&VerificationJob{}).Where("key = ? AND state = ? AND next_at <= ?", key, "pending", time.Now()).Updates(map[string]interface{}{"state": "running", "attempts": gorm.Expr("attempts + 1")})
	return result.RowsAffected != 0, result.Error
}

func (s *Store) SaveVerificationJob(ctx context.Context, row VerificationJob) error {
	return s.db.WithContext(ctx).Model(&VerificationJob{}).Where("key = ?", row.Key).Updates(map[string]interface{}{"state": row.State, "message_id": row.MessageID, "attempts": row.Attempts, "next_at": row.NextAt, "last_error": row.LastError}).Error
}
