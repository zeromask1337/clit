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

func reactionCounts(reactions tg.MessageReactions) []runner.Reaction {
	var counts []runner.Reaction
	for _, raw := range reactions.Results {
		if emoji, ok := raw.Reaction.(*tg.ReactionEmoji); ok {
			_, chosen := raw.GetChosenOrder()
			counts = append(counts, runner.Reaction{Emoji: emoji.Emoticon, Count: raw.Count, Chosen: chosen})
		}
	}
	return counts
}

func message(raw tg.MessageClass) (runner.Message, bool) {
	switch m := raw.(type) {
	case *tg.Message:
		out := runner.Message{ID: m.ID, Chat: peerID(m.PeerID), From: peerID(m.FromID), Out: m.Out, Text: m.Message,
			Date: m.Date, Pinned: m.Pinned, Buttons: buttons(m.ReplyMarkup), Edited: m.EditDate != 0}
		out.Media, _ = media(m.Media)
		out.Reactions = reactionCounts(m.Reactions)
		if m.FromID == nil && (out.Chat > 0 || m.Post) && !m.Out {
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
		event := runner.Message{ID: m.ID, Chat: peerID(m.PeerID), Out: m.Out, Service: true, Date: m.Date}
		if _, ok := m.Action.(*tg.MessageActionTopicCreate); ok {
			event.Topic = m.ID
		}
		return event, true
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
				case *tg.UpdateDeleteChannelMessages:
					for _, id := range v.Messages {
						bus.Delete(channelID(v.ChannelID), id)
					}
					continue
				case *tg.UpdateMessageReactions:
					bus.Reactions(peerID(v.Peer), v.MsgID, v.TopMsgID, reactionCounts(v.Reactions))
					continue
				case *tg.UpdateEncryption:
					observeSecretRequest(bus, account, v.Chat)
					continue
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

func (c *Client) unpack(ctx context.Context, reply tg.MessagesMessagesClass, peer runner.Peer, q runner.MessageQuery) ([]runner.Message, error) {
	data, ok := reply.AsModified()
	if !ok {
		return nil, errors.New("missing messages")
	}
	entities, err := c.entities(ctx, data.GetUsers(), data.GetChats())
	if err != nil {
		return nil, err
	}
	result := make([]runner.Message, 0, q.Limit)
	for _, raw := range data.GetMessages() {
		item, ok := message(raw)
		if !ok || item.Chat == 0 || (peer.ID != 0 && item.Chat != peer.ID) {
			continue
		}
		if item.ID <= q.After || (q.Before != 0 && item.ID >= q.Before) {
			continue
		}
		if q.From.ID != 0 && item.From != q.From.ID && !(q.From.Self && item.Out && item.From == 0) {
			continue
		}
		if peer.ID == 0 {
			item.ChatName = entities[item.Chat].Name
		}
		item.FromName = entities[item.From].Name
		item = item.InForum(peer)
		if q.Topic != 0 && item.Topic != q.Topic {
			continue
		}
		result = append(result, item)
		if len(result) == q.Limit {
			break
		}
	}
	return result, nil
}

func (c *Client) History(ctx context.Context, p runner.Peer, limit int) ([]runner.Message, error) {
	return c.Messages(ctx, p, runner.MessageQuery{Limit: limit})
}

func (c *Client) Messages(ctx context.Context, p runner.Peer, q runner.MessageQuery) ([]runner.Message, error) {
	var raw tg.MessagesMessagesClass
	var err error
	offset, add := q.Before, 0
	if q.After != 0 {
		offset, add = q.After, -q.Limit
	}
	switch {
	case q.Query != "":
		req := &tg.MessagesSearchRequest{Peer: input(p), Q: q.Query, Filter: &tg.InputMessagesFilterEmpty{},
			OffsetID: offset, Limit: q.Limit}
		if q.Topic != 0 {
			req.SetTopMsgID(q.Topic)
		}
		if q.From.ID != 0 {
			req.SetFromID(input(q.From))
		}
		raw, err = c.api.MessagesSearch(ctx, req)
	case q.Topic != 0:
		raw, err = c.api.MessagesGetReplies(ctx, &tg.MessagesGetRepliesRequest{Peer: input(p), MsgID: q.Topic,
			OffsetID: offset, AddOffset: add, MinID: q.After, Limit: q.Limit})
	default:
		raw, err = c.api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: input(p),
			OffsetID: offset, AddOffset: add, MinID: q.After, Limit: q.Limit})
	}
	if err != nil {
		return nil, err
	}
	// Arm the update manager from the same snapshot used for reply matching.
	if batch, ok := raw.(*tg.MessagesChannelMessages); ok && (p.Kind == "supergroup" || p.Kind == "channel") && batch.Pts > 0 {
		if err := c.track(ctx, channel(p).ChannelID, p.Hash, batch.Pts); err != nil {
			return nil, err
		}
	}
	return c.unpack(ctx, raw, p, q)
}

func (c *Client) SearchAll(ctx context.Context, query string, limit int) ([]runner.Message, error) {
	raw, err := c.api.MessagesSearchGlobal(ctx, &tg.MessagesSearchGlobalRequest{Q: query, Filter: &tg.InputMessagesFilterEmpty{},
		OffsetPeer: &tg.InputPeerEmpty{}, Limit: limit})
	if err != nil {
		return nil, err
	}
	return c.unpack(ctx, raw, runner.Peer{}, runner.MessageQuery{Limit: limit})
}

func (c *Client) getRaw(ctx context.Context, p runner.Peer, id int) (tg.MessageClass, error) {
	ids := []tg.InputMessageClass{&tg.InputMessageID{ID: id}}
	var raw tg.MessagesMessagesClass
	var err error
	if p.Kind == "supergroup" || p.Kind == "channel" {
		raw, err = c.api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: channel(p), ID: ids})
	} else {
		raw, err = c.api.MessagesGetMessages(ctx, ids)
	}
	if err != nil {
		return nil, err
	}
	if data, ok := raw.AsModified(); ok && len(data.GetMessages()) == 1 {
		m, ok := data.GetMessages()[0].AsNotEmpty()
		if ok && m.GetID() == id && peerID(m.GetPeerID()) == p.ID {
			return data.GetMessages()[0], nil
		}
	}
	return nil, errors.New("message missing in selected chat")
}

