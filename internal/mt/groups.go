package mt

import (
	"context"
	"errors"
	"slices"
	"strings"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
)

func groupInputUser(user runner.Peer) *tg.InputUser {
	return &tg.InputUser{UserID: user.ID, AccessHash: user.Hash}
}

// The read side also reports rights that this CLI does not grant. Writes
// select only entries explicitly allowed for the requested operation.
func groupAdminFields(v *tg.ChatAdminRights) map[string]*bool {
	return map[string]*bool{
		"change_info": &v.ChangeInfo, "delete_messages": &v.DeleteMessages,
		"ban_users": &v.BanUsers, "invite_users": &v.InviteUsers,
		"pin_messages": &v.PinMessages, "add_admins": &v.AddAdmins,
		"manage_call": &v.ManageCall, "manage_topics": &v.ManageTopics,
		"anonymous": &v.Anonymous, "other": &v.Other,
		"post_stories": &v.PostStories, "edit_stories": &v.EditStories,
		"delete_stories": &v.DeleteStories, "manage_ranks": &v.ManageRanks,
		"manage_linked_peers": &v.ManageLinkedPeers, "manage_welcome_messages": &v.ManageWelcomeMessages,
	}
}

func groupBannedFields(v *tg.ChatBannedRights) map[string]*bool {
	return map[string]*bool{
		"view_messages": &v.ViewMessages, "send_messages": &v.SendMessages,
		"send_media": &v.SendMedia, "send_stickers": &v.SendStickers,
		"send_gifs": &v.SendGifs, "send_games": &v.SendGames,
		"send_inline": &v.SendInline, "embed_links": &v.EmbedLinks,
		"send_polls": &v.SendPolls, "change_info": &v.ChangeInfo,
		"invite_users": &v.InviteUsers, "pin_messages": &v.PinMessages,
		"manage_topics": &v.ManageTopics, "send_photos": &v.SendPhotos,
		"send_videos": &v.SendVideos, "send_roundvideos": &v.SendRoundvideos,
		"send_audios": &v.SendAudios, "send_voices": &v.SendVoices,
		"send_docs": &v.SendDocs, "send_plain": &v.SendPlain,
		"send_reactions": &v.SendReactions, "edit_rank": &v.EditRank,
		"manage_linked_peers": &v.ManageLinkedPeers,
	}
}

func groupRightNames(fields map[string]*bool) []string {
	var names []string
	for name, ptr := range fields {
		if *ptr {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func setGroupRights(fields map[string]*bool, allowed string, names []string) error {
	choices := strings.Split(allowed, ",")
	for _, name := range names {
		ptr := fields[name]
		if ptr == nil || *ptr || !slices.Contains(choices, name) {
			return errors.New("invalid or duplicate group permission")
		}
		*ptr = true
	}
	return nil
}

func (c *Client) RemoveGroupMember(ctx context.Context, group, user runner.Peer) error {
	if group.Kind != "group" {
		return errors.New("removal requires a basic group")
	}
	return groupRPCError(applyResult(ctx, c, c.api.MessagesDeleteChatUser, &tg.MessagesDeleteChatUserRequest{
		ChatID: -group.ID, UserID: groupInputUser(user),
	}))
}

func (c *Client) SetGroupAdmin(ctx context.Context, group, user runner.Peer, rights []string) error {
	switch group.Kind {
	case "group":
		if len(rights) > 0 && !slices.Equal(rights, []string{"basic_admin"}) {
			return errors.New("basic groups require explicit basic_admin rights")
		}
		ok, err := c.api.MessagesEditChatAdmin(ctx, &tg.MessagesEditChatAdminRequest{
			ChatID: -group.ID, UserID: groupInputUser(user), IsAdmin: len(rights) > 0,
		})
		return acknowledged(ok, groupRPCError(err))
	case "supergroup":
		req := &tg.ChannelsEditAdminRequest{Channel: channel(group), UserID: groupInputUser(user)}
		if err := setGroupRights(groupAdminFields(&req.AdminRights), runner.GroupAdminRights, rights); err != nil {
			return err
		}
		return groupRPCError(applyResult(ctx, c, c.api.ChannelsEditAdmin, req))
	default:
		return errors.New("group admin changes require a group or supergroup")
	}
}

func (c *Client) SetGroupRestrictions(ctx context.Context, group, user runner.Peer, change runner.GroupRestrictionsChange) error {
	if group.Kind != "supergroup" {
		return errors.New("individual restrictions require a supergroup")
	}
	rights := tg.ChatBannedRights{ViewMessages: change.Ban, UntilDate: change.Until}
	if err := setGroupRights(groupBannedFields(&rights), runner.GroupRestrictions, change.Deny); err != nil {
		return err
	}
	return groupRPCError(applyResult(ctx, c, c.api.ChannelsEditBanned, &tg.ChannelsEditBannedRequest{
		Channel: channel(group), Participant: input(user), BannedRights: rights,
	}))
}
