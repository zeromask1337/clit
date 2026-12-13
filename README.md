<img src="assets/icon.svg" width="64" height="64" alt="">

# clit

Test Telegram bots and group invitations from a terminal or coding agent. A command performs an action as a signed-in user, listens for the intended bot, and prints one JSON result. One local daemon per profile keeps the connection warm.

## Build and preview

Use Go 1.26 or newer on macOS or Linux. Run these commands in the project directory.

```sh
go build -o bin/clit .
./bin/clit test startgroup 'https://t.me/ExampleBot?startgroup=demo' \
  --group @Sandbox --expect 'Ready demo' --dry-run
```

A dry run validates syntax and prints the planned operation. It works offline, creates no profile, and skips peer resolution and all Telegram calls. The examples below use `clit` on your PATH. You can also use `./bin/clit`.

## Sign in once

Use a test account and a group where you have permission to add bots. Get your own [Telegram API ID and hash](https://core.telegram.org/api/obtaining_api_id) from [API development tools](https://my.telegram.org/apps). A bot token cannot act as the user.

```sh
clit login
clit status
clit dialogs --limit 5
```

Enter the app credentials at the hidden terminal prompts or supply `TG_API_ID` and `TG_API_HASH` in your environment for initial login. Scan the QR using **Telegram → Settings → Devices → Link Desktop Device**. Use `clit login --phone` for phone and code login. Both handle two-step verification.

**Keep the profile directory private.** App credentials and session data are saved locally as files under `~/.clit/default` without application-level encryption. The session can grant access to your account. The profile directory is mode 0700. The CLI writes account configuration and the socket with mode 0600. It does not store the phone login code or two-step password. Avoid syncing this directory or including its contents in logs.

Select another account with `clit --profile qa login` and use the same flag for subsequent commands, or set `CLIT_PROFILE=qa`. `CLIT_HOME` overrides the root directory. Use a short local path for Unix sockets. Each profile is pinned to the user ID recorded at first login.

### If you cannot register an app

For local development only, Telegram publishes a [limited sample app](https://github.com/telegramdesktop/tdesktop/blob/dev/docs/api_credentials.md). A normal build omits its hash. To include it in a personal test build, run the following in the project directory.

```sh
go build -tags telegramtest -o bin/clit .
./bin/clit --profile qa login --test-app
./bin/clit --profile qa status
```

**This uses real Telegram.** Scan with a test account. Messages, joins and invitations affect real users and groups. Pick a fresh profile. On first login, `--test-app` selects the sample instead of reading your app credentials. It refuses to replace an existing personal app. A successful login saves the choice, and `status` reports `"test_app":true`. Use the same profile for later commands.

Telegram may reject the shared app with [`API_ID_PUBLISHED_FLOOD`](https://core.telegram.org/method/auth.exportLoginToken), even if it issued a QR earlier. Stop there and use your own app in a separate profile with `clit login`. Keep the test build local. [Telegram requires your own API ID before publication](https://core.telegram.org/api/obtaining_api_id).

## Test a bot

These examples perform real actions when signed in. Replace the targets and expectations with your own.

```sh
clit test start @ExampleBot --expect 'Welcome'
clit test start @ExampleBot --payload run_42 --expect 'Ready run_42'
clit test send @ExampleBot --text '/menu'
clit test press @ExampleBot --message 42 --button Next --expect 'Page 2'
```

Use the ID in `reply.id` and the exact label in `reply.buttons` for a callback. The result separates the callback acknowledgement in `answer` from the message or changed menu in `reply`. A button with a URL must be inspected separately. A regular text keyboard can be exercised with `test send`. Buttons that require a password or WebView need a Telegram client.

### Group starts

```sh
clit test startgroup @ExampleBot --group @Sandbox --fresh
clit test startgroup 'https://t.me/ExampleBot?startgroup=run_42' \
  --group @Sandbox --expect 'Ready run_42' --timeout 8s
clit test send @ExampleBot --group @Sandbox --topic 123 \
  --text '/ping@ExampleBot' --expect 'pong'
```

- A bare [startgroup link](https://core.telegram.org/api/links#group-channel-bot-links) adds the bot if needed and verifies membership. `--fresh` fails if the bot is already present. Add `--expect` to assert a welcome message on a fresh join.
- A payload also starts the bot in the group. The response window opens after membership verification so the initial welcome cannot satisfy the start assertion. The CLI reports `membership` as `added` or `existing`. It never grants administrator rights or removes members.
- Use `--group=-1001234567890` for a signed group ID from `clit dialogs`. A cold session may need to load the chat into its peer cache. Browse recent messages with `clit history --limit 3 -- -1001234567890`. Supply the group again when pressing a group button.

### Private invitations

```sh
clit invite check 'https://t.me/+EXAMPLE'
clit invite join 'https://t.me/+EXAMPLE'
```

`check` fetches a preview. `join` acts as the signed-in user and may send an approval request. Inspect `invite.status` for `joined`, `member`, or `pending`. A pending request does not confirm membership. Paid and WebView flows require the Telegram client. Treat private links as sensitive, including in shell history.

## Results and timeouts

A successful private interaction can look like this.

```json
{"ok":true,"bot":42,"chat":42,"sent":100,"reply":{"id":101,"from":42,"text":"Welcome"},"ms":214}
```

Tests wait for a fresh message from the resolved bot in the selected chat, or a change to the pressed message. Matching checks a specified topic and direct reply references when available. `--expect` is a case-sensitive substring. Without a reply reference, another matching message from that bot in the same context can be ambiguous. Prefer a unique payload echoed by the bot. Visual consent and group-picker UI still need a client smoke test.

The default operation timeout is 10 seconds, excluding daemon startup. `--no-wait` returns after the action acknowledgement. Use `--debug` for stage timings. Exit 0 means the requested operation completed, 1 signals an operational failure or unmet assertion, and 2 means invalid usage. Check `step`, `done`, `sent` and `membership` after errors. A timeout can follow a successful write. Inspect the chat before retrying.

## Daemon and development

The first data command starts the daemon automatically. `clit status` checks saved account metadata and the local socket, without making a Telegram call. Use `clit daemon start` to prewarm, `clit daemon run` for foreground operation and `clit daemon stop` to release the profile before another login or binary upgrade. Stopping keeps the login. Revoke a session through Telegram's Devices settings.

Only one operation runs per profile at a time. The daemon uses [gotd](https://pkg.go.dev/github.com/gotd/td@v0.179.0/telegram/user) for MTProto, session management and update recovery. Tests subscribe before the action, with one bounded history reconciliation if the stream signals a gap.

```sh
go test ./...
go test -race ./...
go test -tags telegramtest ./...
go vet ./...
```

Tests run offline after dependency download using synthetic Telegram RPC responses and temporary Unix sockets. See the [coding-agent skill](skills/clit/SKILL.md) for automation guidance.
