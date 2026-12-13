# Stories, calls, Stars and secret-chat requests

Each command prints one JSON result. Use `--profile NAME` to select an account.
Add `--dry-run` for offline validation without logging in, starting a daemon or
contacting Telegram. A preview cannot verify a remote ID, visibility or permissions.
The write examples below use previews.

Lists accept `--limit 1` through `--limit 100` and default to 10. Dates are Unix
seconds. For commands with `--cursor`, pass the previous result's `next_cursor`
unchanged with the same target and filters. Stop when the field is absent. Treat
results and cursors as private account data.

## Stories

```sh
clit story list @Alice --limit 5
clit story get @Alice --story-id 42
clit story pinned @Newsroom --limit 10
clit story list me
clit story archive --limit 20
clit story read @Alice --story-id 42 --dry-run
clit story hide @Alice --dry-run
clit story unhide @Alice --dry-run
clit story delete --story-id 17 --dry-run
```

`story list` returns active `stories` newest first. `story pinned` follows the
profile's order. `story archive` reads your own archive. All three accept
`--cursor`. A story ID belongs to one profile. Use `story get` with that same
profile to fetch a single `story`, especially when a list entry has
`"partial":true`. Results can include the caption, media metadata, expiry and
aggregate view counts. Browsing does not mark stories read or increment view
counts. These commands do not download media, post stories or send reactions.

`story read` marks the selected peer's stories read up to and including the
specified ID. Hiding or unhiding changes your story bar. To delete one of your
own stories, check it first with `clit story get me --story-id 17`, then replace
`--dry-run` on the deletion command with `--confirm`. Deletion always targets the
signed-in profile and accepts no chat argument. If acknowledgement fails, check
your profile before retrying.

## Calls

```sh
clit call history --limit 20
clit call history --call-missed --before 450
clit call info @Team
clit call participants @Team --call-id 9007199254740993 --limit 20
clit call subscribe @Team --call-id 9007199254740993 --dry-run
clit call unsubscribe @Team --call-id 9007199254740993 --dry-run
```

`calls` contains private call service records still available in message history.
Use the last record's `message_id` as `--before` to fetch older records. Each
record identifies the chat, direction (`out`), time and video flag. Telegram
may also provide a duration in seconds and a reason such as `missed` or `busy`.

For a group, supergroup or channel with an active or scheduled call, copy
`group_call.id` from `call info` exactly as a decimal string. Each lookup checks
the current call against that ID, so a replacement call requires a fresh lookup.
`call participants` returns visible `call_participants` and accepts `--cursor`.
Telegram can hide listeners. The participant count can exceed the visible list.

Subscribing and unsubscribing change only your start reminder for a scheduled
call. clit has no live audio/video engine. It cannot place, answer or join calls,
stream or record media, or participate in encrypted conference calls. It does
not start or end group calls, invite people or change other participants' settings.

## Telegram Stars

```sh
clit stars balance
clit stars history --limit 20
clit stars history --stars-direction inbound --limit 5
clit stars history --stars-direction inbound --cursor "$next_cursor"
```

Both commands are read-only and use the signed-in user's Stars account.
Omit `--stars-direction` for both directions. `balance` and each
`transactions[].amount` preserve Telegram's signed integer components. Read
`units` as a decimal integer string and add `nanos / 1,000,000,000` Stars.
For example, `{"units":"-2","nanos":-250000000}` means −2.25 Stars.

History includes the transaction ID, date, counterparty type, peer ID when
available and flags such as `pending`, `failed` and `refund`. Invoice payloads,
payment URLs and purchased media stay out of the result. Transfers, purchases,
refund requests, withdrawals and TON balances are outside these commands.

## Secret-chat requests

```sh
clit daemon start
clit secret requests --limit 10
```

`secret_requests` lists incoming requests observed by the current profile's
running daemon, most recently observed first. It retains up to 100 entries in
memory with just the request ID, sender ID (`from`) and date. Later lifecycle
updates remove resolved requests. A daemon restart or a global update gap clears
the cache. An empty list cannot establish whether another device has requests.

The pinned gotd v0.179.0 client exposes MTProto secret-chat lifecycle updates and
low-level RPCs. It lacks a complete device-bound secret-chat backend for key
agreement, key storage, sequence tracking, rekeying and message encryption or
decryption. clit has no server-side list of these device-local chats. It does
not initiate, accept or discard secret chats, read or send their messages, or
store key exchange data or ciphertext in the request cache. Use a Telegram
client with secret-chat support on the device that owns the chat.
