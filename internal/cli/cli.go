// Package cli provides the compact, single-result command line interface.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"clit/internal/local"
	"clit/internal/runner"
	"github.com/spf13/pflag"
)

// Release builds set version with the Go linker's -X flag.
var version = "dev"

type options struct {
	profile string
	login   local.LoginOptions
	stats   statsOptions
	request runner.Request
	flags   *pflag.FlagSet
	help    string
}

func parse(args []string) (options, error) {
	return parseInput(args, os.Stdin)
}

func parseInput(args []string, in io.Reader) (options, error) {
	var opt options
	r := &opt.request
	profile := os.Getenv("CLIT_PROFILE")
	if profile == "" {
		profile = "default"
	}
	f := pflag.NewFlagSet("clit", pflag.ContinueOnError)
	opt.flags = f
	f.SetOutput(io.Discard)
	f.StringVar(&opt.profile, "profile", profile, "Select an account (CLIT_PROFILE or default)")
	f.BoolVar(&opt.login.Phone, "phone", false, "Use phone and code instead of QR")
	f.BoolVar(&opt.login.TestApp, "test-app", false, "Use Telegram's limited sample app on real Telegram (local test build)")
	f.StringVar(&r.Target, "chat", "", "Use this chat in place of the positional CHAT")
	f.StringVar(&r.Group, "group", "", "Bot test group username or signed ID")
	f.StringVar(&r.Text, "text", "", "Message text, caption or poll question (plain by default)")
	stdin := f.Bool("stdin", false, "Read text from stdin, preserving newlines, instead of --text")
	f.StringVar(&r.File, "file", "", "Local input path (repeat for media album)")
	f.StringVar(&r.Output, "output", "", "New local file path, never overwritten")
	f.StringVar(&r.To, "to", "", "Destination chat for a forward")
	f.StringVar(&r.From, "from", "", "Only messages from this sender")
	f.StringVar(&r.User, "user", "", "User or bot username or ID")
	f.StringVar(&r.Title, "title", "", "Title for a group, channel, topic, folder or invite")
	f.StringVar(&r.Query, "query", "", "Search text or name")
	f.StringVar(&r.Cursor, "cursor", "", "Resume from next_cursor on the previous page")
	f.BoolVar(&r.Unread, "unread", false, "Only dialogs with unread messages or an unread mark")
	f.BoolVar(&r.Archived, "archived", false, "Only archived dialogs")
	f.IntVar(&r.Offset, "offset", 0, "Skip this many entries")
	f.IntVar(&r.Before, "before", 0, "Fetch messages older than this message ID")
	f.IntVar(&r.After, "after", 0, "Fetch messages newer than this message ID")
	f.IntVar(&r.ReplyTo, "reply-to", 0, "Reply to this message ID")
	f.StringVar(&r.Emoji, "emoji", "", "Set your reaction to this emoji")
	f.BoolVar(&r.Remove, "remove", false, "Clear the selected setting or your reactions")
	f.BoolVar(&r.Silent, "silent", false, "Request silent delivery")
	f.BoolVar(&r.NoPreview, "no-preview", false, "Suppress link previews")
	f.BoolVar(&r.Confirm, "confirm", false, "Confirm a destructive or privacy-sensitive action")
	f.BoolVar(&r.Revoke, "revoke", false, "Delete for everyone, required in supergroups and channels")
	f.StringVar(&r.Button, "button", "", "Exact callback label")
	f.StringVar(&r.Payload, "payload", "", "Bot start payload")
	f.IntVar(&r.Message, "message", 0, "Message ID in the selected chat")
	f.IntVar(&r.Topic, "topic", 0, "Forum topic ID (destination topic for forwarding)")
	f.StringVar(&r.Expect, "expect", "", "Match a case-sensitive substring")
	f.BoolVar(&r.NoWait, "no-wait", false, "Return after the bot action acknowledgement")
	f.BoolVar(&r.Changes, "changes", false, "Include reaction counts and channel or supergroup deletions, without sender, topic or text filters")
	f.BoolVar(&r.Fresh, "fresh", false, "Require a new bot membership")
	f.BoolVar(&r.Debug, "debug", false, "Include stage timings")
	f.BoolVar(&r.DryRun, "dry-run", false, "Validate and preview offline without a session")
	f.DurationVar(&r.Timeout, "timeout", 10*time.Second, "Request timeout (10s, or 2m for statistics collection and backfill, maximum 5m)")
	f.IntVar(&r.Limit, "limit", 10, "Maximum results (1–100, default 10, unlimited for watch)")
	f.StringVar(&r.TopicColor, "topic-color", "", "Fallback icon color in hex (6FB9F0, FFD67E, CB86DB, 8EEE98, FF93B2 or FB6F5F)")
	f.StringVar(&r.TopicIcon, "topic-icon", "", "Custom emoji ID, or 0 on edit to restore the fallback icon")
	platformFlags(f, r)
	channelFlags(f, r)
	opt.stats.flags(f)
	groupFlags(f, r)
	inboxFlags(f, r)
	f.StringVar(&r.Format, "format", "", "Text or caption format (plain, markdown or html, default plain)")
	f.StringVar(&r.Schedule, "schedule", "", "Delivery time in RFC3339 or Unix seconds, 30 seconds to 365 days ahead")
	f.StringVar(&r.Messages, "messages", "", "1–20 distinct message IDs separated by commas")
	mediaFlags(f, r)
	accountFlags(f, r)
	h := f.BoolP("help", "h", false, "")
	version := f.Bool("version", false, "")
	normalized, err := normalizeArgs(f, args)
	if err != nil {
		return opt, err
	}
	if err := f.ParseAll(normalized, func(flag *pflag.Flag, value string) error {
		if flag.Name == "poll-answer" || flag.Name == "poll-choice" || flag.Changed && flag.Name == "file" {
			return appendMediaFlag(f, r, flag.Name, value)
		}
		if flag.Changed {
			return fmt.Errorf("duplicate --%s", flag.Name)
		}
		// pflag's base-0 parser would treat a zero-padded ID as octal.
		if flag.Value.Type() == "int" {
			n, err := strconv.Atoi(value)
			if err != nil {
				return fmt.Errorf("--%s requires a decimal integer", flag.Name)
			}
			value = strconv.Itoa(n)
		}
		return f.Set(flag.Name, value)
	}); err != nil {
		return opt, err
	}
	if *version {
		r.Op = "version"
		return opt, nil
	}
	a := f.Args()
	if len(a) > 0 && a[0] == "help" {
		*h, a = true, a[1:]
	}
	if *h || len(args) == 0 {
		r.Op = "help"
		if len(a) > 0 {
			cmd, _, _ := lookupCommand(a)
			opt.help = cmd.name
			if opt.help == "" {
				opt.help = a[0]
			}
		}
		return opt, nil
	}
	if len(a) == 0 {
		return opt, errors.New("missing command, try clit --help")
	}
	cmd, effect, consumed := lookupCommand(a)
	if cmd.name == "" {
		return opt, errors.New("unknown command, try clit --help")
	}
	name := cmd.name
	if name != "media album" && len(r.AlbumFiles) > 0 {
		return opt, errors.New("duplicate --file")
	}
	a = a[consumed:]
	flags := cmd.flags(effect)
	var bad error
	f.Visit(func(v *pflag.Flag) {
		switch {
		case !oneOf(v.Name, flags):
			bad = fmt.Errorf("--%s cannot be used with %s", v.Name, name)
		case v.Value.Type() == "string" && v.Value.String() == "":
			bad = fmt.Errorf("--%s cannot be empty", v.Name)
		case oneOf(v.Name, "message reply-to before after topic folder") && v.Value.String() == "0":
			bad = fmt.Errorf("--%s requires a positive ID", v.Name)
		case oneOf(v.Name, "until invite-limit") && v.Value.String() == "0":
			bad = fmt.Errorf("--%s must be positive", v.Name)
		}
	})
	if bad != nil {
		return opt, bad
	}
	if cmd.target != "" && !f.Changed("chat") && !(cmd.target == "[CHAT]" && len(a) == 0) {
		if len(a) != 1 || a[0] == "" {
			return opt, fmt.Errorf("%s requires one %s", name, strings.ToLower(cmd.target))
		}
		r.Target = a[0]
	} else if len(a) != 0 {
		return opt, errors.New("unexpected positional argument")
	}
	for _, flag := range strings.Fields(cmd.required) {
		if !f.Changed(flag) {
			return opt, fmt.Errorf("%s requires --%s", name, flag)
		}
	}
	r.Op = name
	if strings.HasPrefix(name, "stats ") {
		if !f.Changed("timeout") && oneOf(strings.TrimPrefix(name, "stats "), "backfill serve collect") {
			r.Timeout = 2 * time.Minute
		}
		if err := opt.stats.validate(*r, f); err != nil {
			return opt, err
		}
	}
	if effect == "local" || name == "stats serve" && r.Target == "" {
		return opt, nil
	}
	// Keep the original bot and invitation operations distinct on the socket.
	switch name {
	case "watch":
		if !f.Changed("limit") {
			r.Limit = 0
		} else if r.Limit == 0 {
			return opt, errors.New("--limit must be 1 through 100")
		}
	case "send":
		r.Op = "message send"
	case "join":
		r.Op = "chat join"
	case "test start", "test startgroup", "test send", "test press", "invite check", "invite join":
		_, r.Op, _ = strings.Cut(name, " ")
	}
	if *stdin {
		if f.Changed("text") {
			return opt, errors.New("choose --text or --stdin")
		}
		data, err := io.ReadAll(io.LimitReader(in, 4*4096+1))
		if err != nil {
			return opt, err
		}
		r.Text = string(data)
	}
	// The daemon can have a different working directory from its caller.
	for _, path := range []*string{&r.File, &r.Output} {
		if *path != "" {
			abs, err := filepath.Abs(*path)
			if err != nil {
				return opt, err
			}
			*path = abs
		}
	}
	err = r.Normalize()
	return opt, err
}

