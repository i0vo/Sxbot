package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type VerifyConfig struct {
	Mode        string `json:"mode"`
	Probability int    `json:"probability"`
	Failure     string `json:"failure"`
	Timeout     int    `json:"timeout"`
}

func (c VerifyConfig) Validate() error {
	if c.Mode != "off" && c.Mode != "grid" && c.Mode != "math" && c.Mode != "code" {
		return fmt.Errorf("invalid verification mode")
	}
	if c.Probability < 0 || c.Probability > 100 || c.Timeout < 10 || c.Timeout > 2628000 {
		return fmt.Errorf("probability must be 0–100; timeout must be 10–2628000 seconds")
	}
	if c.Failure != "temporary" && c.Failure != "gradient" && c.Failure != "permanent" {
		return fmt.Errorf("invalid verification failure action")
	}
	return nil
}

type Verification struct {
	UID          int64  `gorm:"primaryKey"`
	PollID       string `gorm:"index"`
	Generation   string `gorm:"not null;default:''"`
	Mode         string
	MessageID    int
	ImageID      int
	Deadline     time.Time `gorm:"index"`
	Correct      int
	State        string `gorm:"index"`
	Failure      string
	Reason       string
	Strikes      int
	BlockedUntil *time.Time
	Permanent    bool
}

func (Verification) TableName() string { return "vfy" }

func migrateVerificationGeneration(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	if !db.Migrator().HasTable(&Verification{}) || !db.Migrator().HasColumn(&Verification{}, "Generation") {
		return nil
	}
	// 默认值不会回填旧记录，先补空值再添加非空约束。
	return db.Model(&Verification{}).Where("generation IS NULL").UpdateColumn("generation", "").Error
}

func (s *Store) VerifyConfig(ctx context.Context) (VerifyConfig, error) {
	c := VerifyConfig{Mode: "off", Probability: 20, Failure: "temporary", Timeout: 300}
	var row Setting
	err := s.db.WithContext(ctx).First(&row, "key = ?", "verify").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal([]byte(row.Value), &c); err != nil {
		return c, err
	}
	return c, c.Validate()
}

func (s *Store) SetVerifyConfig(ctx context.Context, c VerifyConfig) error {
	if err := c.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"})}).Create(&Setting{Key: "verify", Value: string(raw)}).Error; err != nil {
			return err
		}
		if c.Mode != "off" {
			return nil
		}
		var rows []Verification
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("state IN ?", []string{"creating", "pending", "passed"}).Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			if err := queueVerificationCleanup(tx, row); err != nil {
				return err
			}
		}
		return tx.Model(&Verification{}).Where("state IN ?", []string{"creating", "pending", "passed"}).Update("state", "idle").Error
	})
}

func (s *Store) Verification(ctx context.Context, uid int64) (Verification, error) {
	row := Verification{UID: uid}
	err := s.db.WithContext(ctx).First(&row, "uid = ?", uid).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Verification{UID: uid}, nil
	}
	return row, err
}

func (s *Store) SaveVerification(ctx context.Context, row Verification) error {
	return s.db.WithContext(ctx).Save(&row).Error
}

func (s *Store) DueVerifications(ctx context.Context, now time.Time) ([]Verification, error) {
	var rows []Verification
	err := s.db.WithContext(ctx).Where("state IN ? AND deadline <= ?", []string{"pending", "creating"}, now).
		Where("NOT EXISTS (?)", s.db.Model(&ProcessedUpdate{}).Select("1").Where("done = ? AND poll_id = vfy.poll_id AND poll_uid = vfy.uid AND received_at <= vfy.deadline", false)).Order("deadline asc").Limit(100).Find(&rows).Error
	return rows, err
}

// 答题和超时竞争同一条状态；封禁与会话关闭必须一起提交。
func (s *Store) FinishVerification(ctx context.Context, uid int64, pollID string, answer *int, now time.Time) (Verification, bool, error) {
	var row Verification
	changed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, "uid = ?", uid).Error; err != nil {
			return err
		}
		if row.State != "pending" || row.PollID != pollID {
			return nil
		}
		if answer == nil {
			if now.Before(row.Deadline) {
				return nil
			}
			var count int64
			if err := tx.Model(&ProcessedUpdate{}).Where("done = ? AND poll_uid = ? AND poll_id = ? AND received_at <= ?", false, uid, pollID, row.Deadline).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return nil
			}
		}
		if answer != nil && now.Before(row.Deadline) && *answer == row.Correct {
			row.State = "passed"
		} else {
			row.State = "blocked"
			row.Reason = "回答错误"
			if !now.Before(row.Deadline) {
				row.Reason = "验证超时"
			}
			row.Strikes++
			row.Permanent = row.Failure == "permanent"
			if row.Permanent {
				row.BlockedUntil = nil
				if err := tx.Model(&User{}).Where("uid = ?", uid).Update("status", StatusBanned).Error; err != nil {
					return err
				}
			} else {
				duration := 5 * time.Minute
				if row.Failure == "gradient" {
					duration = min(24*time.Hour, duration<<min(row.Strikes-1, 9))
				}
				until := now.Add(duration)
				row.BlockedUntil = &until
			}
			if err := tx.Model(&Session{}).Where("uid = ?", uid).Update("active", false).Error; err != nil {
				return err
			}
		}
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		if err := queueVerificationCleanup(tx, row); err != nil {
			return err
		}
		kinds := []string{"failure_user", "failure_owner"}
		if row.State == "passed" {
			kinds = []string{"support"}
		}
		for _, kind := range kinds {
			if err := queueVerificationJob(tx, row, kind); err != nil {
				return err
			}
		}
		changed = true
		return nil
	})
	return row, changed, err
}

// 按本次验证标识解除，旧通知不能解除后来的封禁。
func (s *Store) ReleaseVerification(ctx context.Context, uid int64, token string, ownerID int64, messageID int) (bool, error) {
	changed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row Verification
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, "uid = ?", uid).Error; err != nil {
			return err
		}
		expected := row.Generation
		if expected == "" {
			expected = strconv.FormatInt(row.Deadline.Unix(), 10)
		}
		if row.State != "blocked" || expected != token {
			return queueDeleteVerificationMessage(tx, ownerID, messageID)
		}
		permanent := row.Permanent
		result := tx.Model(&Verification{}).Where("uid = ? AND state = ? AND deadline = ?", uid, "blocked", row.Deadline).Updates(map[string]interface{}{"state": "passed", "permanent": false, "blocked_until": nil, "strikes": 0})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		if permanent {
			if err := tx.Model(&User{}).Where("uid = ?", uid).Update("status", StatusNormal).Error; err != nil {
				return err
			}
		}
		if err := queueDeleteVerificationMessage(tx, ownerID, messageID); err != nil {
			return err
		}
		if err := queueVerificationJob(tx, row, "released"); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed, err
}
