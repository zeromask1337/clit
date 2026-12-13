package messagingtext

import (
	"strings"
	"testing"

	"github.com/gotd/td/tg"
)

func TestMessagingEntityRanges(t *testing.T) {
	for format, body := range map[string]string{
		"html":     "🌍 <b>one <i>😀</i></b> <tg-spoiler>🤫</tg-spoiler>",
		"markdown": "🌍 **one _😀_** ||🤫||",
	} {
		text, entities, err := Parse(body, format)
		if err != nil || text != "🌍 one 😀 🤫" || len(entities) != 3 {
			t.Fatal(format, text, entities, err)
		}
		bold := entities[0].(*tg.MessageEntityBold)
		italic := entities[1].(*tg.MessageEntityItalic)
		spoiler := entities[2].(*tg.MessageEntitySpoiler)
		if bold.Offset != 3 || bold.Length != 6 || italic.Offset != 7 || italic.Length != 2 || spoiler.Offset != 10 || spoiler.Length != 2 {
			t.Fatal(entities)
		}
	}
}

func TestMessagingRejectsUnsafeFormatting(t *testing.T) {
	for format, inputs := range map[string][]string{
		"html": {
			"<b>private", "<b>private</i>", "<script>private</script>",
			`<a href="tg://user?id=42">private</a>`, `<a href="javascript:private">hi</a>`,
			`<a href="https://private@example.org/">hi</a>`,
		},
		"markdown": {
			"[private](tg://user?id=42)", "[private](ftp://example.org)",
			"[private](https://example.org/%gg)", "[private](javascript:alert)", "![private](tg://emoji?id=42)",
		},
	} {
		for _, input := range inputs {
			if _, _, err := Parse(input, format); err == nil || strings.Contains(err.Error(), "private") {
				t.Errorf("unexpected %s error %v for %q", format, err, input)
			}
		}
	}
}
