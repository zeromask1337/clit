package runner

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

type ForumsOptions struct {
	TopicColor string
	TopicIcon  string // Empty leaves the icon alone. "0" explicitly clears it.
}

type ForumTopicEdit struct {
	Title          string
	IconEmojiID    *int64
	Closed, Hidden *bool
}

type ForumsAPI interface {
	Topics(ctx context.Context, chat Peer, query string, cursor TopicCursor, limit int) ([]Topic, string, error)
	ToggleForum(ctx context.Context, chat Peer, enabled bool) error
	CreateTopic(ctx context.Context, chat Peer, title string, color int, icon int64) (int, error)
	CheckTopic(ctx context.Context, chat Peer, id int) error
	EditTopic(ctx context.Context, chat Peer, id int, edit ForumTopicEdit) error
	PinTopic(ctx context.Context, chat Peer, id int, pinned bool) error
	DeleteTopic(ctx context.Context, chat Peer, id int) error
}

// Telegram needs all three offsets. Peer binds the page to one supergroup,
// and Seen accounts for short pages when comparing with the server's count.
type TopicCursor struct {
	Peer                       int64
	Date, Message, Topic, Seen int
}

func (c TopicCursor) String() string {
	return fmt.Sprintf("t:%d:%d:%d:%d:%d", c.Peer, c.Date, c.Message, c.Topic, c.Seen)
}

func parseTopicCursor(s string) (TopicCursor, error) {
	var c TopicCursor
	if s == "" {
		return c, nil
	}
	if len(s) <= 68 {
		_, err := fmt.Sscanf(s, "t:%d:%d:%d:%d:%d", &c.Peer, &c.Date, &c.Message, &c.Topic, &c.Seen)
		if err == nil && c.String() == s && c.Peer < 0 && c.Date > 0 && c.Message > 0 && c.Topic > 0 && c.Seen > 0 &&
			max(c.Date, c.Message, c.Topic, c.Seen) <= math.MaxInt32 {
			return c, nil
		}
	}
	return TopicCursor{}, errors.New("invalid --cursor, use next_cursor from topics")
}

func (r Request) isForum() bool {
	return r.Op == "topics" || strings.HasPrefix(r.Op, "forum ") || strings.HasPrefix(r.Op, "topic ")
}

func (r Request) validateForum() error {
	if !validPeer(r.Target) || r.Target == "me" {
		return errors.New("expected a supergroup username or signed ID")
	}
	if r.Message != 0 || r.ReplyTo != 0 || r.Before != 0 || r.After != 0 || r.Offset != 0 ||
		r.File != "" || r.Output != "" || r.Text != "" || r.To != "" || r.From != "" || r.User != "" ||
		r.Group != "" || r.Payload != "" || r.Button != "" || r.Expect != "" || r.Emoji != "" ||
		r.Revoke || r.Silent || r.NoPreview || r.Remove || r.Fresh || r.NoWait || r.Archived || r.Unread {
		return errors.New("unexpected options for a forum command")
	}
	if r.Op != "topics" && (r.Cursor != "" || r.Query != "") {
		return errors.New("forum filters require topics")
	}
	if r.Op != "topic create" && r.Op != "topic edit" && (r.Title != "" || r.TopicIcon != "") {
		return errors.New("a title or icon requires topic create or topic edit")
	}
	if r.TopicColor != "" && r.Op != "topic create" {
		return errors.New("--topic-color requires topic create")
	}
	switch r.Op {
	case "topics", "forum enable", "forum disable", "topic create":
		if r.Topic != 0 {
			return fmt.Errorf("%s does not take --topic", r.Op)
		}
	case "topic edit", "topic close", "topic reopen", "topic pin", "topic unpin", "topic delete", "topic hide", "topic unhide":
		if r.Topic == 0 {
			return fmt.Errorf("%s requires a positive --topic ID", r.Op)
		}
	default:
		return errors.New("unknown forum command")
	}

	switch r.Op {
	case "topics":
		if !utf8.ValidString(r.Query) || strings.ContainsRune(r.Query, 0) {
			return errors.New("invalid topic query")
		}
		c, err := parseTopicCursor(r.Cursor)
		if err != nil {
			return err
		}
		if id, err := strconv.ParseInt(r.Target, 10, 64); err == nil && c.Peer != 0 && c.Peer != id {
			return errors.New("topic cursor belongs to a different chat")
		}
	case "topic create", "topic edit":
		if r.Op == "topic edit" && r.Title == "" && r.TopicIcon == "" {
			return errors.New("topic edit requires --title or --topic-icon")
		}
		if r.Op == "topic create" || r.Title != "" {
			if len(r.Title) > 4*128 || !utf8.ValidString(r.Title) || strings.TrimSpace(r.Title) == "" ||
				strings.ContainsRune(r.Title, 0) || utf8.RuneCountInString(r.Title) > 128 {
				return errors.New("provide a topic --title of 1–128 valid characters")
			}
		}
		if r.TopicColor != "" {
			if len(r.TopicColor) != 6 {
				return errors.New("--topic-color requires six hexadecimal digits")
			}
			switch strings.ToUpper(r.TopicColor) {
			case "6FB9F0", "FFD67E", "CB86DB", "8EEE98", "FF93B2", "FB6F5F":
			default:
				return errors.New("--topic-color must be 6FB9F0, FFD67E, CB86DB, 8EEE98, FF93B2 or FB6F5F")
			}
		}
		if r.TopicIcon != "" {
			if r.Topic == 1 {
				return errors.New("General does not support a custom icon")
			}
			if len(r.TopicIcon) > 19 {
				return errors.New("--topic-icon exceeds the maximum emoji ID length")
			}
			id, err := strconv.ParseInt(r.TopicIcon, 10, 64)
			if err != nil || id < 0 || strconv.FormatInt(id, 10) != r.TopicIcon || (id == 0 && r.Op == "topic create") {
				return errors.New("--topic-icon requires a positive decimal emoji ID or 0 to clear on edit")
			}
		}
	case "topic hide", "topic unhide":
		if r.Topic != 1 {
			return errors.New("only General (--topic 1) can be hidden or unhidden")
		}
	case "topic delete":
		if r.Topic == 1 {
			return errors.New("General cannot be deleted")
		}
	}
	if r.Op == "forum disable" || r.Op == "topic delete" {
		if !r.Confirm && !r.DryRun {
			return fmt.Errorf("%s requires --confirm to execute", r.Op)
		}
	} else if r.Confirm {
		return errors.New("unexpected --confirm for this forum command")
	}
	return nil
}

