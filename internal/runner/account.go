package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const PrivacyKeys = "last-seen invites calls calls-p2p forwards profile-photo phone-number added-by-phone voice-messages about birthday gifts-auto-save no-paid-messages saved-music"

type AccountEdit struct {
	AccountFirstName, AccountLastName, About string
	AccountClearLastName, AccountClearAbout  bool
}

type AccountOptions struct {
	AccountEdit
	Username, PrivacyKey, PrivacyRule string
}

type AccountProfile struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	About     string `json:"about"`
}

type PrivacyRule struct {
	Type  string  `json:"type"`
	Users []int64 `json:"user_ids,omitempty"`
	Chats []int64 `json:"chat_ids,omitempty"`
}

type PrivacySetting struct {
	Key   string        `json:"key"`
	Rules []PrivacyRule `json:"rules"`
}

type LogoutInfo struct {
	Profile      string `json:"profile,omitempty"`
	Remote       string `json:"remote"`
	LocalCleared bool   `json:"local_cleared"`
}

type AccountResult struct {
	Account *AccountProfile `json:"account,omitempty"`
	Privacy *PrivacySetting `json:"privacy,omitempty"`
	Logout  *LogoutInfo     `json:"logout,omitempty"`
}

type AccountAPI interface {
	AccountProfile(context.Context) (*AccountProfile, error)
	UpdateProfile(context.Context, AccountEdit) (Peer, error)
	UpdateUsername(context.Context, string) (Peer, error)
	GetPrivacy(ctx context.Context, key string) (*PrivacySetting, error)
	SetPrivacy(ctx context.Context, key, rule string) (*PrivacySetting, error)
	BlockedUsers(ctx context.Context, offset, limit int) ([]Peer, error)
	SetBlocked(ctx context.Context, user Peer, block bool) error
	Logout(context.Context) (LogoutInfo, error)
}

func (edit AccountEdit) validate() error {
	if edit == (AccountEdit{}) {
		return errors.New("account update requires a name or bio change")
	}
	if edit.AccountClearLastName && edit.AccountLastName != "" || edit.AccountClearAbout && edit.About != "" {
		return errors.New("cannot set and clear the same field")
	}
	for _, name := range []string{edit.AccountFirstName, edit.AccountLastName} {
		if name != "" && (!utf8.ValidString(name) || utf8.RuneCountInString(name) > 64 ||
			strings.TrimSpace(name) == "" || strings.IndexFunc(name, unicode.IsControl) != -1) {
			return errors.New("account names must contain 1–64 valid characters without control characters")
		}
	}
	if edit.About != "" && (!utf8.ValidString(edit.About) || utf8.RuneCountInString(edit.About) > 140 ||
		strings.TrimSpace(edit.About) == "" || strings.ContainsRune(edit.About, 0)) {
		return errors.New("--about must contain 1–140 valid characters")
	}
	return nil
}

func (r Request) accountCommand() bool {
	switch r.Op {
	case "account show", "account update", "account username", "account blocked", "account block", "account unblock", "privacy get", "privacy set", "logout":
		return true
	}
	return false
}

