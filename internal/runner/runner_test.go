package runner

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func req(op string) Request {
	return Request{Op: op, Target: "@ExampleBot", Timeout: time.Second, Limit: 10}
}

func TestLinks(t *testing.T) {
	for _, tc := range []struct {
		link, op, payload string
		ok                bool
	}{
		{"https://t.me/ExampleBot?startgroup", "startgroup", "", true},
		{"tg://resolve?domain=ExampleBot&startgroup=abc_1", "startgroup", "abc_1", true},
		{"t.me/ExampleBot?start=abc-1", "start", "abc-1", true},
		{"https://t.me/ExampleBot?startgroup&admin=add_admins", "startgroup", "", false},
		{"https://t.me/ExampleBot?startgroup=a&startgroup=b", "startgroup", "", false},
		{"https://evil.com/ExampleBot?start=evil", "start", "", false},
		{"https://t.me/ExampleBot?start=wrong", "startgroup", "", false},
		{"https://t.me/ExampleBot?start=" + strings.Repeat("a", 65), "start", "", false},
		{"tg://resolve?domain=ExampleBot&start=x+y", "start", "", false},
	} {
		r := req(tc.op)
		r.Target = tc.link
		if tc.op == "startgroup" {
			r.Group = "@Sandbox"
		}
		err := r.Normalize()
		if (err == nil) != tc.ok {
			t.Errorf("%s unexpected %v", tc.link, err)
			continue
		}
		if tc.ok && (r.Target != "@ExampleBot" || r.Payload != tc.payload || r.Normalize() != nil) {
			t.Errorf("normalized %+v", r)
		}
	}
	for _, link := range []string{"https://t.me/+x_1", "tg://join?invite=x_1", "t.me/joinchat/x_1"} {
		if token, err := InviteHash(link); err != nil || token != "x_1" {
			t.Errorf("%s %v", link, err)
		}
	}
	for _, link := range []string{"https://t.me@other.example/+x", "https://t.me/+hash?a=x", "tg://join?invite=x&invite=y", "https://t.me/ExampleBot?startgroup", "t.me/+"} {
		if _, err := InviteHash(link); err == nil {
			t.Errorf("accepted %s", link)
		}
	}
}

func TestNoClientAccessDuringPreview(t *testing.T) {
	for _, op := range []string{"send", "start", "startgroup", "press", "join"} {
		r := req(op)
		r.DryRun = true
		switch op {
		case "startgroup":
			r.Group = "@Sandbox"
		case "send":
			r.Text = "demo"
		case "press":
			r.Button = "Next"
			r.Message = 1
		case "join":
			r.Target = "https://t.me/+privateToken"
		}
		// Any call to the API or event hub panics.
		got := Execute(t.Context(), nil, nil, r)
		if !got.OK || got.Preview == "" || strings.Contains(got.Preview, "privateToken") {
			t.Fatal(got)
		}
	}
}

type fake struct {
	API
	bus                *Events
	bot, group         Peer
	sends, reads, adds int
	member             bool
	addErr             error
	duringSend         func()
}

func newFake() *fake {
	return &fake{bus: new(Events), bot: Peer{Kind: "bot", ID: 42}, group: Peer{Kind: "supergroup", ID: -1000000000090}}
}

func (f *fake) Resolve(_ context.Context, s string) (Peer, error) {
	if s == "@Sandbox" {
		return f.group, nil
	}
	return f.bot, nil
}

func (f *fake) History(context.Context, Peer, int) ([]Message, error) {
	f.reads++
	if f.reads == 1 {
		return []Message{{ID: 100}}, nil
	}
	return []Message{{ID: 104, Chat: f.group.ID, From: 42, Text: "recovered", Topic: 5}}, nil
}

func (f *fake) Member(context.Context, Peer, Peer) (bool, error) { return f.member, nil }
func (f *fake) Add(context.Context, Peer, Peer) error {
	f.adds++
	f.member = f.addErr == nil
	return f.addErr
}

