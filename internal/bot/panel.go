package bot

import (
	"fmt"
	"html"
	"strings"

	"github.com/i0vo/Sxbot/internal/store"
)

func welcomeSummary(value string) string {
	plain := html.UnescapeString(htmlTagPattern.ReplaceAllString(value, ""))
	return html.EscapeString(short(strings.Join(strings.Fields(plain), " "), 72))
}

func welcomeListPanel(rows []store.Welcome, expires int64) (string, inlineMarkup) {
	var out strings.Builder
	fmt.Fprintf(&out, "<b>欢迎消息</b>\n用户发送 /start 后收到的内容，共 %d 条。\n", len(rows))
	keyboard := [][]inlineButton{{customButton("新建欢迎消息", "5773677501825945508", "primary", fmt.Sprintf("welcome:create:%d", expires))}}
	if len(rows) == 0 {
		out.WriteString("\n还没有欢迎消息，点击下方按钮创建。\n")
	}
	for _, row := range rows {
		state, toggle := "停用", "启用"
		if row.Enabled {
			state, toggle = "启用", "停用"
		}
		value := row.Value
		if row.Kind != "text" {
			value = row.Caption
		}
		if strings.TrimSpace(value) == "" {
			value = "媒体消息（无说明文字）"
		}
		fmt.Fprintf(&out, "\n<b>#%d</b> · %s · 权重 %d\n<blockquote>%s</blockquote>\n", row.ID, state, row.Weight, welcomeSummary(value))
		keyboard = append(keyboard, []inlineButton{
			customButton(fmt.Sprintf("编辑 #%d", row.ID), "6037286673010660132", "primary", fmt.Sprintf("welcome:open:%d:%d", row.ID, expires)),
			customButton(fmt.Sprintf("预览 #%d", row.ID), "5884351885556585857", "", fmt.Sprintf("welcome:preview:%d:%d", row.ID, expires)),
			customButton(fmt.Sprintf("%s #%d", toggle, row.ID), "6039587087559168309", "", fmt.Sprintf("welcome:toggle:%d:%d", row.ID, expires)),
			customButton(fmt.Sprintf("#%d 权重 %d→%d", row.ID, row.Weight, row.Weight%5+1), "5776424837786374634", "", fmt.Sprintf("welcome:weight:%d:%d", row.ID, expires)),
		})
	}
	out.WriteString("\n<blockquote expandable>发送规则：从已启用的消息中，选权重最高的一条发送；同权重时随机选一条。</blockquote>")
	keyboard = append(keyboard, []inlineButton{customButton("返回配置", "5766902139376898645", "", fmt.Sprintf("welcome:panel:%d", expires))})
	return out.String(), inlineMarkup{InlineKeyboard: keyboard}
}

func welcomeEditorPanel(id uint64, draft string, rows [][]editButton, expires int64) (string, inlineMarkup) {
	if strings.TrimSpace(draft) == "" {
		draft = "尚未设置内容"
	}
	title := "新建欢迎消息"
	if id != 0 {
		title = fmt.Sprintf("编辑欢迎消息 #%d", id)
	}
	content := fmt.Sprintf("<b>%s</b>\n\n<blockquote>%s</blockquote>\n格式：<b>粗体</b> · <i>斜体</i> · <u>下划线</u> · <code>代码</code> · <a href=\"URL\">链接</a> · <blockquote>引用</blockquote>\n\n点击按钮编辑；完成后保存。", title, welcomeSummary(draft))
	keyboard := [][]inlineButton{{
		customButton("修改消息内容", "6037286673010660132", "primary", fmt.Sprintf("welcome:body:%d", expires)),
		customButton("预览消息", "5884351885556585857", "", fmt.Sprintf("welcome:draft:%d", expires)),
	}}
	for r, line := range rows {
		buttons := make([]inlineButton, 0, len(line))
		for c, button := range line {
			label := button.Text
			if label == "" {
				label = "未命名按钮"
			}
			buttons = append(buttons, customButton(label, buttonIcon(button), buttonStyle(button.Color), fmt.Sprintf("welcome:button:%d:%d:%d", r, c, expires)))
		}
		if len(buttons) > 0 {
			keyboard = append(keyboard, buttons)
		}
		keyboard = append(keyboard, []inlineButton{
			customButton(fmt.Sprintf("↑ 第%d行：添加", r+1), "5773677501825945508", "", fmt.Sprintf("welcome:add:%d:%d", r, expires)),
			customButton(fmt.Sprintf("↑ 第%d行：删末个", r+1), "6039505337151655702", "", fmt.Sprintf("welcome:buttondelete:%d:%d", r, expires)),
			customButton(fmt.Sprintf("↑ 删除第%d行", r+1), "6039505337151655702", "", fmt.Sprintf("welcome:rowdelete:%d:%d", r, expires)),
		})
	}
	keyboard = append(keyboard, []inlineButton{customButton("新增一行按钮", "6035162669948867129", "", fmt.Sprintf("welcome:line:%d", expires))}, []inlineButton{
		customButton("保存消息", "5938368005611195877", "success", fmt.Sprintf("welcome:home:%d", expires)),
		customButton("不保存，返回", "5766902139376898645", "", fmt.Sprintf("welcome:list:%d", expires)),
	})
	if id != 0 {
		keyboard = append(keyboard, []inlineButton{customButton("删除此消息", "6039505337151655702", "danger", fmt.Sprintf("welcome:remove:%d:%d", id, expires))})
	}
	return content, inlineMarkup{InlineKeyboard: keyboard}
}
