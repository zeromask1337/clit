package mt

import (
	"context"
	"errors"
	"time"

	"clit/internal/mt/messagingtext"
	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func replyTo(post runner.Post) *tg.InputReplyToMessage {
	if post.ReplyTo == 0 && post.Topic <= 1 {
		return nil
	}
	reply := &tg.InputReplyToMessage{ReplyToMsgID: post.ReplyTo}
	if post.ReplyTo == 0 {
		reply.ReplyToMsgID = post.Topic
	} else if post.Topic > 1 && post.Topic != post.ReplyTo {
		reply.SetTopMsgID(post.Topic)
	}
	return reply
}

// Set the same optional fields on text and document sends. Check the date
// after any upload and topic lookup, immediately before dispatch.
func setPostOptions(req interface {
	SetReplyTo(tg.InputReplyToClass)
	SetEntities([]tg.MessageEntityClass)
	SetScheduleDate(int)
}, post runner.Post, entities []tg.MessageEntityClass) error {
	if reply := replyTo(post); reply != nil {
		req.SetReplyTo(reply)
	}
	if len(entities) != 0 {
		req.SetEntities(entities)
	}
	if post.ScheduleDate != 0 {
		if err := runner.CheckScheduleDate(post.ScheduleDate, time.Now()); err != nil {
			return err
		}
		req.SetScheduleDate(post.ScheduleDate)
	}
	return nil
}

func (c *Client) Post(ctx context.Context, p runner.Peer, post runner.Post) (int, error) {
	text, entities, err := messagingtext.Parse(post.Text, post.Format)
	if err != nil {
		return 0, err
	}
	if post.ScheduleDate != 0 {
		// Stop in-flight retries well before the scheduled delivery time.
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, time.Unix(int64(post.ScheduleDate), 0).Add(-15*time.Second))
		defer cancel()
	}
	if post.ReplyTo == 0 && post.Topic != 0 {
		if err := c.CheckTopic(ctx, p, post.Topic); err != nil {
			return 0, err
		}
	}
	key := randomID()
	var result tg.UpdatesClass
	if post.File != "" {
		var doc *tg.InputMediaUploadedDocument
		doc, err = c.upload(ctx, post.File)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			return 0, errors.New("upload failed, check the connection and provide a readable, non-empty regular file")
		}
		req := &tg.MessagesSendMediaRequest{Peer: input(p), RandomID: key, Message: text, Media: doc, Silent: post.Silent}
		if err := setPostOptions(req, post, entities); err != nil {
			return 0, err
		}
		result, err = c.api.MessagesSendMedia(ctx, req)
	} else {
		req := &tg.MessagesSendMessageRequest{Peer: input(p), Message: text, RandomID: key, Silent: post.Silent, NoWebpage: post.NoPreview}
		if err := setPostOptions(req, post, entities); err != nil {
			return 0, err
		}
		result, err = c.api.MessagesSendMessage(ctx, req)
	}
	if err != nil {
		return 0, messagingRPCError(err)
	}
	if post.ScheduleDate != 0 {
		return c.scheduled(ctx, p, key, post.ScheduleDate, result)
	}
	return c.sent(ctx, p, key, result)
}

func (c *Client) Edit(ctx context.Context, p runner.Peer, id int, post runner.Post) error {
	text, entities, err := messagingtext.Parse(post.Text, post.Format)
	if err != nil {
		return err
	}
	req := &tg.MessagesEditMessageRequest{Peer: input(p), ID: id, NoWebpage: post.NoPreview}
	req.SetMessage(text)
	if len(entities) != 0 {
		req.SetEntities(entities)
	}
	return messagingRPCError(applyResult(ctx, c, c.api.MessagesEditMessage, req))
}

func (c *Client) Forward(ctx context.Context, from, to runner.Peer, id, topic int, silent bool) (int, error) {
	key := randomID()
	req := &tg.MessagesForwardMessagesRequest{
		FromPeer: input(from), ToPeer: input(to), ID: []int{id}, RandomID: []int64{key}, Silent: silent,
	}
	if topic != 0 {
		if err := c.CheckTopic(ctx, to, topic); err != nil {
			return 0, err
		}
		req.SetTopMsgID(topic)
	}
	result, err := c.api.MessagesForwardMessages(ctx, req)
	if err != nil {
		return 0, messagingRPCError(err)
	}
	return c.sent(ctx, to, key, result)
}

func (c *Client) React(ctx context.Context, p runner.Peer, id int, emoji string) error {
	req := &tg.MessagesSendReactionRequest{Peer: input(p), MsgID: id}
	if emoji != "" {
		req.SetReaction([]tg.ReactionClass{&tg.ReactionEmoji{Emoticon: emoji}})
	} else {
		req.SetReaction([]tg.ReactionClass{})
	}
	return applyResult(ctx, c, c.api.MessagesSendReaction, req)
}

func (c *Client) Pin(ctx context.Context, p runner.Peer, id int, unpin, silent bool) error {
	req := &tg.MessagesUpdatePinnedMessageRequest{Peer: input(p), ID: id, Unpin: unpin, Silent: silent}
	return applyResult(ctx, c, c.api.MessagesUpdatePinnedMessage, req)
}

func (c *Client) Delete(ctx context.Context, p runner.Peer, id int, revoke bool) error {
	if p.Kind == "supergroup" || p.Kind == "channel" {
		if !revoke {
			return errors.New("deleting in a channel or supergroup requires --revoke")
		}
		ch := channel(p)
		result, err := c.api.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{Channel: ch, ID: []int{id}})
		if err != nil {
			return messagingRPCError(err)
		}
		// The deleting session receives affectedMessages instead of a
		// deletion update. Apply the confirmed change through gotd so
		// sequence checks and watch subscribers see the same channel ID.
		if result.Pts > 0 && result.PtsCount > 0 {
			update := &tg.UpdateDeleteChannelMessages{
				ChannelID: ch.ChannelID, Messages: []int{id}, Pts: result.Pts, PtsCount: result.PtsCount,
			}
			if err := c.apply(ctx, &tg.UpdateShort{Update: update}); err != nil {
				return errors.New("message deleted but local updates failed, check history before continuing")
			}
		}
		return nil
	}
	_, err := c.api.MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{ID: []int{id}, Revoke: revoke})
	return messagingRPCError(err)
}

func applyResult[T any](ctx context.Context, c *Client, call func(context.Context, T) (tg.UpdatesClass, error), req T) error {
	updates, err := call(ctx, req)
	if err != nil {
		return err
	}
	return c.apply(ctx, updates)
}
