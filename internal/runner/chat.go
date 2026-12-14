package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

func (r Request) action() string {
	switch r.Op {
	case "message send":
		return "send"
	case "chat join":
		return "join"
	case "send":
		return "test send"
	case "join":
		return "invite join"
	}
	return r.Op
}

// Include routing details but never echo bodies, private invitations or paths.
func (r Request) previewDetails() string {
	switch {
	case r.accountCommand():
		return r.accountPreview()
	case r.isChannelCommand():
		return r.channelPreviewDetails()
	case r.groupsCommand():
		return r.groupsPreview()
	case r.isPlatform():
		return r.platformPreview()
	}
	var details strings.Builder
	if r.File != "" {
		details.WriteString(" with file")
	}
	if r.Message != 0 {
		fmt.Fprintf(&details, " message %d", r.Message)
	}
	if r.ReplyTo != 0 {
		fmt.Fprintf(&details, " reply to %d", r.ReplyTo)
	}
	if r.To != "" {
		details.WriteString(" to " + r.To)
	}
	if r.User != "" {
		details.WriteString(" with " + r.User)
	}
	if r.Topic != 0 {
		fmt.Fprintf(&details, " topic %d", r.Topic)
	}
	if r.From != "" {
		details.WriteString(" from " + r.From)
	}
	if r.Before != 0 {
		fmt.Fprintf(&details, " before %d", r.Before)
	}
	if r.After != 0 {
		fmt.Fprintf(&details, " after %d", r.After)
	}
	if r.Unread {
		details.WriteString(" unread")
	}
	if r.Archived {
		details.WriteString(" archived")
	}
	if r.Revoke {
		details.WriteString(" for everyone")
	}
	if r.Remove && r.Op == "react" {
		details.WriteString(" remove reactions")
	}
	if r.Silent {
		details.WriteString(" silently")
	}
	details.WriteString(r.messagingPreview())
	details.WriteString(r.inboxPreview())
	details.WriteString(r.mediaPreview())
	return details.String()
}

