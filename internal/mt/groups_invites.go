package mt

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"clit/internal/runner"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// Never propagate untrusted RPC detail from a request carrying a private
// link, hash or cursor. Preserve common actionable Telegram statuses.
func groupRPCError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	if e, ok := tgerr.As(err); ok {
		switch e.Type {
		case "CHAT_ADMIN_REQUIRED", "CHAT_ADMIN_INVITE_REQUIRED", "CHAT_WRITE_FORBIDDEN", "CHAT_NOT_MODIFIED",
			"CHANNEL_PRIVATE", "USER_ADMIN_INVALID", "USER_CREATOR", "USER_ID_INVALID", "USER_NOT_PARTICIPANT",
			"USER_ALREADY_PARTICIPANT", "ADMIN_RANK_INVALID", "RIGHT_FORBIDDEN", "BANNED_RIGHTS_INVALID",
			"INVITE_HASH_INVALID", "INVITE_HASH_EXPIRED", "CHAT_INVITE_PERMANENT", "EDIT_BOT_INVITE_FORBIDDEN",
			"EXPIRE_DATE_INVALID", "USAGE_LIMIT_INVALID", "HIDE_REQUESTER_MISSING", "PEER_ID_INVALID":
			return errors.New("Telegram returned " + e.Type)
		case "FLOOD_WAIT":
			return fmt.Errorf("Telegram requested a wait of %d seconds", e.Argument)
		}
	}
	return errors.New("Telegram operation failed, check the chat before retrying")
}

func groupExportedInvite(raw tg.ExportedChatInviteClass) (runner.ExportedInvite, error) {
	v, ok := raw.(*tg.ChatInviteExported)
	if !ok {
		return runner.ExportedInvite{}, errors.New("unexpected exported invitation")
	}
	if _, err := runner.InviteHash(v.Link); err != nil {
		return runner.ExportedInvite{}, errors.New("Telegram returned an invalid private link")
	}
	return runner.ExportedInvite{
		Link: v.Link, Title: v.Title, AdminID: v.AdminID, Date: v.Date,
		Permanent: v.Permanent, Revoked: v.Revoked, Approval: v.RequestNeeded,
		Expires: v.ExpireDate, UsageLimit: v.UsageLimit, Usage: v.Usage, Requested: v.Requested,
	}, nil
}

func (c *Client) ExportInvite(ctx context.Context, chat runner.Peer, settings runner.InviteSettings) (runner.ExportedInvite, error) {
	req := &tg.MessagesExportChatInviteRequest{
		Peer: input(chat), ExpireDate: settings.Expires, UsageLimit: settings.UsageLimit,
		Title: settings.Title, RequestNeeded: settings.Approval == "on",
	}
	req.SetFlags()
	raw, err := c.api.MessagesExportChatInvite(ctx, req)
	if err != nil {
		return runner.ExportedInvite{}, groupRPCError(err)
	}
	return groupExportedInvite(raw)
}

func (c *Client) EditInvite(ctx context.Context, chat runner.Peer, link string, changes runner.InviteSettings, revoke bool) (runner.ExportedInvite, bool, error) {
	req := &tg.MessagesEditExportedChatInviteRequest{Peer: input(chat), Link: link, Revoked: revoke}
	if changes.Title != "" {
		req.SetTitle(changes.Title)
	}
	if changes.Expires != 0 {
		req.SetExpireDate(changes.Expires)
	}
	if changes.UsageLimit != 0 {
		req.SetUsageLimit(changes.UsageLimit)
	}
	if changes.Approval != "" {
		// An explicit false differs from an absent optional Bool.
		req.SetRequestNeeded(changes.Approval == "on")
	}
	raw, err := c.api.MessagesEditExportedChatInvite(ctx, req)
	if err != nil {
		return runner.ExportedInvite{}, false, groupRPCError(err)
	}
	if raw == nil {
		return runner.ExportedInvite{}, false, errors.New("missing invitation response")
	}
	_, replaced := raw.(*tg.MessagesExportedChatInviteReplaced)
	invite, err := groupExportedInvite(raw.GetInvite())
	if err != nil {
		return runner.ExportedInvite{}, false, err
	}
	want, _ := runner.InviteHash(link)
	got, _ := runner.InviteHash(invite.Link)
	if want != got || invite.Revoked != revoke || replaced && !revoke {
		return runner.ExportedInvite{}, false, errors.New("invite change unconfirmed, check invite list before retrying")
	}
	return invite, replaced, nil
}

func (c *Client) ListInvites(ctx context.Context, chat runner.Peer, revoked bool, cursor runner.InviteCursor, limit int) ([]runner.ExportedInvite, string, error) {
	req := &tg.MessagesGetExportedChatInvitesRequest{
		Peer: input(chat), AdminID: &tg.InputUserSelf{}, Revoked: revoked, Limit: limit,
	}
	if cursor.Date != 0 {
		req.SetOffsetDate(cursor.Date)
		req.SetOffsetLink(cursor.Value)
	}
	list, err := c.api.MessagesGetExportedChatInvites(ctx, req)
	if err != nil {
		return nil, "", groupRPCError(err)
	}
	out := make([]runner.ExportedInvite, 0, limit)
	var next string
	for _, raw := range list.Invites {
		link, err := groupExportedInvite(raw)
		if err != nil {
			return nil, "", err
		}
		out = append(out, link)
		if len(out) == limit {
			break
		}
	}
	if n := len(out); n > 0 && list.Count > n {
		last := runner.InviteCursor{Date: out[n-1].Date, Value: out[n-1].Link}
		if last != cursor && last.Date > 0 {
			next = last.String()
		}
	}
	return out, next, nil
}

func (c *Client) JoinRequests(ctx context.Context, chat runner.Peer, q runner.JoinRequestQuery) ([]runner.JoinRequest, string, error) {
	req := &tg.MessagesGetChatInviteImportersRequest{
		Peer: input(chat), Requested: true, Limit: q.Limit, OffsetDate: q.OffsetDate, OffsetUser: &tg.InputUserEmpty{},
	}
	if q.OffsetUser.ID != 0 {
		req.OffsetUser = groupInputUser(q.OffsetUser)
	}
	if q.Link != "" {
		req.SetLink(q.Link)
	}
	if q.Query != "" {
		req.SetQ(q.Query)
	}
	list, err := c.api.MessagesGetChatInviteImporters(ctx, req)
	if err != nil {
		return nil, "", groupRPCError(err)
	}
	found, err := c.entities(ctx, list.Users, nil)
	if err != nil {
		return nil, "", groupRPCError(err)
	}
	out := make([]runner.JoinRequest, 0, q.Limit)
	var next string
	page := list.Importers[:min(q.Limit, len(list.Importers))]
	for _, item := range page {
		if item.Requested && item.UserID > 0 {
			out = append(out, runner.JoinRequest{Peer: groupListedUser(found, item.UserID), Date: item.Date})
		}
	}
	if n := len(page); n > 0 && list.Count > n {
		last := page[n-1]
		if last.Date > 0 && last.UserID > 0 && (last.Date != q.OffsetDate || last.UserID != q.OffsetUser.ID) {
			next = runner.InviteCursor{Date: last.Date, Value: strconv.FormatInt(last.UserID, 10)}.String()
		}
	}
	return out, next, nil
}

func (c *Client) DecideJoinRequest(ctx context.Context, chat, user runner.Peer, approve bool) error {
	return groupRPCError(applyResult(ctx, c, c.api.MessagesHideChatJoinRequest, &tg.MessagesHideChatJoinRequestRequest{
		Peer: input(chat), UserID: groupInputUser(user), Approved: approve,
	}))
}
