package mt

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// Never put a serialized filter, query or input peer from a transport error
// into an IPC response. The Telegram error type is enough to diagnose a refusal.
var inboxErrorName = regexp.MustCompile(`^[A-Z_]{1,80}$`)

func inboxRPCError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	if rpc, ok := tgerr.As(err); ok && inboxErrorName.MatchString(rpc.Type) {
		return fmt.Errorf("Telegram rejected the request (%s)", rpc.Type)
	}
	return errors.New("Telegram request failed")
}

func (c *Client) PinChat(ctx context.Context, p runner.Peer, pinned bool) error {
	ok, err := c.api.MessagesToggleDialogPin(ctx, &tg.MessagesToggleDialogPinRequest{
		Peer: &tg.InputDialogPeer{Peer: input(p)}, Pinned: pinned,
	})
	return acknowledged(ok, inboxRPCError(err))
}

// A custom folder is a dialog filter. Its ID is unrelated to the peer folder
// used by getDialogs and searchGlobal for the main list and the archive.
type inboxFolder struct {
	tg.DialogFilter
	shared bool
}

func (c *Client) inboxFolders(ctx context.Context) ([]inboxFolder, error) {
	data, err := c.api.MessagesGetDialogFilters(ctx)
	if err != nil {
		return nil, inboxRPCError(err)
	}
	out := make([]inboxFolder, 0, len(data.Filters))
	seen := map[int]bool{}
	for _, raw := range data.Filters {
		var f inboxFolder
		switch v := raw.(type) {
		case *tg.DialogFilterDefault:
			continue
		case *tg.DialogFilter:
			// Keep the full original TL object, including conditional flags.
			f.DialogFilter = *v
		case *tg.DialogFilterChatlist:
			// Shared folders are read-only here. Never send this projection back.
			f.shared = true
			f.ID, f.Title, f.Emoticon = v.ID, v.Title, v.Emoticon
			f.PinnedPeers, f.IncludePeers = v.PinnedPeers, v.IncludePeers
			if color, ok := v.GetColor(); ok {
				f.SetColor(color)
			}
		default:
			return nil, errors.New("unsupported Telegram folder type")
		}
		if f.ID < 2 || seen[f.ID] {
			return nil, errors.New("invalid or duplicate Telegram folder ID")
		}
		seen[f.ID] = true
		out = append(out, f)
	}
	return out, nil
}

func (c *Client) inboxFolder(ctx context.Context, id int, write bool) (inboxFolder, error) {
	folders, err := c.inboxFolders(ctx)
	if err != nil {
		return inboxFolder{}, err
	}
	for _, f := range folders {
		if f.ID == id {
			if write && f.shared {
				return inboxFolder{}, errors.New("shared folders are read-only")
			}
			return f, nil
		}
	}
	return inboxFolder{}, errors.New("folder not found, check folder list")
}

