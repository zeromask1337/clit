# Upgrading clit

Choose the archive that matches your system. macOS uses `darwin` and Linux uses `linux`. Apple silicon and 64-bit ARM machines use `arm64`. Intel and AMD 64-bit machines use `amd64`. Compare the output of `shasum -a 256 ARCHIVE` with the matching line in the release's `SHA256SUMS`. You can also build from source with Go 1.26 or newer.

1. Let any active writes finish. Stop your old daemon for each profile with `clit --profile NAME daemon stop`. This preserves the login.
2. Replace your executable with the new `clit`. Run `clit --version` and check that it matches the release you installed.
3. Check `clit --profile NAME status` and try `clit --profile NAME send me --text check --dry-run` offline. The next live command starts the new daemon automatically.

If you see an incompatible daemon error after upgrading from 0.x, use `daemon stop` with the affected profile and retry. After a write times out, inspect the destination before retrying.

## For scripts and agents

- Existing `send`, `join`, `test` and `invite` commands keep their meanings. `test send --group CHAT --topic ID` now verifies the selected forum topic before sending. A missing topic stops the operation.
- Use `clit commands` for the installed catalog. Use `clit COMMAND --help` for the exact flags. Scripts should allow additional JSON fields and check both the exit code and `ok`.
- Data commands produce one JSON object. The new `watch` command streams JSON Lines until interrupted or limited. A dry run always produces a single result.
- Review permissions and destinations before enabling writes. Private links, personal information, message text, and account data can be present in live output. Keep logs private.
