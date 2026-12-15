package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// A parser regression must never turn a negative CLI test into an operation
// against the developer's saved profile. Short paths also fit Unix sockets.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__daemon" {
		os.Exit(1)
	}
	home, err := os.MkdirTemp("/tmp", "clit-tests-")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("CLIT_HOME", home); err != nil {
		panic(err)
	}
	if err := os.Setenv("CLIT_PROFILE", "isolated"); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func TestLoginOptions(t *testing.T) {
	opt, err := parse([]string{"--profile", "qa", "login", "--test-app"})
	if err != nil || opt.profile != "qa" || !opt.login.TestApp || opt.login.Phone {
		t.Fatal("expected sample app and QR login", opt, err)
	}
	opt, err = parse([]string{"login", "--phone"})
	if err != nil || opt.login.TestApp || !opt.login.Phone {
		t.Fatal("regular login must still use personal credentials", opt, err)
	}
}

func TestOfflineCommands(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "clit-cli-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("CLIT_HOME", home)
	t.Setenv("CLIT_PROFILE", "qa")
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"status", 0, `"profile":"qa"`},
		{"status --test-app", 2, "--test-app cannot be used"},
		{"invite join t.me/+example --test-app", 2, "--test-app cannot be used"},
		{"--profile second status", 0, `"profile":"second"`},
		{"test startgroup @ExampleBot --group @Sandbox --payload demo --dry-run", 0, "verify + start"},
		{"test startgroup t.me/ExampleBot?startgroup --group=-1000000000090 --dry-run", 0, "verify"},
		{"test startgroup @ExampleBot --dry-run", 2, "requires --group"},
		{"test send @ExampleBot --text /start --dry-run", 0, "send"},
		{"sandbox inspect @ExampleBot --dry-run", 0, "inspect"},
		{"sandbox create @ExampleBot --dry-run", 0, "only you and @ExampleBot"},
		{"sandbox create @ExampleBot --group=-50 --dry-run", 2, "cannot be used"},
		{"sandbox send @ExampleBot --group=-71 --text demo --dry-run", 0, "in -71"},
		{"sandbox send @ExampleBot --group=-71 --message 0 --text demo --dry-run", 2, "positive ID"},
		{"sandbox send @ExampleBot --text demo --dry-run", 2, "requires --group"},
		{"sandbox send @ExampleBot --group=-71 --text demo --expect ok --no-wait --dry-run", 2, "conflicts"},
		{"sandbox send @ExampleBot --group=-1000000000071 --text demo --dry-run", 2, "basic group ID"},
		{"sandbox send @ExampleBot --group=42 --text demo --dry-run", 2, "basic group ID"},
		{"sandbox history @ExampleBot --group=@Existing --dry-run", 2, "basic group ID"},
		{"sandbox create 42 --dry-run", 2, "explicit @bot"},
		{"test press @ExampleBot --message 3 --button Continue --dry-run", 0, "press"},
		{"test start @ExampleBot --payload invalid! --dry-run", 2, "base64url"},
		{"test start @ExampleBot --group @Sandbox", 2, "cannot be used"},
		{"test send @ExampleBot --text hello --no-wait --expect ok", 2, "conflicts"},
		{"invite check t.me/+example --dry-run", 0, "check"},
		{"invite join https://other.example/+example --dry-run", 2, "Telegram link"},
		{"dialogs --limit 101", 2, "limit"},
		{"history --dry-run -- -1000000000090", 0, "history"},
		{"test start @ExampleBot --timeout 0", 2, "timeout"},
		{"test start @ExampleBot", 1, "clit login"},
		{"--profile ../bad status", 2, "profile name"},
		{"daemon stop", 0, `"running":false`},
		{"--version", 0, Version},
		{"--help", 0, "clit test startgroup"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			var b bytes.Buffer
			code := Run(t.Context(), strings.Fields(tc.args), &b)
			if code != tc.code || !strings.Contains(b.String(), tc.want) {
				t.Fatalf("exit %d, output %s", code, &b)
			}
			if !strings.HasPrefix(tc.args, "--v") && tc.args != "--help" && !json.Valid(b.Bytes()) {
				t.Fatal("expected JSON")
			}
		})
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("unexpected state created %v", files)
	}
}
