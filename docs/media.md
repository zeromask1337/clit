# Native media and polls

Use `clit media` for photos, voice notes and photo albums. Use `clit poll` to create a poll, inspect its answers, vote or close it. These commands act as the signed-in user. Start with `--dry-run` and check the destination before sending.

## Photos, voice notes and albums

```sh
clit media photo me --file ./sunrise.jpg --text 'Day one' --dry-run
printf '%s' 'A quick update' | clit media voice @ExampleUser --file ./note.ogg --stdin --silent --dry-run
clit media album @ExampleTeam --topic 7 --file ./before.jpg --file ./after.png \
  --text 'Before and after' --timeout 2m --dry-run
clit media photo @ExampleTeam --reply-to 81 --file ./answer.png --media-spoiler --dry-run
```

- **Photos** accept JPEG and PNG files up to 10 MiB each. Width plus height may be at most 10,000 pixels, with an aspect ratio up to 20:1 in either direction. Telegram can recompress photos. Use `clit send me --file ./original.png` to send a document.
- **Voice notes** accept a single mono or stereo Ogg Opus stream up to 50 MiB and 24 hours. clit verifies page checksums and calculates duration in whole seconds, rounded up. It sends a native voice note without transcoding, decoding the audio or generating a waveform. Convert other formats to Ogg Opus first.
- **Albums** take 2–10 photos. Repeat `--file` in display order. All files are checked before any upload. The caption goes on the first photo. `--media-spoiler` hides every photo until opened. Mixed media albums and per-item captions are unsupported.

Use a nonempty regular file for each upload. Relative paths start at the calling directory. Files are held in memory during validation. A caption is optional and can contain up to 1,024 characters. Use `--text` or `--stdin` for literal text. Standard input preserves newlines and takes no file bytes.

A single successful send returns the new message ID in `sent`. An album returns `sent_ids` in file order. If Telegram omits a mapping, clit reports an uncertain result. **Inspect the chat before retrying** after a timeout, lost response or unclear acknowledgement.

## Create and inspect a poll

```sh
clit poll create @ExampleTeam --topic 7 --text 'Which days work?' \
  --poll-answer Monday --poll-answer Tuesday --poll-answer 'Friday, after lunch' \
  --poll-multiple --dry-run

printf '%s' 'Attend in person?' | clit poll create @ExampleTeam --stdin \
  --poll-answer Yes --poll-answer No --poll-public --dry-run
```

Questions take 1–300 characters. Repeat `--poll-answer` for 2–12 distinct answers of 1–100 characters each. Each flag holds a single literal answer, including any commas. Blank answers and duplicates after trimming surrounding whitespace are rejected.

Polls default to anonymous, single-choice voting. `--poll-multiple` allows multiple selections. **`--poll-public` makes voter identities visible** in Telegram. Creation supports regular text polls only. Telegram controls permissions and may impose additional limits.

Use the returned `sent` ID as `--message` in the same chat. For example, to inspect poll message 35 and then preview a vote for answers 1 and 3, run

```sh
clit poll results @ExampleTeam --topic 7 --message 35
clit poll vote @ExampleTeam --topic 7 --message 35 --poll-choice 1,3 --dry-run
```

The `poll` object includes the question, `closed`, `public_voters`, `multiple_choice` and numbered `answers`. Each answer has a one-based `index`, its text and any visible `voters` count. `chosen` and `correct` appear when true. A missing count means Telegram did not supply it. An explicit zero means zero. `total_voters` counts people when available. Voter lists, internal answer tokens and access hashes stay out of JSON.

Use the answer numbers from `poll results`. Repeat `--poll-choice` or separate numbers with commas. A vote submits the full selection. Check `public_voters`, `quiz` and `revoting_disabled` first, since votes may be public or final. clit refuses duplicate choices, out-of-range numbers, multiple selections on a single-choice poll, and votes on closed, shuffled or open-answer polls. Answer positions can change when `shuffle_answers` or `open_answers` is true. Inspection supports up to 100 answers.

## Stop a poll

```sh
clit poll stop @ExampleTeam --topic 7 --message 35 --dry-run
clit poll stop @ExampleTeam --topic 7 --message 35 --confirm
```

**Stopping a poll is permanent.** The second command executes the change if Telegram grants permission. Vote and stop results identify `chat` and `message_id`. Run `poll results` again to see the current state.

## Routing and offline checks

All commands accept a username, signed chat ID or `me`, and support `--chat`, `--profile`, `--timeout` and `--debug`. Media sends and poll creation accept `--silent` and `--reply-to ID`. A reply follows its target's topic. Supply `--topic ID` to require a specific forum topic. Existing poll commands verify the message belongs to the selected chat and, when specified, topic.

`--dry-run` validates syntax and limits on text, paths and selections offline. It leaves files unopened and omits paths, captions, questions and answer text from the preview. File contents, destinations, topics, message IDs, poll state and permissions require execution. Use `clit media --help`, `clit poll --help` or `clit commands` for the flag catalog.
