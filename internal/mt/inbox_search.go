package mt

import (
	"context"
	"errors"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func inboxMessageFilter(name string) (tg.MessagesFilterClass, error) {
	switch name {
	case "":
		return &tg.InputMessagesFilterEmpty{}, nil
	case "photo":
		return &tg.InputMessagesFilterPhotos{}, nil
	case "video":
		return &tg.InputMessagesFilterVideo{}, nil
	case "photo-video":
		return &tg.InputMessagesFilterPhotoVideo{}, nil
	case "document":
		return &tg.InputMessagesFilterDocument{}, nil
	case "url":
		return &tg.InputMessagesFilterURL{}, nil
	case "gif":
		return &tg.InputMessagesFilterGif{}, nil
	case "voice":
		return &tg.InputMessagesFilterVoice{}, nil
	case "music":
		return &tg.InputMessagesFilterMusic{}, nil
	case "round-video":
		return &tg.InputMessagesFilterRoundVideo{}, nil
	case "round-voice":
		return &tg.InputMessagesFilterRoundVoice{}, nil
	case "chat-photo":
		return &tg.InputMessagesFilterChatPhotos{}, nil
	case "call":
		return &tg.InputMessagesFilterPhoneCalls{}, nil
	case "mention":
		return &tg.InputMessagesFilterMyMentions{}, nil
	case "geo":
		return &tg.InputMessagesFilterGeo{}, nil
	case "contact":
		return &tg.InputMessagesFilterContacts{}, nil
	case "pinned":
		return &tg.InputMessagesFilterPinned{}, nil
	case "poll":
		return &tg.InputMessagesFilterPoll{}, nil
	}
	return nil, errors.New("unknown message filter")
}

func (c *Client) searchChat(ctx context.Context, p runner.Peer, q runner.MessageQuery) (tg.MessagesMessagesClass, error) {
	filter, err := inboxMessageFilter(q.Filter)
	if err != nil {
		return nil, err
	}
	req := &tg.MessagesSearchRequest{Peer: input(p), Q: q.Query, Filter: filter,
		OffsetID: q.Before, Limit: q.Limit, MinDate: q.MinDate, MaxDate: q.MaxDate}
	if q.Topic != 0 {
		req.SetTopMsgID(q.Topic)
	}
	if q.From.ID != 0 {
		req.SetFromID(input(q.From))
	}
	raw, err := c.api.MessagesSearch(ctx, req)
	return raw, inboxRPCError(err)
}

func (c *Client) SearchAll(ctx context.Context, q runner.GlobalSearchQuery) ([]runner.Message, string, error) {
	filter, err := inboxMessageFilter(q.Filter)
	if err != nil {
		return nil, "", err
	}
	cur := q.Cursor
	req := &tg.MessagesSearchGlobalRequest{
		Q: q.Query, Filter: filter, Limit: q.Limit, MinDate: q.MinDate, MaxDate: q.MaxDate,
		UsersOnly: q.Type == "users", GroupsOnly: q.Type == "groups", BroadcastsOnly: q.Type == "channels",
		OffsetPeer: offsetPeer(cur.Peer), OffsetID: cur.Message, OffsetRate: cur.Rate,
	}
	if _, empty := req.OffsetPeer.(*tg.InputPeerEmpty); empty && cur.Peer != 0 {
		return nil, "", errors.New("invalid search cursor peer")
	}
	if q.Archived {
		req.SetFolderID(1)
	}
	folder, err := c.folderView(ctx, q.Folder)
	if err != nil {
		return nil, "", err
	}
	raw, err := c.api.MessagesSearchGlobal(ctx, req)
	if err != nil {
		return nil, "", inboxRPCError(err)
	}
	data, ok := raw.AsModified()
	if !ok {
		return nil, "", errors.New("missing search results")
	}
	hits, err := c.unpack(ctx, raw, runner.Peer{}, q.MessageQuery)
	if err != nil {
		return nil, "", err
	}
	hits, err = c.filterFolderHits(ctx, folder, data, hits)
	if err != nil {
		return nil, "", err
	}
	return hits, nextSearchCursor(raw, cur), nil
}

// Always advance from the server page, even if local sender or folder
// filtering hid every message. The rate is not necessarily a timestamp.
func nextSearchCursor(raw tg.MessagesMessagesClass, previous runner.SearchCursor) string {
	page, ok := raw.(*tg.MessagesMessagesSlice)
	if !ok || (!page.Inexact && page.Count > 0 && page.Count <= len(page.Messages)) {
		return ""
	}
	for i := len(page.Messages) - 1; i >= 0; i-- {
		m, ok := page.Messages[i].AsNotEmpty()
		if !ok || peerID(m.GetPeerID()) == 0 || m.GetID() <= 0 {
			continue
		}
		rate := page.NextRate
		if _, set := page.GetNextRate(); !set && rate == 0 {
			rate = m.GetDate()
		}
		next := runner.SearchCursor{Peer: peerID(m.GetPeerID()), Message: m.GetID(), Rate: rate}
		if next == previous {
			return ""
		}
		return next.String()
	}
	return ""
}
