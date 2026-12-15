package mt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"unicode/utf16"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// Use ordinary history for discovery. Re-read known IDs separately, since
// absence from a history page is not evidence that a post was removed.
func (c *Client) archiveMessages(ctx context.Context, p runner.Peer, q runner.ArchiveQuery, before, limit int) ([]tg.MessageClass, bool, error) {
	var raw tg.MessagesMessagesClass
	var err error
	ids := q.IDs
	if len(ids) == 0 {
		req := &tg.MessagesGetHistoryRequest{Peer: input(p), OffsetID: before, Limit: limit}
		if q.After > 0 {
			req.OffsetID, req.MinID, req.AddOffset = q.After, q.After, -limit
		}
		raw, err = c.api.MessagesGetHistory(ctx, req)
	} else {
		req := &tg.ChannelsGetMessagesRequest{Channel: channel(p)}
		for _, id := range ids {
			req.ID = append(req.ID, &tg.InputMessageID{ID: id})
		}
		raw, err = c.api.ChannelsGetMessages(ctx, req)
	}
	if err != nil {
		return nil, false, channelRPCError(err)
	}
	data, ok := raw.AsModified()
	if !ok {
		return nil, false, errors.New("missing archive page")
	}
	protected := false
	for _, raw := range data.GetChats() {
		if ch, ok := raw.(*tg.Channel); ok && channelID(ch.ID) == p.ID && ch.Noforwards {
			protected = true
		}
	}
	for _, item := range data.GetMessages() {
		id := item.GetID()
		if id <= q.After || before != 0 && id >= before || len(ids) > 0 && !slices.Contains(ids, id) {
			return nil, false, errors.New("unexpected archive post ID")
		}
		if m, ok := item.AsNotEmpty(); ok && peerID(m.GetPeerID()) != p.ID {
			return nil, false, errors.New("archive post outside selected channel")
		}
		if m, ok := item.(*tg.MessageEmpty); ok && m.PeerID != nil && peerID(m.PeerID) != p.ID {
			return nil, false, errors.New("missing post outside selected channel")
		}
	}
	return data.GetMessages(), protected, nil
}

func (c *Client) ArchivePosts(ctx context.Context, p runner.Peer, q runner.ArchiveQuery, before, limit int) (*runner.ArchivePage, error) {
	items, protected, err := c.archiveMessages(ctx, p, q, before, limit)
	if err != nil {
		return nil, err
	}
	page := new(runner.ArchivePage)
	for _, item := range items {
		id := item.GetID()
		if page.Oldest == 0 || id < page.Oldest {
			page.Oldest = id
		}
		page.Newest = max(page.Newest, id)
		switch m := item.(type) {
		case *tg.MessageEmpty:
			if len(q.IDs) > 0 {
				page.Deleted = append(page.Deleted, id)
			}
		case *tg.Message:
			post := runner.ArchivePost{ID: m.ID, Date: m.Date, GroupedID: m.GroupedID}
			if n, ok := m.GetViews(); ok {
				post.Views = &n
			}
			if n, ok := m.GetForwards(); ok {
				post.Forwards = &n
			}
			if replies, ok := m.GetReplies(); ok && replies.Comments {
				post.Comments = &replies.Replies
			}
			if reactions, ok := m.GetReactions(); ok {
				total := 0
				post.ReactionCounts = map[string]int{}
				for _, reaction := range reactions.Results {
					total += reaction.Count
					switch v := reaction.Reaction.(type) {
					case *tg.ReactionEmoji:
						post.ReactionCounts[v.Emoticon] += reaction.Count
					case *tg.ReactionCustomEmoji:
						post.ReactionCounts[fmt.Sprintf("custom:%d", v.DocumentID)] += reaction.Count
					case *tg.ReactionPaid:
						post.ReactionCounts["paid"] += reaction.Count
					}
				}
				post.Reactions = &total
			}
			if q.Content {
				info, loc := media(m.Media)
				post.Content = &runner.PostContent{Text: m.Message, EditedAt: m.EditDate, Links: archiveLinks(m), Media: info,
					MediaID: locationID(loc), Downloadable: !protected && !m.Noforwards && loc != nil && info.Size > 0}
			}
			page.Posts = append(page.Posts, post)
		}
	}
	return page, nil
}

func archiveLinks(m *tg.Message) []string {
	links := []string{}
	var units []uint16
	for _, entity := range m.Entities {
		switch v := entity.(type) {
		case *tg.MessageEntityTextURL:
			links = append(links, v.URL)
		case *tg.MessageEntityURL:
			// Telegram entity offsets count UTF-16 code units.
			if units == nil {
				units = utf16.Encode([]rune(m.Message))
			}
			if v.Offset >= 0 && v.Length > 0 && v.Length <= len(units)-v.Offset {
				links = append(links, string(utf16.Decode(units[v.Offset:v.Offset+v.Length])))
			}
		}
	}
	for _, button := range buttons(m.ReplyMarkup) {
		if button.URL != "" {
			links = append(links, button.URL)
		}
	}
	return links
}

func locationID(loc tg.InputFileLocationClass) int64 {
	switch v := loc.(type) {
	case *tg.InputPhotoFileLocation:
		return v.ID
	case *tg.InputDocumentFileLocation:
		return v.ID
	default:
		return 0
	}
}

func (c *Client) archiveFile(ctx context.Context, p runner.Peer, id int, mediaID int64) (*runner.Media, tg.InputFileLocationClass, error) {
	items, protected, err := c.archiveMessages(ctx, p, runner.ArchiveQuery{IDs: []int{id}}, 0, 1)
	if err != nil {
		return nil, nil, err
	}
	unavailable := errors.New("archive media changed or is no longer downloadable")
	if protected || len(items) != 1 {
		return nil, nil, unavailable
	}
	m, ok := items[0].(*tg.Message)
	if !ok || m.Noforwards {
		return nil, nil, unavailable
	}
	info, loc := media(m.Media)
	if loc == nil || locationID(loc) != mediaID || info.Size <= 0 {
		return nil, nil, unavailable
	}
	return info, loc, nil
}

func (c *Client) ArchiveDownload(ctx context.Context, p runner.Peer, id int, mediaID int64, path string) (int64, error) {
	info, loc, err := c.archiveFile(ctx, p, id, mediaID)
	if err != nil {
		return 0, err
	}
	n, err := c.saveDownload(ctx, path, info, loc)
	if _, ok := tgerr.As(err); ok {
		return 0, channelRPCError(err)
	}
	if err != nil {
		return 0, errors.New("archive media download failed")
	}
	return n, nil
}

// Refresh the file reference and permissions on every range. WithSize is
// the absolute end offset, so a resumed read never fetches the prefix.
func (c *Client) ArchivePart(ctx context.Context, p runner.Peer, id int, q runner.ArchiveQuery) ([]byte, error) {
	info, loc, err := c.archiveFile(ctx, p, id, q.MediaID)
	if err != nil {
		return nil, err
	}
	if info.Size != q.Size || q.Offset < 0 || q.Offset >= info.Size {
		return nil, errors.New("archive media size changed")
	}
	n := min(int64(runner.ArchivePartSize), info.Size-q.Offset)
	var data bytes.Buffer
	data.Grow(int(n))
	_, err = c.download(loc).WithOffset(q.Offset).WithSize(q.Offset+n).Stream(ctx, &data)
	if _, ok := tgerr.As(err); ok {
		return nil, channelRPCError(err)
	}
	if err != nil || int64(data.Len()) != n {
		return nil, errors.New("archive range download failed")
	}
	return data.Bytes(), nil
}
