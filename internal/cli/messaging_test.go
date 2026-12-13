package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMessagingCLI(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "clit-msg-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("CLIT_HOME", home)
	t.Setenv("CLIT_PROFILE", "isolated")
	when := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	date := when.Format(time.RFC3339)
	seconds := strconv.FormatInt(when.Unix(), 10)
	for _, tc := range []struct{ args, want string }{
		{"send me --format html --text <b>secret</b> --schedule " + date, "scheduled for " + date},
		{"reply -123 --message 3 --format markdown --file ./secret --text **secret** --schedule " + seconds, "scheduled for " + date},
		{"edit me --message 7 --format plain --text secret", "format plain"},
		{"bulk forward --chat=-123 --to @Team --messages 4,3 --topic 5", "messages 4,3"},
		{"bulk delete me --messages 5,6 --revoke", "for everyone"},
		{"scheduled cancel @Alice --message 42", "scheduled cancel @Alice message 42"},
		{"draft set @Alice --text secret --format markdown", "draft set @Alice"},
	} {
		var out bytes.Buffer
		code := Run(t.Context(), strings.Fields(tc.args+" --dry-run"), &out)
		if code != 0 || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "secret") || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s returned %d %s", tc.args, code, &out)
		}
	}
	opt, err := parseInput([]string{"draft", "set", "me", "--stdin", "--format", "markdown", "--no-preview"}, strings.NewReader("**Hello**\n"))
	if err != nil || opt.request.Text != "**Hello**\n" || !opt.request.NoPreview || opt.request.Format != "markdown" {
		t.Fatal(opt.request, err)
	}
	for name, want := range map[string]string{
		"scheduled": "scheduled send-now", "draft": "draft clear", "bulk": "bulk forward",
		"send": "--schedule", "reply": "--format", "edit": "--format", "bulk delete": "--messages",
	} {
		var out bytes.Buffer
		if code := Run(t.Context(), strings.Fields(name+" --help"), &out); code != 0 || !strings.Contains(out.String(), want) {
			t.Errorf("%s help: %d %s", name, code, &out)
		}
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("offline commands created files %v", files)
	}
}

func TestMessagingCLIRejectsInvalidOrUnsafeOptions(t *testing.T) {
	for _, raw := range []string{
		"send me --text hi --schedule=", "send me --text hi --schedule 1", "send me --text hi --schedule secret", "send me --text hi --schedule --dry-run",
		"send me --text hi --format secret", "send me --text hi --format html --format plain", "send me --text <secret> --format html",
		"send me --file f --format markdown", "send me --text [secret](bad%XX) --format markdown",
		"test send @ExampleBot --text hi --format html", "test send @ExampleBot --text hi --schedule 1",
		"edit me --message 1 --text hi --schedule 1", "scheduled list me --message 1", "scheduled send-now me --message 0",
		"scheduled cancel @Alice --message 2", "scheduled cancel me --message 1 --confirm=false", "scheduled cancel me --messages 3,4 --confirm",
		"draft set me", "draft set me --text hi --stdin", "draft set me --file x", "draft clear me", "draft clear me --text hi --confirm",
		"bulk delete me --message 1 --confirm", "bulk delete me --messages 1,2", "bulk delete me --messages 1,2 --message 1 --confirm",
		"bulk delete me --messages 3,03 --confirm", "bulk delete me --messages 1, --confirm", "bulk delete me --messages 1-3 --confirm",
		"bulk forward me --messages 1,2", "bulk forward me --to @Alice --messages 1 --messages 2", "bulk forward me --messages 0 --to @Alice",
		"bulk forward me --to @Alice --messages secret", "delete me --messages 4,5 --confirm", "forward me --messages 1 --to @Alice",
	} {
		var out bytes.Buffer
		// Exercise the parser alone so a regression cannot start a real session.
		_, err := parseInput(strings.Fields(raw), strings.NewReader(""))
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s unexpectedly returned %v", raw, err)
			continue
		}
		if code := Run(t.Context(), strings.Fields(raw), &out); code != 2 || !json.Valid(out.Bytes()) {
			t.Errorf("expected a usage error for %s, got %d %s", raw, code, &out)
		}
	}
}
