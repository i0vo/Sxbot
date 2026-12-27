package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type Store struct {
	db *gorm.DB
}

type Config struct {
	Type string
	File string
	Host string
	Port int
	User string
	Pass string
	Name string
	SSL  string
	Max  int32
}

type UserStatus string

const (
	StatusNormal UserStatus = "正常"
	StatusBanned UserStatus = "封禁"
)

type User struct {
	ID       uint64     `gorm:"primaryKey"`
	Name     string     `gorm:"not null;default:''"`
	Uname    string     `gorm:"not null;default:''"`
	UID      int64      `gorm:"not null;uniqueIndex"`
	RegAt    time.Time  `gorm:"not null;autoCreateTime"`
	ActiveAt time.Time  `gorm:"not null;autoUpdateTime"`
	Status   UserStatus `gorm:"not null;default:'正常';check:status IN ('正常','封禁')"`
}

type Setting struct {
	Key         string `gorm:"primaryKey"`
	Value       string `gorm:"type:text;not null"`
	Kind        string `gorm:"not null;default:'text'"`
	Caption     string `gorm:"type:text;not null;default:''"`
	Buttons     string `gorm:"type:text;not null;default:''"`
	Keyboard    string `gorm:"type:text;not null;default:''"`
	SessionMode string `gorm:"not null;default:'manual'"`
}

type Welcome struct {
	ID      uint64    `gorm:"primaryKey;autoIncrement"`
	Enabled bool      `gorm:"not null;default:true"`
	Weight  int       `gorm:"not null;default:1"`
	Value   string    `gorm:"type:text;not null"`
	Kind    string    `gorm:"not null;default:'text'"`
	Caption string    `gorm:"type:text;not null;default:''"`
	Buttons string    `gorm:"type:text;not null;default:''"`
	Created time.Time `gorm:"autoCreateTime"`
}

type Session struct {
	UID      int64      `gorm:"primaryKey"`
	ThreadID int        `gorm:"not null"`
	ChatID   int64      `gorm:"not null"`
	Active   bool       `gorm:"not null;default:true"`
	LastAt   *time.Time `gorm:"autoUpdateTime;index"`
}

type ProcessedUpdate struct {
	PollID     string `gorm:"index"`
	PollUID    int64
	Payload    string `gorm:"type:text;not null;default:''"`
	ReceivedAt *time.Time
	ID         int64      `gorm:"primaryKey"`
	Done       bool       `gorm:"not null;default:false"`
	CreatedAt  *time.Time `gorm:"autoCreateTime;index"`
	ClaimedAt  *time.Time `gorm:"index"`
}

type Admin struct {
	UID     int64  `gorm:"primaryKey"`
	Name    string `gorm:"not null;default:''"`
	Uname   string `gorm:"not null;default:''"`
	Enabled bool   `gorm:"not null;default:true"`
}

func (Welcome) TableName() string { return "wel" }

func (Setting) TableName() string { return "cfg" }

func (User) TableName() string { return "usr" }

func Open(ctx context.Context, cfg Config) (*Store, error) {
	var driver gorm.Dialector
	switch cfg.Type {
	case "", "postgres":
		driver = postgres.Open(cfg.dsn())
	case "sqlite":
		if cfg.File == "" {
			return nil, errors.New("SQLite file path is required")
		}
		path, err := filepath.Abs(cfg.File)
		if err != nil {
			return nil, fmt.Errorf("resolve SQLite file: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, fmt.Errorf("create SQLite directory: %w", err)
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, fmt.Errorf("create SQLite file: %w", err)
		}
		if err := file.Close(); err != nil {
			return nil, fmt.Errorf("close SQLite file: %w", err)
		}
		// Keep Windows drive letters intact in SQLite file URIs.
		dsn := "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
		driver = sqlite.Open(dsn + "?_pragma=busy_timeout(5000)")
	default:
		return nil, fmt.Errorf("unsupported database type %q", cfg.Type)
	}
	db, err := gorm.Open(driver, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get database handle: %w", err)
	}
	max := int(cfg.Max)
	if cfg.Type == "sqlite" {
		// Serialize local writes; SQLite does not support PostgreSQL row locks.
		max = 1
	}
	sqlDB.SetMaxOpenConns(max)
	sqlDB.SetMaxIdleConns(max)
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	if err := migrateVerificationGeneration(ctx, db); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("backfill verification generation: %w", err)
	}
	if err := db.WithContext(ctx).AutoMigrate(&User{}, &Setting{}, &Welcome{}, &Session{}, &ProcessedUpdate{}, &Admin{}, &Verification{}, &VerificationJob{}); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	if err := migrateSettings(ctx, db); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate settings: %w", err)
	}
	return &Store{db: db}, nil
}

