package runner

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type ChannelsOptions struct {
	Archive           *ArchiveQuery `json:",omitempty"`
	ChannelAbout      string        `json:",omitempty"`
	ChannelUsername   string        `json:",omitempty"`
	ChannelSignatures string        `json:",omitempty"`
}

var ErrChannelUsernameRefresh = errors.New("username changed but the local cache did not refresh, use signed IDs or restart the daemon")

type ChannelsResult struct {
	Page       *ArchivePage    `json:"archive_page,omitempty"`
	Part       []byte          `json:"archive_part,omitempty"`
	Channel    *ChannelDetails `json:"channel,omitempty"`
	Stats      *ChannelStats   `json:"stats,omitempty"`
	RetryAfter int             `json:"retry_after_seconds,omitempty"`
}

type ChannelRateLimit int

func (seconds ChannelRateLimit) Error() string {
	return fmt.Sprintf("Telegram rate limit, wait %d seconds", seconds)
}

type ChannelDetails struct {
	Kind              string `json:"kind"`
	Title             string `json:"title"`
	Username          string `json:"username,omitempty"`
	About             string `json:"about"`
	Creator           bool   `json:"creator"`
	Forum             bool   `json:"forum"`
	Signatures        bool   `json:"signatures"`
	SignatureProfiles bool   `json:"signature_profiles"`
	CanViewStats      bool   `json:"can_view_stats"`
	Participants      *int   `json:"participants,omitempty"`
	Admins            *int   `json:"admins,omitempty"`
	Online            *int   `json:"online,omitempty"`
	LinkedChat        int64  `json:"linked_chat,omitempty"`
}

type ChannelMetric struct {
	Current  float64 `json:"current"`
	Previous float64 `json:"previous"`
}

type ChannelNotifications struct {
	Part  float64 `json:"part"`
	Total float64 `json:"total"`
}

type ChannelStats struct {
	Kind                 string                   `json:"kind"`
	MinDate              int                      `json:"min_date"`
	MaxDate              int                      `json:"max_date"`
	Metrics              map[string]ChannelMetric `json:"metrics"`
	EnabledNotifications *ChannelNotifications    `json:"enabled_notifications,omitempty"`
	Daily                []DailyStat              `json:"daily,omitempty"`
	Posts                []PostStat               `json:"posts,omitempty"`
	Unavailable          []string                 `json:"unavailable,omitempty"`
}

// Graph tokens, raw JSON and participant lists stay out of the archive.
type DailyStat struct {
	Day    string  `json:"day"`
	Graph  string  `json:"graph"`
	Series string  `json:"series"`
	Value  float64 `json:"value"`
}

type PostStat struct {
	Kind      string `json:"kind"`
	ID        int    `json:"id"`
	Views     int    `json:"views"`
	Forwards  int    `json:"forwards"`
	Reactions int    `json:"reactions"`
}

type ChannelsAPI interface {
	ArchivePosts(context.Context, Peer, ArchiveQuery, int, int) (*ArchivePage, error)
	ArchiveDownload(context.Context, Peer, int, int64, string) (int64, error)
	ArchivePart(context.Context, Peer, int, ArchiveQuery) ([]byte, error)
	ResolveChannel(ctx context.Context, target string) (Peer, error)
	CreateChannel(ctx context.Context, title, about string, supergroup bool) (int64, error)
	InspectChannel(context.Context, Peer) (*ChannelDetails, error)
	ChannelStats(ctx context.Context, chat Peer, history bool) (*ChannelStats, error)
	SetChannelTitle(ctx context.Context, chat Peer, title string) error
	SetChannelAbout(ctx context.Context, chat Peer, about string) error
	SetChannelUsername(ctx context.Context, chat Peer, username string) error
	SetChannelSignatures(ctx context.Context, chat Peer, enabled, profiles bool) error
}

func (r Request) isChannelCommand() bool {
	switch r.Op {
	case "channel create", "supergroup create", "channel inspect", "channel stats", "stats collect", "stats serve", "stats posts", "stats media", "stats part",
		"channel title", "channel about", "channel username", "channel signatures":
		return true
	}
	return false
}

func validChannelText(s string, maxRunes int) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= maxRunes
}

func validChannelName(s string) bool {
	return nameRE.MatchString(s) && !strings.HasSuffix(s, "_") && !strings.Contains(s, "__")
}

func ValidChannelTarget(s string) bool {
	if validChannelName(s) {
		return s != "me"
	}
	// A regular channel's signed ID is -(10^12 + channel ID).
	id, err := strconv.ParseInt(s, 10, 64)
	return err == nil && id < -1_000_000_000_000 && id > -2_000_000_000_000 && strconv.FormatInt(id, 10) == s
}

