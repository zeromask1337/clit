# Organize and search your inbox

Use `--dry-run` to validate a command offline. A preview skips chat resolution, folder lookups and all writes. Run `clit folder --help` or `clit search-all --help` for the flags, or `clit commands` for the JSON catalog.

## Chat folders

```sh
clit folder list
clit folder create --title Work --folder-types groups,channels --folder-skip muted,archived
clit folder create --title Family --folder-include @Alice,-12345
```

`folder list` returns `folders` in Telegram order. Each has an `id`, a `title` and any rules or explicit chat IDs. Shared folders have `shared: true` and are read-only. The main list and archive are built in and omitted. Creation picks a free ID and returns the new `folder`. Replace `3` below with the ID you received.

```sh
clit dialogs --folder 3 --unread --limit 20
clit folder update --folder 3 --title Projects
clit folder update --folder 3 --folder-include @Alice --folder-exclude @Newsroom
clit folder update --folder 3 --folder-remove @Alice
clit folder update --folder 3 --folder-skip none
clit folder delete --folder 3 --dry-run
clit folder delete --folder 3 --confirm
```

Deletion removes the folder only. Your chats and messages stay intact.

| Option | Effect |
| --- | --- |
| `--title` | Set a name of 1–12 characters. Required on creation. |
| `--folder-types` | Set automatic inclusions using `contacts`, `non-contacts`, `groups`, `channels` or `bots`. |
| `--folder-skip` | Skip automatic matches using `muted`, `read` or `archived`. |
| `--folder-include` | Always include the named chats and remove their explicit exclusions. |
| `--folder-exclude` | Always exclude the named chats and remove their explicit inclusions. |
| `--folder-remove` | Clear the named chats’ explicit rules on update. They can still match automatically. |

Separate values with commas and no spaces. Use `me`, usernames or signed IDs for up to 100 distinct chat changes per command. Supply at least one chat type or included chat when creating a folder. Telegram may enforce lower account limits.

Updates keep omitted settings. Supplying `--folder-types` or `--folder-skip` replaces that whole set. Use `none` to clear it. Existing icons, colors, title formatting and folder pins are preserved. To rename a formatted title or change a pinned chat’s membership, use Telegram. Avoid simultaneous edits on another device. Telegram writes the whole folder and provides no conditional update. If a write times out, check `folder list` before retrying.

## Chat pins

```sh
clit chat pin @ExampleTeam
clit chat unpin @ExampleTeam
```

These commands change the dialog pin in the chat’s current list. Folder-specific pins stay in place. To pin one message, use `clit pin @ExampleTeam --message 42`.

## Search messages

```sh
clit search @ExampleTeam --query release --from @Alice --topic 5 --before 400
clit search @ExampleTeam --filter document --min-date 2026-03-01 --max-date 2026-04-01
clit search @ExampleTeam --from me --limit 20
clit search-all --query invoice --filter photo-video --search-type groups
clit search-all --query invoice --from @Alice --folder 3 --limit 50
clit search-all --filter voice --archived --min-date 1704067200
```

Both searches accept text, one message filter, or both. Single-chat search also accepts a sender alone. Telegram decides which filters and combinations are available in a particular chat or across chats.

- `--filter` accepts `photo`, `video`, `photo-video`, `document`, `url`, `gif`, `voice`, `music`, `round-video`, `round-voice`, `chat-photo`, `call`, `mention`, `geo`, `contact`, `pinned` or `poll`.
- `--min-date` and `--max-date` are exclusive. Use Unix seconds from 1 through 2147483647, a date like `2026-03-01` for midnight UTC, or a whole-second RFC3339 timestamp like `2026-03-01T10:00:00+03:00`.
- `--search-type` limits global results to `users`, `groups` or `channels`. Use `--archived` to search the archive.

## Paging and local filters

`--limit` defaults to 10 and accepts 1–100. For one chat, pass the oldest returned message ID as `--before` to continue. For `dialogs` and `search-all`, repeat the command with the same filters and its own `next_cursor` value as `--cursor`. Stop when the field is absent. For example, with `jq` installed, fetch up to two pages of global results.

```sh
page=$(clit search-all --query invoice --from @Alice --limit 50)
printf '%s\n' "$page" | jq .messages
cursor=$(printf '%s\n' "$page" | jq -r '.next_cursor // empty')
if [ -n "$cursor" ]; then
  clit search-all --query invoice --from @Alice --limit 50 --cursor "$cursor"
fi
```

**A short or empty page can still have a cursor.** Telegram filters the sender for single-chat search. For global search, clit checks the sender locally on one server page. It also evaluates custom folders locally for both dialogs and global search. Telegram receives the global query even when a custom folder or sender is specified.

Folder views retain the underlying dialog or search order. Explicit inclusions and folder pins bypass automatic skip rules. For automatic matches clit uses available contact, chat type, archive, unread and per-chat mute information. Unread mentions count as unread and bypass the mute exclusion. Inherited notification defaults or missing peer details can cause differences from Telegram’s app. A global search with automatic folder rules can fetch one additional batch of matching dialogs and skips chats whose membership it cannot establish.
