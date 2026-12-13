package cli

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMediaInput(t *testing.T) {
	args := []string{"media", "--file", "first,photo.jpg", "album", "-1009", "--file", "photo two.png",
		"--stdin", "--reply-to", "008", "--topic", "5", "--silent", "--media-spoiler"}
	opt, err := parseInput(args, strings.NewReader("one\ntwo\n"))
	first, _ := filepath.Abs("first,photo.jpg")
	second, _ := filepath.Abs("photo two.png")
	r := opt.request
	if err != nil || r.Op != "media album" || r.Target != "-1009" || r.File != first ||
		!slices.Equal(r.AlbumFiles, []string{second}) || r.Text != "one\ntwo\n" || r.ReplyTo != 8 ||
		r.Topic != 5 || !r.Silent || !r.MediaSpoiler {
		t.Fatal(r, err)
	}

	opt, err = parseInput([]string{"poll", "create", "--chat=-12", "--stdin", "--poll-answer", "Yes, please",
		"--poll-answer=--no", "--poll-public", "--poll-multiple"}, strings.NewReader("Tea?\n"))
	r = opt.request
	if err != nil || r.Op != "poll create" || r.Text != "Tea?\n" || !r.PollMultiple || !r.PollPublic ||
		!slices.Equal(r.PollAnswers, []string{"Yes, please", "--no"}) {
		t.Fatal(r, err)
	}
	opt, err = parse(strings.Fields("poll vote -12 --message 33 --poll-choice 1,3 --poll-choice 08"))
	if err != nil || !slices.Equal(opt.request.PollChoices, []int{1, 3, 8}) {
		t.Fatal(opt.request, err)
	}
}

func TestMediaUsageErrors(t *testing.T) {
	for _, raw := range []string{
		"media photo me", "media album me --file a", "media album me --file a --file=",
		"media album me" + strings.Repeat(" --file a", 11),
		"media voice me --file a --file b", "send me --file a --file b", "reply me --message 2 --file a --file b",
		"media photo me --file a --text secret --stdin", "media voice me --file a --media-spoiler",
		"media photo me --file a --topic 0", "media photo me --file a --message 2",
		"media photo me --file a --no-preview", "media voice me --file --dry-run",
		"poll create me --text secret", "poll create me --poll-answer a --poll-answer b",
		"poll create me --text secret --poll-answer a", "poll create me --text secret --poll-answer a --poll-answer=a",
		"poll create me --text secret --poll-answer a --poll-answer --dry-run",
		"poll create me --text secret --poll-answer a --poll-answer b --poll-public --poll-public",
		"poll results me --message 1 --poll-choice 2", "poll vote me --message 2",
		"poll vote me --message 2 --poll-choice 1,1", "poll vote me --message 2 --poll-choice 0",
		"poll vote me --message 2 --poll-choice secret", "poll vote me --poll-choice 3",
		"poll stop me --message 1", "poll stop me --message 1 --confirm=false", "poll results me --message 0",
	} {
		if _, err := parse(strings.Fields(raw)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestMediaHelp(t *testing.T) {
	for _, tc := range []struct{ args, want, omit string }{
		{"media --help", "clit media voice CHAT --file PATH", "poll create"},
		{"help media album", "2–10 photos", "media voice"},
		{"poll --help", "clit poll results CHAT --message ID", "media photo"},
		{"poll create --help", "--poll-answer TEXT", "poll vote"},
	} {
		var out bytes.Buffer
		if Run(t.Context(), strings.Fields(tc.args), &out) != 0 || !strings.Contains(out.String(), tc.want) ||
			strings.Contains(out.String(), tc.omit) {
			t.Fatal(tc.args, out.String())
		}
	}
}
