# Archive channel statistics in SQLite

Build the current source with `go build -o bin/clit .`. If an older daemon is running, stop it with `clit daemon stop` for the selected profile before the first collection. Use `--profile NAME` throughout for a non-default account.

## Collect from Telegram

Sign in with a Telegram account that can view channel statistics. Check `channel.can_view_stats` with `clit channel inspect @ClubNews`.

```sh
clit stats collect @ClubNews --timeout 30s
clit stats status
clit stats serve -1001234567890 --interval 24h --timeout 30s
```

Replace the example ID with the signed `chat` from your first collection. A public username works too. After the first successful collection, the running service uses the signed ID even if the username moves to another channel.

- `stats collect` performs one read and exits. Check the exit code and `ok`.
- `stats serve` collects immediately, then waits for the interval after each successful collection. The default is 24 hours. Durations such as `6h` and `30m` work. The timeout applies to each Telegram read. Other profile commands can run between reads.
- The service prints one JSON line per attempt. An error line includes `ok: false` and `next_in`. Retries start at one minute, double up to the shorter of one hour or the polling interval (at least a minute), and respect Telegram's longer rate limits. A successful poll restores the normal schedule.
- Stop the foreground process with Ctrl-C or SIGTERM. It uses the regular clit daemon and opens no network listener. Stopping the collector leaves the shared daemon available. Stop the collector before logging out or upgrading.
- `stats status` reads SQLite offline. It reports the first and last available day across all graphs for each chat and source. Individual series can have different ranges and missing days.
- Add `--dry-run` to a collection or import to validate its arguments without opening files, signing in or contacting either service.

For continuous operation, run one foreground process per chat under your service manager. For example, a Linux user service can run the following unit. Adjust the binary path, profile and signed ID first.

```ini
[Unit]
Description=Archive Telegram channel statistics

[Service]
ExecStart=%h/.local/bin/clit --profile default stats serve -1001234567890 --interval 24h --timeout 45s
Restart=on-failure
RestartSec=60
UMask=0077

[Install]
WantedBy=default.target
```

## What gets saved

The default archive is `$CLIT_HOME/PROFILE/stats.sqlite`, normally `~/.clit/default/stats.sqlite`. To choose another location, pass `--db PATH` on each command. The parent directory must exist for custom paths. New databases use mode 0600. Keep the directory private. The database is unencrypted and survives logout. Different profiles have separate default files. An explicit shared file groups data by signed chat ID and source.

Each collection commits as one transaction. The first collection loads the daily points Telegram still provides. Later collections refresh overlapping points and retain older dates. A restart can fill a gap while the dates remain available. No missing day is filled with a synthetic zero. Graphs Telegram reports as unavailable appear in `unavailable`.

| Table | Contents | Identity |
| --- | --- | --- |
| `daily_stats` | Numeric series including growth, interactions, sources and reactions, plus optional TGStat data | Chat, source, graph, series, day |
| `period_stats` | Current and previous Telegram reporting-period figures. Notification part and total have a null previous value | Chat, period start, period end, metric |
| `post_stats` | Cumulative views, forwards and reactions for each recent message or story returned by Telegram | Chat, kind, post ID, observation second |

Telegram chart dates use UTC. TGStat rows keep the date labels returned by TGStat. `saved_at`, `period_start`, `period_end` and `last_saved` are Unix seconds. A post's `saved_at` is the observation time. An increase between samples can be measured only while the post appears in Telegram's recent list. The collector skips hour-of-day and weekday histograms and retains no message bodies, user rankings, login data or graph tokens.

Inspect the most recent follower counts with the SQLite shell. The collector itself includes SQLite.

```sh
sqlite3 -readonly ~/.clit/default/stats.sqlite "
  SELECT day, series, value
  FROM daily_stats
  WHERE chat_id = -1001234567890 AND source = 'telegram' AND graph = 'growth'
  ORDER BY day DESC LIMIT 10"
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
