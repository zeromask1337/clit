package mt

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

// Do not expose raw RPC or update errors, which may contain request data.
func forumError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case tg.IsChatAdminRequired(err):
		return errors.New("Telegram requires admin rights for this forum action")
	case tg.IsChatDiscussionUnallowed(err):
		return errors.New("cannot enable a forum in a linked discussion group")
	case tg.IsChannelForumMissing(err):
		return errors.New("this supergroup is not a forum")
	case tg.IsTopicDeleted(err), tg.IsTopicIDInvalid(err):
		return errors.New("topic missing in selected chat")
	case tg.IsTopicNotModified(err), tg.IsChatNotModified(err):
		return errors.New("Telegram reported no change to the forum or topic")
	case tg.IsPremiumAccountRequired(err):
		return errors.New("Telegram requires Premium for this forum action")
	default:
		return errors.New("Telegram forum request failed")
	}
}

func (c *Client) Topics(ctx context.Context, p runner.Peer, query string, cur runner.TopicCursor, limit int) ([]runner.Topic, string, error) {
	req := &tg.MessagesGetForumTopicsRequest{
		Peer: input(p), Limit: limit, OffsetDate: cur.Date, OffsetID: cur.Message, OffsetTopic: cur.Topic,
	}
	if query != "" {
		req.SetQ(query)
	}
	list, err := c.api.MessagesGetForumTopics(ctx, req)
	if err != nil {
		return nil, "", forumError(err)
	}
	topics := make([]runner.Topic, 0, limit)
	var last *tg.ForumTopic
	seen := cur.Seen
	for _, item := range list.Topics {
		seen++
		v, ok := item.(*tg.ForumTopic)
		if !ok || v.ID <= 0 || peerID(v.Peer) != p.ID {
			continue
		}
		t := runner.Topic{ID: v.ID, Title: v.Title, LastID: v.TopMessage, Unread: v.UnreadCount,
			Pinned: v.Pinned, Closed: v.Closed, Hidden: v.Hidden}
		if v.IconColor != 0 {
			t.IconColor = fmt.Sprintf("%06X", v.IconColor)
		}
		if v.IconEmojiID != 0 {
			t.IconEmojiID = strconv.FormatInt(v.IconEmojiID, 10)
		}
		topics = append(topics, t)
		last = v
		if len(topics) == limit {
			break
		}
	}
	more := seen < list.Count || seen-cur.Seen < len(list.Topics)
	if !more || last == nil || last.ID == cur.Topic || last.TopMessage <= 0 {
		return topics, "", nil
	}
	// The order can change with a search. Never substitute the creation
	// date for a missing last-message date in an activity-ordered result.
	date := 0
	if list.OrderByCreateDate {
		date = last.Date
	} else {
		for _, raw := range list.Messages {
			if m, ok := raw.AsNotEmpty(); ok && m.GetID() == last.TopMessage && peerID(m.GetPeerID()) == p.ID {
				date = m.GetDate()
				break
			}
		}
	}
	if date <= 0 {
		return topics, "", nil
	}
	next := runner.TopicCursor{Peer: p.ID, Date: date, Message: last.TopMessage, Topic: last.ID, Seen: seen}
	return topics, next.String(), nil
}

// CheckTopic prevents using an ordinary message ID or another chat's topic
// as the target of a forum mutation, post or forward. General also needs a match.
func (c *Client) CheckTopic(ctx context.Context, p runner.Peer, id int) error {
	topics, err := c.api.MessagesGetForumTopicsByID(ctx, &tg.MessagesGetForumTopicsByIDRequest{Peer: input(p), Topics: []int{id}})
	if err != nil {
		return forumError(err)
	}
	for _, raw := range topics.Topics {
		if topic, ok := raw.(*tg.ForumTopic); ok && topic.ID == id && peerID(topic.Peer) == p.ID {
			return nil
		}
	}
	return errors.New("topic missing in selected chat")
}

func (c *Client) ToggleForum(ctx context.Context, p runner.Peer, enabled bool) error {
	req := &tg.ChannelsToggleForumRequest{Channel: channel(p), Enabled: enabled}
	return forumError(applyResult(ctx, c, c.api.ChannelsToggleForum, req))
}

