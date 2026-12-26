<img src="assets/icon.gif" width="64" height="64" alt="">

# clit

Control Telegram from a terminal or coding agent as a signed-in user.

With [Homebrew](https://brew.sh) on macOS or Linux:

```sh
brew install zeromask1337/tap/clit
```

Or install the latest release for macOS (Apple Silicon) or Linux (arm64 or amd64):

```sh
curl -fsSL https://raw.githubusercontent.com/zeromask-labs/clit/master/install.sh | sh
```

Pin a release with `sh -s -- --version 1.1.0`. The installer verifies the archive against `SHA256SUMS` and replaces `clit` in `~/.local/bin` by default (set `CLIT_INSTALL_DIR` for another directory). Except for unsigned releases 1.0.0 and 1.0.1, the installer requires `openssl` to verify the [signed checksum manifest](docs/release-signing.md).

The installer also copies `skills/clit/` and `docs/` to `${XDG_DATA_HOME:-$HOME/.local/share}/clit/`. Changing the binary directory leaves these paths alone. Or download an archive from [GitHub Releases](https://github.com/zeromask-labs/clit/releases).

For Homebrew, look under `$(brew --prefix zeromask1337/tap/clit)/share/clit/` for `skills/clit/` and `docs/`. The [tap formula](https://github.com/zeromask1337/homebrew-tap/blob/HEAD/Formula/clit.rb) updates after a separate PR merges. The 1.0.1 formula installs only the binary. If your skill is missing, see [Quick setup](#quick-setup).

Data commands return one JSON object. `watch`, `stats serve` and `stats backfill` stream JSON Lines.

## Upgrade or uninstall

For Homebrew installs, use `brew upgrade clit` or `brew uninstall clit`. The script checks for the Homebrew formula and Cellar links before installing.

For script installs, stop each profile’s daemon with `clit --profile NAME daemon stop`, then rerun the install command. The script checks the staged executable’s `--version` before atomically replacing the binary. It skips a working copy of the requested version when the skill files and docs directory are present. Pass `--reinstall` to repeat the installation.

```sh
curl -fsSL https://raw.githubusercontent.com/zeromask-labs/clit/master/install.sh | sh -s -- --uninstall
```

For a custom directory, append `--install-dir "$HOME/bin"` with the original directory or set `CLIT_INSTALL_DIR` on the shell running the script. Uninstall removes only the matching executable and its adjacent `.clit-install.sha256` receipt. It leaves `~/.clit`, sessions, data files and the directory itself intact.

The script refuses symlinks, missing or mismatched receipts, and unmarked binaries. Older script installs have no receipt. If you know you installed that copy yourself, move it aside before reinstalling, or remove that binary manually to uninstall. Leave package-managed copies to their package manager. Use a trusted install directory and run one installer at a time. An interruption between publishing the binary and receipt can require moving both aside after inspection.

## Quick setup

### Set up with a coding agent

Copy this prompt into your agent. Keep a private terminal open for sign-in.

```text
Set up zeromask-labs/clit for my Telegram account using a released binary.
Do not build from source. Try Homebrew first:
brew install zeromask1337/tap/clit

If Homebrew is unavailable or installation fails, run:
curl -fsSL https://raw.githubusercontent.com/zeromask-labs/clit/master/install.sh | sh
Apply the printed PATH instruction if needed. Check command -v clit,
clit --version and clit --help before continuing.

Find skills/clit/SKILL.md under $(brew --prefix zeromask1337/tap/clit)/share/clit
for Homebrew or ${XDG_DATA_HOME:-$HOME/.local/share}/clit for the installer.
If missing, fetch SKILL.md and agents/openai.yaml from
https://raw.githubusercontent.com/zeromask-labs/clit/v<version>/skills/clit/
using the installed version. Preserve the directory structure. Load the skill
directly or copy the clit skill folder into your user skills directory
without overwriting local edits. Tell me where it is.

Check clit status. If login is needed, pause and tell me to run clit login
myself in a private, unrecorded terminal outside this chat. I'll get my API
ID and hash at https://my.telegram.org/apps and complete QR or phone login.
Never run or observe login, request or log credentials, phone numbers, QR
images, codes or passwords, or inspect session files. Wait for me to say
I'm done. Verify with clit status and clit me. Report only whether setup
worked, without account details. Do not read chats or send messages.
```

Or manually:

```sh
clit login
clit status && clit me
```

`clit login` prompts for your [Telegram API ID and hash](https://my.telegram.org/apps) (or reads `TG_API_ID` and `TG_API_HASH`), then opens an auto-refreshing QR code in your browser (pass `--cli-qr` to render the QR code in the terminal, or `--phone` for phone and code sign-in). See `clit login --help` and [the upgrade guide](docs/upgrade.md) before replacing a daemon or binary.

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

`clit` is written in pure Blood (`package.blood` + `src/*.blood`) with no Go dependency. It implements MTProto 2.0 (AES-256-IGE, 2048-bit DH/RSA/SRP, Layer 236 TL codec), the background profile daemon, interactive phone/QR login, HTML/Markdown formatting, media validation (`image`), HTTPS TGStat imports (`http`/`http.tls`), and the SQLite 3 statistics archive (`bsqlite`).

Build and test from the repository root with Blood 0.0.22+ and Clang 16+:

```sh
blood check
blood test --release
blood build -o bin/clit
```

### Benchmarks (Full Blood vs Go)

Apple M4, macOS 27.3 arm64, Blood 0.0.22 vs Go 1.27.5 (`CGO_ENABLED=0 -ldflags="-s -w"`), 100 runs + 10 warmups via `scripts/bench-blood.py`.

| Workload | Go median | Blood median | Speedup | Go peak MiB | Blood peak MiB |
| --- | ---: | ---: | ---: | ---: | ---: |
| `--version` | 4.376 ms | 1.312 ms | 3.34× | 16.25 | 2.75 |
| `commands` | 4.646 ms | 1.310 ms | 3.55× | 17.58 | 2.66 |
| Send preview (plain) | 4.497 ms | 1.354 ms | 3.32× | 16.88 | 3.11 |
| Send preview (Markdown) | 4.526 ms | 1.342 ms | 3.37× | 16.98 | 3.19 |
| Send preview (HTML) | 4.522 ms | 1.361 ms | 3.32× | 16.90 | 3.20 |
| `status` | 4.405 ms | 1.326 ms | 3.32× | 16.48 | 2.92 |
| `history` (Unix socket) | 4.741 ms | 1.448 ms | 3.27× | 17.19 | 3.44 |
| `stats list` (SQLite 3) | 5.213 ms | 1.938 ms | 2.69× | 18.17 | 7.78 |
| Standalone binary size | 24.66 MiB | 8.48 MiB | **−65.6%** | — | — |

Tests run offline with synthetic responses and local SQLite archives. No Telegram account is needed. See the [release guide](docs/release-signing.md) for unsigned rehearsals, signed releases and Homebrew updates.