// migrateSettings separates legacy bottom-keyboard data from welcome data.
// It is idempotent: an existing keyboard row always wins, while the legacy
// value remains untouched as a rollback copy.
func migrateSettings(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var keyboard Setting
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&keyboard, "key = ?", "keyboard").Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		var legacy Setting
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&legacy, "key = ?", "welcome").Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if legacy.Keyboard == "" {
			return nil
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Setting{
			Key:      "keyboard",
			Value:    "",
			Kind:     "keyboard",
			Caption:  "",
			Buttons:  "",
			Keyboard: legacy.Keyboard,
		}).Error
	})
}

func (Session) TableName() string         { return "ses" }
func (ProcessedUpdate) TableName() string { return "upd" }
func (Admin) TableName() string           { return "adm" }

func (s *Store) Admins(ctx context.Context) ([]Admin, error) {
	var rows []Admin
	err := s.db.WithContext(ctx).Order("uid asc").Find(&rows).Error
	return rows, err
}
func (s *Store) SaveAdmin(ctx context.Context, row Admin) error {
	return s.db.WithContext(ctx).Save(&row).Error
}
func (s *Store) UpdateAdminProfile(ctx context.Context, uid int64, name, uname string) error {
	return s.db.WithContext(ctx).Model(&Admin{}).Where("uid = ?", uid).Updates(map[string]interface{}{"name": name, "uname": uname}).Error
}
func (s *Store) DeleteAdmin(ctx context.Context, uid int64) error {
	return s.db.WithContext(ctx).Delete(&Admin{}, "uid = ?", uid).Error
}
func (s *Store) ToggleAdmin(ctx context.Context, uid int64) error {
	return s.db.WithContext(ctx).Model(&Admin{}).Where("uid = ?", uid).UpdateColumn("enabled", gorm.Expr("NOT enabled")).Error
}
func (s *Store) IsAdmin(ctx context.Context, uid int64) (bool, error) {
	var row Admin
	err := s.db.WithContext(ctx).Where("uid = ? AND enabled = ?", uid, true).First(&row).Error
	return err == nil, err
}

func (s *Store) Session(ctx context.Context, uid, chatID int64) (Session, error) {
	var row Session
	err := s.db.WithContext(ctx).First(&row, "uid = ? AND chat_id = ?", uid, chatID).Error
	return row, err
}

func (s *Store) SessionByThread(ctx context.Context, threadID int, chatID int64) (Session, error) {
	var row Session
	err := s.db.WithContext(ctx).First(&row, "thread_id = ? AND chat_id = ?", threadID, chatID).Error
	return row, err
}

func (s *Store) SaveSession(ctx context.Context, row Session) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		if !row.Active {
			return nil
		}
		return tx.Model(&Verification{}).Where("uid = ? AND state = ?", row.UID, "passed").Update("state", "idle").Error
	})
}

func (s *Store) SetSessionActive(ctx context.Context, uid int64, active bool) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&Session{}).Where("uid = ?", uid).Updates(map[string]interface{}{"active": active, "last_at": time.Now()}).Error; err != nil {
			return err
		}
		if !active {
			return nil
		}
		return tx.Model(&Verification{}).Where("uid = ? AND state = ?", uid, "passed").Update("state", "idle").Error
	})
}

func (s *Store) TouchSession(ctx context.Context, uid int64) error {
	return s.db.WithContext(ctx).Model(&Session{}).Where("uid = ?", uid).Update("last_at", time.Now()).Error
}

func (s *Store) ActiveSessions(ctx context.Context) ([]Session, error) {
	var rows []Session
	err := s.db.WithContext(ctx).Where("active = ?", true).Find(&rows).Error
	return rows, err
}

func (s *Store) DeleteSession(ctx context.Context, uid int64) error {
	return s.db.WithContext(ctx).Delete(&Session{}, "uid = ?", uid).Error
}

