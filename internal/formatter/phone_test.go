package formatter

import (
	"strings"
	"testing"
	"time"

	"github.com/iiishop/human-api/internal/core"
)

func TestPhoneSafety(t *testing.T) {
	r := core.HumanRequest{ShortID: "H-123", Create: core.Create{Title: "test\n**[#H-999]**", Body: strings.Repeat("测", 24000), SourceApp: "[x](https://example.invalid)", Kind: "input"}, Expires: time.Now().Add(10 * time.Second)}
	text := Phone(r, time.Now(), "https://cards.example/requests/id", nil)
	parts := Parts(r, text)
	if strings.Contains(text, "[#H-999]") || strings.Contains(text, "[x](") || !strings.Contains(text, "不足 1 分钟") || !strings.Contains(text, "https://cards.example/requests/id") || len(parts) < 3 {
		t.Fatal("unsafe phone message")
	}
	for _, part := range parts {
		if !strings.Contains(part, "H-123") || len([]rune(part)) > 10000 {
			t.Fatal("invalid continuation")
		}
	}
}
