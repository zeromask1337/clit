package runner

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAccountValidationBeforeAPI(t *testing.T) {
	r := Request{Op: "account update", Timeout: time.Second, Limit: 10, Confirm: true}
	for _, bad := range []AccountEdit{
		{AccountFirstName: strings.Repeat("世", 65)}, {AccountFirstName: "  "}, {AccountFirstName: "\xff"},
		{AccountLastName: "x\ny"}, {AccountLastName: "\x00"}, {AccountLastName: strings.Repeat("X", 65)},
		{About: strings.Repeat("🌸", 141)}, {About: "\n\t "}, {About: "a\x00b"}, {About: "\xff"},
	} {
		r.AccountEdit = bad
		if res := Execute(t.Context(), nil, nil, r); res.OK || res.Step != "validate" {
			t.Fatal(res)
		}
	}
	r.AccountEdit = AccountEdit{AccountFirstName: strings.Repeat("世", 64), About: strings.Repeat("🌸", 140)}
	if r.Normalize() != nil || r.Normalize() != nil {
		t.Fatal("valid fields rejected")
	}
	r.AccountEdit = AccountEdit{}
	for _, op := range []string{"account update", "account username", "account block", "account unblock", "privacy set", "logout"} {
		r.Op, r.Confirm = op, false
		if res := Execute(t.Context(), nil, nil, r); res.OK || !strings.Contains(res.Error, "--confirm") {
			t.Fatal(res)
		}
	}
	r.Op, r.Confirm, r.Username = "account username", true, "@Example"
	if r.Normalize() != nil || r.Normalize() != nil {
		t.Fatal("not idempotent")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if res := Execute(ctx, nil, nil, r); res.OK || res.Error != context.Canceled.Error() {
		t.Fatal(res)
	}
}

type accountResolveFake struct {
	API
	peer Peer
}

func (f accountResolveFake) Resolve(context.Context, string) (Peer, error) {
	return f.peer, nil
}

func TestAccountBlockRefusesSelfOrNonUser(t *testing.T) {
	for _, op := range []string{"account block", "account unblock"} {
		for _, user := range []Peer{{Kind: "user", ID: 11, Self: true}, {Kind: "channel", ID: 73}, {Kind: "bot"}} {
			r := Request{Op: op, Target: "@Someone", Timeout: time.Second, Limit: 10, Confirm: true}
			res := Execute(t.Context(), accountResolveFake{peer: user}, nil, r)
			if res.OK || res.Step != "resolve user" {
				t.Fatal(res)
			}
		}
	}
}
