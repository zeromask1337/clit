# Channels and supergroups

Use `channel` for broadcast channels and supergroups. Run `clit channel --help` or
`clit supergroup create --help` for the available flags. Each call prints one JSON
result. Add `--dry-run` to validate offline without signing in. A preview shows
the operation and destination but omits the proposed title, description and
username. It cannot verify the chat type, permissions or name availability.

## Create a private chat

```sh
clit channel create --title 'Club news' --channel-about 'Weekly announcements' --dry-run
clit supergroup create --title 'Club discussion' --dry-run
```

Remove `--dry-run` to create the chat. Each execution creates a separate chat.
Neither command invites anyone, sets a public username or enables forum mode.
Save the signed `chat` ID from the result. If creation times out or returns an
uncertain result, check Telegram or `clit dialogs` before retrying. A failure
with `"done":["created"]` means Telegram created the chat but local processing
failed.

## Inspect and configure

Replace the example IDs with the signed IDs you verified. You can also use an
exact public username or `--chat=-1001234567890`. Prefer the signed ID across a
rename. A cold profile may need to load the relevant page with `clit dialogs`.

```sh
clit channel inspect -1001234567890
clit channel title -1001234567890 --title 'Club announcements' --dry-run
clit channel about -1001234567890 --channel-about 'Meetings and events' --dry-run
clit channel about -1001234567890 --remove --confirm --dry-run
clit channel username -1001234567890 --channel-username ClubNews --confirm --dry-run
clit channel username -1001234567890 --remove --confirm --dry-run
clit channel signatures -1001234567890 --channel-signatures on --confirm --dry-run
```

`channel inspect` returns the signed `chat` ID and a `channel` object with the
title, description, main username when present, type, creator status, forum and
signature settings, and `can_view_stats`. Counts and the signed `linked_chat` ID
appear when Telegram supplies them. A missing count means it was unavailable.

Configuration requires the corresponding Telegram permissions. Each command
changes one setting. Remove `--dry-run` only when ready to apply it.

- Titles accept 1–128 characters and descriptions accept 1–255. To clear a
  description, use `--remove --confirm`.
- Setting a username can make the chat public. Replacing or removing it can
  release the old name. Both operations require `--confirm`. Use 5–32 ASCII
  letters, digits or underscores, starting with a letter, with no repeated or
  trailing underscores. A leading `@` is optional. Telegram decides availability.
  The command does not manage collectible usernames. Other active usernames
  may still make the chat public after removal. If the result includes
  `"done":["username changed"]`, the change succeeded but refreshing the local
  cache failed. Use signed IDs or restart the daemon before relying on names.
- Only broadcast channels support post signatures. Choose `on` for author
  names, `profiles` to also link author profiles, or `off` to disable both.
  All three modes require `--confirm`.

## Statistics

```sh
clit channel stats @ClubNews
clit channel stats -1001234567891 --timeout 30s
```

Telegram controls eligibility and the reporting period. Check
`channel.can_view_stats` with `channel inspect`. Statistics may be unavailable
even to administrators. The signed-in client follows Telegram's statistics
data center redirects automatically. If it cannot reach the requested data
center, the command returns an error.

`stats.min_date` and `stats.max_date` are Unix timestamps in seconds. Each entry
in `stats.metrics` contains `current` and `previous` values.

- Broadcast results include followers and average views, shares and reactions
  per post and per story. `stats.enabled_notifications` contains Telegram's
  `part` and `total` values.
- Supergroup results include members, messages, viewers and posters.

These are aggregate results. The command omits graphs, individual posts,
user lists and rankings.

Use [the SQLite archive](stats.md) to keep daily graphs, period summaries
and recent post counters after they leave Telegram's reporting window.
