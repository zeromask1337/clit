package mt

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"

	"clit/internal/runner"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
)

func buttons(markup tg.ReplyMarkupClass) []runner.Button {
	var result []runner.Button
	switch v := markup.(type) {
	case *tg.ReplyInlineMarkup:
		for _, row := range v.Rows {
			for _, raw := range row.Buttons {
				b := runner.Button{Label: raw.Text, Kind: "unsupported"}
				switch t := raw.Type.(type) {
				case *tg.InlineButtonTypeCallback:
					if t.RequiresPassword {
						b.Kind = "password"
					} else {
						b.Kind = "callback"
						b.Data = t.Data
					}
				case *tg.InlineButtonTypeURL:
					b.Kind = "url"
					b.URL = t.URL
				case *tg.InlineButtonTypeWebView:
					b.Kind = "webview"
				case *tg.InlineButtonTypeURLAuth:
					b.Kind = "login"
				case *tg.InlineButtonTypeDisabled:
					b.Kind = "disabled"
				}
				result = append(result, b)
			}
		}
	case *tg.ReplyKeyboardMarkup:
		for _, row := range v.Rows {
			for _, raw := range row.Buttons {
				kind := "unsupported"
				if _, ok := raw.Type.(*tg.ButtonTypeDefault); ok {
					kind = "text"
				}
				result = append(result, runner.Button{Label: raw.Text, Kind: kind})
			}
		}
	}
	return result
}

func message(raw tg.MessageClass) (runner.Message, bool) {
	switch m := raw.(type) {
	case *tg.Message:
		out := runner.Message{ID: m.ID, Chat: peerID(m.PeerID), From: peerID(m.FromID), Out: m.Out, Text: m.Message,
			Buttons: buttons(m.ReplyMarkup), Edited: m.EditDate != 0}
		if m.FromID == nil && out.Chat > 0 && !m.Out {
			out.From = out.Chat
		}
		if h, ok := m.ReplyTo.(*tg.MessageReplyHeader); ok {
			out.ReplyTo = h.ReplyToMsgID
			if h.ForumTopic {
				out.Topic = h.ReplyToTopID
				if out.Topic == 0 {
					out.Topic = h.ReplyToMsgID
				}
			}
		}
		return out, true
	case *tg.MessageService:
		// Keep the high-water ID, but never match a service event as a bot reply.
		return runner.Message{ID: m.ID, Chat: peerID(m.PeerID), Out: m.Out}, true
	default:
		return runner.Message{}, false
	}
}

func updatesOf(u tg.UpdatesClass) []tg.UpdateClass {
	switch v := u.(type) {
	case *tg.Updates:
		return v.Updates
	case *tg.UpdatesCombined:
		return v.Updates
	case *tg.UpdateShort:
		return []tg.UpdateClass{v.Update}
	}
	return nil
}

// gotd's updates manager expands short message forms before this handler.
func Options(dir string, account int64, bus *runner.Events) user.Options {
	return user.Options{Dir: dir, UserID: account,
		Updates: updates.Config{
			OnTooLong:        func() { bus.Gap(0) },
			OnChannelTooLong: func(id int64) { bus.Gap(channelID(id)) },
		},
		Handler: telegram.UpdateHandlerFunc(func(_ context.Context, batch tg.UpdatesClass) error {
			for _, u := range updatesOf(batch) {
				var raw tg.MessageClass
				edit := false
				switch v := u.(type) {
				case *tg.UpdateNewMessage:
					raw = v.Message
				case *tg.UpdateNewChannelMessage:
					raw = v.Message
				case *tg.UpdateEditMessage:
					raw = v.Message
					edit = true
				case *tg.UpdateEditChannelMessage:
					raw = v.Message
					edit = true
				default:
					continue
				}
				if msg, ok := message(raw); ok {
					msg.Edited = edit || msg.Edited
					bus.Publish(msg)
				}
			}
			return nil
		}),
	}
}

