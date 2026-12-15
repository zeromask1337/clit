package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCommandCatalogAndOfflinePreviews(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "clit-catalog-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("CLIT_HOME", home)
	t.Setenv("CLIT_PROFILE", "isolated")
	var out bytes.Buffer
	if Run(t.Context(), []string{"commands"}, &out) != 0 {
		t.Fatal(out.String())
	}
	var info struct {
		OK       bool
		Version  string
		Commands []struct {
			Name, Effect, Usage, Target string
			Flags, Required             []string
		}
		Flags map[string]any
	}
	if err := json.Unmarshal(out.Bytes(), &info); err != nil || !info.OK || info.Version != Version {
		t.Fatal(err, out.String())
	}
	examples := map[string]string{
		"me": "", "resolve": "me", "dialogs": "--query Team --unread --archived --cursor=-42:111:22:0",
		"contacts": "--offset 2", "find": "--query Alice", "members": "-123 --query Alex",
		"topics": "@Forum", "history": "-1000000000042 --before 9 --topic 2",
		"get": "me --message 3", "search": "@Forum --query secret --from @Alice --topic 3",
		"search-all": "--query secret", "wait": "@Forum --after 42 --expect secret --from @Alice",
		"watch":    "@Forum --topic 1 --expect secret --from @Alice --limit 3",
		"send":     "me --file /no/such/secret --text secret --silent",
		"reply":    "--chat=-12 --message 5 --text secret --no-preview",
		"download": "@Alice --message 3 --output ./secret",
		"forward":  "@Alice --message 5 --to -12345 --topic 8",
		"edit":     "me --message 5 --text secret", "react": "me --message 5 --emoji 👍",
		"pin": "@Forum --message 7 --silent", "unpin": "@Forum --message 7",
		"delete": "-123 --message 7 --revoke", "read": "@Alice --message 2",
		"unread": "@Alice", "mute": "@Alice", "unmute": "@Alice", "archive": "123", "unarchive": "123",
		"join": "@Forum", "leave": "@Forum", "group add": "-50 --user @Alice",
		"group create": "--title secret --user @Alice", "invite join": "t.me/+secret",
		"invite check": "t.me/+secret", "test start": "@ExampleBot --payload secret",
		"test startgroup": "@ExampleBot --group=-50", "test send": "@ExampleBot --text secret",
		"test press":      "@ExampleBot --message 3 --button secret",
		"sandbox inspect": "@ExampleBot --group=-50",
		"sandbox create":  "@ExampleBot",
		"sandbox send":    "@ExampleBot --group=-50 --text secret --message 3 --expect secret",
		"sandbox history": "@ExampleBot --group=-50 --limit 4",
		"forum enable":    "@Forum", "forum disable": "@Forum",
		"topic create": "-1000000000042 --title secret --topic-color 6FB9F0",
		"topic edit":   "@Forum --topic 8 --title secret --topic-icon 0",
		"topic close":  "@Forum --topic 8", "topic reopen": "@Forum --topic 8",
		"topic pin": "@Forum --topic 8", "topic unpin": "@Forum --topic 8",
		"topic hide": "@Forum --topic 1", "topic unhide": "@Forum --topic 1",
		"topic delete": "@Forum --topic 8",
		"story list":   "@Alice --limit 3", "story get": "@Alice --story-id 7",
		"story pinned": "@Newsroom --cursor 9", "story archive": "--limit 5",
		"story read": "@Alice --story-id 7", "story hide": "@Alice", "story unhide": "@Alice",
		"story delete": "--story-id 8", "call history": "--call-missed --before 9",
		"call info": "-1000000000090", "call participants": "@Forum --call-id 99 --cursor secret",
		"call subscribe": "@Forum --call-id 99", "call unsubscribe": "@Forum --call-id 99",
		"stars balance": "", "stars history": "--stars-direction outbound --cursor secret",
		"secret requests": "--limit 5",
		"channel inspect": "@Newsroom", "channel stats": "-1000000000090",
		"channel create": "--title secret --channel-about secret", "supergroup create": "--title secret",
		"channel title": "@Sandbox --title secret", "channel about": "@Newsroom --channel-about secret",
		"channel username": "@Newsroom --channel-username secret", "channel signatures": "@Newsroom --channel-signatures profiles",
		"group member": "-50 --user @Alice", "group members": "@Forum --group-filter admins --offset 2",
		"group remove": "-50 --user @Alice", "group ban": "@Forum --user @Alice",
		"group unban": "@Forum --user 42", "group restrict": "@Forum --user @Alice --rights send_media,send_polls",
		"group unrestrict": "@Forum --user 42", "group admin grant": "@Forum --user @Alice --rights pin_messages",
		"group admin revoke": "@Forum --user @Alice", "invite list": "@Forum --invite-revoked",
		"invite create": "@Forum --title secret --invite-limit 5", "invite edit": "@Forum --invite-link t.me/+secret --invite-approval on",
		"invite revoke": "-50 --invite-link https://t.me/+secret", "invite requests": "@Forum --invite-link t.me/+secret",
		"invite approve": "@Forum --user 42", "invite decline": "@Forum --user @Alice",
		"folder list": "", "folder create": "--title secret --folder-types groups --folder-include @Alice,-42",
		"folder update": "--folder 3 --folder-remove @Alice --folder-skip muted,read",
		"folder delete": "--folder 3", "chat pin": "-42", "chat unpin": "@Alice",
		"scheduled list": "@Alice --limit 4", "scheduled send-now": "me --message 7",
		"scheduled cancel": "me --message 7", "draft get": "@Alice",
		"draft set": "me --text **secret** --format markdown", "draft clear": "me",
		"bulk forward": "-123 --messages 5,6 --to @Forum --topic 8 --silent",
		"bulk delete":  "-123 --messages 7,8 --revoke",
		"media photo":  "me --file ./secret.jpg --text secret --media-spoiler",
		"media voice":  "@Alice --file ./secret.ogg --reply-to 3",
		"media album":  "-123 --file ./secret.jpg --file ./secret.png --silent",
		"poll create":  "@Forum --topic 2 --text secret --poll-answer secret1 --poll-answer secret2",
		"poll vote":    "@Forum --message 12 --poll-choice 2",
		"poll results": "@Forum --message 12 --topic 2",
		"poll stop":    "@Forum --message 12",

		"account show": "", "account blocked": "--offset 5 --limit 2",
		"account update":   "--account-first-name secret --account-last-name secret --about secret",
		"account username": "--username secret", "account block": "@Alice", "account unblock": "73",
		"privacy get": "--privacy-key phone-number", "privacy set": "--privacy-key last-seen --privacy-rule contacts",
		"logout": "--profile qa",
	}
	for _, cmd := range info.Commands {
		if cmd.Effect == "local" {
			continue
		}
		example, ok := examples[cmd.Name]
		if !ok || !strings.HasPrefix(cmd.Usage, "clit "+cmd.Name) || !slices.Contains(cmd.Flags, "dry-run") {
			t.Fatalf("incomplete command %+v", cmd)
		}
		delete(examples, cmd.Name)
		for _, flag := range cmd.Flags {
			if _, ok := info.Flags[flag]; !ok {
				t.Fatalf("undocumented --%s on %s", flag, cmd.Name)
			}
		}
		args := strings.Fields(cmd.Name + " " + example + " --dry-run")
		checkWireRequest(t, args)
		out.Reset()
		code := Run(t.Context(), args, &out)
		var result struct {
			OK      bool
			Preview string
		}
		if err := json.Unmarshal(out.Bytes(), &result); code != 0 || err != nil || !result.OK || result.Preview == "" || strings.Contains(strings.Replace(out.String(), cmd.Name, "", 1), "secret") {
			t.Errorf("%s returned %d %s", cmd.Name, code, out.String())
		}
	}
	if len(examples) != 0 {
		t.Fatal("missing commands", examples)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("offline commands created files %v", files)
	}
}

