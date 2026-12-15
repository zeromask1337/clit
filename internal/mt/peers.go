// Package mt adapts the gotd user client to the command runner.
package mt

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"clit/internal/runner"
	"github.com/gotd/td/constant"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
)

type Client struct {
	self     int64
	download func(tg.InputFileLocationClass) *downloader.Builder
	api      *tg.Client
	peers    *peers.Manager
	apply    func(context.Context, tg.UpdatesClass) error
	track    func(context.Context, int64, int64, int) error
}

func New(u *user.User) *Client {
	return &Client{self: u.ID(), download: u.Client().Download, api: u.API(), peers: u.Peers(), apply: u.Updates().Handle, track: u.Updates().TrackChannel}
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
	if p.Self {
		return &tg.InputPeerSelf{}
	}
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
		out.Self = v.Self()
		if v.Raw().Bot {
			out.Kind = "bot"
		}
		out.Hash = v.Raw().AccessHash
	case peers.Channel:
		out.Kind = "channel"
		out.Forum = v.Raw().Forum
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
	if s == "me" {
		p, err = c.peers.Self(ctx)
	} else if n, e := strconv.ParseInt(s, 10, 64); e == nil {
		p, err = c.peers.ResolveTDLibID(ctx, constant.TDLibPeerID(n))
		if err != nil && ctx.Err() == nil {
			// A cold session may know the signed ID but still need its access hash.
			if _, _, loadErr := c.ListDialogs(ctx, runner.DialogQuery{Limit: 100}); loadErr == nil {
				p, err = c.peers.ResolveTDLibID(ctx, constant.TDLibPeerID(n))
			}
		}
	} else {
		p, err = c.resolveUsername(ctx, s)
	}
	if err != nil {
		return runner.Peer{}, err
	}
	peer := asPeer(p)
	if id, err := strconv.ParseInt(s, 10, 64); err == nil && peer.ID != id {
		return runner.Peer{}, errors.New("resolved chat ID differs from requested ID")
	}
	if s == "me" && !peer.Self {
		return runner.Peer{}, errors.New("could not confirm signed-in user")
	}
	return peer, nil
}

// A username can be reassigned while the daemon is running. Resolve it
// without the profile's day-long username cache, then remember the fresh
// peer in the profile so subsequent signed-ID lookups can use its hash.
func (c *Client) resolveUsername(ctx context.Context, name string) (peers.Peer, error) {
	p, err := (peers.Options{}).Build(c.api).ResolveDomain(ctx, name)
	if err != nil {
		return nil, err
	}
	switch v := p.(type) {
	case peers.User:
		if v.Raw().Min {
			return nil, errors.New("incomplete user lookup")
		}
		err = c.peers.Apply(ctx, []tg.UserClass{v.Raw()}, nil)
	case peers.Channel:
		if v.Raw().Min {
			return nil, errors.New("incomplete channel lookup")
		}
		err = c.peers.Apply(ctx, nil, []tg.ChatClass{v.Raw()})
	default:
		return nil, errors.New("unexpected username owner")
	}
	return p, err
}

func (c *Client) Member(ctx context.Context, group, user runner.Peer) (bool, error) {
	switch group.Kind {
	case "group":
		members, _, err := c.basicMembers(ctx, group)
		if err != nil {
			return false, err
		}
		for _, p := range members.Participants {
			if p.GetUserID() == user.ID {
				return true, nil
			}
		}
		return false, nil
	case "supergroup":
		resp, err := c.api.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{Channel: channel(group), Participant: input(user)})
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
			return !p.Left && !p.BannedRights.ViewMessages && peerID(p.Peer) == user.ID, nil
		case interface{ GetUserID() int64 }:
			return p.GetUserID() == user.ID, nil
		default:
			return false, errors.New("unknown participant type")
		}
	default:
		return false, errors.New("invalid group")
	}
}

func (c *Client) Add(ctx context.Context, group, user runner.Peer) error {
	u := &tg.InputUser{UserID: user.ID, AccessHash: user.Hash}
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
		if missing.UserID == user.ID {
			return fmt.Errorf("Telegram could not invite user %d (missing_invitees)", user.ID)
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
		return result, groupRPCError(err)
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
	if err != nil && !tg.IsInviteRequestSent(err) {
		return result, groupRPCError(err)
	}
	status, err := c.joinResult(ctx, reply, err)
	if status != "" {
		result.Status = status
	}
	return result, err
}