func (c *Client) CreateTopic(ctx context.Context, p runner.Peer, title string, color int, icon int64) (int, error) {
	req := &tg.MessagesCreateForumTopicRequest{Peer: input(p), Title: title, RandomID: randomID()}
	if color != 0 {
		req.SetIconColor(color)
	}
	if icon != 0 {
		req.SetIconEmojiID(icon)
	}
	batch, err := c.api.MessagesCreateForumTopic(ctx, req)
	if err != nil {
		return 0, forumError(err)
	}
	id, verified := createdTopicID(batch, p, req.RandomID, title)
	if err := c.apply(ctx, batch); err != nil {
		return 0, errors.New("topic updates failed, inspect topics before retrying")
	}
	// updateMessageID identifies the request but does not include a peer.
	if id <= 1 || (!verified && c.CheckTopic(ctx, p, id) != nil) {
		return 0, errors.New("topic creation unconfirmed, inspect topics before retrying")
	}
	return id, nil
}

func createdTopicID(batch tg.UpdatesClass, p runner.Peer, key int64, title string) (int, bool) {
	var mapped, candidate int
	var otherMapping, ambiguous, outgoing bool
	for _, update := range updatesOf(batch) {
		var message tg.MessageClass
		switch v := update.(type) {
		case *tg.UpdateMessageID:
			if v.RandomID != key {
				otherMapping = true
			} else if mapped != 0 && mapped != v.ID {
				return 0, false
			} else {
				mapped = v.ID
			}
		case *tg.UpdateNewChannelMessage:
			message = v.Message
		case *tg.UpdateNewMessage:
			message = v.Message
		}
		m, ok := message.(*tg.MessageService)
		if !ok || peerID(m.PeerID) != p.ID {
			continue
		}
		if a, ok := m.Action.(*tg.MessageActionTopicCreate); ok && a.Title == title {
			if candidate != 0 && candidate != m.ID {
				ambiguous = true
			}
			candidate = m.ID
			outgoing = m.Out
		}
	}
	if mapped != 0 {
		return mapped, mapped == candidate
	}
	if otherMapping || ambiguous || !outgoing {
		return 0, false
	}
	return candidate, true
}

func (c *Client) EditTopic(ctx context.Context, p runner.Peer, id int, edit runner.ForumTopicEdit) error {
	req := &tg.MessagesEditForumTopicRequest{Peer: input(p), TopicID: id}
	if edit.Title != "" {
		req.SetTitle(edit.Title)
	}
	if edit.IconEmojiID != nil {
		req.SetIconEmojiID(*edit.IconEmojiID)
	}
	if edit.Closed != nil {
		req.SetClosed(*edit.Closed)
	}
	if edit.Hidden != nil {
		req.SetHidden(*edit.Hidden)
	}
	return forumError(applyResult(ctx, c, c.api.MessagesEditForumTopic, req))
}

func (c *Client) PinTopic(ctx context.Context, p runner.Peer, id int, pinned bool) error {
	req := &tg.MessagesUpdatePinnedForumTopicRequest{Peer: input(p), TopicID: id, Pinned: pinned}
	return forumError(applyResult(ctx, c, c.api.MessagesUpdatePinnedForumTopic, req))
}

func (c *Client) DeleteTopic(ctx context.Context, p runner.Peer, id int) error {
	if id <= 1 {
		return errors.New("cannot delete General or an invalid topic")
	}
	req := &tg.MessagesDeleteTopicHistoryRequest{Peer: input(p), TopMsgID: id}
	// A positive affectedHistory.offset means there is more to delete.
	// This method has no offset parameter, so repeat the same scoped request.
	for batch := range 100 {
		if err := ctx.Err(); err != nil {
			if batch > 0 {
				break
			}
			return err
		}
		result, err := c.api.MessagesDeleteTopicHistory(ctx, req)
		if err != nil {
			if batch > 0 {
				break
			}
			return forumError(err)
		}
		if result.Offset == 0 {
			return nil
		}
		if result.Offset < 0 {
			break
		}
	}
	return errors.New("topic deletion may be incomplete, inspect topics before retrying")
}
