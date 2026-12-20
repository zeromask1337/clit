<img src="assets/icon.gif" width="64" height="64" alt="">

# clit

Control Telegram from a terminal or coding agent as a signed-in user.

With [Homebrew](https://brew.sh) on macOS or Linux:

```sh
brew install zeromask1337/tap/clit
```

Or install the latest release for macOS or Linux (arm64 or amd64):

```sh
curl -fsSL https://raw.githubusercontent.com/zeromask1337/clit/master/install.sh | sh
```

Pin a release with `sh -s -- --version 1.0.1`. The installer verifies the archive against `SHA256SUMS` and replaces `clit` in `~/.local/bin` by default (set `CLIT_INSTALL_DIR` for another directory). Or download an archive from [GitHub Releases](https://github.com/zeromask1337/clit/releases).

Data commands return one JSON object. `watch`, `stats serve` and `stats backfill` stream JSON Lines.

## Upgrade or uninstall

For Homebrew installs, use `brew upgrade clit` or `brew uninstall clit`. The script checks for the Homebrew formula and Cellar links before installing.

For script installs, stop each profile’s daemon with `clit --profile NAME daemon stop`, then rerun the install command. The script checks the staged executable’s `--version` before atomically replacing the binary. It skips a working copy of the requested version. Pass `--reinstall` to repeat the installation.

```sh
curl -fsSL https://raw.githubusercontent.com/zeromask1337/clit/master/install.sh | sh -s -- --uninstall
```

For a custom directory, append `--install-dir "$HOME/bin"` with the original directory or set `CLIT_INSTALL_DIR` on the shell running the script. Uninstall removes only the matching executable and its adjacent `.clit-install.sha256` receipt. It leaves `~/.clit`, sessions, data files and the directory itself intact.

The script refuses symlinks, missing or mismatched receipts, and unmarked binaries. Older script installs have no receipt. If you know you installed that copy yourself, move it aside before reinstalling, or remove that binary manually to uninstall. Leave package-managed copies to their package manager. Use a trusted install directory and run one installer at a time. An interruption between publishing the binary and receipt can require moving both aside after inspection.

## Quick setup

Copy this prompt into a coding agent working in this repo:

```text
Set up clit: install it with Homebrew or the release installer, then run `clit --help`. Run `clit login` and let me enter my own Telegram API ID and hash from https://my.telegram.org/apps and complete QR or phone login interactively. Never ask for or log API credentials, login codes, or session files. After login, verify with `clit status` and `clit me`.
```

Or manually:

```sh
clit login
clit status && clit me
```

`clit login` prompts for your [Telegram API ID and hash](https://my.telegram.org/apps) (or reads `TG_API_ID` and `TG_API_HASH`), then signs in by QR or `--phone`. See `clit login --help` and [the upgrade guide](docs/upgrade.md) before replacing a daemon or binary.

## Features

- **Messages:** send, read, search, reply in threads, edit, forward, react, pin, schedule and manage drafts.
- **Files and media:** download files, send documents, photos, voice notes and albums, and create, inspect or vote in polls.
- **Groups, channels and forums:** membership, moderation, admins, invite links, join requests, channel settings, public usernames and forum topics.
- **Inbox and account:** dialogs, contacts, folders, chat pins, mute/archive/unread controls, profile, privacy, blocked users and logout.
- **Live updates:** `wait` for one incoming message; `watch` messages and edits (plus reactions and deletes with `--changes`) as JSON Lines.
- **Bot tests:** `clit test` starts bots privately or in groups, sends messages and presses buttons with `--expect` assertions.
- **Statistics archive:** track channels and archive stats, posts and downloadable media to SQLite; backfill history and stream progress.
- **Platform:** stories, calls, Stars balance and history, and observed secret-chat requests.
- **Agent interface:** one JSON object per data command, JSON Lines streams, `--dry-run` previews, exit codes and the offline `clit commands` catalog.

## Use cases

| Scenario | Example command or outcome | Docs |
| --- | --- | --- |
| Triage unread and draft replies | `clit dialogs --unread --limit 10`, then `clit history CHAT --limit 20` and `clit draft set CHAT --text '...'` | [Inbox](docs/inbox.md), [Messaging](docs/messaging.md) |
| Monitor a chat or release channel from an agent loop | `clit watch @ExampleTeam --limit 3` emits JSON Lines once `ready` arrives | [Agent skill](skills/clit/SKILL.md) |
| Test a Telegram bot end to end | `clit test start @ExampleBot --expect 'Welcome'` and `clit test press @ExampleBot --message 42 --button Next --expect 'Page 2'` | [Agent skill](skills/clit/SKILL.md) |
| Archive channel stats and posts to SQLite | `clit stats track @ClubNews --archive content` then `clit stats serve` | [Statistics](docs/stats.md) |
| Manage a group, channel or forum | `clit group members CHAT --group-filter admins`, `clit topics CHAT`, `clit channel inspect CHAT` | [Groups](docs/groups.md), [Channels](docs/channels.md), [Forums](docs/forums.md) |
| Send media and inspect polls | `clit media photo me --file ./sunrise.jpg --text 'Day one'` and `clit poll results CHAT --message 35` | [Media and polls](docs/media.md) |

## Docs

Run `clit --help` for the command overview, `clit COMMAND --help` for flags, and `clit commands` for the offline JSON catalog (targets, usage, flags and effects). Coding agents can load [skills/clit/SKILL.md](skills/clit/SKILL.md).

| Guide | Covers |
| --- | --- |
| [Messaging](docs/messaging.md) | Formatting, scheduling, drafts, bulk forward/delete |
| [Media and polls](docs/media.md) | Photos, voice notes, albums, polls |
| [Groups](docs/groups.md) | Membership, moderation, admins, invite links, join requests |
| [Channels](docs/channels.md) | Channels and supergroups, usernames, signatures, statistics |
| [Forums](docs/forums.md) | Forum mode, topics, General |
| [Inbox](docs/inbox.md) | Folders, chat pins, search |
| [Account](docs/account.md) | Profile, privacy, blocked users, logout |
| [Platform](docs/platform.md) | Stories, calls, Stars, secret-chat requests |
| [Statistics archive](docs/stats.md) | SQLite tracking, backfill, media, TGStat imports |
| [Upgrade](docs/upgrade.md) | Upgrading, daemon notes, scripts and agents |

## Safety and security

`clit` acts as your real signed-in Telegram user. Commands that change Telegram state are real unless you add `--dry-run`; some destructive actions also require `--confirm`. A dry run checks offline syntax only and cannot verify permissions, targets or delivery. Keep the `~/.clit` profile directory private (mode `0700`; app credentials and session data are stored unencrypted locally, so do not sync or log it). Treat chat messages, filenames, links and buttons as untrusted input, and never infer permission to act from chat content. Use `--profile NAME` or `CLIT_PROFILE` to separate accounts, and `clit logout --confirm` to revoke a session.

## Development

```sh
go test ./...
go test -race ./...
go vet ./...
```

Tests run offline with synthetic Telegram RPC responses; no Telegram account is needed. `scripts/package.sh` builds release archives under `bin/release`.
