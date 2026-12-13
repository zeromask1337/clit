package cli

import (
	"clit/internal/runner"
	"github.com/spf13/pflag"
)

func accountFlags(f *pflag.FlagSet, r *runner.Request) {
	f.StringVar(&r.AccountFirstName, "account-first-name", "", "New first name (1–64 characters)")
	f.StringVar(&r.AccountLastName, "account-last-name", "", "New last name (1–64 characters)")
	f.BoolVar(&r.AccountClearLastName, "account-clear-last-name", false, "Remove the last name")
	f.StringVar(&r.About, "about", "", "New account bio (1–140 characters, subject to Telegram limits)")
	f.BoolVar(&r.AccountClearAbout, "account-clear-about", false, "Remove the bio")
	f.StringVar(&r.Username, "username", "", "New public username (5–32 letters, digits or underscores, optional @)")
	f.StringVar(&r.PrivacyKey, "privacy-key", "", "Choose one of "+runner.PrivacyKeys)
	f.StringVar(&r.PrivacyRule, "privacy-rule", "", "Replace all rules and exceptions with everyone, contacts or nobody")
}
