package mt

import (
	"context"
	"errors"
	"strings"

	"clit/internal/runner"
	"github.com/gotd/td/constant"
	"github.com/gotd/td/tg"
)

// Keep access hashes in gotd so a signed ID can be used by a later command.
// Only return entities referenced by the requested result, never bystanders.
func (c *Client) entities(ctx context.Context, users []tg.UserClass, chats []tg.ChatClass) (map[int64]runner.Peer, error) {
	if err := c.peers.Apply(ctx, users, chats); err != nil {
		return nil, err
	}
	found := map[int64]runner.Peer{}
	for _, raw := range users {
		if u, ok := raw.(*tg.User); ok {
			found[u.ID] = asPeer(c.peers.User(u))
		}
	}
	for _, raw := range chats {
		switch v := raw.(type) {
		case *tg.Chat:
			found[-v.ID] = asPeer(c.peers.Chat(v))
		case *tg.Channel:
			found[channelID(v.ID)] = asPeer(c.peers.Channel(v))
		}
	}
	return found, nil
}

func matches(p runner.Peer, q string) bool {
	q = strings.ToLower(q)
	return q == "" || strings.Contains(strings.ToLower(p.Name), q) ||
		strings.Contains(strings.ToLower("@"+p.Username), q)
}

// Telegram only uses the offset peer for ordering, so no access hash is
// necessary to resume a page.
func offsetPeer(id int64) tg.InputPeerClass {
	p := constant.TDLibPeerID(id)
	switch {
	case p.IsUser():
		return &tg.InputPeerUser{UserID: id}
	case p.IsChannel():
		return &tg.InputPeerChannel{ChannelID: p.ToPlain()}
	case p.IsChat():
		return &tg.InputPeerChat{ChatID: -id}
	default:
		return &tg.InputPeerEmpty{}
	}
}

func (c *Client) ListDialogs(ctx context.Context, q runner.DialogQuery) ([]runner.Peer, string, error) {
	folder, err := c.folderView(ctx, q.Folder)
	if err != nil {
		return nil, "", err
	}
	cur := q.Cursor
	req := &tg.MessagesGetDialogsRequest{OffsetPeer: offsetPeer(cur.Peer), OffsetID: cur.Message,
		OffsetDate: cur.Date, Limit: min(q.Limit+cur.SkipPinned, 100), ExcludePinned: cur.Peer != 0}
	if q.Archived {
		req.SetFolderID(1)
	}
	if q.Unread || q.Query != "" || folder != nil {
		req.Limit = 100
	}
	raw, err := c.api.MessagesGetDialogs(ctx, req)
	if err != nil {
		if folder != nil {
			return nil, "", inboxRPCError(err)
		}
		return nil, "", err
	}
	d, ok := raw.AsModified()
	if !ok {
		return nil, "", errors.New("missing dialogs")
	}
	found, err := c.entities(ctx, d.GetUsers(), d.GetChats())
	if err != nil {
		return nil, "", err
	}
	contacts := folderContacts(folder, d.GetUsers())
	dates := map[int64]int{}
	for _, msg := range d.GetMessages() {
		if m, ok := msg.AsNotEmpty(); ok {
			dates[peerID(m.GetPeerID())] = m.GetDate()
		}
	}
	result := make([]runner.Peer, 0, q.Limit)
	next := runner.Cursor{}
	more := false
	for i, rawDialog := range d.GetDialogs() {
		v, ok := rawDialog.(*tg.Dialog)
		if !ok {
			continue
		}
		id := peerID(v.Peer)
		if v.Pinned {
			next.SkipPinned++
			if next.SkipPinned <= cur.SkipPinned {
				continue
			}
		} else if dates[id] > 0 && v.TopMessage > 0 {
			next = runner.Cursor{Peer: id, Date: dates[id], Message: v.TopMessage}
		}
		p, ok := found[id]
		if !ok || (q.Unread && v.UnreadCount == 0 && !v.UnreadMark) || !matches(p, q.Query) ||
			!inFolder(folder, p, v, contacts) {
			continue
		}
		p.LastDate, p.LastID, p.Unread = dates[id], v.TopMessage, v.UnreadCount
		p.UnreadMark, p.Mentions, p.Pinned = v.UnreadMark, v.UnreadMentionsCount, v.Pinned
		p.Archived, p.MuteUntil = v.FolderID == 1, v.NotifySettings.MuteUntil
		result = append(result, p)
		if len(result) == q.Limit {
			more = i+1 < len(d.GetDialogs())
			break
		}
	}
	if slice, ok := raw.(*tg.MessagesDialogsSlice); ok && slice.Count > len(slice.Dialogs) {
		more = true
	}
	if more && next != (runner.Cursor{}) && next != cur {
		return result, next.String(), nil
	}
	return result, "", nil
}

func peerPage(found map[int64]runner.Peer, ids []int64, query string, offset, limit int) []runner.Peer {
	result := make([]runner.Peer, 0, limit)
	for _, id := range ids {
		p, ok := found[id]
		if !ok || !matches(p, query) {
			continue
		}
		delete(found, id)
		if offset > 0 {
			offset--
			continue
		}
		result = append(result, p)
		if len(result) == limit {
			break
		}
	}
	return result
}

