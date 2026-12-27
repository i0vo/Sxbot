package bot

import (
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type richEntity struct {
	Type          string         `json:"type"`
	Offset        int            `json:"offset"`
	Length        int            `json:"length"`
	URL           string         `json:"url,omitempty"`
	Language      string         `json:"language,omitempty"`
	CustomEmojiID string         `json:"custom_emoji_id,omitempty"`
	User          *tgbotapi.User `json:"user,omitempty"`
}

type incomingUpdate struct {
	UpdateID      int64                   `json:"update_id"`
	Message       *incomingMessage        `json:"message,omitempty"`
	CallbackQuery *tgbotapi.CallbackQuery `json:"callback_query,omitempty"`
	PollAnswer    *pollAnswer             `json:"poll_answer,omitempty"`
}

type incomingMessage struct {
	tgbotapi.Message
	Entities        []richEntity `json:"entities,omitempty"`
	CaptionEntities []richEntity `json:"caption_entities,omitempty"`
	MessageThreadID int          `json:"message_thread_id,omitempty"`
}

func (m *incomingMessage) telegramMessage() *tgbotapi.Message {
	if m == nil {
		return nil
	}
	message := m.Message
	message.Entities = legacyEntities(m.Entities)
	message.CaptionEntities = legacyEntities(m.CaptionEntities)
	return &message
}

func (u incomingUpdate) telegramUpdate() tgbotapi.Update {
	return tgbotapi.Update{UpdateID: int(u.UpdateID), Message: u.Message.telegramMessage(), CallbackQuery: u.CallbackQuery}
}

type richSpan struct {
	start, end  int
	open, close string
	children    []*richSpan
}

var htmlTagPattern = regexp.MustCompile(`</?[A-Za-z][^>]*>`)
var unsafeHTMLPattern = regexp.MustCompile(`(?is)<(?:script|style|iframe|object|embed|svg|math|form|input|textarea|button)[^>]*>.*?</(?:script|style|iframe|object|embed|svg|math|form|input|textarea|button)\s*>`)
var tagNamePattern = regexp.MustCompile(`(?is)^</?\s*([a-z0-9-]+)`)
var hrefPattern = regexp.MustCompile(`(?is)\s+href\s*=\s*["']([^"']*)["']`)
var emojiIDPattern = regexp.MustCompile(`(?i)emoji-id\s*=\s*["']([0-9]+)["']`)

var allowedHTMLTags = map[string]bool{
	"b": true, "strong": true, "i": true, "em": true, "u": true, "ins": true,
	"s": true, "strike": true, "del": true, "tg-spoiler": true, "tg-emoji": true,
	"a": true, "code": true, "pre": true, "blockquote": true,
}

func cloneRichText(text string, entities []richEntity) string {
	if len(entities) == 0 {
		if htmlTagPattern.MatchString(text) {
			return sanitizeHTML(text)
		}
		return text
	}
	if strings.Contains(text, "<tg-emoji") {
		return sanitizeHTML(text)
	}
	if htmlTagPattern.MatchString(text) {
		return injectCustomEmojiHTML(sanitizeHTML(text), entities)
	}
	spans := make([]*richSpan, 0, len(entities))
	for _, entity := range entities {
		start, end, ok := utf16ByteRange(text, entity.Offset, entity.Length)
		if !ok {
			continue
		}
		open, close := richEntityTags(entity, text[start:end])
		if open == "" {
			continue
		}
		spans = append(spans, &richSpan{start: start, end: end, open: open, close: close})
	}
	if len(spans) == 0 {
		return text
	}
	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].start == spans[j].start {
			return spans[i].end > spans[j].end
		}
		return spans[i].start < spans[j].start
	})
	roots := make([]*richSpan, 0, len(spans))
	stack := make([]*richSpan, 0, len(spans))
	for _, span := range spans {
		for len(stack) > 0 && span.start >= stack[len(stack)-1].end {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 && span.end <= stack[len(stack)-1].end {
			parent := stack[len(stack)-1]
			parent.children = append(parent.children, span)
			stack = append(stack, span)
			continue
		}
		if len(stack) > 0 && span.start < stack[len(stack)-1].end {
			continue
		}
		roots = append(roots, span)
		stack = append(stack, span)
	}
	var out strings.Builder
	writeRichSpans(&out, text, roots, 0, len(text))
	return out.String()
}

func sanitizeHTML(text string) string {
	text = unsafeHTMLPattern.ReplaceAllString(text, "")
	return htmlTagPattern.ReplaceAllStringFunc(text, func(tag string) string {
		match := tagNamePattern.FindStringSubmatch(tag)
		if len(match) != 2 || !allowedHTMLTags[strings.ToLower(match[1])] {
			return html.EscapeString(tag)
		}
		name := strings.ToLower(match[1])
		if name == "a" && !strings.HasPrefix(strings.ToLower(hrefValue(tag)), "https://") && !strings.HasPrefix(strings.ToLower(hrefValue(tag)), "http://") && !strings.HasPrefix(strings.ToLower(hrefValue(tag)), "tg://") {
			return strings.Replace(tag, hrefValue(tag), "", 1)
		}
		if name == "tg-emoji" {
			id := emojiIDPattern.FindStringSubmatch(tag)
			if len(id) != 2 {
				return html.EscapeString(tag)
			}
			if strings.HasPrefix(tag, "</") {
				return "</tg-emoji>"
			}
			return `<tg-emoji emoji-id="` + id[1] + `">`
		}
		if strings.HasPrefix(tag, "</") {
			return "</" + name + ">"
		}
		if name == "blockquote" && strings.Contains(strings.ToLower(tag), "expandable") {
			return "<blockquote expandable>"
		}
		if name == "a" {
			url := hrefValue(tag)
			if url != "" {
				return `<a href="` + html.EscapeString(url) + `">`
			}
			return "<a>"
		}
		return "<" + name + ">"
	})
}

