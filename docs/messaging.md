# Messaging with clit

Use `me` for Saved Messages, a username such as `@ExampleTeam`, or a signed chat ID. Run `clit commands` for the JSON catalog or `clit scheduled --help` for one command group. All examples below use `--dry-run` to validate offline. Remove it only when you intend to act on the selected account and chat.

A preview omits text, links in the text, and file paths. It checks syntax and limits without opening an upload or contacting Telegram. Chat permissions, message ownership, topics and the kind of message being edited are checked only during execution.

## Send later

```sh
when=$(( $(date +%s) + 3600 ))
clit send me --text 'Check the build' --schedule "$when" --dry-run
clit reply @ExampleTeam --message 501 --topic 123 --text '**Ready**' --format markdown --schedule "$when" --dry-run
clit send me --file ./report.pdf --text '<b>Report</b>' --format html --schedule "$when" --dry-run
clit scheduled list me --limit 20 --dry-run
clit scheduled send-now me --message 17 --dry-run
clit scheduled cancel me --message 18 --confirm --dry-run
```

- Supply Unix seconds or a whole-second RFC3339 timestamp with a zone, such as `2027-01-20T09:30:00+03:00`. Choose a time 30 seconds to 365 days ahead. Allow extra time for uploads and keep the system clock accurate. The daemon checks the time again just before submitting the post.
- Telegram holds the queue. A successful scheduled send returns `scheduled_id` and `schedule_date` (Unix seconds). For replies, `message_id` identifies the original message. The CLI checks that the original belongs to the chat and any selected topic.
- Use the queued ID from `scheduled_id` or `scheduled list` in the same chat. The list returns `messages` with `id` and `date` in Telegram's order. The limit applies locally, defaults to 10 and accepts 1–100. Ordinary history IDs belong to a separate namespace.
- `scheduled send-now` delivers immediately and returns the live ID in `sent` when confirmed. `scheduled cancel` requires `--confirm`. Both check the selected queued message first.
- clit never retries a failed schedule as an immediate send. A timeout, clock skew or ambiguous acknowledgement may leave delivery uncertain. Check both the queue and history before retrying. Telegram can reject a schedule based on chat permissions or queue limits. Repeating schedules and delivery when a user comes online are unsupported.

## Format text and captions

```sh
clit send me --format markdown --text '**Build** is _ready_ 🚀' --dry-run
clit reply @ExampleTeam --message 501 --format html --text '<b>See</b> <a href="https://example.org">details</a>' --dry-run
clit edit me --message 502 --format html --text '<i>Updated caption</i>' --dry-run
printf '%s' '**Weekly report**' | clit send me --file ./report.pdf --stdin --format markdown --dry-run
```

The default `--format plain` keeps markup literal. Choose `--text` or `--stdin`. An edit replaces the entire text or caption and its formatting.

- `markdown` uses gotd's CommonMark subset, including **bold** (`**bold**`), italic (`*italic*`), strikethrough (`~~old~~`), spoilers (`||hidden||`), inline and fenced code, block quotes and `[label](https://example.org)`. Unmatched delimiters can remain literal.
- `html` accepts balanced lowercase `b`, `strong`, `i`, `em`, `u`, `ins`, `s`, `strike`, `del`, `tg-spoiler`, `blockquote`, `pre`, `code` and `a` tags. Only `a` takes an attribute, a quoted `href`. Escape literal `&`, `<` and `>` as `&amp;`, `&lt;` and `&gt;`.
- Use absolute HTTP or HTTPS links without credentials. Special Telegram links for inline mentions, custom emoji and timestamps are unsupported. Telegram controls which entity combinations it accepts.
- The source and rendered message each allow up to 4096 characters and the rendered text allows up to 100 formatting entities. A file caption allows 1024 rendered characters and cannot use `--no-preview`. A dry run of `edit` cannot determine whether the target has a caption.

## Manage a chat draft

```sh
clit draft get @ExampleTeam --dry-run
clit draft set @ExampleTeam --text '**Review** the plan' --format markdown --no-preview --dry-run
printf '%s' 'A new note' | clit draft set me --stdin --dry-run
clit draft clear @ExampleTeam --confirm --dry-run
```

`draft get` returns `draft.present` and, when available, plain text, the update date, preview preference, a same-chat reply ID and a media indicator. The response omits raw entities and attachments. `draft set` replaces the selected chat's entire draft with non-empty text, including any previous media or reply context. To remove the draft, use `draft clear --confirm`. These commands address the chat draft only. Topic-specific drafts and media uploads to drafts are unsupported.

## Forward or delete selected messages

```sh
clit bulk forward @ExampleTeam --messages 501,503,507 --to me --silent --dry-run
clit bulk forward me --messages 12,15 --to @ExampleTeam --topic 123 --dry-run
clit bulk delete me --messages 12,15 --confirm --dry-run
clit bulk delete @ExampleTeam --messages 501,503 --revoke --confirm --dry-run
```

Supply 1–20 distinct positive decimal IDs separated by commas without spaces. Ranges, wildcards and repeated flags are rejected. Forwarding uses the destination topic. Deletion requires `--confirm`. Use `--revoke` to delete for everyone, which is required in channels and supergroups.

clit checks every source ID against the chat before the first write. It then processes one message at a time in the given order and stops at the first failure. Albums can be split. For larger selections consider `--timeout 1m` (maximum 5 minutes).

The JSON `bulk` array records each attempted action with `message_id`, `ok` and any acknowledged forward ID in `sent`. A failure returns a nonzero exit code, `step`, `error` and the current `message_id` when available. Earlier writes remain in effect. A failed item can have an uncertain outcome. Inspect the chats before retrying individual IDs.