func (c *Client) Contacts(ctx context.Context, query string, offset, limit int) ([]runner.Peer, error) {
	raw, err := c.api.ContactsGetContacts(ctx, 0)
	if err != nil {
		return nil, err
	}
	list, ok := raw.AsModified()
	if !ok {
		return nil, errors.New("missing contacts")
	}
	found, err := c.entities(ctx, list.Users, nil)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(list.Contacts))
	for _, contact := range list.Contacts {
		ids = append(ids, contact.UserID)
	}
	return peerPage(found, ids, query, offset, limit), nil
}

func (c *Client) Find(ctx context.Context, query string, limit int) ([]runner.Peer, error) {
	list, err := c.api.ContactsSearch(ctx, &tg.ContactsSearchRequest{Q: query, Limit: limit})
	if err != nil {
		return nil, err
	}
	found, err := c.entities(ctx, list.Users, list.Chats)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, group := range [][]tg.PeerClass{list.MyResults, list.Results} {
		for _, raw := range group {
			ids = append(ids, peerID(raw))
		}
	}
	return peerPage(found, ids, "", 0, limit), nil
}

func (c *Client) basicMembers(ctx context.Context, group runner.Peer) (*tg.ChatParticipants, []tg.UserClass, error) {
	resp, err := c.api.MessagesGetFullChat(ctx, -group.ID)
	if err != nil {
		return nil, nil, err
	}
	chat, ok := resp.FullChat.(*tg.ChatFull)
	if !ok || chat.ID != -group.ID {
		return nil, nil, errors.New("group identity changed")
	}
	members, ok := chat.Participants.(*tg.ChatParticipants)
	if !ok || members.ChatID != chat.ID {
		return nil, nil, errors.New("cannot inspect group participants")
	}
	return members, resp.Users, nil
}

func (c *Client) Members(ctx context.Context, p runner.Peer, query string, offset, limit int) ([]runner.Peer, error) {
	var ids []int64
	var users []tg.UserClass
	switch p.Kind {
	case "group":
		members, entities, err := c.basicMembers(ctx, p)
		if err != nil {
			return nil, err
		}
		users = entities
		for _, member := range members.Participants {
			ids = append(ids, member.GetUserID())
		}
	case "supergroup", "channel":
		var filter tg.ChannelParticipantsFilterClass = &tg.ChannelParticipantsRecent{}
		if query != "" {
			filter = &tg.ChannelParticipantsSearch{Q: query}
		}
		raw, err := c.api.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{
			Channel: channel(p), Filter: filter, Limit: limit, Offset: offset,
		})
		if err != nil {
			return nil, err
		}
		list, ok := raw.AsModified()
		if !ok {
			return nil, errors.New("missing participants")
		}
		users, query, offset = list.Users, "", 0 // already filtered and paged
		for _, member := range list.Participants {
			if m, ok := member.(interface{ GetUserID() int64 }); ok {
				ids = append(ids, m.GetUserID())
			}
		}
	default:
		return nil, errors.New("members requires a group or channel")
	}
	found, err := c.entities(ctx, users, nil)
	if err != nil {
		return nil, err
	}
	return peerPage(found, ids, query, offset, limit), nil
}

func (c *Client) Topics(ctx context.Context, p runner.Peer, query string, limit int) ([]runner.Topic, error) {
	if p.Kind != "supergroup" {
		return nil, errors.New("topics requires a supergroup")
	}
	req := &tg.MessagesGetForumTopicsRequest{Peer: input(p), Limit: limit}
	if query != "" {
		req.SetQ(query)
	}
	list, err := c.api.MessagesGetForumTopics(ctx, req)
	if err != nil {
		return nil, err
	}
	topics := make([]runner.Topic, 0, limit)
	for _, item := range list.Topics {
		if v, ok := item.(*tg.ForumTopic); ok {
			topics = append(topics, runner.Topic{ID: v.ID, Title: v.Title, LastID: v.TopMessage, Unread: v.UnreadCount, Pinned: v.Pinned, Closed: v.Closed})
		}
		if len(topics) == limit {
			break
		}
	}
	return topics, nil
}

// A topic ID is also a message ID. Without this check a mistyped topic can
// turn into an ordinary reply, potentially in another thread.
func (c *Client) checkTopic(ctx context.Context, p runner.Peer, id int) error {
	if id == 0 {
		return nil
	}
	topics, err := c.api.MessagesGetForumTopicsByID(ctx, &tg.MessagesGetForumTopicsByIDRequest{Peer: input(p), Topics: []int{id}})
	if err != nil {
		return err
	}
	for _, raw := range topics.Topics {
		if topic, ok := raw.(*tg.ForumTopic); ok && topic.ID == id && peerID(topic.Peer) == p.ID {
			return nil
		}
	}
	return errors.New("topic missing in selected chat")
}
