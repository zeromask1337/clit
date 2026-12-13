package runner

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// GroupMember distinguishes a ban from a restriction. A restricted user
// can also have left, so role alone does not establish membership.
type GroupMember struct {
	Peer         Peer     `json:"peer"`
	Role         string   `json:"role"`
	Present      bool     `json:"present"`
	Rank         string   `json:"rank,omitempty"`
	AdminRights  []string `json:"admin_rights,omitempty"`
	Restrictions []string `json:"restrictions,omitempty"`
	Until        int      `json:"until,omitempty"`
}

type ExportedInvite struct {
	Link       string `json:"link"`
	Title      string `json:"title,omitempty"`
	AdminID    int64  `json:"admin_id"`
	Date       int    `json:"date"`
	Permanent  bool   `json:"permanent,omitempty"`
	Revoked    bool   `json:"revoked,omitempty"`
	Approval   bool   `json:"approval"`
	Expires    int    `json:"expires,omitempty"`
	UsageLimit int    `json:"usage_limit,omitempty"`
	Usage      int    `json:"usage"`
	Requested  int    `json:"requested,omitempty"`
}

type JoinRequest struct {
	Peer Peer `json:"peer"`
	Date int  `json:"date"`
}

type GroupsResult struct {
	Member       *GroupMember     `json:"member,omitempty"`
	Members      []GroupMember    `json:"members,omitzero"`
	Rights       []string         `json:"rights,omitempty"`
	Until        int              `json:"until,omitempty"`
	InviteLink   *ExportedInvite  `json:"invite_link,omitempty"`
	InviteLinks  []ExportedInvite `json:"invite_links,omitzero"`
	Replaced     bool             `json:"replaced,omitempty"`
	JoinRequests []JoinRequest    `json:"join_requests,omitzero"`
}

type GroupMemberQuery struct {
	Filter, Query string
	Offset, Limit int
}

type GroupRestrictionsChange struct {
	Ban   bool
	Deny  []string
	Until int
}

type InviteSettings struct {
	Title, Approval     string
	Expires, UsageLimit int
}

type JoinRequestQuery struct {
	Link, Query       string
	OffsetDate, Limit int
	OffsetUser        Peer
}

type GroupsAPI interface {
	GetGroupMember(ctx context.Context, group, user Peer) (GroupMember, error)
	GroupMembers(context.Context, Peer, GroupMemberQuery) ([]GroupMember, error)
	RemoveGroupMember(ctx context.Context, group, user Peer) error
	SetGroupRestrictions(ctx context.Context, group, user Peer, change GroupRestrictionsChange) error
	SetGroupAdmin(ctx context.Context, group, user Peer, rights []string) error
	ExportInvite(context.Context, Peer, InviteSettings) (ExportedInvite, error)
	EditInvite(ctx context.Context, chat Peer, link string, changes InviteSettings, revoke bool) (invite ExportedInvite, replaced bool, err error)
	ListInvites(ctx context.Context, chat Peer, revoked bool, cursor InviteCursor, limit int) ([]ExportedInvite, string, error)
	JoinRequests(context.Context, Peer, JoinRequestQuery) ([]JoinRequest, string, error)
	DecideJoinRequest(ctx context.Context, chat, user Peer, approve bool) error
}

