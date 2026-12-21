package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/i0vo/Sxbot/internal/store"
)

func TestWelcomeInlinePanels(t *testing.T) {
	content, markup := welcomeListPanel([]store.Welcome{{ID: 7, Enabled: true, Weight: 3, Kind: "text", Value: `<b>Help</b> &lt;script&gt;`}}, 1234567890)
	if !strings.Contains(content, "&lt;script&gt;") || strings.Contains(content, "<script>") || strings.Contains(content, "<tg-button") {
		t.Fatal("unexpected body markup")
	}
	found := map[string]bool{}
	for _, line := range markup.InlineKeyboard {
		for _, button := range line {
			found[button.Data] = true
		}
	}
	for _, action := range []string{"welcome:open:7:1234567890", "welcome:toggle:7:1234567890", "welcome:preview:7:1234567890", "welcome:weight:7:1234567890"} {
		if !found[action] {
			t.Fatalf("missing inline action %s", action)
		}
	}
	if markup.InlineKeyboard[1][1].Text != "预览 #7" || markup.InlineKeyboard[1][2].Text != "停用 #7" || markup.InlineKeyboard[1][3].Text != "#7 权重 3→4" {
		t.Fatal("list actions must identify their target and next state")
	}
	body, editor := welcomeEditorPanel(7, "hello", [][]editButton{{{Text: `A & B "test"`}}}, 1234567890)
	if strings.Contains(body, "<tg-button") {
		t.Fatal("embedded buttons in editor")
	}
	if !strings.Contains(body, `<b>粗体</b>`) || !strings.Contains(body, `<a href="URL">链接</a>`) {
		t.Fatal("editor should show supported HTML syntax")
	}
	found = map[string]bool{}
	labelFound := false
	for _, line := range editor.InlineKeyboard {
		for _, button := range line {
			found[button.Data] = true
			if button.Text == `A & B "test"` {
				labelFound = true
			}
		}
	}
	if !labelFound {
		t.Fatal("inline label changed")
	}
	if editor.InlineKeyboard[1][0].Icon != "" {
		t.Fatal("unset custom button must not receive a default icon")
	}
	for _, action := range []string{"welcome:button:0:0:1234567890", "welcome:home:1234567890", "welcome:remove:7:1234567890"} {
		if !found[action] {
			t.Fatalf("missing editor action %s", action)
		}
	}
	_, unsaved := welcomeEditorPanel(0, "hello", nil, 1)
	for _, line := range unsaved.InlineKeyboard {
		for _, button := range line {
			if strings.HasPrefix(button.Data, "welcome:remove:") {
				t.Fatal("unsaved message deletion")
			}
		}
	}
}

func TestInlinePanelRequests(t *testing.T) {
	content, markup := welcomeListPanel(nil, 1234567890)
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var payload struct {
			RichMessage struct {
				HTML string `json:"html"`
			} `json:"rich_message"`
			Text        string       `json:"text"`
			ReplyMarkup inlineMarkup `json:"reply_markup"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		body := payload.Text
		if r.URL.Path == "/editMessageText" {
			body = payload.RichMessage.HTML
		}
		if body != content || strings.Contains(body, "<tg-button") {
			t.Error("unexpected message body")
		}
		if len(payload.ReplyMarkup.InlineKeyboard) != 2 || payload.ReplyMarkup.InlineKeyboard[0][0].Data != "welcome:create:1234567890" {
			t.Error("missing inline keyboard")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	defer server.Close()
	b := &Bot{apiURL: server.URL, client: server.Client()}
	if err := b.sendRichMessage(context.Background(), 123, content, markup); err != nil {
		t.Fatal(err)
	}
	if b.msgID != 42 {
		t.Fatal("sent panel ID was not saved")
	}
	if err := b.editRichMessage(context.Background(), 123, 42, content, markup); err != nil {
		t.Fatal(err)
	}
	if strings.Join(paths, ",") != "/sendMessage,/editMessageText" {
		t.Fatalf("wrong API methods: %v", paths)
	}
}
