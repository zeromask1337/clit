package runner

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestInboxRejectInvalidIPC(t *testing.T) {
	// Exercise the daemon entry point without the CLI's allowlist and without
	// an API. Invalid input must fail before even attempting resolution.
	for _, r := range []Request{
		{Op: "folder delete", InboxOptions: InboxOptions{Folder: 2}},
		{Op: "folder delete", Confirm: true},
		{Op: "folder delete", Confirm: true, InboxOptions: InboxOptions{Folder: 1}},
		{Op: "folder delete", Confirm: true, InboxOptions: InboxOptions{Folder: 3, FolderInclude: "@Alice"}},
		{Op: "folder update", Title: "new"},
		{Op: "folder update", InboxOptions: InboxOptions{Folder: 3, FolderTypes: "none,bots"}},
		{Op: "folder create", Title: "new", InboxOptions: InboxOptions{Folder: 2, FolderTypes: "groups"}},
		{Op: "folder create", Title: "new", InboxOptions: InboxOptions{FolderInclude: "@a", FolderRemove: "@b"}},
		{Op: "folder create", Title: "new\x00", InboxOptions: InboxOptions{FolderInclude: "@a"}},
		{Op: "folder create", Title: "new", InboxOptions: InboxOptions{FolderInclude: strings.Repeat("x", 4000)}},
		{Op: "chat pin", Target: "@Alice", Message: 22},
		{Op: "chat unpin", Target: "t.me/+secret"},
		{Op: "pin", Target: "@Alice", Message: 5, InboxOptions: InboxOptions{Folder: 2}},
		{Op: "dialogs", InboxOptions: InboxOptions{SearchType: "groups"}},
		{Op: "search-all", Query: "hello", Topic: 2},
		{Op: "search-all", Query: "hello", From: "bad name"},
		{Op: "search-all", Query: "hello", InboxOptions: InboxOptions{MinDate: "2147483648"}},
		{Op: "search", Target: "me", InboxOptions: InboxOptions{Filter: "video", Folder: 3}},
		{Op: "search", Target: "me", InboxOptions: InboxOptions{Filter: "photo", MaxDate: "-1"}},
		{Op: "search", Target: "me", Query: " ", InboxOptions: InboxOptions{Filter: "video"}},
		{Op: "history", Target: "me", InboxOptions: InboxOptions{Filter: "photo"}},
	} {
		r.Limit, r.Timeout = 10, time.Second
		if res := Execute(t.Context(), nil, nil, r); res.OK || res.Step != "validate" || strings.Contains(res.Error, "secret") {
			t.Errorf("%+v => %+v", r, res)
		}
	}
}

func TestInboxBoundsAndRequestRoundTrip(t *testing.T) {
	r := req("folder update")
	r.Target, r.Folder, r.Title, r.DryRun = "", 8, strings.Repeat("😀", 12), true
	r.FolderSkip = "none"
	var peers []string
	for i := 1; i <= 100; i++ {
		peers = append(peers, fmt.Sprintf("-%d", i))
	}
	r.FolderInclude = strings.Join(peers, ",")
	if err := r.Normalize(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Request
	if err := json.Unmarshal(data, &decoded); err != nil || decoded.Normalize() != nil || decoded.InboxOptions != r.InboxOptions {
		t.Fatal(err, decoded)
	}
	if res := Execute(t.Context(), nil, nil, decoded); !res.OK || res.Preview != "folder update 8 rename skip none include 100" {
		t.Fatal(res)
	}
	r.FolderExclude = "me"
	if err := r.Normalize(); err == nil {
		t.Fatal("accepted over 100 simultaneous edits")
	}
	r.FolderExclude, r.Title = "", r.Title+"x"
	if err := r.Normalize(); err == nil {
		t.Fatal("accepted 13-character title")
	}
	// The fake resolves different spellings to the same signed ID.
	r.DryRun, r.Title, r.FolderInclude, r.FolderExclude = false, "", "@ExampleBot", "42"
	if res := Execute(t.Context(), newFake(), nil, r); res.OK || !strings.Contains(res.Error, "distinct") {
		t.Fatal(res)
	}
}

func TestInboxSearchCursorValidation(t *testing.T) {
	for _, raw := range []string{"s:1:0:1", "s:-1000000000090:2147483647:10"} {
		cur, err := parseSearchCursor(raw)
		if err != nil || cur.String() != raw {
			t.Fatal(raw, cur, err)
		}
	}
	for _, raw := range []string{
		"s:0:10:2", "s:3:2147483648:2", "s:3:-1:2", "s:1:2:0", "s:-5:2:2147483648",
		"s:-1000000000000:7:1", "s:9223372036854775807:7:1", "s:-9223372036854775808:7:1",
		"s:01:2:3", "s:1:2:3:4", "s:1:2:3 ", "1:2:3:0", strings.Repeat("9", 100),
	} {
		r := req("search-all")
		r.Target, r.Query, r.Cursor = "", "term", raw
		if err := r.Normalize(); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
