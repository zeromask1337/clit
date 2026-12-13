// Package runner describes a bot interaction independently of Telegram's TL types.
package runner

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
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
	NoWait  bool
	DryRun  bool
	Debug   bool
	Limit   int
	Timeout time.Duration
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
	if r.Limit < 1 || r.Limit > 100 {
		return errors.New("limit must be 1 through 100")
	}
	switch r.Op {
	case "dialogs":
		if r.Target != "" {
			return errors.New("dialogs takes no target")
		}
	case "history":
		if !validPeer(r.Target) {
			return errors.New("expected a username or signed chat ID")
		}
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
		if r.Topic < 0 || r.Topic > 2147483647 || r.Message > 2147483647 || (r.Topic != 0 && (r.Group == "" || (r.Op != "send" && r.Op != "press"))) {
			return errors.New("a topic requires a group send or press and a positive topic ID")
		}
		if r.NoWait && r.Expect != "" {
			return errors.New("--expect conflicts with --no-wait")
		}
		if r.Fresh && r.Op != "startgroup" {
			return errors.New("--fresh requires startgroup")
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
