package mt

import (
	"context"
	"errors"
	"math"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func acknowledged(ok bool, err error) error {
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Telegram did not acknowledge the change")
	}
	return nil
}

func (c *Client) Read(ctx context.Context, p runner.Peer, through int) error {
	if p.Kind == "channel" || p.Kind == "supergroup" {
		ok, err := c.api.ChannelsReadHistory(ctx, &tg.ChannelsReadHistoryRequest{Channel: channel(p), MaxID: through})
		if err != nil || ok {
			return err
		}
		// Telegram can return false when clearing a manual unread mark
		// without advancing the inbox cursor. Verify just this dialog
		// without repeating the write or marking newer messages as read.
		page, err := c.api.MessagesGetPeerDialogs(ctx, []tg.InputDialogPeerClass{&tg.InputDialogPeer{Peer: input(p)}})
		if err != nil {
			return messagingRPCError(err)
		}
		if len(page.Dialogs) == 1 {
			d, ok := page.Dialogs[0].(*tg.Dialog)
			if ok && peerID(d.Peer) == p.ID && !d.UnreadMark &&
				(d.ReadInboxMaxID >= through || d.UnreadCount == 0 && d.TopMessage >= through) {
				return nil
			}
		}
		return errors.New("could not verify the read status of the selected chat")
	}
	_, err := c.api.MessagesReadHistory(ctx, &tg.MessagesReadHistoryRequest{Peer: input(p), MaxID: through})
	return err
}

func (c *Client) MarkUnread(ctx context.Context, p runner.Peer) error {
	return acknowledged(c.api.MessagesMarkDialogUnread(ctx, &tg.MessagesMarkDialogUnreadRequest{
		Peer: &tg.InputDialogPeer{Peer: input(p)}, Unread: true,
	}))
}

func (c *Client) Mute(ctx context.Context, p runner.Peer, mute bool) error {
	req := &tg.AccountUpdateNotifySettingsRequest{Peer: &tg.InputNotifyPeer{Peer: input(p)}}
	until := 0
	if mute {
		until = math.MaxInt32
	}
	req.Settings.SetMuteUntil(until)
	return acknowledged(c.api.AccountUpdateNotifySettings(ctx, req))
}

func (c *Client) Archive(ctx context.Context, p runner.Peer, archive bool) error {
	folder := tg.InputFolderPeer{Peer: input(p)}
	if archive {
		folder.FolderID = 1
	}
	return applyResult(ctx, c, c.api.FoldersEditPeerFolders, []tg.InputFolderPeer{folder})
}

func (c *Client) Join(ctx context.Context, p runner.Peer) (string, error) {
	if p.Kind != "channel" && p.Kind != "supergroup" {
		return "", errors.New("join requires a channel or supergroup, use invite join for a private link")
	}
	raw, err := c.api.ChannelsJoinChannel(ctx, &tg.ChannelsJoinChannelRequest{Channel: channel(p)})
	return c.joinResult(ctx, raw, err)
}

func (c *Client) joinResult(ctx context.Context, raw tg.MessagesChatInviteJoinResultClass, err error) (string, error) {
	if tg.IsInviteRequestSent(err) {
		return "pending", nil
	}
	if err != nil {
		return "", err
	}
	switch v := raw.(type) {
	case *tg.MessagesChatInviteJoinResultOk:
		return "joined", c.apply(ctx, v.Updates)
	case *tg.MessagesChatInviteJoinResultWebView:
		return "webview_required", errors.New("complete this invitation in a Telegram client")
	default:
		return "", errors.New("unexpected join result")
	}
}

func (c *Client) Leave(ctx context.Context, p runner.Peer) error {
	switch p.Kind {
	case "group":
		return applyResult(ctx, c, c.api.MessagesDeleteChatUser, &tg.MessagesDeleteChatUserRequest{ChatID: -p.ID, UserID: &tg.InputUserSelf{}})
	case "supergroup", "channel":
		return applyResult(ctx, c, c.api.ChannelsLeaveChannel, tg.InputChannelClass(channel(p)))
	default:
		return errors.New("leave requires a group or channel")
	}
}

func (c *Client) CreateGroup(ctx context.Context, title string, user runner.Peer) (int64, error) {
	resp, err := c.api.MessagesCreateChat(ctx, &tg.MessagesCreateChatRequest{
		Title: title, Users: []tg.InputUserClass{&tg.InputUser{UserID: user.ID, AccessHash: user.Hash}},
	})
	if err != nil {
		return 0, err
	}
	var id int64
	if batch, ok := resp.Updates.(interface{ GetChats() []tg.ChatClass }); ok {
		for _, raw := range batch.GetChats() {
			if chat, ok := raw.(*tg.Chat); ok && chat.Creator && chat.Title == title && chat.ID > 0 {
				if id != 0 {
					return 0, errors.New("ambiguous create result, check Telegram before retrying")
				}
				id = -chat.ID
			}
		}
	}
	if err := c.apply(ctx, resp.Updates); err != nil {
		return id, err
	}
	if id == 0 {
		return id, errors.New("group creation or invitation unconfirmed, check Telegram before retrying")
	}
	if len(resp.MissingInvitees) != 0 {
		return id, errors.New("group created but the invited user was not added. Use the returned chat ID with group add")
	}
	return id, nil
}