// pflag interprets a signed chat ID as a group of short flags. Treat only
// standalone negative integers as chat arguments, never a flag's value.
func normalizeArgs(f *pflag.FlagSet, args []string) ([]string, error) {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "--") {
			if flag := f.Lookup(a[2:]); flag != nil && flag.NoOptDefVal == "" && i+1 < len(args) {
				// Don't let a missing flag value swallow --dry-run or --help
				// and accidentally execute an action.
				i++
				if strings.HasPrefix(args[i], "--") || args[i] == "-h" {
					return nil, fmt.Errorf("%s needs a value, use %s=VALUE for text starting with flags", a, a)
				}
			}
		} else if id, err := strconv.ParseInt(a, 10, 64); err == nil && id < 0 {
			if out == nil {
				out = append([]string(nil), args...)
			}
			out[i] = "--chat=" + a
		}
	}
	if out != nil {
		return out, nil
	}
	return args, nil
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
		printHelp(out, opt.flags, opt.help)
		return 0
	}
	if op == "commands" {
		if enc.Encode(catalog(opt.flags)) != nil {
			return 1
		}
		return 0
	}
	if op == "version" {
		fmt.Fprintln(out, version)
		return 0
	}
	p, err := local.Open(opt.profile)
	if err != nil {
		return fail(err, 2)
	}
	switch op {
	case "stats collect", "stats serve", "stats backfill", "stats status", "stats import-tgstat",
		"stats track", "stats update", "stats untrack", "stats list":
		if err := opt.runStats(ctx, p, enc); err != nil {
			return fail(err, 1)
		}
		return 0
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
		if op == "watch" && !opt.request.DryRun {
			err = p.Watch(ctx, opt.request, func(frame runner.Result) error {
				return enc.Encode(frame)
			})
			if err != nil {
				return fail(err, 1)
			}
			return 0
		}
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