func hrefValue(tag string) string {
	match := hrefPattern.FindStringSubmatch(tag)
	if len(match) == 2 {
		return match[1]
	}
	return ""
}

func injectCustomEmojiHTML(text string, entities []richEntity) string {
	type replacement struct {
		start, end int
		value      string
	}
	items := make([]replacement, 0)
	for _, entity := range entities {
		if entity.Type != "custom_emoji" || entity.CustomEmojiID == "" {
			continue
		}
		start, end, ok := utf16ByteRange(text, entity.Offset, entity.Length)
		if !ok {
			continue
		}
		items = append(items, replacement{start, end, `<tg-emoji emoji-id="` + html.EscapeString(entity.CustomEmojiID) + `">` + text[start:end] + `</tg-emoji>`})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].start > items[j].start })
	for _, item := range items {
		text = text[:item.start] + item.value + text[item.end:]
	}
	return text
}

func richEntityTags(entity richEntity, value string) (string, string) {
	switch entity.Type {
	case "custom_emoji":
		if entity.CustomEmojiID == "" {
			return "", ""
		}
		return `<tg-emoji emoji-id="` + html.EscapeString(entity.CustomEmojiID) + `">`, `</tg-emoji>`
	case "bold":
		return "<b>", "</b>"
	case "italic":
		return "<i>", "</i>"
	case "underline":
		return "<u>", "</u>"
	case "strikethrough":
		return "<s>", "</s>"
	case "spoiler":
		return "<tg-spoiler>", "</tg-spoiler>"
	case "code":
		return "<code>", "</code>"
	case "pre":
		if entity.Language == "" {
			return "<pre>", "</pre>"
		}
		return `<pre><code class="language-` + html.EscapeString(entity.Language) + `">`, "</code></pre>"
	case "blockquote":
		return "<blockquote>", "</blockquote>"
	case "expandable_blockquote":
		return `<blockquote expandable>`, "</blockquote>"
	case "text_link":
		if entity.URL == "" {
			return "", ""
		}
		return `<a href="` + html.EscapeString(entity.URL) + `">`, "</a>"
	case "text_mention":
		if entity.User == nil {
			return "", ""
		}
		return `<a href="tg://user?id=` + strconv.FormatInt(int64(entity.User.ID), 10) + `">`, "</a>"
	case "url":
		return `<a href="` + html.EscapeString(value) + `">`, "</a>"
	case "mention":
		username := strings.TrimPrefix(value, "@")
		if username == "" {
			return "", ""
		}
		return `<a href="https://t.me/` + html.EscapeString(username) + `">`, "</a>"
	default:
		return "", ""
	}
}

func writeRichSpans(out *strings.Builder, text string, spans []*richSpan, from, to int) {
	for _, span := range spans {
		if span.start < from || span.end > to {
			continue
		}
		out.WriteString(html.EscapeString(text[from:span.start]))
		out.WriteString(span.open)
		innerEnd := span.start
		for _, child := range span.children {
			if child.start < innerEnd || child.end > span.end {
				continue
			}
			out.WriteString(html.EscapeString(text[innerEnd:child.start]))
			writeRichSpans(out, text, []*richSpan{child}, child.start, child.end)
			innerEnd = child.end
		}
		if innerEnd < span.end {
			out.WriteString(html.EscapeString(text[innerEnd:span.end]))
		}
		out.WriteString(span.close)
		from = span.end
	}
	if from < to {
		out.WriteString(html.EscapeString(text[from:to]))
	}
}

func utf16ByteRange(text string, offset, length int) (int, int, bool) {
	if offset < 0 || length <= 0 {
		return 0, 0, false
	}
	positions := map[int]int{0: 0}
	units := 0
	for byteIndex, r := range text {
		units += len(utf16.Encode([]rune{r}))
		positions[units] = byteIndex + len(string(r))
	}
	start, hasStart := positions[offset]
	end, hasEnd := positions[offset+length]
	return start, end, hasStart && hasEnd && end > start
}

func legacyEntities(entities []richEntity) []tgbotapi.MessageEntity {
	result := make([]tgbotapi.MessageEntity, 0, len(entities))
	for _, entity := range entities {
		result = append(result, tgbotapi.MessageEntity{Type: entity.Type, Offset: entity.Offset, Length: entity.Length, URL: entity.URL, Language: entity.Language, User: entity.User})
	}
	return result
}
