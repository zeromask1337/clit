package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func accountTestHome(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "clit-account-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("CLIT_HOME", dir)
	t.Setenv("CLIT_PROFILE", "default")
}

func TestAccountCLIUsage(t *testing.T) {
	accountTestHome(t)
	for _, args := range []string{
		"account update --account-first-name Alex", "account update --confirm --dry-run",
		"account update --about one --account-clear-about --dry-run",
		"account update --account-last-name Lee --account-clear-last-name --dry-run",
		"account update --account-first-name= --dry-run", "account update --about --dry-run",
		"account update --username Alice --confirm", "account username --username Alice",
		"account username --username Alice --remove --dry-run", "account username --dry-run",
		"account username --username @Alex --dry-run", "account username --username @@Alice --dry-run",
		"account username --username 1user --dry-run", "account username --username Alice_ --dry-run",
		"account show --about one", "account blocked --limit 101", "account blocked --offset -1",
		"account block me --dry-run", "account block @Alice", "account block -44 --dry-run",
		"account block 1099511627776 --dry-run", "account block 0042 --dry-run",
		"account unblock 73", "account unblock 0 --dry-run", "account unblock @Alice @Bob --dry-run",
		"privacy get", "privacy get --privacy-key unknown --dry-run", "privacy get --privacy-key calls --confirm",
		"privacy set --privacy-key about --privacy-rule everyone", "privacy set --privacy-key about --dry-run",
		"privacy set --privacy-key calls --privacy-rule anybody --dry-run", "privacy set --privacy-rule nobody --dry-run",
		"logout", "logout --confirm=false", "logout --confirm --confirm", "logout --profile ../foo --dry-run",
		"logout qa --confirm", "logout --username Alice --confirm",
	} {
		t.Run(args, func(t *testing.T) {
			var out bytes.Buffer
			if code := Run(t.Context(), strings.Fields(args), &out); code != 2 || !json.Valid(out.Bytes()) {
				t.Fatal(code, out.String())
			}
		})
	}
}

func TestAccountHelpAndPreviews(t *testing.T) {
	accountTestHome(t)
	for _, tc := range []struct{ args, want string }{
		{"account update --account-first-name secret --account-clear-about --dry-run", "first name, clear bio"},
		{"account username --remove --dry-run", "release"},
		{"privacy set --privacy-key about --privacy-rule nobody --dry-run", "replace all rules and exceptions"},
		{"--profile selected logout --dry-run", "profile selected"},
		{"account update --help", "--account-clear-last-name"},
		{"help privacy set", "last-seen"},
		{"help account", "clit account block USER"},
		{"logout --help", "--confirm"},
	} {
		var out bytes.Buffer
		if code := Run(t.Context(), strings.Fields(tc.args), &out); code != 0 || !strings.Contains(out.String(), tc.want) ||
			strings.Contains(out.String(), "secret") || strings.Contains(out.String(), "remove reactions") {
			t.Error(tc.args, out.String())
		}
		if strings.Contains(tc.args, "--dry-run") && !json.Valid(out.Bytes()) {
			t.Fatal("expected JSON", out.String())
		}
	}
}
