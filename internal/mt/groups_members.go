package mt

import (
	"context"
	"errors"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func basicGroupMember(raw tg.ChatParticipantClass, user runner.Peer) runner.GroupMember {
	m := runner.GroupMember{Peer: user, Present: true, Role: "member"}
	m.Rank, _ = raw.GetRank()
	switch raw.(type) {
	case *tg.ChatParticipantCreator:
		m.Role = "creator"
	case *tg.ChatParticipantAdmin:
		m.Role, m.AdminRights = "admin", []string{"basic_admin"}
	}
	return m
}

func supergroupMember(raw tg.ChannelParticipantClass) (runner.GroupMember, error) {
	m := runner.GroupMember{Present: true, Role: "member"}
	switch p := raw.(type) {
	case *tg.ChannelParticipant:
		m.Peer.ID, m.Rank = p.UserID, p.Rank
	case *tg.ChannelParticipantSelf:
		m.Peer.ID, m.Rank, m.Peer.Self = p.UserID, p.Rank, true
	case *tg.ChannelParticipantCreator:
		m.Peer.ID, m.Rank, m.Role = p.UserID, p.Rank, "creator"
		m.AdminRights = groupRightNames(groupAdminFields(&p.AdminRights))
	case *tg.ChannelParticipantAdmin:
		m.Peer.ID, m.Rank, m.Role, m.Peer.Self = p.UserID, p.Rank, "admin", p.Self
		m.AdminRights = groupRightNames(groupAdminFields(&p.AdminRights))
	case *tg.ChannelParticipantBanned:
		m.Peer.ID, m.Rank, m.Role = peerID(p.Peer), p.Rank, "restricted"
		m.Present = !p.Left && !p.BannedRights.ViewMessages
		if p.BannedRights.ViewMessages {
			m.Role = "banned"
		}
		m.Restrictions, m.Until = groupRightNames(groupBannedFields(&p.BannedRights)), p.BannedRights.UntilDate
	case *tg.ChannelParticipantLeft:
		m.Peer.ID, m.Role, m.Present = peerID(p.Peer), "left", false
	default:
		return runner.GroupMember{}, errors.New("unrecognized supergroup participant")
	}
	return m, nil
}

func (c *Client) GetGroupMember(ctx context.Context, group, user runner.Peer) (runner.GroupMember, error) {
	absent := runner.GroupMember{Peer: user, Role: "absent"}
	switch group.Kind {
	case "group":
		members, _, err := c.basicMembers(ctx, group)
		if err != nil {
			return runner.GroupMember{}, err
		}
		for _, raw := range members.Participants {
			if raw.GetUserID() == user.ID {
				return basicGroupMember(raw, user), nil
			}
		}
		return absent, nil
	case "supergroup":
		resp, err := c.api.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{
			Channel: channel(group), Participant: input(user),
		})
		if tg.IsUserNotParticipant(err) {
			return absent, nil
		}
		if err != nil {
			return runner.GroupMember{}, groupRPCError(err)
		}
		m, err := supergroupMember(resp.Participant)
		if err != nil {
			return runner.GroupMember{}, err
		}
		if m.Peer.ID != user.ID || m.Peer.Self && !user.Self {
			return runner.GroupMember{}, errors.New("unexpected user in group participant response")
		}
		m.Peer = user
		return m, nil
	default:
		return runner.GroupMember{}, errors.New("membership requires a group or supergroup")
	}
}

func (c *Client) GroupMembers(ctx context.Context, group runner.Peer, q runner.GroupMemberQuery) ([]runner.GroupMember, error) {
	if group.Kind == "group" {
		return c.basicGroupPage(ctx, group, q)
	}
	if group.Kind != "supergroup" {
		return nil, errors.New("members require a group or supergroup")
	}
	var filter tg.ChannelParticipantsFilterClass
	switch q.Filter {
	case "", "recent":
		filter = &tg.ChannelParticipantsRecent{}
		if q.Query != "" {
			filter = &tg.ChannelParticipantsSearch{Q: q.Query}
		}
	case "admins":
		filter = &tg.ChannelParticipantsAdmins{}
	case "bots":
		filter = &tg.ChannelParticipantsBots{}
	case "banned":
		filter = &tg.ChannelParticipantsKicked{Q: q.Query}
	case "restricted":
		filter = &tg.ChannelParticipantsBanned{Q: q.Query}
	default:
		return nil, errors.New("invalid group member filter")
	}
	raw, err := c.api.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{
		Channel: channel(group), Filter: filter, Limit: q.Limit, Offset: q.Offset,
	})
	if err != nil {
		return nil, groupRPCError(err)
	}
	list, ok := raw.AsModified()
	if !ok {
		return nil, errors.New("missing group participants")
	}
	found, err := c.entities(ctx, list.Users, nil)
	if err != nil {
		return nil, err
	}
	out := make([]runner.GroupMember, 0, q.Limit)
	for _, rawMember := range list.Participants {
		m, err := supergroupMember(rawMember)
		if err != nil {
			return nil, err
		}
		// Telegram can also ban a channel posting as itself. This interface
		// handles users and bots only.
		if m.Peer.ID <= 0 {
			continue
		}
		m.Peer = groupListedUser(found, m.Peer.ID)
		out = append(out, m)
		if len(out) == q.Limit {
			break
		}
	}
	return out, nil
}

func groupListedUser(found map[int64]runner.Peer, id int64) runner.Peer {
	if user, ok := found[id]; ok {
		return user
	}
	return runner.Peer{Kind: "user", ID: id}
}

func (c *Client) basicGroupPage(ctx context.Context, group runner.Peer, q runner.GroupMemberQuery) ([]runner.GroupMember, error) {
	if q.Filter == "banned" || q.Filter == "restricted" {
		return nil, errors.New("bans and individual restrictions require a supergroup")
	}
	members, users, err := c.basicMembers(ctx, group)
	if err != nil {
		return nil, err
	}
	found, err := c.entities(ctx, users, nil)
	if err != nil {
		return nil, err
	}
	out := make([]runner.GroupMember, 0, q.Limit)
	for _, raw := range members.Participants {
		user := groupListedUser(found, raw.GetUserID())
		m := basicGroupMember(raw, user)
		if q.Filter == "admins" && m.Role == "member" || q.Filter == "bots" && user.Kind != "bot" || !matches(user, q.Query) {
			continue
		}
		if q.Offset > 0 {
			q.Offset--
			continue
		}
		out = append(out, m)
		if len(out) == q.Limit {
			break
		}
	}
	return out, nil
}
