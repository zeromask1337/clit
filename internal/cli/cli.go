// Package cli provides the compact, single-result command line interface.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"clit/internal/local"
	"clit/internal/runner"
	"github.com/spf13/pflag"
)

const Version = "0.1.0"
const help = `clit — Telegram bot tests from a signed-in user account

  clit login [--phone] [--test-app]       Scan a QR or sign in by phone
  clit status                             Show local profile and daemon state
  clit daemon start|stop|run              Keep a session warm or run in the foreground
  clit dialogs [--limit N]                Recent chats and signed IDs
  clit history CHAT [--limit N]           Recent messages and typed buttons
  clit test start BOT [--payload VALUE]   Start a bot privately
  clit test startgroup BOT --group CHAT [--payload VALUE] [--fresh]
  clit test send BOT --text TEXT [--group CHAT] [--topic ID]
  clit test press BOT --message ID --button LABEL [--group CHAT] [--topic ID]
  clit invite check LINK                  Preview a private invitation
  clit invite join LINK                   Join or request access as this user

BOT accepts @username or a numeric user ID. Starts also accept quoted t.me links.
CHAT accepts @username or a signed ID from dialogs. Use --group=-100… for IDs.
Tests wait for a fresh reply or menu edit. Bare startgroup verifies membership.
  --expect TEXT   Require a case-sensitive substring in the bot's response
  --no-wait       Return after the action, without asserting a reply
  --fresh         Require a new membership in startgroup
  --dry-run       Validate and preview without opening a session
  --timeout 10s   Operation timeout, up to 5m
  --debug         Include stage timings
  --profile NAME  Select an account (default CLIT_PROFILE or default)
  --test-app      Use Telegram's limited sample app on real Telegram (local test build)

Example
  clit test startgroup @ExampleBot --group @Sandbox --payload demo --expect Ready
`

type options struct {
	profile string
	login   local.LoginOptions
	request runner.Request
}

var allowed = map[string]string{
	"login": "phone test-app", "status": "", "daemon start": "", "daemon stop": "", "daemon run": "",
	"dialogs": "limit", "history": "limit", "check": "", "join": "",
	"start": "payload expect no-wait", "startgroup": "group payload fresh expect no-wait",
	"send": "group text topic expect no-wait", "press": "group message button topic expect no-wait",
}

func parse(args []string) (options, error) {
	var opt options
	r := &opt.request
	profile := os.Getenv("CLIT_PROFILE")
	if profile == "" {
		profile = "default"
	}
	f := pflag.NewFlagSet("clit", pflag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&opt.profile, "profile", profile, "")
	f.BoolVar(&opt.login.Phone, "phone", false, "")
	f.BoolVar(&opt.login.TestApp, "test-app", false, "")
	f.StringVar(&r.Group, "group", "", "")
	f.StringVar(&r.Text, "text", "", "")
	f.StringVar(&r.Button, "button", "", "")
	f.StringVar(&r.Payload, "payload", "", "")
	f.IntVar(&r.Message, "message", 0, "")
	f.IntVar(&r.Topic, "topic", 0, "")
	f.StringVar(&r.Expect, "expect", "", "")
	f.BoolVar(&r.NoWait, "no-wait", false, "")
	f.BoolVar(&r.Fresh, "fresh", false, "")
	f.BoolVar(&r.Debug, "debug", false, "")
	f.BoolVar(&r.DryRun, "dry-run", false, "")
	f.DurationVar(&r.Timeout, "timeout", 10*time.Second, "")
	f.IntVar(&r.Limit, "limit", 10, "")
	h := f.BoolP("help", "h", false, "")
	version := f.Bool("version", false, "")
	if err := f.Parse(args); err != nil {
		return opt, err
	}
	if *version {
		r.Op = "version"
		return opt, nil
	}
	a := f.Args()
	if *h || len(args) == 0 || (len(a) == 1 && a[0] == "help") {
		r.Op = "help"
		return opt, nil
	}
	if len(a) == 0 {
		return opt, errors.New("missing command, try clit --help")
	}
	r.Op = a[0]
	a = a[1:]
	data := false
	switch r.Op {
	case "test", "invite":
		if len(a) != 2 {
			return opt, errors.New("expected a subcommand and one target, see clit --help")
		}
		if (r.Op == "test" && !oneOf(a[0], "start startgroup send press")) || (r.Op == "invite" && !oneOf(a[0], "check join")) {
			return opt, errors.New("unknown subcommand")
		}
		r.Op, r.Target = a[0], a[1]
		data = true
	case "history":
		if len(a) != 1 {
			return opt, errors.New("history requires one chat, use history -- -100… for signed IDs")
		}
		r.Target = a[0]
		data = true
	case "daemon":
		if len(a) != 1 {
			return opt, errors.New("use daemon start, stop or run")
		}
		r.Op += " " + a[0]
	case "dialogs", "login", "status":
		if len(a) > 0 {
			return opt, errors.New("unexpected positional argument")
		}
		data = r.Op == "dialogs"
	default:
		return opt, errors.New("unknown command, try clit --help")
	}
	flags, ok := allowed[r.Op]
	if !ok {
		return opt, errors.New("unknown daemon command")
	}
	flags += " profile"
	if data {
		flags += " timeout debug dry-run"
	}
	var bad error
	f.Visit(func(v *pflag.Flag) {
		if !oneOf(v.Name, flags) {
			bad = fmt.Errorf("--%s cannot be used with %s", v.Name, r.Op)
		}
	})
	if bad != nil {
		return opt, bad
	}
	if f.Changed("expect") && r.Expect == "" {
		return opt, errors.New("--expect cannot be empty")
	}
	if data {
		err := r.Normalize()
		return opt, err
	}
	return opt, nil
}

func oneOf(s, choices string) bool {
	for _, choice := range strings.Fields(choices) {
		if s == choice {
			return true
		}
	}
	return false
}

func Run(ctx context.Context, args []string, out io.Writer) int {
	if len(args) == 2 && args[0] == "__daemon" {
		p, err := local.Open(args[1])
		if err != nil || p.Child(ctx) != nil {
			return 1
		}
		return 0
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	fail := func(err error, code int) int {
		enc.Encode(struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}{false, err.Error()})
		return code
	}
	opt, err := parse(args)
	if err != nil {
		return fail(err, 2)
	}
	op := opt.request.Op
	if op == "help" {
		fmt.Fprint(out, help)
		return 0
	}
	if op == "version" {
		fmt.Fprintln(out, Version)
		return 0
	}
	p, err := local.Open(opt.profile)
	if err != nil {
		return fail(err, 2)
	}
	switch op {
	case "login":
		var st local.Status
		st, err = p.Login(ctx, opt.login)
		if err == nil {
			err = enc.Encode(st)
		}
	case "daemon run":
		err = p.Serve(ctx, func() error { return enc.Encode(local.Status{OK: true, Running: true, Profile: p.Name}) })
	case "status", "daemon start", "daemon stop":
		if op == "daemon start" {
			err = p.Start(ctx)
		}
		if op == "daemon stop" {
			err = p.Stop(ctx)
		}
		if err == nil {
			var st local.Status
			st, err = p.Status(ctx)
			if err == nil {
				err = enc.Encode(st)
			}
		}
	default:
		var result runner.Result
		result, err = p.Call(ctx, opt.request)
		if err == nil {
			if enc.Encode(result) != nil || !result.OK {
				return 1
			}
			return 0
		}
	}
	if err != nil {
		return fail(err, 1)
	}
	return 0
}
