# Upgrading to clit 1.1.0

Choose the archive that matches your system. macOS uses `darwin` and Linux uses `linux`. Apple silicon and 64-bit ARM machines use `arm64`. Intel and AMD 64-bit machines use `amd64`. Compare the output of `shasum -a 256 ARCHIVE` with the matching line in the release's `SHA256SUMS`. You can also build from source with Go 1.26 or newer.

1. Let any active writes finish. Stop your old daemon for each profile with `clit --profile NAME daemon stop`. This preserves the login.
2. Replace your executable with the new `clit`. Run `clit --version` and check for `1.1.0`.
3. Check `clit --profile NAME status` and try `clit --profile NAME sandbox create @ExampleBot --dry-run` offline. The next live command starts the new daemon automatically.

Versions 1.0.x and 1.1.0 use daemon protocol v3. A running 1.0.x daemon cannot handle the new sandbox commands. If you see an incompatible daemon error, run `clit --profile NAME daemon stop` for the affected profile and retry. After a write times out, inspect the destination before retrying.

## For scripts and agents

- The new [sandbox commands](../README.md#test-a-group-with-just-one-bot) require an explicit bot username. Each live `sandbox create` creates a real group. Save its negative `chat` ID for `sandbox inspect`, `sandbox send` and `sandbox history`.
- Existing `send`, `join`, `test` and `invite` commands keep their meanings. `test send --group CHAT --topic ID` verifies the selected forum topic before sending. A missing topic stops the operation.
- Use `clit commands` for the installed catalog. Use `clit COMMAND --help` for the exact flags. Scripts should allow additional JSON fields and check both the exit code and `ok`.
- Data commands produce one JSON object. The `watch` command streams JSON Lines until interrupted or limited. A dry run always produces a single result.
- Review permissions and destinations before enabling writes. Private links, personal information, message text, and account data can be present in live output. Keep logs private.
