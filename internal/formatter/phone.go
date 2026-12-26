package formatter

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/iiishop/human-api/internal/core"
)

func literal(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		if strings.ContainsRune("!#*+-.[\\]_`~<>()|&", r) {
			return r + 0xfee0
		}
		return r
	}, strings.TrimSpace(s))
}

func source(s string) string {
	if strings.TrimSpace(s) == "" {
		return "来源未提供"
	}
	return literal(s)
}

// Correction is sent as an unbound message, so only the original question
// can be the target of the next reply.
func Correction(r core.HumanRequest) string {
	switch r.Kind {
	case "choose", "review":
		if r.Constraints.RequireAnnotate {
			return Hint(r)
		}
		return "请引用原提问，重发全部编号，如 " + example(r)
	case "confirm":
		return "请引用原提问回 " + confirmation
	default:
		return "请引用原提问，重发完整内容（" + inputHint(r) + "）。"
	}
}

const confirmation = "`y` 批准、`n` 拒绝，或 `later 30m` 顺延"

func Hint(r core.HumanRequest) string {
	switch r.Kind {
	case "confirm":
		return "引用本条回复 " + confirmation
	case "choose", "review":
		if r.Constraints.RequireAnnotate {
			return "须在本机卡片选图并填写区域批注。"
		}
		if r.Constraints.Ordered {
			return "引用本条按优先级回复编号，如 " + example(r)
		}
		return "引用本条回复编号，如 " + example(r)
	default:
		return "引用本条回复" + inputHint(r)
	}
}

func example(r core.HumanRequest) string {
	var ids []string
	for i := 1; i <= r.Constraints.Min; i++ {
		ids = append(ids, fmt.Sprint(i))
	}
	return "`" + strings.Join(ids, ",") + "`"
}

func inputHint(r core.HumanRequest) string {
	if r.Kind == "ask" || r.AllowFile {
		return "文字，或发照片、文件、语音（合计 ≤ 8 MiB）"
	}
	if r.Multiline {
		return "文字，可换行"
	}
	return "一行文字"
}

func Phone(r core.HumanRequest, now time.Time, link string, missing []int) string {
	title := literal(r.Title)
	if r.Danger {
		title = "高风险 · " + title
	}
	if len(r.Options) > 0 {
		s := r.Constraints
		title += fmt.Sprintf(" · 选 %d", s.Min)
		if s.Max != s.Min {
			title += fmt.Sprintf("–%d", s.Max)
		}
		title += " 项"
	}
	lines := []string{"**[#" + r.ShortID + "]** " + source(r.SourceHost) + " / " + source(r.SourceApp), "**" + title + "**"}
	if r.Status == "snoozed" {
		lines = append(lines, "已顺延，仍待答复。")
	}
	if r.Body != "" {
		lines = append(lines, "说明 · "+literal(r.Body))
	}
	if r.Kind == "review" {
		lines = append(lines, fmt.Sprintf("共 %d 张 · 按图上编号选择", len(r.Options)))
		for _, n := range missing {
			lines = append(lines, fmt.Sprintf("图 %d 未载入，请在本机查看原图。", n))
		}
	} else {
		for i, opt := range r.Options {
			lines = append(lines, fmt.Sprintf("%d · %s", i+1, literal(opt)))
		}
		if len(r.Attachments) > 0 {
			lines = append(lines, "附件请在本机查看。")
		}
	}
	if link != "" {
		lines = append(lines, "[打开请求卡片]("+link+")")
	}
	remaining := "不足 1 分钟"
	if m := int(r.Expires.Sub(now) / time.Minute); m > 0 {
		remaining = fmt.Sprintf("%d 分钟", m)
	}
	lines = append(lines, r.Expires.UTC().Format("2006/01/02 15:04 UTC")+" 截止 · 发出时剩 "+remaining, Hint(r))
	return strings.Join(lines, "  \n")
}

func Receipt(r core.HumanRequest, channel string) string {
	tag := "[#" + r.ShortID + "] "
	switch r.Status {
	case "expired":
		return "⏰ " + tag + "已过期，无需回复。"
	case "cancelled":
		return tag + "发起方已取消。"
	}
	if r.Via != channel {
		return tag + "已在其他入口处理，无需回复。"
	}
	result := ""
	switch r.Response.Action {
	case "approve":
		result = "已批准，"
	case "reject":
		result = "已拒绝，"
	default:
		if len(r.Response.Selected) > 0 {
			var ids []string
			for _, i := range r.Response.Selected {
				ids = append(ids, fmt.Sprint(i))
			}
			result = "已选 " + strings.Join(ids, "、") + "，"
		}
		if n := len(r.Response.Attachments); n > 0 {
			result = fmt.Sprintf("含 %d 个附件，", n)
		}
	}
	return "✅ " + tag + result + "已回传给 " + source(r.SourceApp) + "。"
}

// Parts leaves space for the header and for UTF-16 clients. Prefer hard
// line breaks so ordinary numbered options stay together.
func Parts(r core.HumanRequest, text string) []string {
	const limit = 9000
	rest := []rune(text)
	var parts []string
	for len(rest) > limit {
		n := limit
		for n > limit/2 && rest[n-1] != '\n' {
			n--
		}
		if n == limit/2 {
			n = limit
		}
		parts = append(parts, string(rest[:n]))
		rest = rest[n:]
	}
	parts = append(parts, string(rest))
	if len(parts) > 1 {
		for i := range parts {
			parts[i] = fmt.Sprintf("**[#%s] · %d/%d**  \n%s", r.ShortID, i+1, len(parts), parts[i])
		}
	}
	return parts
}