func (res *Result) chat(ctx context.Context, api API, events *Events, r Request, step func(string)) error {
	var err error
	switch r.Op {
	case "folder list", "folder create", "folder update", "folder delete", "chat pin", "chat unpin":
		return res.inbox(ctx, api, r, step)
	case "dialogs":
		step("dialogs")
		cursor, _ := ParseCursor(r.Cursor)
		res.Dialogs, res.NextCursor, err = api.ListDialogs(ctx, DialogQuery{
			Cursor: cursor, Query: r.Query, Unread: r.Unread, Archived: r.Archived, Limit: r.Limit, Folder: r.Folder,
		})
		return err
	case "contacts":
		step("contacts")
		res.Peers, err = api.Contacts(ctx, r.Query, r.Offset, r.Limit)
		return err
	case "find":
		step("find")
		res.Peers, err = api.Find(ctx, r.Query, r.Limit)
		return err
	case "search-all":
		return res.searchAll(ctx, api, r, step)
	case "group create":
		return res.inviteUser(ctx, api, Peer{}, r, step)
	case "me":
		r.Target = "me"
	}

	step("resolve")
	peer, err := api.Resolve(ctx, r.Target)
	if err != nil {
		return err
	}
	res.Chat = peer.ID
	if r.messagingCommand() {
		return res.messaging(ctx, api, peer, r, step)
	}
	if r.Op == "me" || r.Op == "resolve" {
		res.Peer = &peer
		return nil
	}
	if r.Topic != 0 && r.Op != "forward" && peer.Kind != "supergroup" {
		return errors.New("topics require a supergroup")
	}
	var from Peer
	if r.From != "" {
		step("resolve sender")
		if from, err = api.Resolve(ctx, r.From); err != nil {
			return err
		}
	}
	// Some Telegram methods take a user-wide message ID without a peer.
	// Always inspect the exact chat first, including replies and forwards.
	id := r.Message
	if r.Op == "message send" {
		id = r.ReplyTo
	}
	if id != 0 && r.Op != "download" {
		step("check message")
		item, err := api.Get(ctx, peer, id)
		if err != nil {
			return err
		}
		if item.ID != id || item.Chat != peer.ID {
			return errors.New("message missing in selected chat")
		}
		if r.Op == "get" {
			res.Message = &item
			return nil
		}
		if r.Op == "edit" && item.Media != nil && item.Media.Kind != "webpage" {
			if err := r.validateMessageText(true); err != nil {
				return err
			}
		}
		if r.Op != "forward" && r.Topic != 0 && item.Topic != r.Topic {
			return errors.New("reply target is outside the selected topic")
		}
		if (r.Op == "message send" || r.Op == "reply") && r.Topic == 0 {
			r.Topic = item.Topic
		}
		res.MessageID = id
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	step(res.Action)
	switch r.Op {
	case "members":
		res.Peers, err = api.Members(ctx, peer, r.Query, r.Offset, r.Limit)
	case "search", "history":
		res.Messages, err = api.Messages(ctx, peer, r.messageQuery(from))
	case "wait":
		err = res.waitIncoming(ctx, api, events, peer, from, r, step)
	case "message send", "reply":
		return res.post(ctx, api, peer, r, id)
	case "forward":
		to, err := res.forwardDestination(ctx, api, r, step)
		if err != nil {
			return err
		}
		step("forward")
		res.Sent, err = api.Forward(ctx, peer, to, id, r.Topic, r.Silent)
		return err
	case "download":
		res.MessageID = id
		res.Bytes, err = api.Download(ctx, peer, id, r.Output)
		if err == nil {
			res.File = r.Output
		}
	case "edit":
		err = api.Edit(ctx, peer, id, r.messagePost())
	case "react":
		err = api.React(ctx, peer, id, r.Emoji)
	case "pin", "unpin":
		err = api.Pin(ctx, peer, id, r.Op == "unpin", r.Silent)
	case "delete":
		if err := checkDeleteScope(peer, r.Revoke); err != nil {
			return err
		}
		err = api.Delete(ctx, peer, id, r.Revoke)
	case "read":
		if id == 0 {
			step("latest message")
			latest, err := api.History(ctx, peer, 1)
			if err != nil || len(latest) == 0 {
				return err
			}
			res.MessageID = latest[0].ID
			step("read")
		}
		err = api.Read(ctx, peer, res.MessageID)
	case "unread":
		err = api.MarkUnread(ctx, peer)
	case "mute", "unmute":
		err = api.Mute(ctx, peer, r.Op == "mute")
	case "archive", "unarchive":
		err = api.Archive(ctx, peer, r.Op == "archive")
	case "chat join":
		res.Membership, err = api.Join(ctx, peer)
	case "leave":
		err = api.Leave(ctx, peer)
		if err == nil {
			res.Membership = "left"
		}
	case "group add":
		return res.inviteUser(ctx, api, peer, r, step)
	default:
		return errors.New("unknown chat operation")
	}
	return err
}

func (res *Result) inviteUser(ctx context.Context, api API, chat Peer, r Request, step func(string)) error {
	if r.Op == "group add" && chat.Kind != "group" && chat.Kind != "supergroup" {
		return errors.New("destination must be a group or supergroup")
	}
	step("resolve user")
	user, err := api.Resolve(ctx, r.User)
	if err != nil {
		return err
	}
	if user.Self || (user.Kind != "user" && user.Kind != "bot") {
		return errors.New("expected another user or bot")
	}
	res.Peer = &user
	if r.Op == "group create" {
		step("create")
		res.Chat, err = api.CreateGroup(ctx, r.Title, user)
		if res.Chat != 0 {
			res.Done = append(res.Done, "created")
		}
		if err != nil {
			return err
		}
		chat = Peer{ID: res.Chat, Kind: "group"}
	} else {
		step("membership")
		member, err := api.Member(ctx, chat, user)
		if err != nil {
			return err
		}
		if member {
			res.Membership = "existing"
			return nil
		}
		return res.add(ctx, api, chat, user, step)
	}
	step("verify")
	member, err := api.Member(ctx, chat, user)
	if err != nil {
		return err
	}
	if !member {
		return errors.New("created group but membership was not confirmed")
	}
	res.Membership = "added"
	return nil
}

func (res *Result) waitIncoming(ctx context.Context, api API, events *Events, peer, from Peer, r Request, step func(string)) error {
	stream, cancel := events.subscribe(peer.ID, from.ID)
	defer cancel()
	step("snapshot")
	filter := match{chat: peer.ID, sender: from.ID, topic: r.Topic, expect: r.Expect, after: r.After}
	if r.After == 0 {
		latest, err := api.History(ctx, peer, 1)
		if err != nil {
			return err
		}
		if len(latest) > 0 {
			filter.after = latest[0].ID
		}
	} else {
		recent, err := api.Messages(ctx, peer, MessageQuery{After: r.After, Limit: 100})
		if err != nil {
			return err
		}
		for i := len(recent) - 1; i >= 0; i-- {
			if filter.accepts(recent[i], true) {
				res.Message = &recent[i]
				return nil
			}
		}
		if len(recent) == 100 {
			return errors.New("more history may be available, advance --after using history")
		}
	}
	step("wait")
	var err error
	res.Message, err = stream.wait(ctx, api, peer, filter)
	if errors.Is(err, ErrTimeout) {
		return errors.New("timeout waiting for an incoming message")
	}
	return err
}
