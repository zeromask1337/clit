package mt

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"clit/internal/runner"
	"github.com/gotd/td/constant"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// A wrapped gotd error may include a formatted input peer and its access hash.
// Only pass through known RPC codes and context errors.
func channelRPCError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	if rpc, ok := tgerr.As(err); ok {
		switch rpc.Type {
		case "CHAT_ADMIN_REQUIRED":
			return errors.New("Telegram requires administrator rights (CHAT_ADMIN_REQUIRED)")
		case "CHANNEL_INVALID", "CHANNEL_PRIVATE", "CHANNEL_PUBLIC_GROUP_NA", "CHAT_WRITE_FORBIDDEN",
			"CHANNELS_ADMIN_PUBLIC_TOO_MUCH", "CHANNELS_TOO_MUCH", "CHAT_ABOUT_TOO_LONG", "CHAT_TITLE_EMPTY",
			"CHAT_NOT_MODIFIED", "CHAT_ABOUT_NOT_MODIFIED", "USERNAME_NOT_MODIFIED", "USER_RESTRICTED",
			"USERNAME_INVALID", "USERNAME_OCCUPIED", "USERNAME_NOT_OCCUPIED", "USERNAME_PURCHASE_AVAILABLE":
			return fmt.Errorf("Telegram rejected the channel request (%s)", rpc.Type)
		case "FLOOD_WAIT":
			return runner.ChannelRateLimit(rpc.Argument)
		}
	}
	return errors.New("Telegram channel request failed")
}

// Look up public names afresh. A long-lived daemon may still have the previous
// owner of a renamed or released username in gotd's username cache.
func (c *Client) ResolveChannel(ctx context.Context, target string) (runner.Peer, error) {
	if id, err := strconv.ParseInt(target, 10, 64); err == nil {
		if !constant.TDLibPeerID(id).IsChannel() || constant.TDLibPeerID(id).IsMonoforum() {
			return runner.Peer{}, errors.New("expected a signed channel or supergroup ID")
		}
		p, err := c.Resolve(ctx, target)
		return p, channelRPCError(err)
	}
	resolved, err := c.api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{
		Username: strings.TrimPrefix(target, "@"),
	})
	if err != nil {
		return runner.Peer{}, channelRPCError(err)
	}
	p, ok := resolved.Peer.(*tg.PeerChannel)
	if !ok {
		return runner.Peer{}, errors.New("expected a broadcast channel or supergroup")
	}
	ch, err := matchingChannel(resolved.Chats, p.ChannelID)
	if err != nil {
		return runner.Peer{}, err
	}
	if err := c.peers.Apply(ctx, nil, []tg.ChatClass{ch}); err != nil {
		return runner.Peer{}, errors.New("could not save channel details")
	}
	return asPeer(c.peers.Channel(ch)), nil
}

func matchingChannel(chats []tg.ChatClass, id int64) (*tg.Channel, error) {
	var found *tg.Channel
	for _, raw := range chats {
		ch, ok := raw.(*tg.Channel)
		if !ok || ch.ID != id {
			continue
		}
		// Telegram can repeat the selected channel in getFullChannel's
		// chats vector. Only identical copies are unambiguous.
		if found != nil && reflect.DeepEqual(found, ch) {
			continue
		}
		if found != nil || ch.Min || ch.Monoforum || ch.Broadcast == ch.Megagroup || id <= 0 || id > constant.MaxTDLibChannelID {
			return nil, errors.New("invalid or ambiguous channel details")
		}
		found = ch
	}
	if found == nil {
		return nil, errors.New("missing details for the selected channel")
	}
	return found, nil
}

