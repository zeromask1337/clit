package mt

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"clit/internal/runner"
	"github.com/gotd/td/constant"
	"github.com/gotd/td/tg"
)

func (c *Client) sandboxBot(ctx context.Context, handle string) (*tg.User, error) {
	name := strings.TrimPrefix(handle, "@")
	// Resolve afresh, without using a cached peer or listing any dialogs.
	peer, err := c.api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: name})
	if err != nil {
		return nil, err
	}
	if id, ok := peer.Peer.(*tg.PeerUser); ok {
		for _, user := range peer.Users {
			b, ok := user.(*tg.User)
			if ok && b.ID == id.UserID && b.ID != c.self && b.AccessHash != 0 && exactBot(b, handle) {
				return b, nil
			}
		}
	}
	return nil, errors.New("username did not resolve to the exact active bot")
}

func exactBot(b *tg.User, handle string) bool {
	return b.ID > 0 && b.Bot && !b.Deleted && !b.Min && strings.EqualFold(handle, "@"+b.Username)
}

func (c *Client) Sandbox(ctx context.Context, handle string, chat int64, create bool) (runner.Sandbox, error) {
	var s runner.Sandbox
	if c.self <= 0 || (chat != 0 && (create || !constant.TDLibPeerID(chat).IsChat())) {
		return s, errors.New("invalid sandbox account or basic group")
	}
	if chat == 0 {
		b, err := c.sandboxBot(ctx, handle)
		if err != nil {
			return s, err
		}
		s.Bot, s.CanJoin, s.ReadsAll = b.ID, !b.BotNochats, b.BotChatHistory
		if !create {
			return s, nil
		}
		if !s.CanJoin {
			return s, errors.New("this bot cannot join groups")
		}
		chat, err = c.CreateGroup(ctx, "Bot test · @"+b.Username, runner.Peer{Kind: "bot", ID: b.ID, Hash: b.AccessHash})
		if err != nil {
			s.Chat = chat
			return s, fmt.Errorf("create group (check Telegram before retrying): %w", err)
		}
		if !constant.TDLibPeerID(chat).IsChat() {
			return s, errors.New("invalid group ID after creation, check Telegram before retrying")
		}
	}
	s.Chat = chat
	full, err := c.api.MessagesGetFullChat(ctx, -chat)
	if err != nil {
		return s, err
	}
	// Telegram supplies the users and participants in one fresh snapshot. Avoid
	// a separate rate-limited username lookup for every membership check.
	var bot *tg.User
	for _, raw := range full.Users {
		if u, ok := raw.(*tg.User); ok && u.ID != c.self && exactBot(u, handle) {
			if bot != nil || (s.Bot != 0 && s.Bot != u.ID) {
				return s, errors.New("bot identity changed")
			}
			bot = u
		}
	}
	if bot == nil || !sandboxMembers(full, -chat, c.self, bot.ID) {
		return s, errors.New("expected a basic group with only you as owner and this bot as an ordinary member")
	}
	s.Bot, s.CanJoin, s.ReadsAll = bot.ID, !bot.BotNochats, bot.BotChatHistory
	s.Verified = true
	for _, info := range full.FullChat.(*tg.ChatFull).BotInfo {
		if info.UserID == bot.ID {
			for _, cmd := range info.Commands {
				s.Commands = append(s.Commands, cmd.Command)
			}
		}
	}
	return s, nil
}

func sandboxMembers(full *tg.MessagesChatFull, id, self, bot int64) bool {
	detail, ok := full.FullChat.(*tg.ChatFull)
	if !ok || detail.ID != id {
		return false
	}
	list, ok := detail.Participants.(*tg.ChatParticipants)
	if !ok || list.ChatID != id || len(list.Participants) != 2 {
		return false
	}
	var owner, member, basic bool
	for _, raw := range list.Participants {
		switch p := raw.(type) {
		case *tg.ChatParticipantCreator:
			owner = p.UserID == self
		case *tg.ChatParticipant:
			member = p.UserID == bot
		}
	}
	for _, raw := range full.Chats {
		if g, ok := raw.(*tg.Chat); ok && g.ID == id {
			basic = g.Creator && !g.Left && !g.Deactivated && g.MigratedTo == nil && g.ParticipantsCount == 2
		}
	}
	return basic && owner && member
}
