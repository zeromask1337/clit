package runner

import (
	"context"
	"errors"
	"time"
)

type Peer struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"` // user, bot, group, supergroup or channel
	Name     string `json:"name,omitempty"`
	Username string `json:"username,omitempty"`
	Hash     int64  `json:"-"`
}

type Button struct {
	Label string `json:"label"`
	Kind  string `json:"kind"`
	URL   string `json:"url,omitempty"`
	Data  []byte `json:"-"`
}

type Message struct {
	ID      int      `json:"id"`
	Chat    int64    `json:"-"`
	From    int64    `json:"from,omitempty"`
	Topic   int      `json:"topic,omitempty"`
	ReplyTo int      `json:"reply_to,omitempty"`
	Text    string   `json:"text,omitempty"`
	Edited  bool     `json:"edited,omitempty"`
	Out     bool     `json:"out,omitempty"`
	Buttons []Button `json:"buttons,omitempty"`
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
	Sent       int       `json:"sent,omitempty"`
	Reply      *Message  `json:"reply,omitempty"`
	Answer     *Answer   `json:"answer,omitempty"`
	Invite     *Invite   `json:"invite,omitempty"`
	Messages   []Message `json:"messages,omitempty"`
	Dialogs    []Peer    `json:"dialogs,omitempty"`
	Trace      []string  `json:"trace,omitempty"`
	MS         int64     `json:"ms"`
}

// API methods that mutate Telegram are only called by Execute after validation
// and preview checks. A failed operation may still have changed server state.
type API interface {
	Resolve(context.Context, string) (Peer, error)
	Dialogs(context.Context, int) ([]Peer, error)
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
