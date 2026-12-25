# Archive channel statistics in SQLite

Build with `blood build -o bin/clit` and use the resulting binary. Stop a previous version of the daemon with `clit daemon stop` before using the new collector. Use the same `--profile NAME` and optional `--db PATH` for related commands.

## Choose channels

```sh
clit stats track @ClubNews
clit stats track @ClubEvents --archive content
clit stats track @ClubPhotos --archive full
clit stats list
clit stats serve --interval 1h --timeout 2m
```

`stats track` resolves a broadcast channel using your signed-in account. It saves the signed channel ID and a local username for lookup. The collector always uses the ID, even if the name changes hands. You can also use a signed ID directly. Only channels you explicitly track enter the list. Tracking never joins a channel, marks messages read or starts a service. A running collector picks up additions automatically.

| Mode | What the archive keeps |
| --- | --- |
| `stats` (default) | Subscriber observations, post IDs, timestamps, album IDs, views, forwards, comment counts and reactions by type when available |
| `content` | All of `stats` plus text or caption, links, media metadata, observed revisions and deletion markers |
| `full` | All of `content` plus available photo and document files, including videos, audio and stickers |

Public and other readable broadcast channels use ordinary Telegram history. When `channel.can_view_stats` is true the collector also saves Telegram's detailed admin report, including available daily series and recent story counters. A missing counter stays unknown. Historical posts yield their totals at observation time. First-day views and past subscriber counts require observations from those dates or another source.

### Change the list while serving

Run these in another terminal. They work offline against the same SQLite archive.

```sh
clit stats update @ClubEvents --archive full
clit stats update @ClubPhotos --archive stats
clit stats untrack @ClubNews
clit stats list
clit stats status
```

Use the saved username or signed ID from `stats list`. Repeating `track` with the same mode is safe. Changing modes requires `update`. Upgrading starts another pass over older accessible history for the newly selected data. Leaving `full` or untracking clears pending transfers for that channel. If settings change during a poll, the stale results are discarded. Previously saved statistics, post versions and completed files remain available. `stats status` includes those archives after untracking.

## Backfill and recovery

After tracking a channel, choose one foreground command for the archive. To catch up one channel and exit, run

```sh
clit stats backfill @ClubPhotos --interval 1h
```

To keep polling every tracked channel while backfilling only the selected channel at an accelerated pace, run

```sh
clit stats serve --backfill @ClubPhotos --interval 1h
```

This form continues serving the list after the backfill completes. Stop any previous collector on the same database before starting either command. Use the same profile and `--db PATH` as when tracking the channel. The selection uses the saved channel ID and its existing archive mode. A backfill cannot enroll a channel or enable media downloads.

The worker takes a current snapshot at startup and polls statistics hourly by default. `--interval` controls those polls. Between polls the worker closes gaps, walks older pages of up to 100 messages and processes queued media. It checks for due polls between requests. A slow request or a Telegram flood wait can delay a poll. History pages save the counters visible at collection time. Only regular polls request subscriber counts and admin graphs.

Both commands stream JSON Lines. A backfill emits `page` events as history advances, `stats media` events with the current file's cumulative `bytes` and `file_size`, and a `complete` event when the history and download queue are finished. Check `clit stats status` offline for `progress` by tracked channel. `history_complete` indicates that the older history cursor reached the beginning. `pending_files` includes delayed retries. `saved_bytes` includes completed files and checkpointed ranges. `total_bytes` covers only files discovered so far.

Stop with Ctrl-C or SIGTERM and rerun the same command to resume. Each history page commits its cursor, posts and queued media together. Files over 2 MiB use private staging files and 2 MiB ranges. Each range gets a fresh Telegram file reference and permission check. The worker syncs the bytes to disk before recording progress in SQLite. An interruption can cost the current range. Removing a staging file restarts just that transfer. Leaving `full` or untracking discards pending ranges and keeps completed files.

The request timeout for `stats backfill`, `stats serve` and `stats collect` defaults to two minutes. It applies to each range, so a file can take hours to finish. Use `--timeout 5m` on a slow connection. After three failures at the same offset, the standalone backfill exits with an error and leaves the transfer queued. Telegram flood waits pause the worker and do not count toward that limit. The continuous service keeps retrying.

## Regular collection

- `stats serve` runs one foreground collector per archive, prints JSON Lines and opens no network listener. It polls the list on startup and then each channel hourly by default. Change the interval with `--interval 30m` or `--interval 6h`. With an empty list it waits for additions. The list is checked between rounds and at most five seconds apart when idle.
- Each poll reads up to 100 recent messages. Without accelerated backfill, subsequent polls also walk one older history page at a time. If posts arrived faster than one page between polls, a separate cursor fills that gap one page per poll. Progress is saved with each committed snapshot. This also applies after a restart.
- For `content` and `full`, the collector revisits up to 100 previously observed IDs per poll. An explicit empty message returned for a known ID is recorded as a deletion at the time of detection. Falling outside a history page never counts as a deletion. Visibility changes can affect what Telegram returns. Intermediate edits and posts deleted between polls may never be observed.
- Downloads are queued in SQLite and run between polling rounds. Protected, expiring and unsupported attachments are skipped. A failed transfer remains queued for retry.
- Per-channel retries start at one minute and back off independently. Telegram flood waits pause the shared collector. Other clit commands can run between requests. Stop the collector with Ctrl-C or SIGTERM. Stop it before logging out or upgrading.
- `clit stats collect @ClubNews` performs one direct poll using the saved mode and processes due downloads for that channel. An untracked chat gets a single statistics snapshot and stays untracked. `clit stats serve @ClubNews` runs the explicit single-chat form with a default interval of 24 hours. Admin reports for supergroups remain available through the explicit forms.
- `--dry-run` previews a command without signing in or opening the archive. No system service is installed. For continuous collection you can run the foreground command under a service manager.

