# Account, privacy and logout

Select the profile with `--profile NAME` or `CLIT_PROFILE`. The default is `default`. Check `clit --profile qa status` before making changes. All commands below support `--dry-run` without opening a session, creating files or contacting Telegram. All writes require `--confirm` to execute.

## Profile

```sh
clit --profile qa account show
clit --profile qa account update --account-first-name Alex --account-last-name Lee --about 'Working on clit' --dry-run
clit --profile qa account update --about 'Working on clit' --confirm
clit --profile qa account update --account-clear-last-name --account-clear-about --confirm
clit --profile qa account username --username alex_example --dry-run
clit --profile qa account username --remove --dry-run
```

`account show` fetches your current first name, last name, username and bio in `account`. Edits return the updated identity in `peer`. Omitted fields stay unchanged. Use the clear flags to remove a last name or bio. First names cannot be cleared. Each name accepts 1–64 characters. The CLI accepts up to 140 characters for the bio. Telegram may enforce a lower limit.

Changing the username is a separate operation. Supply a name with an optional leading `@`, 5–32 ASCII letters, digits or underscores, starting with a letter and ending with a letter or digit. Availability is checked by Telegram. Changing or removing a username can release it to someone else. Collectible usernames are outside the scope of this command.

Previews omit the new profile text and username. Command arguments may still appear in shell history. Keep profile output private.

## Privacy

```sh
clit --profile qa privacy get --privacy-key phone-number
clit --profile qa privacy set --privacy-key phone-number --privacy-rule contacts --dry-run
clit --profile qa privacy set --privacy-key phone-number --privacy-rule contacts --confirm
clit --profile qa privacy get --privacy-key phone-number
```

**A confirmed set replaces all rules for that key, including existing exceptions.** Inspect the current rules first. The three replacement choices are `everyone`, `contacts` and `nobody`. Use a Telegram client to maintain individual exceptions. Telegram determines which combinations and account tiers are eligible.

`privacy.rules` preserves Telegram's order. Each rule has a `type` and may include `user_ids` or `chat_ids`. Chat participant exceptions use Telegram's raw group or supergroup numbers. Do not pass these unsigned chat numbers directly as CLI chat targets. The result excludes phone numbers, access hashes and unrelated users or chats.

| Setting | `--privacy-key` |
| --- | --- |
| Last seen and online | `last-seen` |
| Group invitations | `invites` |
| Calls and peer-to-peer calls | `calls`, `calls-p2p` |
| Links from forwarded messages | `forwards` |
| Profile photo, bio, birthday and music | `profile-photo`, `about`, `birthday`, `saved-music` |
| Phone number visibility and discovery | `phone-number`, `added-by-phone` |
| Voice messages | `voice-messages` |
| Automatic gift display | `gifts-auto-save` |
| Exemptions from paid messages | `no-paid-messages` |

## Blocked users

```sh
clit --profile qa account blocked --offset 0 --limit 20
clit --profile qa account block @Alice --dry-run
clit --profile qa account unblock 123456789 --confirm
```

Block and unblock accept another user or bot by username or positive ID. They act on the main blocklist. Story-only restrictions and chat bans are separate. The list returns users in `peers`. Telegram may omit details for deleted users. `--limit` defaults to 10 and accepts 1–100. The offset counts Telegram entries, including any non-user entries omitted from the output. Load the relevant page before unblocking by ID if the daemon has yet to resolve the user.

## Logout

```sh
clit --profile qa logout --dry-run
clit --profile qa logout --confirm
clit --profile qa status
```

Logout revokes the selected Telegram session. Other profiles and devices keep their sessions. Use `daemon stop` to disconnect while keeping a login.

A running daemon rejects logout while another active operation holds the profile. After revocation it stops, ending passive listeners. If the daemon is stopped, the CLI checks the saved session under the same exclusive lock. No interactive sign-in is attempted.

Check `logout.profile`, `logout.remote` and `logout.local_cleared` in the JSON result.

| Remote result | Meaning |
| --- | --- |
| `revoked` | Telegram acknowledged logout. |
| `already_unauthorized` | The session was already expired, revoked or unauthorized. |
| `session_missing` | The session file was missing or empty. Only local cleanup was possible. Check Telegram **Settings → Devices** for a remaining session. |
| `unconfirmed` | Revocation could not be verified. The CLI retains the login for inspection or retry. |

Cleanup removes the daemon socket and three files in the selected profile, `session.json`, `updates.json` and `account.json`, including its saved app credentials. The directory, lock and unrelated files remain. Keep the directory private (0700) and its files private (0600). Logout refuses linked or exposed state files, malformed sessions and mismatched accounts. If the reply is lost or cleanup fails, check `status` and Telegram **Settings → Devices** before retrying. You will need to sign in again after cleanup.