func (f *fake) Send(context.Context, Peer, string, int) (int, error) {
	f.sends++
	if f.duringSend != nil {
		f.duringSend()
	}
	return 101, nil
}

func (f *fake) run(t *testing.T, r Request) Result {
	t.Helper()
	res := Execute(t.Context(), f, f.bus, r)
	if len(f.bus.listeners) != 0 {
		t.Fatal("subscription leaked")
	}
	return res
}

func TestBareGroup(t *testing.T) {
	r := req("startgroup")
	r.Group = "@Sandbox"
	f := newFake()
	res := f.run(t, r)
	if !res.OK || res.Membership != "added" || f.adds != 1 || f.reads != 0 {
		t.Fatal(res)
	}
	res = f.run(t, r)
	if !res.OK || res.Membership != "existing" || f.adds != 1 {
		t.Fatal(res)
	}
	f.member = false
	f.addErr = errors.New("unable to add")
	if failed := f.run(t, r); failed.OK || failed.Step != "add" || failed.Membership != "" {
		t.Fatal(failed)
	}
	f.group.Kind = "channel"
	if failed := f.run(t, r); failed.OK || failed.Step != "resolve group" || f.adds != 2 {
		t.Fatal(failed)
	}
	f.bot.Kind = "user"
	if failed := f.run(t, r); failed.OK || failed.Step != "resolve bot" {
		t.Fatal(failed)
	}
}

func TestReplyIdentityAndTiming(t *testing.T) {
	f := newFake()
	r := req("send")
	r.Group = "@Sandbox"
	r.Topic = 5
	r.Text = "/test"
	r.Expect = "Ready"
	r.Debug = true
	f.duringSend = func() {
		good := Message{ID: 111, Chat: f.group.ID, From: 42, Topic: 5, ReplyTo: 101, Text: "Ready"}
		for _, modify := range []func(*Message){
			func(m *Message) { m.Chat = -10 }, func(m *Message) { m.From = 99 }, func(m *Message) { m.ID = 100 },
			func(m *Message) { m.ID = 101 }, func(m *Message) { m.Topic = 6 }, func(m *Message) { m.Out = true },
			func(m *Message) { m.Text = "coffee?" }, func(m *Message) { m.ReplyTo = 77 },
		} {
			bad := good
			bad.ID = 105
			modify(&bad)
			f.bus.Publish(bad)
		}
		f.bus.Publish(good)
	}
	res := f.run(t, r)
	if !res.OK || res.Reply.ID != 111 || res.Sent != 101 || len(res.Trace) == 0 || f.reads != 1 || f.sends != 1 {
		t.Fatal(res)
	}
}

func TestGapRecoveryAndTimeout(t *testing.T) {
	r := req("send")
	r.Group = "@Sandbox"
	r.Text = "/test"
	r.Topic = 5
	f := newFake()
	f.duringSend = func() { f.bus.Gap(f.group.ID) }
	res := f.run(t, r)
	if !res.OK || res.Reply.Text != "recovered" || f.reads != 2 || f.sends != 1 {
		t.Fatal(res)
	}
	f = newFake()
	r.Timeout = 10 * time.Millisecond
	res = f.run(t, r)
	if res.OK || res.Step != "wait" || res.Error != ErrTimeout.Error() || !slices.Equal(res.Done, []string{"send"}) || f.sends != 1 || f.reads != 1 {
		t.Fatal(res)
	}
	f = newFake()
	r.NoWait = true
	if res = f.run(t, r); !res.OK || f.reads != 0 || f.sends != 1 || res.Reply != nil {
		t.Fatal(res)
	}
}

func TestUnsupportedAndAmbiguousButtons(t *testing.T) {
	for _, kind := range []string{"url", "webview", "password", "disabled", "login", "text", "unsupported"} {
		if _, err := callback([]Button{{Label: "Go", Kind: kind}}, "Go"); err == nil {
			t.Fatal(kind)
		}
	}
	if _, err := callback([]Button{{Label: "Go", Kind: "callback"}, {Label: "Go", Kind: "callback"}}, "Go"); err == nil {
		t.Fatal("duplicate button")
	}
}
