package runner

import (
	"context"
	"errors"
	"time"
)

type Peer struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"` // user, bot, group, supergroup or channel
	Name       string `json:"name,omitempty"`
	Username   string `json:"username,omitempty"`
	Hash       int64  `json:"-"`
	Self       bool   `json:"self,omitempty"`
	Forum      bool   `json:"forum,omitempty"`
	LastID     int    `json:"last_id,omitempty"`
	LastDate   int    `json:"last_date,omitempty"`
	Unread     int    `json:"unread,omitempty"`
	UnreadMark bool   `json:"unread_mark,omitempty"`
	Mentions   int    `json:"mentions,omitempty"`
	Pinned     bool   `json:"pinned,omitempty"`
	Archived   bool   `json:"archived,omitempty"`
	MuteUntil  int    `json:"mute_until,omitempty"`
}

type Button struct {
	Label string `json:"label"`
	Kind  string `json:"kind"`
	URL   string `json:"url,omitempty"`
	Data  []byte `json:"-"`
}

type Message struct {
	ID        int        `json:"id"`
	Chat      int64      `json:"chat,omitempty"`
	ChatName  string     `json:"chat_name,omitempty"`
	FromName  string     `json:"from_name,omitempty"`
	Date      int        `json:"date,omitempty"`
	Service   bool       `json:"service,omitempty"`
	Pinned    bool       `json:"pinned,omitempty"`
	Media     *Media     `json:"media,omitempty"`
	Reactions []Reaction `json:"reactions,omitempty"`
	From      int64      `json:"from,omitempty"`
	Topic     int        `json:"topic,omitempty"`
	ReplyTo   int        `json:"reply_to,omitempty"`
	Text      string     `json:"text,omitempty"`
	Edited    bool       `json:"edited,omitempty"`
	Out       bool       `json:"out,omitempty"`
	Buttons   []Button   `json:"buttons,omitempty"`
}

// InForum normalizes Telegram's implicit General topic consistently for
// history, individual lookups and live updates.
func (m Message) InForum(p Peer) Message {
	if p.Forum && m.Topic == 0 && !m.Service {
		m.Topic = 1
	}
	return m
}

type Media struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
	MIME string `json:"mime,omitempty"`
	Size int64  `json:"size,omitempty"`
}

type Reaction struct {
	Emoji  string `json:"emoji"`
	Count  int    `json:"count"`
	Chosen bool   `json:"chosen,omitempty"`
}

type Topic struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Hidden      bool   `json:"hidden,omitempty"`
	IconColor   string `json:"icon_color,omitempty"`
	IconEmojiID string `json:"icon_emoji_id,omitempty"`
	LastID      int    `json:"last_id,omitempty"`
	Unread      int    `json:"unread,omitempty"`
	Closed      bool   `json:"closed,omitempty"`
	Pinned      bool   `json:"pinned,omitempty"`
}

type Invite struct {
	Title  string `json:"title,omitempty"`
	Status string `json:"status"`
	Chat   int64  `json:"chat,omitempty"`
}

type Answer struct {
	Text  string `json:"text,omitempty"`
	Alert bool   `json:"alert,omitempty"`
	URL   string `json:"url,omitempty"`
}

type Result struct {
	OK         bool      `json:"ok"`
	Error      string    `json:"error,omitempty"`
	Step       string    `json:"step,omitempty"`
	Done       []string  `json:"done,omitempty"`
	Preview    string    `json:"preview,omitempty"`
	Bot        int64     `json:"bot,omitempty"`
	Chat       int64     `json:"chat,omitempty"`
	Membership string    `json:"membership,omitempty"`
	Sandbox    *Sandbox  `json:"sandbox,omitempty"`
	Sent       int       `json:"sent,omitempty"`
	Reply      *Message  `json:"reply,omitempty"`
	Answer     *Answer   `json:"answer,omitempty"`
	Invite     *Invite   `json:"invite,omitempty"`
	Action     string    `json:"action,omitempty"`
	Event      string    `json:"event,omitempty"`
	Peer       *Peer     `json:"peer,omitempty"`
	To         int64     `json:"to,omitempty"`
	MessageID  int       `json:"message_id,omitempty"`
	Message    *Message  `json:"message,omitempty"`
	File       string    `json:"file,omitempty"`
	Bytes      int64     `json:"bytes,omitempty"`
	NextCursor string    `json:"next_cursor,omitempty"`
	Peers      []Peer    `json:"peers,omitzero"`
	Topics     []Topic   `json:"topics,omitzero"`
	TopicID    int       `json:"topic_id,omitempty"`
	Messages   []Message `json:"messages,omitzero"`
	Dialogs    []Peer    `json:"dialogs,omitzero"`
	Trace      []string  `json:"trace,omitempty"`
	MS         int64     `json:"ms"`

	AccountResult
	ChannelsResult
	GroupsResult
	InboxResult
	MediaResult
	MessagingResult
	PlatformResult
}

// API methods that mutate Telegram are only called by Execute after validation
// and preview checks. A failed operation may still have changed server state.
type API interface {
	Directory
	Messaging
	ChatManagement
	AccountAPI
	ChannelsAPI
	ForumsAPI
	GroupsAPI
	InboxAPI
	MediaAPI
	MessagingAPI
	PlatformAPI

	Sandbox(ctx context.Context, username string, chat int64, create bool) (Sandbox, error)
	Resolve(context.Context, string) (Peer, error)
	History(context.Context, Peer, int) ([]Message, error)
	Get(context.Context, Peer, int) (Message, error)
	Member(context.Context, Peer, Peer) (bool, error)
	Add(context.Context, Peer, Peer) error
	Start(context.Context, Peer, Peer, string) (int, error)
	Send(context.Context, Peer, string, int) (int, error)
	Press(context.Context, Peer, int, []byte) (Answer, error)
	Invite(context.Context, string, bool) (Invite, error)
}

var ErrTimeout = errors.New("timeout waiting for a matching bot response")

func (r *Result) finish(start time.Time, err error) {
	r.MS = time.Since(start).Milliseconds()
	r.OK = err == nil
	if err != nil {
		r.Error = err.Error()
	} else {
		r.Step = ""
		r.Done = nil
	}
}
