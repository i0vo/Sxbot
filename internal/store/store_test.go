package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLitePersistence(t *testing.T) {
	ctx := context.Background()
	cfg := Config{Type: "sqlite", File: filepath.Join(t.TempDir(), "data space", "sxbot.db"), Max: 10}
	s, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := os.Stat(cfg.File); err != nil {
		t.Fatal(err)
	}
	for _, model := range []interface{}{&User{}, &Setting{}, &Welcome{}, &Session{}, &ProcessedUpdate{}, &Admin{}} {
		if !s.db.Migrator().HasTable(model) {
			t.Fatalf("missing table for %T", model)
		}
	}
	if err := s.SaveUser(ctx, 123, "test", "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveUser(ctx, 123, "updated", "updated"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAdmin(ctx, Admin{UID: 123, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.ToggleAdmin(ctx, 123); err != nil {
		t.Fatal(err)
	}
	admins, err := s.Admins(ctx)
	if err != nil || len(admins) != 1 || admins[0].Enabled {
		t.Fatalf("admin toggle: %v, %v", admins, err)
	}
	if err := s.db.Create(&Setting{Key: "welcome", Value: "hello", Keyboard: "[]"}).Error; err != nil {
		t.Fatal(err)
	}
	if ok, err := s.BeginUpdate(ctx, 1); err != nil || !ok {
		t.Fatalf("first claim: %v, %v", ok, err)
	}
	if ok, err := s.BeginUpdate(ctx, 1); err != nil || ok {
		t.Fatalf("duplicate claim: %v, %v", ok, err)
	}
	if err := s.CompleteUpdate(ctx, 1); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	user, err := s.UserByUID(ctx, 123)
	if err != nil || user.Name != "updated" {
		t.Fatalf("persisted user: %v, %v", user, err)
	}
	if keyboard, err := s.Keyboard(ctx); err != nil || keyboard != "[]" {
		t.Fatalf("legacy keyboard migration: %q, %v", keyboard, err)
	}
	if ok, err := s.BeginUpdate(ctx, 1); err != nil || ok {
		t.Fatalf("completed update after reopen: %v, %v", ok, err)
	}
	if err := s.CleanupUpdates(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
}
