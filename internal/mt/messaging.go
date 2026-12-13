package mt

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"clit/internal/mt/messagingtext"
	"clit/internal/runner"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

var messagingErrorCode = regexp.MustCompile(`^[A-Z][A-Z_]{1,63}$`)

// Keep Telegram's error category, never an arbitrary RPC diagnostic or
// wrapped request containing private text, peer or upload details.
func messagingRPCError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	if rpc, ok := tgerr.As(err); ok && messagingErrorCode.MatchString(rpc.Type) {
		if rpc.Type == "FLOOD_WAIT" && rpc.Argument > 0 && rpc.Argument <= 86400 {
			return fmt.Errorf("Telegram FLOOD_WAIT, wait %d seconds", rpc.Argument)
		}
		return errors.New("Telegram reported " + rpc.Type)
	}
	return errors.New("Telegram request failed, inspect the chat before retrying")
}

// An ordinary sent ID does not prove that the message entered the queue.
// Match a scheduled update for this chat and time, using the random-ID
// mapping when Telegram supplies one.
func (c *Client) scheduled(ctx context.Context, p runner.Peer, key int64, date int, updates tg.UpdatesClass) (int, error) {
	var candidates []int
	var mapped int
	var hasMapping, conflicting bool
	for _, raw := range updatesOf(updates) {
		switch u := raw.(type) {
		case *tg.UpdateMessageID:
			hasMapping = true
			if u.RandomID == key {
				if mapped != 0 && mapped != u.ID {
					conflicting = true
				}
				mapped = u.ID
			}
		case *tg.UpdateNewScheduledMessage:
			m, ok := u.Message.(*tg.Message)
			if ok && peerID(m.PeerID) == p.ID && m.Date == date && m.ID > 0 {
				candidates = append(candidates, m.ID)
			}
		}
	}
	var id int
	for _, candidate := range candidates {
		if conflicting || (hasMapping && candidate != mapped) {
			continue
		}
		if id != 0 && id != candidate {
			id = 0
			break
		}
		id = candidate
	}
	if err := c.apply(ctx, updates); err != nil {
		return id, messagingRPCError(err)
	}
	if id == 0 {
		return 0, errors.New("Telegram did not confirm scheduling, inspect the queue and chat before retrying")
	}
	return id, nil
}

func (c *Client) ListScheduled(ctx context.Context, p runner.Peer, limit int) ([]runner.Message, error) {
	raw, err := c.api.MessagesGetScheduledHistory(ctx, &tg.MessagesGetScheduledHistoryRequest{Peer: input(p)})
	if err != nil {
		return nil, messagingRPCError(err)
	}
	return c.unpack(ctx, raw, p, runner.MessageQuery{Limit: limit})
}

func (c *Client) GetScheduled(ctx context.Context, p runner.Peer, id int) (runner.Message, error) {
	raw, err := c.api.MessagesGetScheduledMessages(ctx, &tg.MessagesGetScheduledMessagesRequest{Peer: input(p), ID: []int{id}})
	if err != nil {
		return runner.Message{}, messagingRPCError(err)
	}
	if data, ok := raw.AsModified(); ok && len(data.GetMessages()) == 1 {
		m, ok := message(data.GetMessages()[0])
		if ok && !m.Service && m.ID == id && m.Chat == p.ID {
			return m.InForum(p), nil
		}
	}
	return runner.Message{}, errors.New("scheduled message missing in selected chat")
}

func (c *Client) SendScheduled(ctx context.Context, p runner.Peer, id int) (int, error) {
	u, err := c.api.MessagesSendScheduledMessages(ctx, &tg.MessagesSendScheduledMessagesRequest{Peer: input(p), ID: []int{id}})
	if err != nil {
		return 0, messagingRPCError(err)
	}
	return c.scheduledChange(ctx, p, id, true, u)
}

func (c *Client) CancelScheduled(ctx context.Context, p runner.Peer, id int) error {
	u, err := c.api.MessagesDeleteScheduledMessages(ctx, &tg.MessagesDeleteScheduledMessagesRequest{Peer: input(p), ID: []int{id}})
	if err != nil {
		return messagingRPCError(err)
	}
	_, err = c.scheduledChange(ctx, p, id, false, u)
	return err
}

// Telegram removes messages from the same queue on both delivery and
// cancellation. Only the former has a mapping to a live message ID.
func (c *Client) scheduledChange(ctx context.Context, p runner.Peer, id int, send bool, updates tg.UpdatesClass) (int, error) {
	var sent, matched int
	var malformed bool
	for _, raw := range updatesOf(updates) {
		u, ok := raw.(*tg.UpdateDeleteScheduledMessages)
		if !ok || peerID(u.Peer) != p.ID {
			continue
		}
		for i, deleted := range u.Messages {
			if deleted != id {
				continue
			}
			matched++
			if len(u.SentMessages) == len(u.Messages) && u.SentMessages[i] > 0 {
				sent = u.SentMessages[i]
			} else if u.SentMessages != nil {
				// A partial mapping cannot establish the fate of this ID.
				malformed = true
			}
		}
	}
	err := c.apply(ctx, updates)
	if malformed || matched != 1 || send != (sent != 0) {
		return 0, errors.New("could not confirm the scheduled change, inspect the queue and chat before retrying")
	}
	return sent, messagingRPCError(err)
}

func (c *Client) GetDraft(ctx context.Context, p runner.Peer) (runner.Draft, error) {
	dialogs, err := c.api.MessagesGetPeerDialogs(ctx, []tg.InputDialogPeerClass{&tg.InputDialogPeer{Peer: input(p)}})
	if err != nil {
		return runner.Draft{}, messagingRPCError(err)
	}
	for _, raw := range dialogs.Dialogs {
		dialog, ok := raw.(*tg.Dialog)
		if !ok || peerID(dialog.Peer) != p.ID {
			continue
		}
		switch d := dialog.Draft.(type) {
		case nil, *tg.DraftMessageEmpty:
			return runner.Draft{}, nil
		case *tg.DraftMessage:
			result := runner.Draft{Present: true, Text: d.Message, Date: d.Date, NoPreview: d.NoWebpage, HasMedia: d.Media != nil}
			if reply, ok := d.ReplyTo.(*tg.InputReplyToMessage); ok && reply.ReplyToPeerID == nil {
				result.ReplyTo = reply.ReplyToMsgID
			}
			return result, nil
		default:
			return runner.Draft{}, errors.New("unsupported draft type")
		}
	}
	if len(dialogs.Dialogs) == 0 {
		return runner.Draft{}, nil
	}
	return runner.Draft{}, errors.New("missing selected chat in draft response")
}

func (c *Client) SaveDraft(ctx context.Context, p runner.Peer, post runner.Post) error {
	text, entities, err := messagingtext.Parse(post.Text, post.Format)
	if err != nil {
		return err
	}
	req := &tg.MessagesSaveDraftRequest{Peer: input(p), Message: text, NoWebpage: post.NoPreview}
	if len(entities) != 0 {
		req.SetEntities(entities)
	}
	ok, err := c.api.MessagesSaveDraft(ctx, req)
	return acknowledged(ok, messagingRPCError(err))
}
