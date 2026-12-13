package runner

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Keep these lists shared between offline help and daemon validation. The
// basic group switch is deliberately separate from granular supergroup rights.
const (
	GroupAdminRights  = "change_info,delete_messages,ban_users,invite_users,pin_messages,add_admins,manage_call,manage_topics"
	GroupRestrictions = "send_messages,send_media,send_stickers,send_gifs,send_games,send_inline,embed_links,send_polls,change_info,invite_users,pin_messages,manage_topics,send_photos,send_videos,send_roundvideos,send_audios,send_voices,send_docs,send_plain,send_reactions"
)

type GroupsOptions struct {
	GroupFilter, Rights        string
	Until                      int
	InviteLink, InviteApproval string
	InviteLimit                int
	InviteRevoked              bool
}

func (r Request) groupsCommand() bool {
	switch r.Op {
	case "group member", "group members", "group remove", "group ban", "group unban",
		"group restrict", "group unrestrict", "group admin grant", "group admin revoke",
		"invite create", "invite edit", "invite revoke", "invite list", "invite requests",
		"invite approve", "invite decline":
		return true
	}
	return false
}

func validateGroupRights(raw, allowed string) error {
	if raw == "" || len(raw) > len(allowed) {
		return errors.New("provide an explicit, non-empty --rights list")
	}
	choices := strings.Split(allowed, ",")
	seen := make(map[string]bool)
	for name := range strings.SplitSeq(raw, ",") {
		if !slices.Contains(choices, name) || seen[name] {
			return errors.New("unknown, empty or duplicate --rights entry, see command help")
		}
		seen[name] = true
	}
	return nil
}

// Telegram interprets a ban expiring in under 30 seconds or over 366
// days as permanent. Leave room for resolution and the whole RPC timeout.
func (r Request) validateGroupExpiry() error {
	if r.Until == 0 {
		return nil
	}
	now := time.Now()
	if r.Until < 0 || r.Until > math.MaxInt32 || int64(r.Until) <= now.Add(r.Timeout).Unix() {
		return errors.New("--until must be a future Unix timestamp through 2147483647 beyond the operation timeout")
	}
	if r.Op == "group ban" || r.Op == "group restrict" {
		if int64(r.Until) <= now.Add(r.Timeout+30*time.Second).Unix() || int64(r.Until) > now.Add(365*24*time.Hour).Unix() {
			return errors.New("temporary bans and restrictions must last longer than 30s plus the timeout and at most 365 days")
		}
	}
	return nil
}

