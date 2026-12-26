package bb

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/iiishop/human-api/internal/core"
)

var short = regexp.MustCompile("^[0-9A-F]{3,8}$")

// The caller passes only previously delivered requests in this conversation.
// Keep closed codes in the candidate set so abbreviations cannot be reused.
func route(all []core.HumanRequest, ref, text string) (core.HumanRequest, string, string) {
	var zero, chosen core.HumanRequest
	const invalid = "引用或短码无效，请引用仍待处理的原消息回复。"
	count := 0
	for _, r := range all {
		if r.Active() {
			count++
			if ref == "" || ref == r.ID {
				chosen = r
			}
		}
	}
	if ref != "" && chosen.ID == "" {
		return zero, "", invalid
	}
	if count == 0 {
		return zero, "", ""
	}
	if words := strings.Fields(text); len(words) > 0 {
		head := strings.ToUpper(words[0])
		if strings.HasPrefix(head, "[#H-") {
			head = strings.TrimSuffix(head[2:], "]")
		}
		code, explicit := strings.CutPrefix(head, "H-")
		free := (ref != "" || count == 1) && (chosen.Kind == "ask" || chosen.Kind == "input")
		// In an already targeted text reply even an eight-digit date is data.
		// An all-numeric code can still be addressed explicitly with H-.
		looksLikeCode := strings.ContainsAny(code, "ABCDEF") && (len(code) == 8 || strings.ContainsAny(code, "0123456789"))
		bare := short.MatchString(code) && (!free || looksLikeCode)
		if explicit || bare {
			if !short.MatchString(code) {
				return zero, "", invalid
			}
			var match core.HumanRequest
			for _, r := range all {
				if strings.HasPrefix(strings.ToUpper(r.ShortID), "H-"+code) {
					if match.ID != "" {
						return zero, "", invalid
					}
					match = r
				}
			}
			if !match.Active() || ref != "" && match.ID != ref {
				return zero, "", invalid
			}
			return match, strings.TrimSpace(strings.TrimSpace(text)[len(words[0]):]), ""
		}
	}
	if ref == "" && count > 1 {
		return zero, "", fmt.Sprintf("当前有 %d 条待处理请求，请引用对应消息或带上短码回复。", count)
	}
	return chosen, text, ""
}
