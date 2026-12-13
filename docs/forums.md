# Forums and topics

These commands manage Telegram supergroups. Use a public username such as `@ExampleTeam` or the signed chat ID from `clit dialogs`. Telegram checks the account's permissions. Basic groups, broadcast channels, bot forums and private chats are outside this command group.

Add `--dry-run` to any example for offline validation. A preview omits titles and search text. It cannot verify permissions, forum status or topic membership. Use `clit help forum`, `clit help topic` or `clit commands` for the full flag list.

## Enable and list topics

```sh
clit forum enable @ExampleTeam --dry-run
clit topics @ExampleTeam --limit 10
clit topics -1000000000042 --query release --limit 5
```

Remove `--dry-run` to enable the list layout for the whole supergroup. Enabling an existing forum returns an error to preserve its layout. Telegram may reject enabling topics in a linked discussion group.

Each entry in `topics` includes the topic `id` and `title`. Use `id` with `--topic`. The `last_id` field identifies the latest message. Other fields include unread counts, closed, pinned and hidden status, and icon details when available. Custom emoji IDs are decimal strings so JSON readers can preserve all digits.

To continue, pass the returned `next_cursor` as `--cursor` with the same chat and query. For example, with `jq` installed, fetch up to two pages.

```sh
page=$(clit topics @ExampleTeam --query release --limit 5)
printf '%s\n' "$page"
cursor=$(printf '%s\n' "$page" | jq -r '.next_cursor // empty')
if [ -n "$cursor" ]; then
  clit topics @ExampleTeam --query release --limit 5 --cursor "$cursor"
fi
```

Pages can be shorter than `--limit` (1–100). The cursor uses Telegram's ordering by creation date or latest activity. A changing forum can shift between pages. If Telegram omits the message or date needed to continue safely, the result has no cursor.

## Create and manage a topic

```sh
clit topic create @ExampleTeam --title "Release planning" --topic-color 6FB9F0
clit topic edit @ExampleTeam --topic 42 --title "Release notes"
clit topic edit @ExampleTeam --topic 42 --topic-icon 5368324170671202286
clit topic edit @ExampleTeam --topic 42 --topic-icon 0
clit topic pin @ExampleTeam --topic 42
clit topic unpin @ExampleTeam --topic 42
clit topic close @ExampleTeam --topic 42
clit topic reopen @ExampleTeam --topic 42
```

Use the `topic_id` returned by creation in place of `42`. The CLI checks the topic ID against the selected supergroup before each change. IDs are local to a chat, so confirm the chat as well as the number. Topic pins affect the forum list. Use `clit pin CHAT --message ID` to pin a message.

Titles must contain 1–128 characters and cannot be blank. On creation, choose a fallback icon color from `6FB9F0`, `FFD67E`, `CB86DB`, `8EEE98`, `FF93B2` or `FB6F5F`. The color cannot be edited later. Use a positive custom emoji ID that your account can use for a topic icon. On edit, `--topic-icon 0` restores the fallback. Closing or reopening is a separate operation from changing the title or icon.

## General

General always uses topic ID `1`, even after a rename. Only General can be hidden or unhidden. It can be renamed, closed and reopened. It cannot be deleted or given a custom icon.

```sh
clit topic hide @ExampleTeam --topic 1
clit topic unhide @ExampleTeam --topic 1
clit topic reopen @ExampleTeam --topic 1
```

Visibility and closure are separate settings. Check the `closed` field after unhiding General and reopen it if needed.

## Destructive actions

**Deleting a topic removes its history for everyone.** Disabling a forum changes the entire supergroup. Both commands require `--confirm` to execute. Preview them first and check the target. Replace `--dry-run` with `--confirm` only when ready.

```sh
clit topic delete @ExampleTeam --topic 42 --dry-run
clit forum disable @ExampleTeam --dry-run
```

A write can take effect even if the command times out or cannot confirm the result. Large deletions can span multiple requests and stop at the timeout or after 100 batches. Inspect `clit topics CHAT` or `clit resolve CHAT` before retrying, especially after an unconfirmed creation or a partial deletion.