func TestChatUsageErrors(t *testing.T) {
	for _, args := range []string{
		"send @Alice", "send @Alice --text --dry-run", "send @Alice --text --dry-run=true", "send @Alice --text --help", "send @Alice --text hi --expect pong", "send @Alice --text hi --group @Forum",
		"send @Alice --text hi --reply-to 0", "send -100 -200 --text hi", "send @Alice --chat @Bob --text hi",
		"send --chat @Alice --chat @Bob --text hi", "send me --file f --no-preview",
		"send me --text hi --stdin", "reply @Alice --text hi", "history @Alice --before 4 --after 1",
		"history @Alice --topic 0", "search --query text", "search-all @Alice --query text",
		"edit me --message 1", "delete @Alice --message 2", "leave -42", "react @Alice --message 3",
		"react @Alice --message 3 --emoji 👍 --remove", "forward me --message 5 --to t.me/+secret",
		"download me --message 0 --output f", "group create --title name --user me",
		"get me --message 2147483648", "dialogs --cursor nonsense", "find --query=",
		"contacts --offset -1", "wait @Forum --timeout 6m", "send me --text hi --confirm",
	} {
		t.Run(args, func(t *testing.T) {
			var out bytes.Buffer
			if code := Run(t.Context(), strings.Fields(args), &out); code != 2 || !json.Valid(out.Bytes()) {
				t.Fatalf("got %d %s", code, &out)
			}
		})
	}
}

func TestInputAndSignedTargets(t *testing.T) {
	opt, err := parseInput([]string{"send", "-123", "--stdin", "--file", "doc.txt", "--reply-to", "008"}, strings.NewReader("Привет\nworld\n"))
	want, _ := filepath.Abs("doc.txt")
	r := opt.request
	if err != nil || r.Op != "message send" || r.Text != "Привет\nworld\n" || r.File != want || r.Target != "-123" || r.ReplyTo != 8 {
		t.Fatalf("%+v %v", r, err)
	}
	opt, err = parse([]string{"send", "me", "--text", "-123"})
	if err != nil || opt.request.Text != "-123" {
		t.Fatal(opt, err)
	}
	for _, bad := range []string{"", " ", strings.Repeat("x", 4097), strings.Repeat("😀", 4097), "\xff"} {
		if _, err := parseInput([]string{"send", "me", "--stdin"}, strings.NewReader(bad)); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
	var out bytes.Buffer
	if code := Run(t.Context(), []string{"send", "--help"}, &out); code != 0 || !strings.Contains(out.String(), "--reply-to") || strings.Contains(out.String(), "test start") {
		t.Fatal(&out)
	}
}
