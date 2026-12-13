// Package mt adapts the gotd user client to the bot test runner.
package mt

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"clit/internal/runner"
	"github.com/gotd/td/constant"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
)

type Client struct {
	api   *tg.Client
	peers *peers.Manager
	apply func(context.Context, tg.UpdatesClass) error
	track func(context.Context, int64, int64, int) error
}

func New(u *user.User) *Client {
	return &Client{api: u.API(), peers: u.Peers(), apply: u.Updates().Handle, track: u.Updates().TrackChannel}
}

func channelID(id int64) int64 {
	var p constant.TDLibPeerID
	p.Channel(id)
	return int64(p)
}

func peerID(p tg.PeerClass) int64 {
	switch p := p.(type) {
	case *tg.PeerUser:
		return p.UserID
	case *tg.PeerChat:
		return -p.ChatID
	case *tg.PeerChannel:
		return channelID(p.ChannelID)
	}
	return 0
}

func input(p runner.Peer) tg.InputPeerClass {
	switch p.Kind {
	case "group":
		return &tg.InputPeerChat{ChatID: -p.ID}
	case "supergroup", "channel":
		return &tg.InputPeerChannel{ChannelID: constant.TDLibPeerID(p.ID).ToPlain(), AccessHash: p.Hash}
	default:
		return &tg.InputPeerUser{UserID: p.ID, AccessHash: p.Hash}
	}
}

func channel(p runner.Peer) *tg.InputChannel {
	return &tg.InputChannel{ChannelID: constant.TDLibPeerID(p.ID).ToPlain(), AccessHash: p.Hash}
}

func asPeer(p peers.Peer) runner.Peer {
	out := runner.Peer{ID: int64(p.TDLibPeerID()), Name: p.VisibleName()}
	out.Username, _ = p.Username()
	switch v := p.(type) {
	case peers.User:
		out.Kind = "user"
		if v.Raw().Bot {
			out.Kind = "bot"
		}
		out.Hash = v.Raw().AccessHash
	case peers.Channel:
		out.Kind = "channel"
		if v.Raw().Megagroup && !v.Raw().Broadcast {
			out.Kind = "supergroup"
		}
		out.Hash = v.Raw().AccessHash
	case peers.Chat:
		out.Kind = "group"
	}
	return out
}

func (c *Client) Resolve(ctx context.Context, s string) (runner.Peer, error) {
	var p peers.Peer
	var err error
	if n, e := strconv.ParseInt(s, 10, 64); e == nil {
		p, err = c.peers.ResolveTDLibID(ctx, constant.TDLibPeerID(n))
		if err != nil && ctx.Err() == nil {
			// A cold session may know the signed ID but still need its access hash.
			if _, loadErr := c.Dialogs(ctx, 100); loadErr == nil {
				p, err = c.peers.ResolveTDLibID(ctx, constant.TDLibPeerID(n))
			}
		}
	} else {
		p, err = c.peers.ResolveDomain(ctx, s)
	}
	if err != nil {
		return runner.Peer{}, err
	}
	return asPeer(p), nil
}

func (c *Client) Dialogs(ctx context.Context, limit int) ([]runner.Peer, error) {
	raw, err := c.api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{OffsetPeer: &tg.InputPeerEmpty{}, Limit: limit})
	if err != nil {
		return nil, err
	}
	d, ok := raw.AsModified()
	if !ok {
		return nil, errors.New("missing dialogs")
	}
	if err := c.peers.Apply(ctx, d.GetUsers(), d.GetChats()); err != nil {
		return nil, err
	}
	found := map[int64]runner.Peer{}
	for _, v := range d.GetUsers() {
		if u, ok := v.(*tg.User); ok {
			p := asPeer(c.peers.User(u))
			found[p.ID] = p
		}
	}
	for _, v := range d.GetChats() {
		var p runner.Peer
		switch v := v.(type) {
		case *tg.Chat:
			p = asPeer(c.peers.Chat(v))
		case *tg.Channel:
			p = asPeer(c.peers.Channel(v))
		default:
			continue
		}
		found[p.ID] = p
	}
	var result []runner.Peer
	for _, dialog := range d.GetDialogs() {
		if v, ok := dialog.(*tg.Dialog); ok {
			if p, exists := found[peerID(v.Peer)]; exists {
				result = append(result, p)
			}
		}
		if len(result) == limit {
			break
		}
	}
	return result, nil
}

