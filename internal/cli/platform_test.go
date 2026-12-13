package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestPlatformHelpAndFlags(t *testing.T) {
	for _, tt := range []struct{ args, want, absent string }{
		{"story --help", "story delete", "call history"},
		{"help call", "call participants", "story list"},
		{"call subscribe --help", "--call-id", "--cursor"},
		{"stars history --help", "--stars-direction", "--confirm"},
		{"secret requests --help", "metadata", "--chat "},
	} {
		var out bytes.Buffer
		if code := Run(t.Context(), strings.Fields(tt.args), &out); code != 0 ||
			!strings.Contains(out.String(), tt.want) || strings.Contains(out.String(), tt.absent) {
			t.Errorf("%s returned %d %s", tt.args, code, &out)
		}
	}
	opt, err := parse(strings.Fields("story get @Alice --story-id 008"))
	if err != nil || opt.request.Op != "story get" || opt.request.StoryID != 8 {
		t.Fatal(opt.request, err)
	}
	opt, err = parse(strings.Fields("call subscribe -1000000000090 --call-id 9007199254740993"))
	if err != nil || opt.request.Op != "call subscribe" || opt.request.Target != "-1000000000090" || opt.request.CallID != "9007199254740993" {
		t.Fatal(opt.request, err)
	}
}

func TestPlatformUsageErrors(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "clit-platform-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("CLIT_HOME", home)
	t.Setenv("CLIT_PROFILE", "isolated")
	for _, args := range []string{
		"story get @Alice", "story get @Alice --story-id 0", "story get @Alice --story-id 2147483648",
		"story list @Alice --story-id 7", "story archive @Alice", "story hide me",
		"story delete --story-id 7", "story delete --story-id 7 --confirm=false",
		"story delete @Alice --story-id 7 --confirm", "story delete --story-id --dry-run",
		"story read @Alice --story-id 1 --confirm", "story pinned @Alice --cursor -3",
		"call history @Alice", "call history --call-id 1", "call history --before 0",
		"call participants @Team", "call subscribe @Team --call-id 0", "call info me",
		"call subscribe @Team --call-id 1 --call-id 2", "call unsubscribe @Team --call-id 9223372036854775808",
		"stars history --stars-direction all", "stars history --cursor=", "stars history --limit 101",
		"stars balance --cursor extra", "stars balance @Alice", "stars send", "secret send @Alice",
		"secret requests --chat @Alice", "history @Alice --call-missed",
	} {
		t.Run(args, func(t *testing.T) {
			var out bytes.Buffer
			if code := Run(t.Context(), strings.Fields(args), &out); code != 2 || !json.Valid(out.Bytes()) {
				t.Fatalf("got %d %s", code, &out)
			}
		})
	}
}