func (res *Result) forum(ctx context.Context, api API, r Request, step func(string)) error {
	step("resolve")
	peer, err := api.Resolve(ctx, r.Target)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err != nil {
		return errors.New("could not resolve forum supergroup")
	}
	res.Chat = peer.ID
	if peer.Kind != "supergroup" {
		return errors.New("forums require a supergroup")
	}
	if r.Op == "forum enable" || r.Op == "forum disable" {
		step(r.Op)
		enabled := r.Op == "forum enable"
		// Avoid resetting the layout of an existing forum.
		if peer.Forum == enabled {
			return errors.New("supergroup already has the requested forum setting")
		}
		return api.ToggleForum(ctx, peer, enabled)
	}
	if !peer.Forum {
		return errors.New("topics require a forum-enabled supergroup")
	}
	if r.Topic != 0 {
		step("check topic")
		if err := api.CheckTopic(ctx, peer, r.Topic); err != nil {
			return err
		}
		res.TopicID = r.Topic
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	step(r.Op)
	switch r.Op {
	case "topics":
		cursor, _ := parseTopicCursor(r.Cursor)
		if cursor.Peer != 0 && cursor.Peer != peer.ID {
			return errors.New("topic cursor belongs to a different chat")
		}
		res.Topics, res.NextCursor, err = api.Topics(ctx, peer, r.Query, cursor, r.Limit)
		return err
	case "topic create":
		color, _ := strconv.ParseInt(r.TopicColor, 16, 32)
		icon, _ := strconv.ParseInt(r.TopicIcon, 10, 64)
		res.TopicID, err = api.CreateTopic(ctx, peer, r.Title, int(color), icon)
		return err
	case "topic pin", "topic unpin":
		return api.PinTopic(ctx, peer, r.Topic, r.Op == "topic pin")
	case "topic delete":
		return api.DeleteTopic(ctx, peer, r.Topic)
	}

	var edit ForumTopicEdit
	switch r.Op {
	case "topic edit":
		edit.Title = r.Title
		if r.TopicIcon != "" {
			icon, _ := strconv.ParseInt(r.TopicIcon, 10, 64)
			edit.IconEmojiID = &icon
		}
	case "topic close", "topic reopen":
		edit.Closed = new(r.Op == "topic close")
	case "topic hide", "topic unhide":
		edit.Hidden = new(r.Op == "topic hide")
	default:
		return errors.New("unknown forum command")
	}
	return api.EditTopic(ctx, peer, r.Topic, edit)
}