func (s *Store) BeginUpdate(ctx context.Context, id int64) (bool, error) {
	var accepted bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row ProcessedUpdate
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, "id = ?", id).Error
		now := time.Now()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			row = ProcessedUpdate{ID: id, ClaimedAt: &now}
			accepted = tx.Create(&row).Error == nil
			return nil
		}
		if err != nil {
			return err
		}
		if row.Done {
			accepted = false
			return nil
		}
		if row.ClaimedAt != nil && time.Since(*row.ClaimedAt) < 5*time.Minute {
			accepted = false
			return nil
		}
		accepted = true
		return tx.Model(&row).Update("claimed_at", &now).Error
	})
	return accepted, err
}

func (s *Store) CompleteUpdate(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Model(&ProcessedUpdate{}).Where("id = ?", id).Updates(map[string]interface{}{"done": true, "claimed_at": nil, "payload": ""}).Error
}

func (s *Store) CleanupUpdates(ctx context.Context, before time.Time) error {
	return s.db.WithContext(ctx).Where("done = ? AND (created_at IS NULL OR created_at < ?)", true, before).Delete(&ProcessedUpdate{}).Error
}

func (s *Store) SetUserStatus(ctx context.Context, uid int64, status UserStatus) error {
	return s.db.WithContext(ctx).Model(&User{}).Where("uid = ?", uid).Update("status", status).Error
}

func (s *Store) UserStatus(ctx context.Context, uid int64) (UserStatus, error) {
	var row User
	err := s.db.WithContext(ctx).Select("status").First(&row, "uid = ?", uid).Error
	return row.Status, err
}

func (s *Store) UserByUID(ctx context.Context, uid int64) (User, error) {
	var row User
	err := s.db.WithContext(ctx).Where("uid = ?", uid).First(&row).Error
	return row, err
}

func (s *Store) Welcomes(ctx context.Context) ([]Welcome, error) {
	var rows []Welcome
	err := s.db.WithContext(ctx).Order("id asc").Find(&rows).Error
	return rows, err
}

func (s *Store) SaveWelcome(ctx context.Context, row *Welcome) error {
	if row.Weight < 1 {
		row.Weight = 1
	}
	if row.Weight > 5 {
		row.Weight = 5
	}
	return s.db.WithContext(ctx).Save(row).Error
}

func (s *Store) DeleteWelcome(ctx context.Context, id uint64) error {
	return s.db.WithContext(ctx).Delete(&Welcome{}, id).Error
}

func (s *Store) ToggleWelcome(ctx context.Context, id uint64) error {
	var row Welcome
	if err := s.db.WithContext(ctx).First(&row, id).Error; err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&row).Update("enabled", !row.Enabled).Error
}

func (s *Store) BumpWelcomeWeight(ctx context.Context, id uint64) error {
	var row Welcome
	if err := s.db.WithContext(ctx).First(&row, id).Error; err != nil {
		return err
	}
	row.Weight++
	if row.Weight > 5 {
		row.Weight = 1
	}
	return s.db.WithContext(ctx).Model(&row).Update("weight", row.Weight).Error
}

func (s *Store) ActiveWelcome(ctx context.Context) (Welcome, error) {
	var rows []Welcome
	if err := s.db.WithContext(ctx).Where("enabled = ?", true).Order("weight desc").Find(&rows).Error; err != nil {
		return Welcome{}, err
	}
	if len(rows) == 0 {
		return Welcome{}, gorm.ErrRecordNotFound
	}
	max := rows[0].Weight
	pool := make([]Welcome, 0, len(rows))
	for _, row := range rows {
		if row.Weight != max {
			break
		}
		pool = append(pool, row)
	}
	return pool[rand.Intn(len(pool))], nil
}

func (s *Store) Welcome(ctx context.Context) (string, error) {
	var setting Setting
	err := s.db.WithContext(ctx).First(&setting, "key = ?", "welcome").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return setting.Value, err
}

func (s *Store) SetWelcome(ctx context.Context, value string) error {
	var setting Setting
	err := s.db.WithContext(ctx).First(&setting, "key = ?", "welcome").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.WithContext(ctx).Create(&Setting{Key: "welcome", Value: value, Kind: "text", Caption: ""}).Error
	}
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&setting).Updates(map[string]interface{}{
		"value":   value,
		"kind":    "text",
		"caption": "",
	}).Error
}

