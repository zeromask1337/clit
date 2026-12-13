package local

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstLoginCredentials(t *testing.T) {
	p := tempProfile(t)
	t.Setenv("TG_API_ID", "123")
	t.Setenv("TG_API_HASH", "personal")
	a, err := p.loginAccount(terminal{}, false)
	if err != nil || a.AppID != 123 || a.AppHash != "personal" {
		t.Fatal("regular login failed to select the configured app", err)
	}
	a, err = p.loginAccount(terminal{}, true)
	if testAppHash == "" {
		if err == nil || !strings.Contains(err.Error(), "-tags telegramtest") || a != (account{}) {
			t.Fatal("default build must decline a new sample app login")
		}
	} else if err != nil || a.AppID != testAppID || a.AppHash != testAppHash || a.ID != 0 {
		t.Fatal("test build must select only the sample app", err)
	}
	if _, err := os.Stat(p.Dir); !os.IsNotExist(err) {
		t.Fatal("selecting credentials should not write a profile")
	}
}

func TestLoginPreservesProfile(t *testing.T) {
	p := tempProfile(t)
	lock, err := p.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	saved := account{AppID: 123, AppHash: "personal", ID: 777}
	if err := p.save(saved); err != nil {
		t.Fatal(err)
	}
	if _, err := p.loginAccount(terminal{}, true); err == nil || !strings.Contains(err.Error(), "--profile") {
		t.Fatal("expected a profile conflict")
	}
	if got, err := p.loginAccount(terminal{}, false); err != nil || got != saved {
		t.Fatal("personal app changed", err)
	}
	st, err := p.Status(t.Context())
	if err != nil || st.Account != saved.ID || st.TestApp {
		t.Fatal("unexpected personal profile status", st, err)
	}
	saved = account{AppID: testAppID, AppHash: "sample", ID: 999}
	if err := p.save(saved); err != nil {
		t.Fatal(err)
	}
	for _, testApp := range []bool{false, true} {
		if got, err := p.loginAccount(terminal{}, testApp); err != nil || got != saved {
			t.Fatal("failed to reuse saved test account", err)
		}
	}
	st, err = p.Status(t.Context())
	if err != nil || st.Account != saved.ID || !st.TestApp {
		t.Fatal("sample app missing from status", st, err)
	}
	if err := os.WriteFile(filepath.Join(p.Dir, "account.json"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.loginAccount(terminal{}, true); err == nil {
		t.Fatal("sample app should not override a damaged profile")
	}
}