func unpack(reply tg.MessagesMessagesClass, peer runner.Peer) ([]runner.Message, error) {
	data, ok := reply.AsModified()
	if !ok {
		return nil, errors.New("missing messages")
	}
	var result []runner.Message
	for _, m := range data.GetMessages() {
		if item, ok := message(m); ok && item.Chat == peer.ID {
			result = append(result, item)
		}
	}
	return result, nil
}

func (c *Client) History(ctx context.Context, p runner.Peer, limit int) ([]runner.Message, error) {
	raw, err := c.api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: input(p), Limit: limit})
	if err != nil {
		return nil, err
	}
	// Arm the update manager from the same snapshot used for reply matching.
	// A cold session may have never received an update for this supergroup.
	if batch, ok := raw.(*tg.MessagesChannelMessages); ok && p.Kind == "supergroup" && batch.Pts > 0 {
		if err := c.track(ctx, channel(p).ChannelID, p.Hash, batch.Pts); err != nil {
			return nil, err
		}
	}
	return unpack(raw, p)
}

func (c *Client) Get(ctx context.Context, p runner.Peer, id int) (runner.Message, error) {
	ids := []tg.InputMessageClass{&tg.InputMessageID{ID: id}}
	var raw tg.MessagesMessagesClass
	var err error
	if p.Kind == "supergroup" || p.Kind == "channel" {
		raw, err = c.api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: channel(p), ID: ids})
	} else {
		raw, err = c.api.MessagesGetMessages(ctx, ids)
	}
	if err != nil {
		return runner.Message{}, err
	}
	list, err := unpack(raw, p)
	if err != nil {
		return runner.Message{}, err
	}
	if len(list) != 1 || list[0].ID != id {
		return runner.Message{}, errors.New("message missing in selected chat")
	}
	return list[0], nil
}

func randomID() int64 {
	var b [8]byte
	rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:]))
}

func (c *Client) sent(ctx context.Context, p runner.Peer, key int64, u tg.UpdatesClass) (int, error) {
	id := 0
	if short, ok := u.(*tg.UpdateShortSentMessage); ok {
		id = short.ID
	}
	for _, v := range updatesOf(u) {
		if ack, ok := v.(*tg.UpdateMessageID); ok && ack.RandomID == key {
			id = ack.ID
			break
		}
		var m tg.MessageClass
		switch v := v.(type) {
		case *tg.UpdateNewMessage:
			m = v.Message
		case *tg.UpdateNewChannelMessage:
			m = v.Message
		}
		if msg, ok := message(m); ok && msg.Out && msg.Chat == p.ID {
			id = msg.ID
		}
	}
	return id, c.apply(ctx, u)
}

func (c *Client) Start(ctx context.Context, p, bot runner.Peer, payload string) (int, error) {
	if payload == "" && p.ID == bot.ID {
		return c.Send(ctx, p, "/start", 0)
	}
	key := randomID()
	result, err := c.api.MessagesStartBot(ctx, &tg.MessagesStartBotRequest{
		Bot: &tg.InputUser{UserID: bot.ID, AccessHash: bot.Hash}, Peer: input(p), RandomID: key, StartParam: payload,
	})
	if err != nil {
		return 0, err
	}
	return c.sent(ctx, p, key, result)
}

func (c *Client) Send(ctx context.Context, p runner.Peer, text string, topic int) (int, error) {
	req := &tg.MessagesSendMessageRequest{Peer: input(p), Message: text, RandomID: randomID()}
	if topic > 0 {
		req.SetReplyTo(&tg.InputReplyToMessage{ReplyToMsgID: topic})
	}
	result, err := c.api.MessagesSendMessage(ctx, req)
	if err != nil {
		return 0, err
	}
	return c.sent(ctx, p, req.RandomID, result)
}

func (c *Client) Press(ctx context.Context, p runner.Peer, id int, data []byte) (runner.Answer, error) {
	req := &tg.MessagesGetBotCallbackAnswerRequest{Peer: input(p), MsgID: id}
	req.SetData(data)
	result, err := c.api.MessagesGetBotCallbackAnswer(ctx, req)
	if err != nil {
		return runner.Answer{}, err
	}
	return runner.Answer{Text: result.Message, Alert: result.Alert, URL: result.URL}, nil
}

var _ runner.API = (*Client)(nil)
