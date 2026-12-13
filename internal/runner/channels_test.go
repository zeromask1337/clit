package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestChannelValidationAndPreview(t *testing.T) {
	longTitle := strings.Repeat("💡", 128)
	longAbout := strings.Repeat("ж", 255)
	for _, tc := range []struct {
		op, target, title, about, username, signatures string
		remove                                         bool
	}{
		{op: "channel create", title: longTitle, about: longAbout},
		{op: "supergroup create", title: "Club"},
		{op: "channel inspect", target: "-1000000000090"},
		{op: "channel stats", target: "ClubNews"},
		{op: "channel title", target: "@ClubNews", title: "News"},
		{op: "channel about", target: "@ClubNews", about: "Description"},
		{op: "channel about", target: "@ClubNews", remove: true},
		{op: "channel username", target: "@ClubNews", username: "@local_news"},
		{op: "channel username", target: "@ClubNews", remove: true},
		{op: "channel signatures", target: "@ClubNews", signatures: "profiles"},
	} {
		r := req(tc.op)
		r.Target, r.Title, r.ChannelAbout = tc.target, tc.title, tc.about
		r.ChannelUsername, r.ChannelSignatures, r.Remove = tc.username, tc.signatures, tc.remove
		r.DryRun = true
		if err := r.Normalize(); err != nil {
			t.Fatal(tc.op, err)
		}
		if r.ChannelUsername != strings.TrimPrefix(tc.username, "@") {
			t.Fatal("username was not normalized")
		}
		wire, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var again Request
		if err := json.Unmarshal(wire, &again); err != nil || again.Normalize() != nil || again.ChannelsOptions != r.ChannelsOptions {
			t.Fatal(tc.op, err)
		}
		res := Execute(t.Context(), nil, nil, again)
		if !res.OK || !strings.HasPrefix(res.Preview, tc.op) || strings.Contains(res.Preview, "reactions") ||
			strings.Contains(res.Preview, "local_news") || strings.Contains(res.Preview, "Description") ||
			strings.Contains(res.Preview, longTitle) || strings.Contains(res.Preview, longAbout) {
			t.Fatal(res)
		}
		if tc.remove && !strings.Contains(res.Preview, "remove") {
			t.Fatal(res)
		}
	}
}

func TestChannelRejectsInvalidRequestsBeforeRPC(t *testing.T) {
	for _, tc := range []struct {
		op, target, title, about, username, signatures string
		remove, confirm                                bool
	}{
		{op: "channel create"},
		{op: "channel create", title: "   "},
		{op: "channel create", title: "Title", target: "@ClubNews"},
		{op: "supergroup create", title: "Title", about: strings.Repeat("界", 256)},
		{op: "supergroup create", title: "Title", username: "secret"},
		{op: "channel title", target: "@ClubNews", title: strings.Repeat("ж", 129)},
		{op: "channel title", target: "@ClubNews", title: "secret\x00"},
		{op: "channel title", target: "@ClubNews", title: "\xff"},
		{op: "channel about", target: "@ClubNews", about: " \n "},
		{op: "channel about", target: "@ClubNews", about: "secret\x00"},
		{op: "channel about", target: "@ClubNews", remove: true},
		{op: "channel about", target: "@ClubNews", about: "secret", remove: true, confirm: true},
		{op: "channel about", target: "@ClubNews", confirm: true},
		{op: "channel username", target: "@ClubNews", username: "secret"},
		{op: "channel username", target: "@ClubNews", remove: true},
		{op: "channel username", target: "@ClubNews", confirm: true},
		{op: "channel username", target: "@ClubNews", username: "secret", remove: true, confirm: true},
		{op: "channel signatures", target: "@ClubNews", signatures: "on"},
		{op: "channel signatures", target: "@ClubNews", signatures: "secret", confirm: true},
		{op: "channel inspect", target: "me"},
		{op: "channel inspect", target: "-123"},
		{op: "channel inspect", target: "123"},
		{op: "channel inspect", target: "t.me/+secret"},
		{op: "channel stats", target: "@ClubNews", about: "secret"},
		{op: "channel stats", target: "@ClubNews", signatures: "on"},
		{op: "channel stats", target: "@ClubNews", remove: true},
		{op: "channel other", target: "@ClubNews"},
		{op: "me", about: "secret"},
	} {
		r := req(tc.op)
		r.Target, r.Title, r.ChannelAbout = tc.target, tc.title, tc.about
		r.ChannelUsername, r.ChannelSignatures, r.Remove, r.Confirm = tc.username, tc.signatures, tc.remove, tc.confirm
		res := Execute(t.Context(), nil, nil, r)
		if res.OK || res.Step != "validate" || res.Error == "" || strings.Contains(res.Error, "secret") {
			t.Errorf("%+v passed validation or leaked input: %+v", tc, res)
		}
	}
	for _, username := range []string{"@abcd", "2team", "_news", "@@news1", "news_", "new__name", "a.bcd", "тесты", strings.Repeat("x", 33)} {
		r := req("channel username")
		r.Confirm, r.ChannelUsername = true, username
		if err := r.Normalize(); err == nil {
			t.Errorf("accepted username %q", username)
		}
	}
}

type cancelChannelAPI struct {
	API
	cancel context.CancelFunc
}

func (a cancelChannelAPI) ResolveChannel(context.Context, string) (Peer, error) {
	a.cancel()
	return Peer{ID: -1000000000091, Kind: "channel"}, nil
}

func TestChannelCancelBeforeWrite(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := req("channel title")
	r.Title = "New"
	res := Execute(ctx, cancelChannelAPI{cancel: cancel}, nil, r)
	if res.OK || res.Error != context.Canceled.Error() {
		t.Fatal(res)
	}
}