func (r *Request) normalizeChannel() error {
	if r.Archive != nil || r.Op == "stats posts" || r.Op == "stats media" || r.Op == "stats part" {
		return r.validateArchive()
	}
	create := r.Op == "channel create" || r.Op == "supergroup create"
	if create {
		if r.Target != "" {
			return fmt.Errorf("%s takes no target", r.Op)
		}
	} else if !ValidChannelTarget(r.Target) {
		return errors.New("expected a channel or supergroup username or signed ID")
	}

	if create || r.Op == "channel title" {
		if !validChannelText(r.Title, 128) {
			return errors.New("--title requires 1–128 valid characters")
		}
	} else if r.Title != "" {
		return errors.New("unexpected --title")
	}
	if r.ChannelAbout != "" && !validChannelText(r.ChannelAbout, 255) {
		return errors.New("--channel-about requires 1–255 valid characters")
	}
	if r.ChannelAbout != "" && !create && r.Op != "channel about" ||
		r.ChannelUsername != "" && r.Op != "channel username" ||
		r.ChannelSignatures != "" && r.Op != "channel signatures" ||
		r.Remove && r.Op != "channel about" && r.Op != "channel username" {
		return errors.New("unexpected channel options")
	}

	switch r.Op {
	case "channel create", "supergroup create", "channel inspect", "channel stats", "stats collect", "stats serve", "channel title":
		if r.Confirm {
			return errors.New("unexpected --confirm")
		}
	case "channel about":
		if (r.ChannelAbout != "") == r.Remove {
			return errors.New("choose --channel-about or --remove")
		}
	case "channel username":
		if (r.ChannelUsername != "") == r.Remove {
			return errors.New("choose --channel-username or --remove")
		}
		if !r.Remove {
			name := strings.TrimPrefix(r.ChannelUsername, "@")
			if !validChannelName(r.ChannelUsername) || len(name) < 5 {
				return errors.New("--channel-username requires 5–32 letters, digits or underscores, starting with a letter and without trailing or repeated underscores")
			}
			r.ChannelUsername = name
		}
	case "channel signatures":
		switch r.ChannelSignatures {
		case "on", "off", "profiles":
		default:
			return errors.New("--channel-signatures must be on, off or profiles")
		}
	default:
		return errors.New("unknown command")
	}
	if (r.Remove || r.Op == "channel username" || r.Op == "channel signatures") && !r.DryRun && !r.Confirm {
		return fmt.Errorf("%s requires --confirm to execute", r.Op)
	}
	return nil
}

func (r Request) channelPreviewDetails() string {
	switch {
	case r.Remove:
		return " remove"
	case r.Op == "channel signatures":
		return " " + r.ChannelSignatures
	case r.Op == "channel username":
		return " set public username"
	case r.ChannelAbout != "" && r.Op != "channel about":
		return " with description"
	}
	return ""
}

func (res *Result) runChannel(ctx context.Context, api ChannelsAPI, r Request, step func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.Op == "channel create" || r.Op == "supergroup create" {
		step(r.Op)
		var err error
		res.Chat, err = api.CreateChannel(ctx, r.Title, r.ChannelAbout, r.Op == "supergroup create")
		if err != nil && res.Chat != 0 {
			res.Done = append(res.Done, "created")
		}
		return err
	}
	step("resolve channel")
	peer, err := api.ResolveChannel(ctx, r.Target)
	if err != nil {
		return err
	}
	if peer.Kind != "channel" && peer.Kind != "supergroup" {
		return errors.New("expected a broadcast channel or supergroup")
	}
	res.Chat = peer.ID
	if err := ctx.Err(); err != nil {
		return err
	}
	step(r.Op)
	switch r.Op {
	case "channel inspect":
		res.Channel, err = api.InspectChannel(ctx, peer)
	case "channel stats", "stats collect", "stats serve":
		res.Stats, err = api.ChannelStats(ctx, peer, r.Op != "channel stats")
	case "stats posts", "stats media", "stats part":
		if peer.Kind != "channel" || strconv.FormatInt(peer.ID, 10) != r.Target {
			return errors.New("expected the selected broadcast channel")
		}
		if r.Op == "stats posts" {
			res.Page, err = api.ArchivePosts(ctx, peer, *r.Archive, r.Before, r.Limit)
		} else if r.Op == "stats part" {
			res.Part, err = api.ArchivePart(ctx, peer, r.Message, *r.Archive)
		} else {
			res.Bytes, err = api.ArchiveDownload(ctx, peer, r.Message, r.Archive.MediaID, r.Output)
		}
	case "channel title":
		err = api.SetChannelTitle(ctx, peer, r.Title)
	case "channel about":
		err = api.SetChannelAbout(ctx, peer, r.ChannelAbout)
	case "channel username":
		err = api.SetChannelUsername(ctx, peer, r.ChannelUsername)
		if errors.Is(err, ErrChannelUsernameRefresh) {
			res.Done = append(res.Done, "username changed")
		}
	case "channel signatures":
		if peer.Kind != "channel" {
			return errors.New("post signatures require a broadcast channel")
		}
		err = api.SetChannelSignatures(ctx, peer, r.ChannelSignatures != "off", r.ChannelSignatures == "profiles")
	default:
		return errors.New("unknown channel operation")
	}
	return err
}
