# Groups and invitations

Use `clit resolve CHAT` to check the destination and signed ID. Group commands accept basic groups and supergroups. Invite management also works with broadcast channels. Telegram decides which participants you can see and which changes your account may make.

The moderation, admin, invite management and join decision examples below use `--dry-run` for offline validation. **Replace `--dry-run` with `--confirm` to execute a change.** Verify the chat, user and permissions first. A dry run cannot resolve usernames, check the chat type or verify your privileges. After a timeout, check the current state before retrying.

## Inspect membership

```sh
clit group member @ExampleTeam --user me
clit group member @ExampleTeam --user @ExampleUser
clit group members @ExampleTeam --group-filter admins --limit 20
clit group members @ExampleTeam --group-filter restricted --query Alex
clit group members @ExampleTeam --group-filter banned --offset 10
```

- `group member` returns a `member` object. Check `present` separately from `role`. A restricted user can leave. Roles include `creator`, `admin`, `member`, `restricted`, `banned`, `left` and `absent`. When available, the result includes `admin_rights`, individual `restrictions`, `until` and `rank`.
- `group members` returns a `members` array. Use `--group-filter recent` (default), `admins`, `bots`, `restricted` or `banned`. The last two require a supergroup. Search with `--query` on recent, restricted or banned pages. Use `--offset` to skip entries and `--limit` to request 1–100 results (default 10). These commands handle users and bots. A channel posting as itself is outside their scope.
- To invite a user or bot, the existing `clit group add CHAT --user @ExampleUser` checks and verifies membership. It executes without `--confirm`. Add `--dry-run` to preview it.

## Remove, ban and restrict

```sh
clit group remove -12345 --user @ExampleUser --dry-run
clit group ban @ExampleTeam --user 12345 --until "$(( $(date +%s) + 3600 ))" --dry-run
clit group unban @ExampleTeam --user 12345 --dry-run
clit group restrict @ExampleTeam --user 12345 --rights send_media,send_polls --dry-run
clit group unrestrict @ExampleTeam --user 12345 --dry-run
```

`group remove` removes one basic group member and keeps message history. In a supergroup, use a timed ban to remove someone temporarily. Unbanning permits rejoining and does not add the user back. Unrestricting clears individual restrictions while group defaults still apply. The CLI checks the current role before changing it. It refuses to moderate the owner, yourself or a current admin. Revoke admin rights first if appropriate.

**Omitting `--until` makes a ban or restriction indefinite.** Supply an absolute Unix timestamp in seconds, up to 2147483647. Temporary bans and restrictions must last longer than 30 seconds plus the operation timeout and no longer than 365 days. This avoids Telegram interpreting a short or far-future expiry as permanent.

`group restrict --rights` replaces the user's individual **denied** permissions. Choose a comma-separated list without spaces or duplicates. The supported names are

- `send_messages`, `send_plain`, `send_media`, `send_photos`, `send_videos`, `send_roundvideos`, `send_audios`, `send_voices`, `send_docs`
- `send_stickers`, `send_gifs`, `send_games`, `send_inline`, `embed_links`, `send_polls`, `send_reactions`
- `change_info`, `invite_users`, `pin_messages`, `manage_topics` (forums only)

## Grant and revoke admin rights

```sh
clit group admin grant @ExampleTeam --user @Moderator --rights delete_messages,pin_messages --dry-run
clit group admin revoke @ExampleTeam --user @Moderator --dry-run
clit group admin grant -12345 --user @Moderator --rights basic_admin --dry-run
```

A grant **replaces the full admin permission set** of an existing member. Inspect the member first and include every right to retain. The CLI leaves the rank unchanged. Telegram may give every admin baseline capabilities such as access to the admin log.

Supergroups accept `change_info`, `delete_messages`, `ban_users`, `invite_users`, `pin_messages`, `manage_call`, `manage_topics` (forums only) and `add_admins`. Select `add_admins` only if you intend to let this user appoint other admins. There is no wildcard or default grant. A basic group has a single full admin switch. It requires `--rights basic_admin` alone. Revocation removes the admin role and keeps the membership.

## Manage private links

```sh
clit invite create @ExampleTeam --title Guests --invite-limit 10 --dry-run
clit invite create @ExampleTeam --title Applicants --invite-approval on --dry-run
clit invite list @ExampleTeam --limit 20
clit invite list @ExampleTeam --invite-revoked
clit invite edit @ExampleTeam --invite-link "$LINK" --title Visitors --dry-run
clit invite revoke @ExampleTeam --invite-link "$LINK" --dry-run
```

**Successful create, edit and list results contain private URLs.** Keep `invite_link.link`, `invite_links`, link-page cursors and shell arguments out of logs. Set `LINK` privately to a URL from your result. Links and titles are omitted from dry runs. A revoked permanent link may be replaced automatically. In that case the result sets `replaced` and you can retrieve the new link with `invite list`.

- `invite list` shows your own exported links. For another page pass the returned `next_cursor` to `--cursor` with the same filters. An invite-list cursor contains the last private URL.
- `--title` accepts 1–32 characters. `--until` sets an absolute expiry in Unix seconds beyond the operation timeout. A new link has no requested expiry or use limit by default.
- `--invite-limit` accepts 1–99999 uses. A link requiring approval cannot have a usage limit. Set `--invite-approval on` or `--invite-approval off` explicitly to change approval.
- `invite edit` changes only supplied settings. Clearing a label, expiry or usage limit, creating paid links and bulk revocation are unsupported. Telegram can reject changes to permanent links.

## Review join requests

```sh
clit invite requests @ExampleTeam --limit 10
clit invite requests @ExampleTeam --invite-link "$LINK"
clit invite requests @ExampleTeam --query Alex
clit invite approve @ExampleTeam --user 12345 --dry-run
clit invite decline @ExampleTeam --user 67890 --dry-run
```

Use either a link or a search query. The `join_requests` array includes the requester and request date. Page with `--cursor` and the same filters. Use the returned `peer.id` for a decision on one pending request in that chat. A cold daemon may need another listing to resolve a user ID. No command approves or dismisses all requests.
