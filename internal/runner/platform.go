package runner

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func (r Request) isPlatform() bool {
	group, _, _ := strings.Cut(r.Op, " ")
	switch group {
	case "story", "call", "stars", "secret":
		return true
	}
	return false
}

func validPlatformCursor(cursor string) bool {
	return len(cursor) <= 1024 && utf8.ValidString(cursor) && !strings.ContainsFunc(cursor, unicode.IsControl)
}

func (r Request) validatePlatform() error {
	var allowed PlatformOptions
	var target, cursor bool
	switch r.Op {
	case "story list", "story pinned", "story archive":
		target, cursor = r.Op != "story archive", true
		if r.Cursor != "" {
			id, err := strconv.ParseInt(r.Cursor, 10, 32)
			if err != nil || id < 1 || strconv.FormatInt(id, 10) != r.Cursor {
				return errors.New("invalid story --cursor, use next_cursor from the previous page")
			}
		}
	case "story get", "story read", "story delete":
		target = r.Op != "story delete"
		if r.StoryID < 1 || r.StoryID > math.MaxInt32 {
			return errors.New("--story-id must be 1 through 2147483647")
		}
		allowed.StoryID = r.StoryID
		if r.Op == "story delete" && !r.DryRun && !r.Confirm {
			return errors.New("story delete requires --confirm to execute")
		}
	case "story hide", "story unhide":
		target = true
		if r.Target == "me" {
			return errors.New("choose another peer's stories")
		}
	case "call history":
		allowed.CallMissed = r.CallMissed
	case "call info", "call participants", "call subscribe", "call unsubscribe":
		target, cursor = true, r.Op == "call participants"
		if id, _ := strconv.ParseInt(r.Target, 10, 64); id > 0 || r.Target == "me" {
			return errors.New("group calls require a group or channel")
		}
		if r.Op != "call info" {
			id, err := strconv.ParseInt(r.CallID, 10, 64)
			if err != nil || id == 0 || strconv.FormatInt(id, 10) != r.CallID {
				return errors.New("provide the decimal --call-id from call info")
			}
			allowed.CallID = r.CallID
		}
	case "stars history":
		cursor = true
		if r.StarsDirection != "" && r.StarsDirection != "inbound" && r.StarsDirection != "outbound" {
			return errors.New("--stars-direction must be inbound or outbound")
		}
		allowed.StarsDirection = r.StarsDirection
	case "stars balance", "secret requests":
	default:
		return errors.New("unknown platform command")
	}
	if target && !validPeer(r.Target) {
		return errors.New("expected a username or signed chat ID")
	}
	if !target && r.Target != "" {
		return fmt.Errorf("%s takes no target", r.Op)
	}
	if r.Cursor != "" && (!cursor || !validPlatformCursor(r.Cursor)) {
		return errors.New("invalid --cursor, use next_cursor from the previous page")
	}
	if allowed != r.PlatformOptions || r.Before != 0 && r.Op != "call history" || r.Confirm && r.Op != "story delete" {
		return errors.New("unexpected options for this command")
	}
	return nil
}

func (r Request) platformPreview() string {
	switch {
	case r.Op == "story delete":
		return fmt.Sprintf(" on my profile, story %d", r.StoryID)
	case r.StoryID != 0:
		return fmt.Sprintf(" --story-id %d", r.StoryID)
	case r.CallID != "":
		return " --call-id " + r.CallID
	case r.StarsDirection != "":
		return " " + r.StarsDirection
	case r.Op == "call history":
		var details string
		if r.CallMissed {
			details = " missed"
		}
		if r.Before > 0 {
			details += fmt.Sprintf(" before %d", r.Before)
		}
		return details
	}
	return ""
}

// PlatformError is a fixed, user-facing diagnostic. Raw transport and decode
// errors can contain private RPC data and must never cross the socket.
type PlatformError string

func (e PlatformError) Error() string { return string(e) }

func (res *Result) platform(ctx context.Context, api API, events *Events, r Request, step func(string)) error {
	err := res.runPlatform(ctx, api, events, r, step)
	if err == nil {
		if !validPlatformCursor(res.NextCursor) || res.NextCursor != "" && res.NextCursor == r.Cursor {
			res.NextCursor = ""
			return errors.New("Telegram returned an invalid page cursor")
		}
		return nil
	}
	if safe, ok := err.(PlatformError); ok {
		return safe
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("Telegram request failed, check access and the result before retrying")
}

func (res *Result) runPlatform(ctx context.Context, api API, events *Events, r Request, step func(string)) error {
	var peer Peer
	var err error
	if r.Target != "" {
		step("resolve")
		if peer, err = api.Resolve(ctx, r.Target); err != nil {
			return err
		}
		res.Chat = peer.ID
		if strings.HasPrefix(r.Op, "call ") && peer.Kind != "group" && peer.Kind != "supergroup" && peer.Kind != "channel" {
			return PlatformError("group calls require a group or channel")
		}
		if strings.HasPrefix(r.Op, "story ") && peer.Kind == "group" {
			return PlatformError("basic groups do not have stories")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	step(r.Op)
	switch r.Op {
	case "story list", "story pinned", "story archive":
		before, _ := strconv.Atoi(r.Cursor)
		res.Stories, res.NextCursor, err = api.Stories(ctx, peer, StoryQuery{
			Pinned: r.Op == "story pinned", Archive: r.Op == "story archive", Before: before, Limit: r.Limit,
		})
	case "story get":
		res.Story, err = api.GetStory(ctx, peer, r.StoryID)
	case "story read":
		res.StoryID = r.StoryID
		err = api.ReadStories(ctx, peer, r.StoryID)
	case "story hide", "story unhide":
		if peer.Self {
			return PlatformError("choose another peer's stories")
		}
		err = api.HideStories(ctx, peer, r.Op == "story hide")
	case "story delete":
		res.StoryID = r.StoryID
		err = api.DeleteOwnStory(ctx, r.StoryID)
	case "call history":
		res.Calls, err = api.CallHistory(ctx, r.CallMissed, r.Before, r.Limit)
	case "call info":
		res.GroupCall, err = api.GroupCall(ctx, peer)
	case "call participants":
		res.CallID = r.CallID
		res.CallParticipants, res.NextCursor, err = api.CallParticipants(ctx, peer, r.CallID, r.Cursor, r.Limit)
	case "call subscribe", "call unsubscribe":
		res.CallID = r.CallID
		err = api.SetCallReminder(ctx, peer, r.CallID, r.Op == "call subscribe")
	case "stars balance":
		res.Balance, err = api.StarsBalance(ctx)
	case "stars history":
		res.Transactions, res.NextCursor, err = api.StarsHistory(ctx, r.StarsDirection, r.Cursor, r.Limit)
	case "secret requests":
		if events == nil {
			return PlatformError("request metadata requires a running update handler")
		}
		res.SecretRequests = events.recentSecretRequests(r.Limit)
	default:
		return PlatformError("unknown platform command")
	}
	return err
}
