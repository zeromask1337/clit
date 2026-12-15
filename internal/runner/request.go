// Package runner describes Telegram operations independently of Telegram's TL types.
package runner

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Request is shared by the CLI and the local daemon. Only validated requests
// can reach a Telegram client.
type Request struct {
	Op      string
	Target  string
	Group   string
	Payload string
	Text    string
	Button  string
	Message int
	Topic   int
	Expect  string
	Fresh   bool
	Changes bool
	NoWait  bool
	DryRun  bool
	Debug   bool
	Limit   int
	Timeout time.Duration

	Query, From, To, User, Title               string
	Cursor                                     string
	Before, After, Offset, ReplyTo             int
	Unread, Archived                           bool
	Emoji                                      string
	File, Output                               string
	Silent, NoPreview, Remove, Confirm, Revoke bool

	AccountOptions
	ChannelsOptions
	ForumsOptions
	GroupsOptions
	InboxOptions
	MediaOptions
	MessagingOptions
	PlatformOptions
}

var (
	nameRE    = regexp.MustCompile(`^@?[A-Za-z][A-Za-z0-9_]{0,31}$`)
	payloadRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	inviteRE  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)
)

func validPeer(s string) bool {
	if nameRE.MatchString(s) {
		return true
	}
	id, err := strconv.ParseInt(s, 10, 64)
	return err == nil && id != 0 && strconv.FormatInt(id, 10) == s
}

func parseLink(raw string) (*url.URL, url.Values, error) {
	if strings.HasPrefix(raw, "t.me/") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.RawPath != "" || u.Opaque != "" ||
		!((u.Scheme == "https" && u.Host == "t.me") || (u.Scheme == "tg" && u.Path == "" && (u.Host == "resolve" || u.Host == "join"))) {
		return nil, nil, errors.New("use an https://t.me or tg:// Telegram link")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, nil, errors.New("invalid link parameters")
	}
	for _, values := range q {
		if len(values) != 1 {
			return nil, nil, errors.New("duplicate link parameter")
		}
	}
	return u, q, nil
}

func (r *Request) parseStart() error {
	u, q, err := parseLink(r.Target)
	if err != nil {
		return err
	}
	name := strings.TrimPrefix(u.Path, "/")
	if u.Host == "resolve" {
		name = q.Get("domain")
		q.Del("domain")
	}
	if strings.HasPrefix(name, "@") || !nameRE.MatchString(name) {
		return errors.New("invalid bot username in link")
	}
	if q.Has("admin") {
		return errors.New("admin links require a manual permissions review")
	}
	if len(q) != 1 || !q.Has(r.Op) {
		return fmt.Errorf("expected a ?%s link with no other actions", r.Op)
	}
	if r.Payload != "" {
		return errors.New("choose a link or --payload")
	}
	r.Target = "@" + name
	r.Payload = q.Get(r.Op)
	return nil
}

// InviteHash extracts the opaque token without ever logging it.
func InviteHash(s string) (string, error) {
	u, q, err := parseLink(s)
	if err != nil {
		return "", err
	}
	var hash string
	switch {
	case u.Host == "join" && len(q) == 1:
		hash = q.Get("invite")
	case len(q) == 0 && strings.HasPrefix(u.Path, "/+"):
		hash = strings.TrimPrefix(u.Path, "/+")
	case len(q) == 0 && strings.HasPrefix(u.Path, "/joinchat/"):
		hash = strings.TrimPrefix(u.Path, "/joinchat/")
	}
	if !inviteRE.MatchString(hash) {
		return "", errors.New("expected a private t.me/+… invite link")
	}
	return hash, nil
}

