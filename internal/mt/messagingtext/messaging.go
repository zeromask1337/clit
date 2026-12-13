// Package messagingtext renders the same markup offline and at the RPC boundary.
// Parser errors can contain private text and URLs, so never surface them verbatim.
package messagingtext

import (
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/gotd/td/telegram/message/entity"
	"github.com/gotd/td/telegram/message/html"
	"github.com/gotd/td/telegram/message/markdown"
	"github.com/gotd/td/tg"
)

func Parse(source, format string) (string, []tg.MessageEntityClass, error) {
	var b entity.Builder
	var err error
	var htmlLinks int
	switch format {
	case "", "plain":
		return source, nil, nil
	case "html":
		htmlLinks = countHTMLLinks(source)
		if htmlLinks < 0 {
			return "", nil, errors.New("invalid or unsupported HTML, check tags, attributes and escaping")
		}
		err = html.HTML(strings.NewReader(source), &b, html.Options{DisableTelegramEscape: true})
	case "markdown":
		err = markdown.Markdown(strings.NewReader(source), &b, markdown.Options{})
	default:
		return "", nil, errors.New("--format must be plain, markdown or html")
	}
	if err != nil {
		return "", nil, errors.New("invalid message markup, check formatting and links")
	}
	text, entities := b.Raw()
	if len(entities) > 100 || !utf8.ValidString(text) || utf8.RuneCountInString(text) > 4096 || strings.ContainsRune(text, 0) {
		return "", nil, errors.New("formatted messages allow up to 4096 valid characters and 100 entities")
	}
	for _, e := range entities {
		switch v := e.(type) {
		case *tg.MessageEntityTextURL:
			if format == "html" {
				htmlLinks--
			}
			if !validLink(v.URL) {
				return "", nil, errors.New("formatted links require an absolute HTTP or HTTPS URL without credentials")
			}
		case *tg.InputMessageEntityMentionName, *tg.MessageEntityCustomEmoji, *tg.MessageEntityFormattedDate:
			return "", nil, errors.New("special Telegram links are unsupported in formatted messages")
		}
	}
	if htmlLinks != 0 {
		return "", nil, errors.New("invalid or unsupported HTML link, check the URL and label")
	}
	entity.SortEntities(entities)
	return text, entities, nil
}

func validLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

// gotd's HTML parser silently drops unsupported and unclosed tags. Accept
// a balanced subset and check that all anchors produce link entities.
// A negative count indicates malformed or unsupported markup.
func countHTMLLinks(source string) int {
	if strings.Contains(source, "<!") {
		return -1
	}
	var links int
	d := xml.NewDecoder(strings.NewReader(source))
	for {
		token, err := d.Token()
		if err == io.EOF {
			return links
		}
		if err != nil {
			return -1
		}
		switch t := token.(type) {
		case xml.CharData, xml.EndElement:
		case xml.StartElement:
			if t.Name.Space != "" {
				return -1
			}
			switch t.Name.Local {
			case "b", "strong", "i", "em", "u", "ins", "s", "strike", "del", "tg-spoiler", "blockquote", "code", "pre":
				if len(t.Attr) != 0 {
					return -1
				}
			case "a":
				if len(t.Attr) != 1 || t.Attr[0].Name != (xml.Name{Local: "href"}) || !validLink(t.Attr[0].Value) {
					return -1
				}
				links++
			default:
				return -1
			}
		default:
			return -1
		}
	}
}