func (c *Client) CreateChannel(ctx context.Context, title, about string, supergroup bool) (int64, error) {
	updates, err := c.api.ChannelsCreateChannel(ctx, &tg.ChannelsCreateChannelRequest{
		Broadcast: !supergroup, Megagroup: supergroup, Title: title, About: about,
	})
	if err != nil {
		return 0, fmt.Errorf("%w, check Telegram before retrying creation", channelRPCError(err))
	}
	var created *tg.Channel
	if batch, ok := updates.(interface{ GetChats() []tg.ChatClass }); ok {
		for _, raw := range batch.GetChats() {
			ch, ok := raw.(*tg.Channel)
			if !ok || !ch.Creator || ch.Min || ch.Monoforum || ch.ID <= 0 || ch.ID > constant.MaxTDLibChannelID ||
				ch.Title != title || ch.Megagroup != supergroup || ch.Broadcast == supergroup {
				continue
			}
			if created != nil {
				created = nil
				break
			}
			created = ch
		}
	}
	if updates != nil {
		err = c.apply(ctx, updates)
	}
	if created == nil {
		return 0, errors.New("could not identify the new chat, check Telegram before retrying creation")
	}
	id := channelID(created.ID)
	if err != nil || c.peers.Apply(ctx, nil, []tg.ChatClass{created}) != nil {
		return id, errors.New("chat created but local updates failed, check Telegram before retrying")
	}
	return id, nil
}

func (c *Client) SetChannelTitle(ctx context.Context, chat runner.Peer, title string) error {
	return channelRPCError(applyResult(ctx, c, c.api.ChannelsEditTitle, &tg.ChannelsEditTitleRequest{
		Channel: channel(chat), Title: title,
	}))
}

func (c *Client) SetChannelAbout(ctx context.Context, chat runner.Peer, about string) error {
	ok, err := c.api.MessagesEditChatAbout(ctx, &tg.MessagesEditChatAboutRequest{Peer: input(chat), About: about})
	return acknowledged(ok, channelRPCError(err))
}

func (c *Client) SetChannelUsername(ctx context.Context, chat runner.Peer, username string) error {
	selected := channel(chat)
	ok, err := c.api.ChannelsUpdateUsername(ctx, &tg.ChannelsUpdateUsernameRequest{Channel: selected, Username: username})
	if err := acknowledged(ok, channelRPCError(err)); err != nil {
		return err
	}
	// This RPC returns a Bool without updated entities. Refresh the peer so
	// other commands using ResolveDomain retire the old username as well.
	fresh, err := c.api.ChannelsGetChannels(ctx, []tg.InputChannelClass{selected})
	if err != nil || fresh == nil {
		return runner.ErrChannelUsernameRefresh
	}
	ch, err := matchingChannel(fresh.GetChats(), selected.ChannelID)
	if err != nil || c.peers.Apply(ctx, nil, []tg.ChatClass{ch}) != nil {
		return runner.ErrChannelUsernameRefresh
	}
	return nil
}

func (c *Client) SetChannelSignatures(ctx context.Context, chat runner.Peer, enabled, profiles bool) error {
	return channelRPCError(applyResult(ctx, c, c.api.ChannelsToggleSignatures, &tg.ChannelsToggleSignaturesRequest{
		Channel: channel(chat), SignaturesEnabled: enabled, ProfilesEnabled: profiles,
	}))
}

func (c *Client) InspectChannel(ctx context.Context, chat runner.Peer) (*runner.ChannelDetails, error) {
	selected := channel(chat)
	result, err := c.api.ChannelsGetFullChannel(ctx, selected)
	if err != nil {
		return nil, channelRPCError(err)
	}
	full, ok := result.FullChat.(*tg.ChannelFull)
	if !ok || full.ID != selected.ChannelID {
		return nil, errors.New("missing full details for the selected channel")
	}
	ch, err := matchingChannel(result.Chats, full.ID)
	if err != nil {
		return nil, err
	}
	if ch.Broadcast != (chat.Kind == "channel") {
		return nil, errors.New("channel type changed during lookup")
	}
	details := &runner.ChannelDetails{
		Kind: chat.Kind, Title: ch.Title, Username: ch.Username, About: full.About,
		Creator: ch.Creator, Forum: ch.Forum, Signatures: ch.Signatures,
		SignatureProfiles: ch.SignatureProfiles, CanViewStats: full.CanViewStats,
	}
	if n, ok := full.GetParticipantsCount(); ok {
		details.Participants = &n
	} else if n, ok := ch.GetParticipantsCount(); ok {
		details.Participants = &n
	}
	if n, ok := full.GetAdminsCount(); ok {
		details.Admins = &n
	}
	if n, ok := full.GetOnlineCount(); ok {
		details.Online = &n
	}
	if full.LinkedChatID > 0 {
		details.LinkedChat = channelID(full.LinkedChatID)
	}
	return details, nil
}
