package runner

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestForumRequestValidation(t *testing.T) {
	// Bypass the CLI just as a client writing directly to the daemon can.
	for _, raw := range []string{
		`{"Op":"forum disable"}`,
		`{"Op":"forum disable","Confirm":true,"Topic":2}`,
		`{"Op":"forum enable","Message":3}`,
		`{"Op":"forum unknown"}`,
		`{"Op":"topic create","Title":" "}`,
		`{"Op":"topic create","Title":"secret\u0000"}`,
		`{"Op":"topic create","Title":"secret","TopicColor":"AABBCC"}`,
		`{"Op":"topic create","Title":"secret","TopicIcon":"-9"}`,
		`{"Op":"topic create","Title":"secret","TopicIcon":"9223372036854775808"}`,
		`{"Op":"topic create","Title":"secret","Topic":5}`,
		`{"Op":"topic edit","Topic":8}`,
		`{"Op":"topic edit","Topic":1,"TopicIcon":"0"}`,
		`{"Op":"topic edit","Topic":3,"Title":"secret","TopicColor":"6FB9F0"}`,
		`{"Op":"topic pin","Topic":2147483648}`,
		`{"Op":"topic unpin","Topic":-7}`,
		`{"Op":"topic close","Topic":5,"Title":"secret"}`,
		`{"Op":"topic reopen","Topic":5,"TopicIcon":"0"}`,
		`{"Op":"topic hide","Topic":9}`,
		`{"Op":"topic unhide","Topic":2}`,
		`{"Op":"topic delete","Topic":9}`,
		`{"Op":"topic delete","Topic":1,"DryRun":true}`,
		`{"Op":"topic delete","Confirm":true}`,
		`{"Op":"topic delete","Topic":4,"Confirm":true,"Revoke":true}`,
		`{"Op":"topics","Query":"secret\u0000"}`,
		`{"Op":"topics","Cursor":"t:-1000000000091:1:2:3:4","Target":"-1000000000090"}`,
		`{"Op":"resolve","TopicIcon":"77"}`,
	} {
		r := req("")
		r.Target = "@Forum"
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
		got := Execute(t.Context(), nil, nil, r)
		if got.OK || got.Step != "validate" || got.Error == "" || strings.Contains(got.Error, "secret") {
			t.Errorf("invalid request %s returned %+v", raw, got)
		}
	}
}

func TestForumRequestRoundTrip(t *testing.T) {
	r := req("topic create")
	r.Target, r.DryRun = "@Forum", true
	r.Title, r.TopicIcon, r.TopicColor = strings.Repeat("💡", 128), "9223372036854775807", "fb6f5f"
	for _, title := range []string{"\xff", strings.Repeat("💡", 129)} {
		bad := r
		bad.Title = title
		if bad.Normalize() == nil {
			t.Fatal("invalid title accepted")
		}
	}
	if err := r.Normalize(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Request
	if err := json.Unmarshal(data, &decoded); err != nil || decoded.ForumsOptions != r.ForumsOptions {
		t.Fatal(decoded, err)
	}
	if got := Execute(t.Context(), nil, nil, decoded); !got.OK || got.Preview != "topic create @Forum" {
		t.Fatal(got)
	}
}

func TestTopicCursorValidation(t *testing.T) {
	c := TopicCursor{Peer: -1000000000090, Date: 1400000010, Message: 88, Topic: 7, Seen: 10}
	if got, err := parseTopicCursor(c.String()); err != nil || got != c {
		t.Fatal(got, err)
	}
	for _, bad := range []string{c.String() + " ", "t:-1:1:2:3:0", "t:-1:1:2:0:1", "t:-1:1:0:3:1",
		"t:-1:0:2:3:1", "t:-1:2147483648:2:3:1", "t:9:1:2:3:1", strings.Repeat("1", 1024)} {
		if _, err := parseTopicCursor(bad); err == nil {
			t.Errorf("accepted cursor %s", bad)
		}
	}
}