func (c *Client) Member(ctx context.Context, group, bot runner.Peer) (bool, error) {
	switch group.Kind {
	case "group":
		full, err := c.api.MessagesGetFullChat(ctx, -group.ID)
		if err != nil {
			return false, err
		}
		chat, ok := full.FullChat.(*tg.ChatFull)
		if !ok || chat.ID != -group.ID {
			return false, errors.New("group identity changed")
		}
		members, ok := chat.Participants.(*tg.ChatParticipants)
		if !ok {
			return false, errors.New("cannot inspect group participants")
		}
		for _, p := range members.Participants {
			if p.GetUserID() == bot.ID {
				return true, nil
			}
		}
		return false, nil
	case "supergroup":
		resp, err := c.api.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{Channel: channel(group), Participant: input(bot)})
		if tg.IsUserNotParticipant(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		switch p := resp.Participant.(type) {
		case *tg.ChannelParticipantLeft:
			return false, nil
		case *tg.ChannelParticipantBanned:
			return !p.Left && !p.BannedRights.ViewMessages && peerID(p.Peer) == bot.ID, nil
		case interface{ GetUserID() int64 }:
			return p.GetUserID() == bot.ID, nil
		default:
			return false, errors.New("unknown participant type")
		}
	default:
		return false, errors.New("invalid group")
	}
}

func (c *Client) Add(ctx context.Context, group, bot runner.Peer) error {
	u := &tg.InputUser{UserID: bot.ID, AccessHash: bot.Hash}
	var resp *tg.MessagesInvitedUsers
	var err error
	switch group.Kind {
	case "group":
		resp, err = c.api.MessagesAddChatUser(ctx, &tg.MessagesAddChatUserRequest{ChatID: -group.ID, UserID: u})
	case "supergroup":
		resp, err = c.api.ChannelsInviteToChannel(ctx, &tg.ChannelsInviteToChannelRequest{Channel: channel(group), Users: []tg.InputUserClass{u}})
	default:
		return errors.New("invalid group")
	}
	if err != nil {
		return err
	}
	for _, missing := range resp.MissingInvitees {
		if missing.UserID == bot.ID {
			return fmt.Errorf("Telegram could not invite bot %d (missing_invitees)", bot.ID)
		}
	}
	return c.apply(ctx, resp.Updates)
}

func invitePeer(chat tg.ChatClass) (string, int64) {
	switch v := chat.(type) {
	case *tg.Channel:
		return v.Title, channelID(v.ID)
	case *tg.Chat:
		return v.Title, -v.ID
	default:
		return "", 0
	}
}

func (c *Client) Invite(ctx context.Context, hash string, join bool) (runner.Invite, error) {
	var result runner.Invite
	preview, err := c.api.MessagesCheckChatInvite(ctx, hash)
	if err != nil {
		return result, err
	}
	switch v := preview.(type) {
	case *tg.ChatInviteAlready:
		result.Title, result.Chat = invitePeer(v.Chat)
		result.Status = "member"
		return result, nil
	case *tg.ChatInvitePeek:
		result.Title, result.Chat = invitePeer(v.Chat)
		result.Status = "preview"
	case *tg.ChatInvite:
		result.Title = v.Title
		result.Status = "preview"
		if v.RequestNeeded {
			result.Status = "approval_required"
		}
		if v.SubscriptionPricing.Amount != 0 {
			result.Status = "paid"
			if join {
				return result, errors.New("paid invitations require the Telegram client")
			}
		}
	default:
		return result, errors.New("unsupported invitation")
	}
	if !join {
		return result, nil
	}
	reply, err := c.api.MessagesImportChatInvite(ctx, hash)
	if tg.IsInviteRequestSent(err) {
		result.Status = "pending"
		return result, nil
	}
	if err != nil {
		return result, err
	}
	switch v := reply.(type) {
	case *tg.MessagesChatInviteJoinResultOk:
		result.Status = "joined"
		return result, c.apply(ctx, v.Updates)
	case *tg.MessagesChatInviteJoinResultWebView:
		result.Status = "webview_required"
		return result, errors.New("complete this invitation in a Telegram client")
	default:
		return result, errors.New("unexpected join result")
	}
}
