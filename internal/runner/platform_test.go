package runner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPlatformIPCValidation(t *testing.T) {
	for _, r := range []Request{
		{Op: "story delete", PlatformOptions: PlatformOptions{StoryID: 1}},
		{Op: "story delete", Target: "@Alice", Confirm: true, PlatformOptions: PlatformOptions{StoryID: 1}},
		{Op: "story get", Target: "me", PlatformOptions: PlatformOptions{StoryID: -1}},
		{Op: "story read", Target: "me", PlatformOptions: PlatformOptions{StoryID: 2147483648}},
		{Op: "story list", Target: "me", Cursor: "0"},
		{Op: "story pinned", Target: "me", Cursor: "2147483648"},
		{Op: "story archive", Target: "me"},
		{Op: "call subscribe", Target: "@Team"},
		{Op: "call unsubscribe", Target: "@Team", PlatformOptions: PlatformOptions{CallID: "9223372036854775808"}},
		{Op: "call participants", Target: "@Team", Cursor: "a\x00b", PlatformOptions: PlatformOptions{CallID: "123"}},
		{Op: "call info", Target: "123"},
		{Op: "call history", Target: "@Team"},
		{Op: "stars history", Cursor: strings.Repeat("x", 1025)},
		{Op: "stars history", Cursor: "opaque\nunsafe"},
		{Op: "stars history", PlatformOptions: PlatformOptions{StarsDirection: "both"}},
		{Op: "stars balance", Target: "me"},
		{Op: "stars balance", PlatformOptions: PlatformOptions{CallMissed: true}},
		{Op: "stars send", Confirm: true},
		{Op: "secret requests", Before: 2},
		{Op: "secret accept", Confirm: true},
		{Op: "me", PlatformOptions: PlatformOptions{StoryID: 5}},
	} {
		r.Limit, r.Timeout = 10, time.Second
		// No API is installed. A missed validation would reach the network boundary.
		if res := Execute(t.Context(), nil, nil, r); res.OK || res.Step != "validate" || res.Error == "" {
			t.Errorf("unexpected result for %s: %+v", r.Op, res)
		}
	}
}

func TestPlatformWirePreview(t *testing.T) {
	for _, tc := range []struct {
		r    Request
		want string
	}{
		{Request{Op: "story delete", PlatformOptions: PlatformOptions{StoryID: 4}}, "story delete on my profile, story 4"},
		{Request{Op: "call participants", Target: "@Team", Cursor: "opaque", PlatformOptions: PlatformOptions{CallID: "9007199254740993"}}, "call participants @Team --call-id 9007199254740993"},
		{Request{Op: "stars history", Cursor: "opaque", PlatformOptions: PlatformOptions{StarsDirection: "inbound"}}, "stars history inbound"},
	} {
		r := tc.r
		r.Limit, r.Timeout, r.DryRun = 10, time.Second, true
		if err := r.Normalize(); err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var decoded Request
		if err := json.Unmarshal(wire, &decoded); err != nil || decoded.PlatformOptions != r.PlatformOptions {
			t.Fatal(decoded, err)
		}
		res := Execute(t.Context(), nil, nil, decoded)
		if !res.OK || res.Preview != tc.want {
			t.Errorf("%+v", res)
		}
	}
}

func TestSecretRequestsBoundedSnapshot(t *testing.T) {
	e := new(Events)
	for i := 1; i <= 105; i++ {
		e.ObserveSecretRequest(SecretChatRequest{ID: i, From: 9})
	}
	e.ObserveSecretRequest(SecretChatRequest{ID: 105, From: 10})
	items := e.recentSecretRequests(100)
	if len(items) != 100 || items[0].From != 10 || items[99].ID != 6 {
		t.Fatal(items)
	}
	e.ObserveSecretRequest(SecretChatRequest{ID: 105})
	e.Gap(-1000000000090)
	if got := e.recentSecretRequests(1); len(got) != 1 || got[0].ID != 104 || items[0].ID != 105 {
		t.Fatal("snapshot changed or request removed incorrectly")
	}
	e.Gap(0)
	if got := e.recentSecretRequests(100); got == nil || len(got) != 0 {
		t.Fatal(got)
	}
}
