package mt

import (
	"context"
	"errors"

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

func (c *Client) Post(ctx context.Context, p runner.Peer, post runner.Post) (int, error) {
	if post.ReplyTo == 0 && post.Topic != 0 {
		if err := c.CheckTopic(ctx, p, post.Topic); err != nil {
			return 0, err
		}
	}
	key := randomID()
	var result tg.UpdatesClass
	var err error
	if post.File != "" {
		var doc *tg.InputMediaUploadedDocument
		doc, err = c.upload(ctx, post.File)
		if err != nil {
			return 0, err
		}
		req := &tg.MessagesSendMediaRequest{Peer: input(p), RandomID: key, Message: post.Text, Media: doc, Silent: post.Silent}
		if reply := replyTo(post); reply != nil {
			req.SetReplyTo(reply)
		}
		result, err = c.api.MessagesSendMedia(ctx, req)
	} else {
		req := &tg.MessagesSendMessageRequest{Peer: input(p), Message: post.Text, RandomID: key, Silent: post.Silent, NoWebpage: post.NoPreview}
		if reply := replyTo(post); reply != nil {
			req.SetReplyTo(reply)
		}
		result, err = c.api.MessagesSendMessage(ctx, req)
	}
	if err != nil {
		return 0, err
	}
	return c.sent(ctx, p, key, result)
}

func (c *Client) Edit(ctx context.Context, p runner.Peer, id int, text string, noPreview bool) error {
	req := &tg.MessagesEditMessageRequest{Peer: input(p), ID: id, NoWebpage: noPreview}
	req.SetMessage(text)
	return applyResult(ctx, c, c.api.MessagesEditMessage, req)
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
		return 0, err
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
		_, err := c.api.ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{Channel: channel(p), ID: []int{id}})
		return err
	}
	_, err := c.api.MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{ID: []int{id}, Revoke: revoke})
	return err
}

func applyResult[T any](ctx context.Context, c *Client, call func(context.Context, T) (tg.UpdatesClass, error), req T) error {
	updates, err := call(ctx, req)
	if err != nil {
		return err
	}
	return c.apply(ctx, updates)
}
