package app

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/i0vo/Sxbot/internal/bot"
	"github.com/i0vo/Sxbot/internal/config"
	"github.com/i0vo/Sxbot/internal/netmode"
	"github.com/i0vo/Sxbot/internal/store"
)

func Run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	db, err := store.Open(ctx, store.Config{
		Type: cfg.DBType,
		File: cfg.DBFile,
		Host: cfg.DBHost,
		Port: cfg.DBPort,
		User: cfg.DBUser,
		Pass: cfg.DBPass,
		Name: cfg.DBName,
		SSL:  cfg.DBSSL,
		Max:  cfg.DBMax,
	})
	if err != nil {
		return err
	}
	defer db.Close()

	mode := netmode.Direct
	if cfg.ProxyOn {
		mode = netmode.Proxy
	}
	network, err := netmode.New(mode, cfg.Proxy)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: network, Timeout: 40 * time.Second}

	endpoint := strings.TrimRight(cfg.TGAPI, "/")
	telegram, err := bot.New(cfg.Token, endpoint, client, db, cfg.OwnerID, cfg.GroupID, cfg.ProxyOn, log)
	if err != nil {
		return err
	}
	return telegram.Run(ctx)
}
