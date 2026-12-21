package bot

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/i0vo/Sxbot/internal/store"
)

func (b *Bot) saveWelcome(ctx context.Context) error {
	b.mu.Lock()
	id := b.welcomeID
	draft := b.draft
	rows := append([][]editButton(nil), b.rows...)
	b.mu.Unlock()
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	row := &store.Welcome{ID: id, Enabled: true, Weight: 1, Value: draft, Kind: "text", Buttons: string(raw)}
	if id != 0 {
		items, err := b.store.Welcomes(ctx)
		if err != nil {
			return err
		}
		for _, item := range items {
			if item.ID == id {
				row.Enabled = item.Enabled
				row.Weight = item.Weight
				row.Kind = item.Kind
				row.Caption = item.Caption
				row.Value = draft
				break
			}
		}
	}
	if strings.HasPrefix(draft, "【媒体已挂载】") {
		asset, err := b.store.WelcomeAsset(ctx)
		if err == nil && asset.ID != "" {
			row.Kind, row.Value, row.Caption = asset.Kind, asset.ID, asset.Caption
		}
	}
	return b.store.SaveWelcome(ctx, row)
}
