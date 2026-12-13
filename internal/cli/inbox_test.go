package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestInboxHelpAndDryRun(t *testing.T) {
	t.Setenv("CLIT_HOME", t.TempDir())
	t.Setenv("CLIT_PROFILE", "inbox")
	for _, tc := range []struct{ args, want string }{
		{"folder --help", "clit folder update --folder ID"},
		{"help chat pin", "clit chat pin CHAT"},
		{"search-all --help", "--search-type"},
		{"search --help", "--min-date"},
		{"folder create --title secret --folder-include -42,@Alice --dry-run", "folder create"},
		{"folder update --folder 009 --folder-skip none --dry-run", "folder update 9 skip none"},
		{"folder delete --folder 9 --dry-run", "folder delete 9"},
		{"chat pin -1000000000090 --dry-run", "chat pin -1000000000090"},
		{"chat unpin --chat=-42 --dry-run", "chat unpin -42"},
		{"dialogs --folder 9 --unread --dry-run", "folder 9"},
		{"search @Team --filter photo-video --min-date 2024-01-01 --before 7 --dry-run", "filter photo-video"},
		{"search @Team --from me --dry-run", "from me"},
		{"search-all --filter voice --search-type groups --folder 9 --cursor s:-42:0:22 --dry-run", "filter voice"},
		{"search-all --query secret --from @Alice --archived --max-date 2026-03-04 --dry-run", "before 2026-03-04"},
	} {
		var out bytes.Buffer
		if code := Run(t.Context(), strings.Fields(tc.args), &out); code != 0 ||
			!strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), "secret") {
			t.Errorf("%s returned %d %s", tc.args, code, out.String())
		}
	}
}

func TestInboxUsageErrors(t *testing.T) {
	for _, args := range []string{
		"folder list --folder 3", "folder create --title Empty", "folder create --title TooLongForName --folder-types groups",
		"folder create --title Team --folder-include @Alice --folder-exclude alice",
		"folder create --title Team --folder-include me,,@Alice", "folder create --title Team --folder-types groups,groups",
		"folder update --folder 2", "folder update --folder 2 --folder-types groups,none",
		"folder update --title X", "folder update --folder 2 --folder-skip unknown",
		"folder update --folder 1 --title X", "folder delete --folder 2", "folder delete --folder 2 --confirm=false",
		"folder delete --folder 2147483648 --confirm", "folder delete --folder --dry-run",
		"chat pin @Alice --message 3", "chat unpin @Alice --silent", "chat pin --folder 8 @Alice",
		"dialogs --folder 0", "dialogs --folder -2", "search @Team", "search-all",
		"search-all --from me", "search-all --query term --filter all", "search-all --filter video --before 3",
		"search @Team --filter gif --max-date 0", "search @Team --query term --min-date 2026-02-29",
		"search @Team --query term --min-date 2039-01-03", "search-all --filter gif --min-date 27 --max-date 27",
		"search-all --filter gif --search-type bots", "search @Team --filter gif --cursor s:7:9:4",
		"search-all --query term --cursor -42:9:4:0", "history @Team --filter photo",
	} {
		var out bytes.Buffer
		if code := Run(t.Context(), strings.Fields(args), &out); code != 2 || !json.Valid(out.Bytes()) {
			t.Errorf("%s returned %d %s", args, code, out.String())
		}
	}
}
