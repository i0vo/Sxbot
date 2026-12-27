package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/i0vo/Sxbot/internal/app"
	"github.com/i0vo/Sxbot/internal/config"
)

func main() {
	var token string
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if attr.Key == slog.TimeKey {
				return slog.Attr{}
			}
			if token != "" {
				if attr.Value.Kind() == slog.KindString {
					attr.Value = slog.StringValue(strings.ReplaceAll(attr.Value.String(), token, "[REDACTED]"))
				}
				if err, ok := attr.Value.Any().(error); ok {
					attr.Value = slog.StringValue(strings.ReplaceAll(err.Error(), token, "[REDACTED]"))
				}
			}
			return attr
		},
	}))
	cfg, err := config.Load()
	if err != nil {
		log.Error("load config", "err", err)
		os.Exit(1)
	}

	token = cfg.Token

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, cfg, log); err != nil {
		log.Error("run bot", "err", err)
		os.Exit(1)
	}
}