func (res *Result) groups(ctx context.Context, api API, r Request, step func(string)) error {
	step("resolve chat")
	chat, err := api.Resolve(ctx, r.Target)
	if err != nil {
		return err
	}
	res.Chat = chat.ID
	invitation := strings.HasPrefix(r.Op, "invite ")
	if chat.Kind != "group" && chat.Kind != "supergroup" && !(invitation && chat.Kind == "channel") {
		if invitation {
			return errors.New("invitations require a group, supergroup or channel")
		}
		return errors.New("group commands require a basic group or supergroup")
	}
	switch r.Op {
	case "group ban", "group unban", "group restrict", "group unrestrict":
		if chat.Kind != "supergroup" {
			return errors.New("individual bans and restrictions require a supergroup")
		}
	case "group remove":
		if chat.Kind != "group" {
			return errors.New("group remove requires a basic group, use group ban with --until for a supergroup")
		}
	case "group admin grant":
		if (chat.Kind == "group") != (r.Rights == "basic_admin") {
			return errors.New("basic groups require --rights basic_admin for full admin access, supergroups require granular rights")
		}
	}
	var user Peer
	if r.User != "" {
		step("resolve user")
		user, err = api.Resolve(ctx, r.User)
		if err != nil {
			return err
		}
		if user.Self && r.Op != "group member" || user.ID <= 0 || (user.Kind != "user" && user.Kind != "bot") {
			return errors.New("expected another user or bot")
		}
		if invitation && user.Kind == "bot" {
			return errors.New("join decisions require another user")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if invitation {
		return res.manageInvites(ctx, api, chat, user, r, step)
	}
	if r.Op == "group members" {
		step(r.Op)
		res.Members, err = api.GroupMembers(ctx, chat, GroupMemberQuery{
			Filter: r.GroupFilter, Query: r.Query, Offset: r.Offset, Limit: r.Limit,
		})
		return err
	}
	step("inspect member")
	member, err := api.GetGroupMember(ctx, chat, user)
	if err != nil {
		return err
	}
	if member.Peer.ID != user.ID {
		return errors.New("member does not match the requested user")
	}
	if r.Op == "group member" {
		res.Member = &member
		return nil
	}
	if err := r.checkGroupChange(member); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	res.Peer = &user
	if r.Rights != "" {
		res.Rights = strings.Split(r.Rights, ",")
		if slices.Contains(res.Rights, "manage_topics") && !chat.Forum {
			return errors.New("manage_topics requires a forum supergroup")
		}
	}
	res.Until = r.Until
	step(r.Op)
	switch r.Op {
	case "group remove":
		return api.RemoveGroupMember(ctx, chat, user)
	case "group admin grant", "group admin revoke":
		return api.SetGroupAdmin(ctx, chat, user, res.Rights)
	case "group ban", "group unban", "group restrict", "group unrestrict":
		return api.SetGroupRestrictions(ctx, chat, user, GroupRestrictionsChange{
			Ban: r.Op == "group ban", Deny: res.Rights, Until: r.Until,
		})
	}
	return errors.New("unknown moderation command")
}

// Telegram uses the same replacement RPC to unban and unrestrict. Check
// the actual state before clearing it or granting a role to another user.
func (r Request) checkGroupChange(member GroupMember) error {
	if member.Role == "creator" {
		return errors.New("cannot moderate the group owner")
	}
	if member.Role == "admin" && r.Op != "group admin grant" && r.Op != "group admin revoke" {
		return errors.New("revoke admin rights before moderating an admin")
	}
	switch r.Op {
	case "group unban":
		if member.Role != "banned" {
			return errors.New("user is not banned")
		}
	case "group unrestrict":
		if member.Role != "restricted" {
			return errors.New("user has no individual restrictions")
		}
	case "group admin revoke":
		if member.Role != "admin" {
			return errors.New("user is not an admin")
		}
	case "group admin grant":
		if !member.Present || member.Role != "member" && member.Role != "admin" {
			return errors.New("admin grant requires an unrestricted member or existing admin")
		}
	case "group restrict", "group remove":
		if !member.Present {
			return errors.New("user is not a current group member")
		}
	}
	return nil
}

func (res *Result) manageInvites(ctx context.Context, api API, chat, user Peer, r Request, step func(string)) error {
	var link string
	if r.InviteLink != "" {
		link, _ = groupInviteURL(r.InviteLink)
	}
	settings := InviteSettings{Title: r.Title, Approval: r.InviteApproval, Expires: r.Until, UsageLimit: r.InviteLimit}
	cur, _ := r.inviteCursor()
	var err error
	step(r.Op)
	switch r.Op {
	case "invite list":
		res.InviteLinks, res.NextCursor, err = api.ListInvites(ctx, chat, r.InviteRevoked, cur, r.Limit)
	case "invite create", "invite edit", "invite revoke":
		var invite ExportedInvite
		if r.Op == "invite create" {
			invite, err = api.ExportInvite(ctx, chat, settings)
		} else {
			invite, res.Replaced, err = api.EditInvite(ctx, chat, link, settings, r.Op == "invite revoke")
		}
		if err == nil && r.Op != "invite revoke" {
			res.InviteLink = &invite
		}
	case "invite requests":
		q := JoinRequestQuery{Link: link, Query: r.Query, Limit: r.Limit, OffsetDate: cur.Date}
		if cur.Date != 0 {
			step("resolve request cursor")
			q.OffsetUser, err = api.Resolve(ctx, cur.Value)
			if err != nil {
				return err
			}
			if q.OffsetUser.Kind != "user" || q.OffsetUser.Self {
				return errors.New("invalid request cursor user")
			}
			step(r.Op)
		}
		res.JoinRequests, res.NextCursor, err = api.JoinRequests(ctx, chat, q)
	case "invite approve", "invite decline":
		res.Peer = &user
		err = api.DecideJoinRequest(ctx, chat, user, r.Op == "invite approve")
	default:
		return errors.New("unknown invite command")
	}
	return err
}
