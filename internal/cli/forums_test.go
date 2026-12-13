package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestForumCommandFlagsAndHelp(t *testing.T) {
	opt, err := parse(strings.Fields("topic edit -1000000000090 --topic 008 --title Work --topic-icon 0"))
	r := opt.request
	if err != nil || r.Op != "topic edit" || r.Target != "-1000000000090" || r.Topic != 8 || r.Title != "Work" || r.TopicIcon != "0" {
		t.Fatal(r, err)
	}
	for _, tc := range []struct{ args, want, other string }{
		{"help forum", "clit forum disable CHAT", "clit topic "},
		{"topic --help", "clit topic hide CHAT --topic ID", "clit topics "},
		{"topic create --help", "--topic-color", "clit topic edit"},
		{"topic delete --help", "requires --confirm", "--topic-icon"},
		{"topics --help", "--cursor", "--topic-icon"},
	} {
		var out bytes.Buffer
		if code := Run(t.Context(), strings.Fields(tc.args), &out); code != 0 ||
			!strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), tc.other) {
			t.Errorf("%s returned %d %s", tc.args, code, &out)
		}
	}
}

func TestForumCommandUsageErrors(t *testing.T) {
	for _, args := range []string{
		"forum disable @Forum", "forum disable @Forum --confirm=false", "forum enable @Forum --confirm",
		"topic create @Forum", "topic create @Forum --title secret --topic 9", "topic create @Forum --title --dry-run",
		"topic create @Forum --title secret --topic-icon 0", "topic create @Forum --title secret --topic-color FFFFFF",
		"topic edit @Forum --topic 2", "topic edit @Forum --topic 2 --topic-icon 0 --topic-icon 9",
		"topic edit @Forum --topic 2 --topic-color 6FB9F0", "topic edit @Forum --topic 1 --topic-icon 9",
		"topic close @Forum --topic 7 --title secret", "topic reopen @Forum --topic -1", "topic pin @Forum --message 3",
		"topic unpin @Forum --topic 0", "topic delete @Forum --topic 8", "topic delete @Forum --topic 1 --confirm",
		"topic hide @Forum --topic 2", "topic unhide @Forum", "topics @Forum --cursor=-42:111:22:0",
		"topics @Forum --topic 2", "group create --title secret --user @Alice --topic-icon 5",
	} {
		if _, err := parse(strings.Fields(args)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("unexpected parse result for %q: %v", args, err)
		}
	}
}