// Return only signed IDs, never the input peer (which can carry an access
// hash, or even another input peer in the FromMessage constructors).
func (c *Client) folderPeerIDs(ctx context.Context, peers []tg.InputPeerClass) ([]int64, error) {
	ids := make([]int64, 0, len(peers))
	for _, p := range peers {
		var id int64
		switch v := p.(type) {
		case *tg.InputPeerSelf:
			me, err := c.peers.Self(ctx)
			if err != nil || !me.Self() {
				return nil, errors.New("cannot identify Saved Messages in folder")
			}
			id = me.ID()
		case *tg.InputPeerChat:
			id = -v.ChatID
		case interface{ GetUserID() int64 }:
			id = v.GetUserID()
		case interface{ GetChannelID() int64 }:
			id = channelID(v.GetChannelID())
		default:
			return nil, errors.New("unsupported folder peer")
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (c *Client) folderInfo(ctx context.Context, f inboxFolder) (runner.Folder, error) {
	out := runner.Folder{ID: f.ID, Title: f.Title.Text, Shared: f.shared, Emoticon: f.Emoticon}
	if color, ok := f.GetColor(); ok {
		out.Color = &color
	}
	for _, rule := range []struct {
		name string
		on   bool
	}{
		{"contacts", f.Contacts}, {"non-contacts", f.NonContacts}, {"groups", f.Groups},
		{"channels", f.Broadcasts}, {"bots", f.Bots},
	} {
		if rule.on {
			out.Types = append(out.Types, rule.name)
		}
	}
	if f.ExcludeMuted {
		out.Skip = append(out.Skip, "muted")
	}
	if f.ExcludeRead {
		out.Skip = append(out.Skip, "read")
	}
	if f.ExcludeArchived {
		out.Skip = append(out.Skip, "archived")
	}
	var err error
	if out.Pinned, err = c.folderPeerIDs(ctx, f.PinnedPeers); err != nil {
		return runner.Folder{}, err
	}
	if out.Include, err = c.folderPeerIDs(ctx, f.IncludePeers); err != nil {
		return runner.Folder{}, err
	}
	out.Exclude, err = c.folderPeerIDs(ctx, f.ExcludePeers)
	return out, err
}

func (c *Client) ListFolders(ctx context.Context) ([]runner.Folder, error) {
	list, err := c.inboxFolders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]runner.Folder, 0, len(list))
	for _, f := range list {
		info, err := c.folderInfo(ctx, f)
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

func (c *Client) SaveFolder(ctx context.Context, id int, edit runner.FolderEdit) (runner.Folder, error) {
	var f inboxFolder
	if id == 0 {
		list, err := c.inboxFolders(ctx)
		if err != nil {
			return runner.Folder{}, err
		}
		// 0 and 1 belong to the built-in lists. Include shared folders when
		// allocating a new ID, as updateDialogFilter is also an upsert.
		f.ID = 2
		for slices.ContainsFunc(list, func(other inboxFolder) bool { return other.ID == f.ID }) {
			f.ID++
		}
	} else {
		var err error
		f, err = c.inboxFolder(ctx, id, true)
		if err != nil {
			return runner.Folder{}, err
		}
	}
	if edit.Title != "" && edit.Title != f.Title.Text {
		if len(f.Title.Entities) != 0 {
			return runner.Folder{}, errors.New("rename a formatted folder title in Telegram")
		}
		f.Title.Text = edit.Title
	}
	// The generated setters clear the old flags as well as changing the
	// booleans. Assigning false to a decoded field alone leaves its bit set.
	if edit.Types != nil {
		f.SetContacts(slices.Contains(edit.Types, "contacts"))
		f.SetNonContacts(slices.Contains(edit.Types, "non-contacts"))
		f.SetGroups(slices.Contains(edit.Types, "groups"))
		f.SetBroadcasts(slices.Contains(edit.Types, "channels"))
		f.SetBots(slices.Contains(edit.Types, "bots"))
	}
	if edit.Skip != nil {
		f.SetExcludeMuted(slices.Contains(edit.Skip, "muted"))
		f.SetExcludeRead(slices.Contains(edit.Skip, "read"))
		f.SetExcludeArchived(slices.Contains(edit.Skip, "archived"))
	}
	if len(edit.Include)+len(edit.Exclude)+len(edit.Remove) != 0 {
		info, err := c.folderInfo(ctx, f)
		if err != nil {
			return runner.Folder{}, err
		}
		if err := f.editPeers(info, edit); err != nil {
			return runner.Folder{}, err
		}
	}
	if !f.Contacts && !f.NonContacts && !f.Groups && !f.Broadcasts && !f.Bots &&
		len(f.IncludePeers)+len(f.PinnedPeers) == 0 {
		return runner.Folder{}, errors.New("a folder must include chats or chat types")
	}
	req := &tg.MessagesUpdateDialogFilterRequest{ID: f.ID}
	req.SetFilter(&f.DialogFilter)
	return c.writeFolder(ctx, f, req)
}

// Preserve peer order and all untouched objects. Editing an explicit rule
// moves the chat between lists. It must never silently discard a folder pin.
func (f *inboxFolder) editPeers(info runner.Folder, edit runner.FolderEdit) error {
	remove := map[int64]bool{}
	for _, peers := range [][]runner.Peer{edit.Include, edit.Exclude, edit.Remove} {
		for _, p := range peers {
			if slices.Contains(info.Pinned, p.ID) {
				return errors.New("change this pinned folder chat in Telegram first")
			}
			remove[p.ID] = true
		}
	}
	patch := func(old []tg.InputPeerClass, ids []int64, add []runner.Peer) []tg.InputPeerClass {
		next := make([]tg.InputPeerClass, 0, len(old)+len(add))
		for i, peer := range old {
			if !remove[ids[i]] {
				next = append(next, peer)
			}
		}
		for _, p := range add {
			next = append(next, input(p))
		}
		return next
	}
	f.IncludePeers = patch(f.IncludePeers, info.Include, edit.Include)
	f.ExcludePeers = patch(f.ExcludePeers, info.Exclude, edit.Exclude)
	return nil
}

func (c *Client) DeleteFolder(ctx context.Context, id int) (runner.Folder, error) {
	f, err := c.inboxFolder(ctx, id, true)
	if err != nil {
		return runner.Folder{}, err
	}
	// Omitting the filter entirely is Telegram's delete operation.
	return c.writeFolder(ctx, f, &tg.MessagesUpdateDialogFilterRequest{ID: id})
}

func (c *Client) writeFolder(ctx context.Context, f inboxFolder, req *tg.MessagesUpdateDialogFilterRequest) (runner.Folder, error) {
	info, err := c.folderInfo(ctx, f)
	if err != nil {
		return runner.Folder{}, err
	}
	if err := ctx.Err(); err != nil {
		return runner.Folder{}, err
	}
	ok, err := c.api.MessagesUpdateDialogFilter(ctx, req)
	if err := acknowledged(ok, inboxRPCError(err)); err != nil {
		return runner.Folder{}, err
	}
	return info, nil
}
