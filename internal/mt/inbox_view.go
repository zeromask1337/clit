package mt

import (
	"context"
	"slices"
	"time"

	"clit/internal/runner"
	"github.com/gotd/td/telegram/message/peer"
	"github.com/gotd/td/tg"
)

func (c *Client) folderView(ctx context.Context, id int) (*runner.Folder, error) {
	if id == 0 {
		return nil, nil
	}
	f, err := c.inboxFolder(ctx, id, false)
	if err != nil {
		return nil, err
	}
	info, err := c.folderInfo(ctx, f)
	return &info, err
}

func folderContacts(f *runner.Folder, users []tg.UserClass) map[int64]bool {
	if f == nil {
		return nil
	}
	contacts := map[int64]bool{}
	for _, raw := range users {
		if u, ok := raw.(*tg.User); ok && !u.Min {
			contacts[u.ID] = u.Contact || u.Self
		}
	}
	return contacts
}

func inFolder(f *runner.Folder, p runner.Peer, d *tg.Dialog, contacts map[int64]bool) bool {
	if f == nil {
		return true
	}
	if slices.Contains(f.Exclude, p.ID) {
		return false
	}
	if slices.Contains(f.Include, p.ID) || slices.Contains(f.Pinned, p.ID) {
		return true
	}
	if d == nil || (slices.Contains(f.Skip, "archived") && d.FolderID == 1) ||
		(slices.Contains(f.Skip, "read") && d.UnreadCount == 0 && !d.UnreadMark && d.UnreadMentionsCount == 0) ||
		(slices.Contains(f.Skip, "muted") && int64(d.NotifySettings.MuteUntil) > time.Now().Unix() && d.UnreadMentionsCount == 0) {
		return false
	}
	switch p.Kind {
	case "user":
		contact, known := contacts[p.ID]
		if !known {
			return false
		}
		if contact {
			return slices.Contains(f.Types, "contacts")
		}
		return slices.Contains(f.Types, "non-contacts")
	case "bot":
		return slices.Contains(f.Types, "bots")
	case "group", "supergroup":
		return slices.Contains(f.Types, "groups")
	case "channel":
		return slices.Contains(f.Types, "channels")
	}
	return false
}

// Global search only understands built-in peer folders. For a custom
// folder, check automatic rules against at most one batch of the current
// page's dialogs. An explicit-only folder needs no dialog lookup.
func (c *Client) filterFolderHits(ctx context.Context, f *runner.Folder, data tg.ModifiedMessagesMessages, hits []runner.Message) ([]runner.Message, error) {
	if f == nil || len(hits) == 0 {
		return hits, nil
	}
	allowed := map[int64]bool{}
	pending := map[int64]bool{}
	for _, m := range hits {
		if inFolder(f, runner.Peer{ID: m.Chat}, nil, nil) {
			allowed[m.Chat] = true
		} else if len(f.Types) != 0 && !slices.Contains(f.Exclude, m.Chat) {
			pending[m.Chat] = true
		}
	}
	if len(pending) > 0 {
		chats := tg.ChatClassArray(data.GetChats())
		entities := peer.NewEntities(tg.UserClassArray(data.GetUsers()).UserToMap(), chats.ChatToMap(), chats.ChannelToMap())
		var inputs []tg.InputDialogPeerClass
		for _, raw := range data.GetMessages() {
			if m, ok := raw.AsNotEmpty(); ok && pending[peerID(m.GetPeerID())] {
				delete(pending, peerID(m.GetPeerID()))
				if p, err := entities.ExtractPeer(m.GetPeerID()); err == nil {
					inputs = append(inputs, &tg.InputDialogPeer{Peer: p})
				}
			}
		}
		if len(inputs) > 0 {
			page, err := c.api.MessagesGetPeerDialogs(ctx, inputs)
			if err != nil {
				return nil, inboxRPCError(err)
			}
			found, err := c.entities(ctx, page.Users, page.Chats)
			if err != nil {
				return nil, err
			}
			contacts := folderContacts(f, page.Users)
			for _, raw := range page.Dialogs {
				if d, ok := raw.(*tg.Dialog); ok {
					id := peerID(d.Peer)
					if p, ok := found[id]; ok && inFolder(f, p, d, contacts) {
						allowed[id] = true
					}
				}
			}
		}
	}
	return slices.DeleteFunc(hits, func(m runner.Message) bool { return !allowed[m.Chat] }), nil
}
