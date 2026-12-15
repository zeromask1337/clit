package runner

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// A sandbox is a basic group owned by the signed-in user, with just one bot.
type Sandbox struct {
	Bot      int64    `json:"-"`
	Chat     int64    `json:"-"`
	CanJoin  bool     `json:"can_join"`
	ReadsAll bool     `json:"reads_all"`
	Verified bool     `json:"verified,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

func (r Request) validateSandbox() error {
	if !strings.HasPrefix(r.Target, "@") || !nameRE.MatchString(r.Target) {
		return errors.New("sandbox requires an explicit @bot username")
	}
	if r.Op == "sandbox create" && r.Group != "" {
		return errors.New("sandbox create cannot target an existing group")
	}
	if r.Group != "" || r.Op == "sandbox send" || r.Op == "sandbox history" {
		id, err := strconv.ParseInt(r.Group, 10, 64)
		if err != nil || id >= 0 || id <= -1_000_000_000_000 || strconv.FormatInt(id, 10) != r.Group {
			return errors.New("sandbox requires a negative basic group ID with --group")
		}
	}
	if r.Op == "sandbox send" {
		if strings.TrimSpace(r.Text) == "" {
			return errors.New("sandbox send requires non-empty --text")
		}
		if r.NoWait && r.Expect != "" {
			return errors.New("--expect conflicts with --no-wait")
		}
	} else if r.Text != "" || r.Message != 0 || r.NoWait || r.Expect != "" {
		return errors.New("only sandbox send accepts --text, --message, --no-wait or --expect")
	}
	if r.Topic != 0 || r.Payload != "" || r.Button != "" || r.Fresh || r.ReplyTo != 0 ||
		r.File != "" || r.Output != "" || r.Silent || r.NoPreview || r.Remove || r.Revoke || r.Confirm ||
		r.Query != "" || r.From != "" || r.To != "" || r.User != "" || r.Title != "" || r.Cursor != "" ||
		r.Before != 0 || r.After != 0 || r.Offset != 0 || r.Unread || r.Archived || r.Emoji != "" {
		return errors.New("unsupported sandbox option")
	}
	return nil
}

func (res *Result) sandbox(ctx context.Context, api API, events *Events, r Request, step func(string)) error {
	step(r.Op)
	id, _ := strconv.ParseInt(r.Group, 10, 64) // validated before any API access
	s, err := api.Sandbox(ctx, r.Target, id, r.Op == "sandbox create")
	res.Bot, res.Chat = s.Bot, s.Chat
	if r.Op == "sandbox create" && s.Chat != 0 {
		res.Done = append(res.Done, "created")
	}
	if s.Bot > 0 {
		res.Sandbox = &s
	}
	if err != nil {
		return err
	}
	if r.Op == "sandbox inspect" && id == 0 {
		return nil
	}
	if !s.Verified || s.Chat >= 0 || s.Bot <= 0 || (id != 0 && id != s.Chat) {
		return errors.New("sandbox identity or membership not confirmed")
	}
	peer := Peer{Kind: "group", ID: s.Chat}
	switch r.Op {
	case "sandbox history":
		res.Messages, err = api.History(ctx, peer, r.Limit)
	case "sandbox send":
		if r.Message != 0 {
			step("check reply target")
			recent, err := api.History(ctx, peer, 50)
			if err != nil {
				return err
			}
			found := false
			for _, m := range recent {
				if m.ID == r.Message && m.Chat == s.Chat && m.From == s.Bot && !m.Out && !m.Service {
					found = true
					break
				}
			}
			if !found {
				return errors.New("reply target must be a recent message from this bot in this sandbox")
			}
		}
		return res.interact(ctx, api, events, r, step, Peer{Kind: "bot", ID: s.Bot}, peer)
	}
	return err
}

// Check again after taking the reply snapshot. Never fall back to a DM.
func (res *Result) verifySend(ctx context.Context, api API, r Request) error {
	res.Sandbox.Verified = false
	s, err := api.Sandbox(ctx, r.Target, res.Chat, false)
	if err != nil {
		return err
	}
	if !s.Verified || s.Chat != res.Chat || s.Bot != res.Bot {
		return errors.New("sandbox identity or membership changed")
	}
	res.Sandbox = &s
	return ctx.Err()
}