For example, a Linux user service can run the following unit. Adjust the binary path and profile first.

```ini
[Unit]
Description=Archive Telegram channel statistics

[Service]
ExecStart=%h/.local/bin/clit --profile default stats serve --interval 1h --timeout 2m
Restart=on-failure
RestartSec=60
UMask=0077

[Install]
WantedBy=default.target
```

## Storage

The default archive is `$CLIT_HOME/PROFILE/stats.sqlite`, normally `~/.clit/default/stats.sqlite`. A custom path's parent directory must exist. Different profiles have separate default archives. If you reuse a custom archive across profiles, the tracking list and data belong to that shared file.

The first write upgrades a version 1 or 2 archive to version 3 in place. Existing statistics, TGStat imports, tracking settings, cursors and media paths are retained. Version 1 archives start with an empty tracking list. Older builds cannot open the upgraded schema. `stats list` and `stats status` read older archives without upgrading them.

Keep the directory private. The SQLite file uses mode 0600 and the media directory uses 0700. Both are unencrypted and survive logout. Files live under `<database path>.media/<signed chat ID>/`. The archive uses generated names and keeps the original filename in post metadata. Full archives can consume substantial disk space. Back up the media directory alongside a consistent SQLite backup. The database uses write-ahead logging.

| Table | Contents |
| --- | --- |
| `tracked_channels` | Active subscriptions, modes and history cursors |
| `channel_samples` | Subscriber count and admin statistics availability at observation time |
| `daily_stats` | Numeric graph series by chat, source and day, including optional TGStat data |
| `period_stats` | Current and previous Telegram reporting period figures |
| `posts` | Publication time, album ID, last check and observed deletion time |
| `post_stats` | Timestamped message and story counters |
| `post_versions` | Observed content revisions, links and media metadata |
| `media_files` | Transfer queue, staging tokens, synced byte counts and completed paths relative to the media directory. A pending transfer has a null path |
| `discarded_parts` | Staging files awaiting cleanup after a checkpoint is retired |

Observation timestamps use Unix seconds. Telegram chart dates use UTC. TGStat rows retain the provider's date labels. Overlapping graph samples refresh existing dates while older dates remain. Missing days stay missing. The collector keeps Telegram graph tokens, session credentials and participant lists out of this archive.

Inspect recent subscriber observations and completed downloads with the SQLite shell.

```sh
sqlite3 -readonly ~/.clit/default/stats.sqlite "
  SELECT chat_id, datetime(saved_at, 'unixepoch'), subscribers
  FROM channel_samples ORDER BY saved_at DESC LIMIT 10;
  SELECT chat_id, post_id, size, path FROM media_files
  WHERE path IS NOT NULL LIMIT 10;"
```

## Optional TGStat imports

Telegram collection works independently. Only a live import contacts TGStat. Historical coverage depends on when TGStat tracked the channel and the limits of your API subscription. See TGStat's [subscriber counts](https://api.tgstat.ru/docs/ru/channels/subscribers.html) and [daily views](https://api.tgstat.ru/docs/ru/channels/views.html).

Set `TGSTAT_TOKEN` in the importing process environment using your secret manager. Keep it out of command arguments and logs. A live import uses one [channel lookup](https://api.tgstat.ru/docs/ru/channels/get.html) and one request per selected metric. Check the returned signed `chat` ID against the Telegram archive. The default `--metric both` imports both series atomically. Select `subscribers` or `views` to request only one. The start and end dates are inclusive, sent as UTC day boundaries.

```sh
clit stats import-tgstat @ClubNews --start-date 2025-01-01 --end-date 2025-12-31
clit stats import-tgstat @ClubNews --metric subscribers --start-date 2024-01-01 --end-date 2024-12-31
```

For an offline import, use a saved `group=day` JSON response from either endpoint, up to 8 MiB. The response has no channel identifier, so supply the correct signed Telegram ID. File mode infers the metric and never needs a token.

```json
{"status":"ok","response":[{"period":"2025-01-01","participants_count":42}]}
```

```sh
clit stats import-tgstat -1001234567890 --file ./subscribers.json
clit stats status
```

Repeated imports refresh the same TGStat dates. The rows use `source = 'tgstat'` and graphs `subscribers` or `views`. Telegram observations remain separate because the two providers can count activity differently.