// Normalize is idempotent so the daemon can independently validate IPC input.
func (r *Request) Normalize() error {
	if r.Timeout <= 0 || r.Timeout > 5*time.Minute {
		return errors.New("timeout must be positive and at most 5m")
	}
	if (r.Limit < 1 || r.Limit > 100) && !(r.Op == "watch" && r.Limit == 0) {
		return errors.New("limit must be 1 through 100")
	}
	for _, id := range []int{r.Message, r.Topic, r.ReplyTo, r.Before, r.After, r.Offset} {
		if id < 0 || id > math.MaxInt32 {
			return errors.New("IDs and offsets must be between 0 and 2147483647")
		}
	}
	if r.Changes && (r.Op != "watch" || r.From != "" || r.Topic != 0 || r.Expect != "") {
		return errors.New("--changes requires watch without --from, --topic or --expect")
	}
	if r.Before != 0 && r.After != 0 {
		return errors.New("choose --before or --after")
	}
	if !utf8.ValidString(r.Text) || utf8.RuneCountInString(r.Text) > 4096 || strings.ContainsRune(r.Text, 0) {
		return errors.New("text must contain at most 4096 valid characters")
	}
	if len(r.Query) > 4096 || len(r.Expect) > 16384 || len(r.Button) > 4096 {
		return errors.New("query, expectation or button too long")
	}
	// Validate options shared across the wire before any feature can
	// return early. A malformed request must not silently lose a filter,
	// a scheduling instruction or an account change.
	switch {
	case r.AccountOptions != (AccountOptions{}) && !r.accountCommand():
		return errors.New("unexpected account options")
	case r.ChannelsOptions != (ChannelsOptions{}) && !r.isChannelCommand():
		return errors.New("unexpected channel options")
	case r.ForumsOptions != (ForumsOptions{}) && !r.isForum():
		return errors.New("topic appearance options require topic create or topic edit")
	case r.GroupsOptions != (GroupsOptions{}) && !r.groupsCommand():
		return errors.New("unexpected group or invite options")
	case r.PlatformOptions != (PlatformOptions{}) && !r.isPlatform():
		return errors.New("unexpected platform options")
	}
	if err := r.validateInbox(); err != nil {
		return err
	}
	if err := r.normalizeMessaging(); err != nil {
		return err
	}
	if err := r.validateMediaOptions(); err != nil {
		return err
	}
	switch {
	case r.accountCommand():
		return r.validateAccount()
	case r.isChannelCommand():
		return r.normalizeChannel()
	case r.isForum():
		return r.validateForum()
	case r.groupsCommand():
		return r.validateGroups()
	case r.mediaCommand():
		return r.validateMedia()
	case r.isPlatform():
		return r.validatePlatform()
	}
	switch r.Op {
	case "sandbox inspect", "sandbox create", "sandbox send", "sandbox history":
		return r.validateSandbox()
	case "folder list", "folder create", "folder update", "folder delete", "chat pin", "chat unpin":
		return r.validateInboxAction()
	case "check", "join":
		if _, err := InviteHash(r.Target); err != nil {
			return err
		}
	case "start", "startgroup", "send", "press":
		if (r.Op == "start" || r.Op == "startgroup") && strings.Contains(r.Target, "/") {
			if err := r.parseStart(); err != nil {
				return err
			}
		}
		if !validPeer(r.Target) || strings.HasPrefix(r.Target, "-") {
			return errors.New("expected a bot username or user ID")
		}
		if r.Group != "" && !validPeer(r.Group) {
			return errors.New("invalid --group")
		}
		if r.Op == "startgroup" && r.Group == "" {
			return errors.New("startgroup requires --group")
		}
		if r.Op == "start" && r.Group != "" {
			return errors.New("use startgroup for groups")
		}
		if r.Payload != "" && ((r.Op != "start" && r.Op != "startgroup") || !payloadRE.MatchString(r.Payload)) {
			return errors.New("a start payload must contain 1–64 base64url characters")
		}
		if r.Op == "send" && strings.TrimSpace(r.Text) == "" {
			return errors.New("send requires --text")
		}
		if r.Op == "press" && (r.Message <= 0 || r.Button == "") {
			return errors.New("press requires --message and --button")
		}
		if r.Topic != 0 && (r.Group == "" || (r.Op != "send" && r.Op != "press")) {
			return errors.New("a topic requires a group send or press and a positive topic ID")
		}
		if r.NoWait && r.Expect != "" {
			return errors.New("--expect conflicts with --no-wait")
		}
		if r.Fresh && r.Op != "startgroup" {
			return errors.New("--fresh requires startgroup")
		}
	default:
		return r.validateChat()
	}
	return nil
}

func (r Request) validateChat() error {
	switch r.Op {
	case "me", "dialogs", "contacts", "find", "search-all", "group create":
		if r.Target != "" {
			return fmt.Errorf("%s takes no target", r.Op)
		}
	default:
		if !validPeer(r.Target) {
			return errors.New("expected me, a username or signed chat ID")
		}
	}
	if r.From != "" && !validPeer(r.From) {
		return errors.New("invalid --from peer")
	}
	if r.File != "" && (r.Op != "message send" && r.Op != "reply" || !filepath.IsAbs(r.File)) {
		return errors.New("--file requires an absolute upload path for send or reply")
	}
	if r.Output != "" && (r.Op != "download" || !filepath.IsAbs(r.Output)) {
		return errors.New("--output requires an absolute download path")
	}
	if r.messagingCommand() {
		return r.validateMessagingCommand()
	}
	switch r.Op {
	case "get", "download", "reply", "forward", "edit", "react", "pin", "unpin", "delete":
		if r.Message == 0 {
			return fmt.Errorf("%s requires a positive --message ID", r.Op)
		}
	}
	switch r.Op {
	case "me", "resolve", "contacts", "members", "history", "get", "wait", "watch",
		"pin", "unpin", "read", "unread", "mute", "unmute", "archive", "unarchive", "chat join":
	case "dialogs":
		if _, err := ParseCursor(r.Cursor); err != nil {
			return err
		}
	case "search", "search-all":
		return r.validateSearch()
	case "find":
		if strings.TrimSpace(r.Query) == "" {
			return errors.New("provide a non-empty --query")
		}
	case "message send", "reply", "edit":
		if (r.Op != "message send" && r.ReplyTo != 0) || (r.Op == "message send" && r.Message != 0) {
			return errors.New("use --reply-to with send or --message with reply")
		}
		return r.validateMessageText(r.File != "")
	case "forward":
		if !validPeer(r.To) {
			return errors.New("forward requires a valid --to chat")
		}
	case "download":
		if r.Output == "" {
			return errors.New("download requires --output")
		}
	case "react":
		if r.Remove && r.Emoji != "" || !r.Remove && strings.TrimSpace(r.Emoji) == "" || len(r.Emoji) > 128 {
			return errors.New("choose --emoji or --remove")
		}
	case "delete", "leave":
		if !r.Confirm && !r.DryRun {
			return fmt.Errorf("%s requires --confirm to execute", r.Op)
		}
	case "group create", "group add":
		if !validPeer(r.User) || strings.HasPrefix(r.User, "-") || r.User == "me" {
			return errors.New("provide a username or user ID with --user")
		}
		if r.Op == "group create" && (strings.TrimSpace(r.Title) == "" || utf8.RuneCountInString(r.Title) > 128) {
			return errors.New("group create requires a title of 1–128 characters")
		}
	default:
		return errors.New("unknown command")
	}
	return nil
}

func (r Request) wait() bool {
	if r.NoWait {
		return false
	}
	return r.Expect != "" || r.Op != "startgroup" || r.Payload != ""
}
