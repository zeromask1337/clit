package runner

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestMediaValidateBeforeClient(t *testing.T) {
	photo := req("media photo")
	photo.File = "/private/secret.jpg"
	album := req("media album")
	album.File, album.AlbumFiles = photo.File, []string{"/private/secret.png"}
	create := req("poll create")
	create.Text, create.PollAnswers = "secret?", []string{"Yes", "No"}
	vote := req("poll vote")
	vote.Message, vote.PollChoices = 7, []int{1}
	stop := req("poll stop")
	stop.Message = 7

	for _, tc := range []struct {
		base Request
		edit func(*Request)
	}{
		{photo, func(r *Request) { r.File = "" }},
		{photo, func(r *Request) { r.File = "relative" }},
		{photo, func(r *Request) { r.File += "\x00" }},
		{photo, func(r *Request) { r.File += strings.Repeat("a", 4096) }},
		{photo, func(r *Request) { r.Text = strings.Repeat("😀", 1025) }},
		{photo, func(r *Request) { r.Message = 1 }},
		{photo, func(r *Request) { r.Topic = -1 }},
		{photo, func(r *Request) { r.Target = "t.me/+secret" }},
		{album, func(r *Request) { r.AlbumFiles = []string{"relative"} }},
		{album, func(r *Request) { r.AlbumFiles = nil }},
		{album, func(r *Request) { r.AlbumFiles = slices.Repeat([]string{"/a"}, 10) }},
		{album, func(r *Request) { r.Op = "message send" }},
		{create, func(r *Request) { r.Text = " \n" }},
		{create, func(r *Request) { r.Text = strings.Repeat("a", 301) }},
		{create, func(r *Request) { r.PollAnswers = []string{"Yes", " Yes "} }},
		{create, func(r *Request) { r.PollAnswers = []string{"Yes", "  "} }},
		{create, func(r *Request) { r.PollAnswers = []string{"Yes", "\xff"} }},
		{create, func(r *Request) { r.PollAnswers = []string{"Yes", "N\x00"} }},
		{create, func(r *Request) { r.PollAnswers = []string{"Yes", strings.Repeat("é", 101)} }},
		{create, func(r *Request) { r.PollAnswers = make([]string, 13) }},
		{create, func(r *Request) { r.File = photo.File }},
		{create, func(r *Request) { r.PollChoices = []int{1} }},
		{vote, func(r *Request) { r.Message = 0 }},
		{vote, func(r *Request) { r.PollChoices = []int{1, 1} }},
		{vote, func(r *Request) { r.PollChoices = []int{101} }},
		{vote, func(r *Request) { r.PollChoices = nil }},
		{vote, func(r *Request) { r.Op = "poll results" }},
		{stop, func(r *Request) {}},
		{stop, func(r *Request) { r.Confirm, r.ReplyTo = true, 1 }},
	} {
		r := tc.base
		tc.edit(&r)
		res := Execute(t.Context(), nil, nil, r)
		if res.OK || res.Step != "validate" || res.Error == "" || strings.Contains(res.Error, "secret") {
			t.Errorf("%+v: %+v", r, res)
		}
	}

	stop.DryRun = true
	if !Execute(t.Context(), nil, nil, stop).OK {
		t.Fatal("offline closure preview required confirmation")
	}
	stop.DryRun, stop.Confirm = false, true
	if err := stop.Normalize(); err != nil {
		t.Fatal(err)
	}
}

func TestMediaRequestRoundTrip(t *testing.T) {
	r := req("poll create")
	r.Text, r.PollMultiple, r.PollPublic, r.DryRun = strings.Repeat("😀", 300), true, true, true
	r.PollAnswers = []string{"secret", strings.Repeat("é", 100)}
	if err := r.Normalize(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	var wire Request
	if err != nil || json.Unmarshal(data, &wire) != nil || !slices.Equal(wire.PollAnswers, r.PollAnswers) {
		t.Fatal(string(data), err)
	}
	res := Execute(t.Context(), nil, nil, wire)
	if !res.OK || res.Preview != "poll create @ExampleBot (2 answers, public voters, multiple choice)" {
		t.Fatal(res)
	}
}