func (r Request) validateGroups() error {
	if !validPeer(r.Target) || r.Target == "me" || !nameRE.MatchString(r.Target) && !strings.HasPrefix(r.Target, "-") {
		return errors.New("provide a chat username or negative chat ID")
	}
	var allowed GroupsOptions
	var user, title, query, offset, cursor, read bool
	switch r.Op {
	case "group member":
		user, read = true, true
	case "group members":
		read, offset, query = true, true, true
		allowed.GroupFilter = r.GroupFilter
		switch r.GroupFilter {
		case "", "recent", "restricted", "banned":
		case "admins", "bots":
			if r.Query != "" {
				return errors.New("--query cannot filter admins or bots")
			}
		default:
			return errors.New("invalid --group-filter, use recent, admins, bots, banned or restricted")
		}
	case "group admin grant":
		user = true
		allowed.Rights = r.Rights
		if r.Rights != "basic_admin" {
			if err := validateGroupRights(r.Rights, GroupAdminRights); err != nil {
				return err
			}
		}
	case "group restrict":
		user = true
		allowed.Rights, allowed.Until = r.Rights, r.Until
		if err := validateGroupRights(r.Rights, GroupRestrictions); err != nil {
			return err
		}
	case "group ban":
		user = true
		allowed.Until = r.Until
	case "group remove", "group unban", "group unrestrict", "group admin revoke", "invite approve", "invite decline":
		user = true
	case "invite create", "invite edit":
		title = true
		allowed.Until, allowed.InviteLimit, allowed.InviteApproval = r.Until, r.InviteLimit, r.InviteApproval
		if r.Op == "invite edit" {
			allowed.InviteLink = r.InviteLink
			if r.Title == "" && r.Until == 0 && r.InviteLimit == 0 && r.InviteApproval == "" {
				return errors.New("invite edit requires a change to the title, expiry, usage limit or approval")
			}
		}
		if r.Title != "" && (!utf8.ValidString(r.Title) || strings.ContainsRune(r.Title, 0) || strings.TrimSpace(r.Title) == "" || utf8.RuneCountInString(r.Title) > 32) {
			return errors.New("invite title must contain 1–32 valid characters")
		}
		if r.InviteLimit < 0 || r.InviteLimit > 99999 {
			return errors.New("--invite-limit must be 1 through 99999")
		}
		if r.InviteApproval != "" && r.InviteApproval != "on" && r.InviteApproval != "off" {
			return errors.New("use --invite-approval on or off")
		}
		if r.InviteApproval == "on" && r.InviteLimit != 0 {
			return errors.New("approval links cannot have a usage limit")
		}
	case "invite revoke":
		allowed.InviteLink = r.InviteLink
	case "invite list":
		read, cursor = true, true
		allowed.InviteRevoked = r.InviteRevoked
	case "invite requests":
		read, cursor, query = true, true, true
		allowed.InviteLink = r.InviteLink
		if r.Query != "" && r.InviteLink != "" {
			return errors.New("choose --query or --invite-link")
		}
	default:
		return errors.New("unknown group or invite command")
	}
	if r.GroupsOptions != allowed || !user && r.User != "" || !title && r.Title != "" ||
		!query && r.Query != "" || !offset && r.Offset != 0 || !cursor && r.Cursor != "" || read && r.Confirm {
		return errors.New("unexpected options for group or invite command")
	}
	if user && (!validPeer(r.User) || strings.HasPrefix(r.User, "-") || r.User == "me" && r.Op != "group member") {
		return errors.New("provide another username or user ID with --user")
	}
	if r.Query != "" && (!utf8.ValidString(r.Query) || strings.ContainsRune(r.Query, 0) || strings.TrimSpace(r.Query) == "" || utf8.RuneCountInString(r.Query) > 128) {
		return errors.New("--query must contain 1–128 valid characters")
	}
	if r.InviteLink != "" || r.Op == "invite edit" || r.Op == "invite revoke" {
		if _, err := groupInviteURL(r.InviteLink); err != nil {
			return err
		}
	}
	if cursor {
		if _, err := r.inviteCursor(); err != nil {
			return err
		}
	}
	if err := r.validateGroupExpiry(); err != nil {
		return err
	}
	if !read && !r.Confirm && !r.DryRun {
		return fmt.Errorf("%s requires --confirm to execute", r.Op)
	}
	return nil
}

func groupInviteURL(link string) (string, error) {
	if len(link) > 512 {
		return "", errors.New("invite link too long")
	}
	hash, err := InviteHash(link)
	if err != nil {
		return "", errors.New("provide a private Telegram URL with --invite-link")
	}
	return "https://t.me/+" + hash, nil
}

// Invite pages use a date and either the last private URL or a public
// requester ID. A link cursor is just as sensitive as the link itself.
type InviteCursor struct {
	Date  int
	Value string
}

func (c InviteCursor) String() string {
	return strconv.Itoa(c.Date) + ":" + c.Value
}

func (r Request) inviteCursor() (InviteCursor, error) {
	if r.Cursor == "" {
		return InviteCursor{}, nil
	}
	date, value, _ := strings.Cut(r.Cursor, ":")
	n, err := strconv.Atoi(date)
	c := InviteCursor{Date: n, Value: value}
	if err == nil && n > 0 && n <= math.MaxInt32 && len(value) <= 512 && c.String() == r.Cursor {
		if r.Op == "invite list" {
			if _, err := groupInviteURL(value); err == nil {
				return c, nil
			}
		} else if id, err := strconv.ParseInt(value, 10, 64); err == nil && id > 0 && validPeer(value) {
			return c, nil
		}
	}
	return InviteCursor{}, errors.New("invalid --cursor, use next_cursor from the same invite command")
}

func (r Request) groupsPreview() string {
	var details strings.Builder
	if r.User != "" {
		details.WriteString(" user " + r.User)
	}
	if r.GroupFilter != "" {
		details.WriteString(" filter " + r.GroupFilter)
	}
	if r.Rights != "" {
		label := " rights "
		if r.Op == "group restrict" {
			label = " deny "
		}
		details.WriteString(label + r.Rights)
	}
	if r.Until != 0 {
		fmt.Fprintf(&details, " until %d", r.Until)
	} else if r.Op == "group ban" || r.Op == "group restrict" {
		details.WriteString(" indefinitely")
	}
	if r.Title != "" {
		details.WriteString(" with title")
	}
	if r.InviteLimit != 0 {
		fmt.Fprintf(&details, " max uses %d", r.InviteLimit)
	}
	if r.InviteApproval != "" {
		details.WriteString(" approval " + r.InviteApproval)
	}
	if r.InviteRevoked {
		details.WriteString(" revoked")
	}
	if r.InviteLink != "" {
		details.WriteString(" for private link")
	}
	return details.String()
}
