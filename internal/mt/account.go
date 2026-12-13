package mt

import (
	"context"
	"errors"

	"clit/internal/runner"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// Do not forward RPC payloads or wrapped errors containing profile data.
func accountRPCError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case tgerr.Is(err, "FLOOD_WAIT"):
		return errors.New("Telegram rate limit reached, try again later")
	case tgerr.Is(err, "USERNAME_OCCUPIED", "USERNAME_PURCHASE_AVAILABLE"):
		return errors.New("username unavailable")
	case tgerr.Is(err, "USERNAME_NOT_MODIFIED"):
		return errors.New("username unchanged")
	case tgerr.Is(err, "ABOUT_TOO_LONG"):
		return errors.New("bio exceeds this account's Telegram limit")
	case tgerr.Is(err, "PRIVACY_KEY_INVALID", "PRIVACY_VALUE_INVALID"):
		return errors.New("Telegram rejected this privacy setting or rule")
	case tgerr.Is(err, "PREMIUM_ACCOUNT_REQUIRED"):
		return errors.New("Telegram Premium is required for this change")
	}
	return errors.New("Telegram account request failed, check account state before retrying")
}

func (c *Client) AccountProfile(ctx context.Context) (*runner.AccountProfile, error) {
	resp, err := c.api.UsersGetFullUser(ctx, &tg.InputUserSelf{})
	if err != nil {
		return nil, accountRPCError(err)
	}
	for _, raw := range resp.Users {
		u, ok := raw.(*tg.User)
		if ok && u.Self && !u.Bot && u.ID > 0 && u.ID == resp.FullUser.ID {
			return &runner.AccountProfile{
				ID: u.ID, FirstName: u.FirstName, LastName: u.LastName,
				Username: u.Username, About: resp.FullUser.About,
			}, nil
		}
	}
	return nil, errors.New("could not confirm signed-in profile")
}

func (c *Client) UpdateProfile(ctx context.Context, edit runner.AccountEdit) (runner.Peer, error) {
	req := &tg.AccountUpdateProfileRequest{}
	if edit.AccountFirstName != "" {
		req.SetFirstName(edit.AccountFirstName)
	}
	if edit.AccountLastName != "" || edit.AccountClearLastName {
		req.SetLastName(edit.AccountLastName)
	}
	if edit.About != "" || edit.AccountClearAbout {
		req.SetAbout(edit.About)
	}
	raw, err := c.api.AccountUpdateProfile(ctx, req)
	return c.accountUpdated(ctx, raw, err)
}

func (c *Client) UpdateUsername(ctx context.Context, name string) (runner.Peer, error) {
	raw, err := c.api.AccountUpdateUsername(ctx, name)
	return c.accountUpdated(ctx, raw, err)
}

func (c *Client) accountUpdated(ctx context.Context, raw tg.UserClass, err error) (runner.Peer, error) {
	if err != nil {
		return runner.Peer{}, accountRPCError(err)
	}
	u, ok := raw.(*tg.User)
	if !ok || !u.Self || u.Bot || u.ID <= 0 {
		return runner.Peer{}, errors.New("profile update unconfirmed, check account show before retrying")
	}
	// Apply alone does not refresh gotd's separate Self cache used by me.
	// A failed refresh must not turn an acknowledged edit into a retry.
	_ = c.peers.User(&tg.User{Self: true, ID: u.ID}).Sync(ctx)
	return asPeer(c.peers.User(u)), nil
}

func (c *Client) BlockedUsers(ctx context.Context, offset, limit int) ([]runner.Peer, error) {
	list, err := c.api.ContactsGetBlocked(ctx, &tg.ContactsGetBlockedRequest{Offset: offset, Limit: limit})
	if err != nil {
		return nil, accountRPCError(err)
	}
	if list == nil {
		return nil, errors.New("missing blocklist")
	}
	found, err := c.entities(ctx, list.GetUsers(), nil)
	if err != nil {
		return nil, accountRPCError(err)
	}
	// The entities vector can contain bystanders and is not in blocklist order.
	// Keep an ID even when Telegram withholds a deleted user's details.
	users := make([]runner.Peer, 0, limit)
	entries := list.GetBlocked()
	for _, entry := range entries[:min(len(entries), limit)] {
		if u, ok := entry.PeerID.(*tg.PeerUser); ok && u.UserID > 0 {
			p, ok := found[u.UserID]
			if !ok {
				p = runner.Peer{Kind: "user", ID: u.UserID}
			}
			users = append(users, p)
		}
	}
	return users, nil
}

func (c *Client) SetBlocked(ctx context.Context, user runner.Peer, block bool) error {
	var ok bool
	var err error
	if block {
		ok, err = c.api.ContactsBlock(ctx, &tg.ContactsBlockRequest{ID: input(user)})
	} else {
		ok, err = c.api.ContactsUnblock(ctx, &tg.ContactsUnblockRequest{ID: input(user)})
	}
	if err != nil {
		return accountRPCError(err)
	}
	return acknowledged(ok, nil)
}

// An uncertain transport failure or a session belonging to a different
// account is never sufficient evidence to discard a login.
func StaleSession(err error) bool {
	return errors.Is(err, user.ErrNotAuthorized) ||
		tgerr.Is(err, "AUTH_KEY_UNREGISTERED", "SESSION_EXPIRED", "SESSION_REVOKED")
}

func (c *Client) Logout(ctx context.Context) (runner.LogoutInfo, error) {
	// telegram.Client.LogOut wipes storage even on RPC errors. Only revoke
	// this session here and let the profile owner close gotd before cleanup.
	// Never retain or return the future authentication token.
	_, err := c.api.AuthLogOut(ctx)
	if StaleSession(err) {
		return runner.LogoutInfo{Remote: "already_unauthorized"}, nil
	}
	if err != nil {
		return runner.LogoutInfo{Remote: "unconfirmed"}, accountRPCError(err)
	}
	return runner.LogoutInfo{Remote: "revoked"}, nil
}