func (r Request) validateAccount() error {
	// Only the selected operation can consume a clearing flag or an edit.
	if r.Op != "account update" && r.AccountEdit != (AccountEdit{}) ||
		r.Op != "account username" && (r.Username != "" || r.Remove) ||
		r.Op != "privacy get" && r.Op != "privacy set" && r.PrivacyKey != "" ||
		r.Op != "privacy set" && r.PrivacyRule != "" ||
		r.Op != "account blocked" && r.Offset != 0 ||
		r.Op != "account block" && r.Op != "account unblock" && r.Target != "" {
		return errors.New("unexpected options for this account command")
	}
	switch r.Op {
	case "account show", "account blocked", "privacy get":
		if r.Confirm {
			return errors.New("inspection does not take --confirm")
		}
	default:
		if !r.Confirm && !r.DryRun {
			return fmt.Errorf("%s requires --confirm to execute", r.Op)
		}
	}
	switch r.Op {
	case "account update":
		return r.AccountEdit.validate()
	case "account username":
		if r.Remove == (r.Username != "") {
			return errors.New("choose --username or --remove")
		}
		if !r.Remove && (!nameRE.MatchString(r.Username) || len(strings.TrimPrefix(r.Username, "@")) < 5 || strings.HasSuffix(r.Username, "_")) {
			return errors.New("use a 5–32 character username starting with a letter and ending with a letter or digit")
		}
	case "account block", "account unblock":
		if !validAccountUser(r.Target) {
			return errors.New("provide another user's username or positive ID")
		}
	case "privacy get", "privacy set":
		if !slices.Contains(strings.Fields(PrivacyKeys), r.PrivacyKey) {
			return errors.New("choose a --privacy-key from " + PrivacyKeys)
		}
		if r.Op == "privacy set" && r.PrivacyRule != "everyone" && r.PrivacyRule != "contacts" && r.PrivacyRule != "nobody" {
			return errors.New("--privacy-rule must be everyone, contacts or nobody")
		}
	}
	return nil
}

func validAccountUser(target string) bool {
	if nameRE.MatchString(target) {
		return !strings.EqualFold(strings.TrimPrefix(target, "@"), "me")
	}
	// Match gotd's positive, 40-bit TDLib user ID range.
	id, err := strconv.ParseUint(target, 10, 40)
	return err == nil && id > 0 && strconv.FormatUint(id, 10) == target
}

func (r Request) accountPreview() string {
	switch r.Op {
	case "account update":
		var fields []string
		if r.AccountFirstName != "" {
			fields = append(fields, "first name")
		}
		if r.AccountLastName != "" {
			fields = append(fields, "last name")
		}
		if r.AccountClearLastName {
			fields = append(fields, "clear last name")
		}
		if r.About != "" {
			fields = append(fields, "bio")
		}
		if r.AccountClearAbout {
			fields = append(fields, "clear bio")
		}
		return " " + strings.Join(fields, ", ")
	case "account username":
		if r.Remove {
			return " (release)"
		}
		return " (set)"
	case "privacy get":
		return " " + r.PrivacyKey
	case "privacy set":
		return " " + r.PrivacyKey + " to " + r.PrivacyRule + " (replace all rules and exceptions)"
	case "logout":
		return " and remove the saved login for this profile"
	}
	return ""
}

func (res *Result) account(ctx context.Context, api API, r Request, step func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	var user Peer
	if r.Op == "account block" || r.Op == "account unblock" {
		step("resolve user")
		user, err = api.Resolve(ctx, r.Target)
		if err != nil {
			return errors.New("could not resolve user, check the username or load the relevant page of account blocked")
		}
		if user.Self || user.ID <= 0 || user.Kind != "user" && user.Kind != "bot" {
			return errors.New("expected another user or bot")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	step(r.Op)
	switch r.Op {
	case "account show":
		res.Account, err = api.AccountProfile(ctx)
	case "account update":
		user, err = api.UpdateProfile(ctx, r.AccountEdit)
	case "account username":
		user, err = api.UpdateUsername(ctx, strings.TrimPrefix(r.Username, "@"))
	case "account blocked":
		res.Peers, err = api.BlockedUsers(ctx, r.Offset, r.Limit)
	case "account block", "account unblock":
		err = api.SetBlocked(ctx, user, r.Op == "account block")
	case "privacy get":
		res.Privacy, err = api.GetPrivacy(ctx, r.PrivacyKey)
	case "privacy set":
		res.Privacy, err = api.SetPrivacy(ctx, r.PrivacyKey, r.PrivacyRule)
	case "logout":
		var status LogoutInfo
		status, err = api.Logout(ctx)
		res.Logout = &status
	}
	if err == nil && user.ID != 0 {
		res.Peer = &user
	}
	return err
}