type WelcomeAsset struct {
	Kind    string
	ID      string
	Caption string
	Buttons string
}

func (s *Store) WelcomeAsset(ctx context.Context) (WelcomeAsset, error) {
	var setting Setting
	if err := s.db.WithContext(ctx).First(&setting, "key = ?", "welcome").Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return WelcomeAsset{}, nil
		}
		return WelcomeAsset{}, err
	}
	return WelcomeAsset{Kind: setting.Kind, ID: setting.Value, Caption: setting.Caption, Buttons: setting.Buttons}, nil
}

func (s *Store) SetWelcomeAsset(ctx context.Context, asset WelcomeAsset) error {
	var setting Setting
	err := s.db.WithContext(ctx).First(&setting, "key = ?", "welcome").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.WithContext(ctx).Create(&Setting{Key: "welcome", Value: asset.ID, Kind: asset.Kind, Caption: asset.Caption}).Error
	}
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&setting).Updates(map[string]interface{}{"value": asset.ID, "kind": asset.Kind, "caption": asset.Caption}).Error
}

func (s *Store) SetButtons(ctx context.Context, buttons any) error {
	raw, err := json.Marshal(buttons)
	if err != nil {
		return err
	}
	var setting Setting
	err = s.db.WithContext(ctx).First(&setting, "key = ?", "welcome").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.WithContext(ctx).Create(&Setting{
			Key:     "welcome",
			Kind:    "text",
			Buttons: string(raw),
		}).Error
	}
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&setting).Update("buttons", string(raw)).Error
}

func (s *Store) Buttons(ctx context.Context) (string, error) {
	var setting Setting
	if err := s.db.WithContext(ctx).First(&setting, "key = ?", "welcome").Error; err != nil {
		return "", err
	}
	return setting.Buttons, nil
}

func (s *Store) Keyboard(ctx context.Context) (string, error) {
	var setting Setting
	err := s.db.WithContext(ctx).First(&setting, "key = ?", "keyboard").Error
	if err == nil {
		return setting.Keyboard, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	// Read the legacy column once so existing deployments keep their keyboard
	// until the next save migrates it to the independent setting row.
	if err := s.db.WithContext(ctx).First(&setting, "key = ?", "welcome").Error; err != nil {
		return "", err
	}
	return setting.Keyboard, nil
}

func (s *Store) SetKeyboard(ctx context.Context, value string) error {
	var setting Setting
	err := s.db.WithContext(ctx).First(&setting, "key = ?", "keyboard").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.WithContext(ctx).Create(&Setting{Key: "keyboard", Kind: "keyboard", Keyboard: value}).Error
	}
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&setting).Update("keyboard", value).Error
}

func (s *Store) SessionMode(ctx context.Context) (string, error) {
	var row Setting
	if err := s.db.WithContext(ctx).First(&row, "key = ?", "welcome").Error; err != nil {
		return "manual", err
	}
	if row.SessionMode == "" {
		return "manual", nil
	}
	return row.SessionMode, nil
}

func (s *Store) SetSessionMode(ctx context.Context, mode string) error {
	if mode != "permanent" && mode != "ten_min" && mode != "manual" {
		return fmt.Errorf("invalid session mode")
	}
	var row Setting
	err := s.db.WithContext(ctx).First(&row, "key = ?", "welcome").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.WithContext(ctx).Create(&Setting{Key: "welcome", Kind: "text", SessionMode: mode}).Error
	}
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&row).Update("session_mode", mode).Error
}

func (c Config) dsn() string {
	return (&url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.User, c.Pass),
		Host:   net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path:   c.Name,
		RawQuery: url.Values{
			"sslmode": []string{c.SSL},
		}.Encode(),
	}).String()
}

func (s *Store) Close() {
	db, err := s.db.DB()
	if err == nil {
		_ = db.Close()
	}
}

func (s *Store) SaveUser(ctx context.Context, uid int64, name, uname string) error {
	user := User{
		UID:      uid,
		Name:     name,
		Uname:    uname,
		ActiveAt: time.Now(),
		Status:   StatusNormal,
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "uid"}},
		DoUpdates: clause.AssignmentColumns([]string{"name", "uname", "active_at"}),
	}).Create(&user).Error
}

func (s *Store) UserCount(ctx context.Context) (int64, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&User{}).Count(&count).Error
	return count, err
}