func (c *Client) Get(ctx context.Context, p runner.Peer, id int) (runner.Message, error) {
	m, err := c.getRaw(ctx, p, id)
	if err != nil {
		return runner.Message{}, err
	}
	item, _ := message(m)
	return item.InForum(p), nil
}

func randomID() int64 {
	var b [8]byte
	rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:]))
}

func sentID(p runner.Peer, key int64, u tg.UpdatesClass) int {
	if short, ok := u.(*tg.UpdateShortSentMessage); ok {
		return short.ID
	}
	candidate := 0
	ambiguous := false
	for _, v := range updatesOf(u) {
		var m tg.MessageClass
		switch v := v.(type) {
		case *tg.UpdateMessageID:
			if v.RandomID == key {
				return v.ID
			}
			// A mapping for a different request rules out guessing by chat.
			ambiguous = true
			continue
		case *tg.UpdateNewMessage:
			m = v.Message
		case *tg.UpdateNewChannelMessage:
			m = v.Message
		}
		if msg, ok := m.(*tg.Message); ok && msg.Out && peerID(msg.PeerID) == p.ID {
			if candidate != 0 && candidate != msg.ID {
				ambiguous = true
			}
			candidate = msg.ID
		}
	}
	if ambiguous {
		return 0
	}
	return candidate
}

func (c *Client) sent(ctx context.Context, p runner.Peer, key int64, u tg.UpdatesClass) (int, error) {
	id := sentID(p, key, u)
	if err := c.apply(ctx, u); err != nil {
		return id, err
	}
	if id == 0 {
		return 0, errors.New("Telegram returned no unambiguous sent ID, inspect the chat before retrying")
	}
	return id, nil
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
	// A bot start can be acknowledged by a fresh bot response alone.
	// Keep the test's pre-action snapshot when there is no outgoing ID.
	return sentID(p, key, result), c.apply(ctx, result)
}

func (c *Client) Send(ctx context.Context, p runner.Peer, text string, topic int) (int, error) {
	return c.Post(ctx, p, runner.Post{Text: text, Topic: topic})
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
