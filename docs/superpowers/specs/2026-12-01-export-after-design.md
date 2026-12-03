# `tdl chat export --after`: design

Tracking: #11

Status: approved by the owner, 2026-12-01; the part marked **(call)** ratified by the owner, 2026-12-03

## Use case

The owner downloads large chats over many runs, and moves or deletes the files. Later they want only what came after an existing list, whether or not that list was finished. Older gaps are not part of it: they are reached through the old list itself.

```
tdl chat export -c CHAT --after old.json -o new.json
tdl dl -f new.json
```

## Behaviour

- `--after FILE`, repeatable. Exports only messages whose ID is higher than the highest message ID in all the files together.
- A file with no messages is accepted, as long as another has some. So `--after old.json --after new.json` works when nothing was new last time.
- Every message object in a file counts, media or not, if its `type` is `message` and its ID is positive. A message ID that is missing, or isn't a whole number within 32 bits, is an error, not skipped. Exports from Telegram Desktop work too, made with "Export chat history" for that one chat.
- In private chats and basic groups, Telegram numbers messages per account, so a list must come from the same account. Channels and supergroups number them per chat. The docs say so.
- Changing `--topic`, `--reply`, `-f`, `--all` or the range between rounds can leave gaps below the next cutoff. The docs say so.
- It combines with `-T`, `-i`, `--topic`, `--reply`, `-f` and `--all`: a message must pass all of them. The export stops at the first message that isn't newer, because messages come newest first.
- Nothing new: the export is written with no messages, tdl says so, and exits successfully.
- The files are only read. The old list, its resume list and its downloads aren't touched.

It is an error, before the output file is touched, if:

- a file can't be read, isn't valid JSON, has no chat ID, or has no `messages` array;
- a `message` in a file has a missing ID, or one that isn't a whole number within 32 bits;
- a file's chat ID isn't the ID that this export would write;
- no file has a message;
- `-o`, or its default `tdl-export.json`, names one of the files: the same absolute, cleaned path ignoring letter case, or the same file through a link.

## An interrupted export never looks complete **(call)**

Today, an export that fails or is cancelled leaves valid JSON with only the newest messages. `--after` on such a file would skip everything the export hadn't reached, so for every export, with or without `--after`:

- it is written to `<output>` directly, as today (so links, redirected streams and permissions behave as before);
- the closing `]}` is written only after the export finished without an error and wasn't cancelled. Otherwise the file is left as invalid JSON, which `tdl dl` and `--after` refuse. A Ctrl+C or close error after the last message was checked can still leave complete JSON; it then holds every message, so it is correct.

An interrupted export still replaces an existing `<output>`, as it does today. A temporary file and rename were tried first: they changed how symlinks, `/dev/stdout` redirected to a file and file permissions behave, and a killed process left a `.tmp` that blocked retries.

Decided by Claude during review on 2026-12-03, after Codex's review found those regressions; ratified by the owner the same day. Reversible: the rename version is in this branch's history (ead559f).

Partial exports made by older versions can't be recognised. The docs say so.

## Alternatives

- **A permanent download history** (`feat/dl-history`): dropped by the owner. It also fills older gaps, which isn't wanted, at many times the size.
- **The manual way** (`-T id -i LAST+1`): works today, without the checks above.

## Tests

| Area | Cases |
|---|---|
| Highest ID | one file; several; order in the file doesn't matter; non-media; non-`message` types; IDs of 0 and below; Telegram Desktop shape; an empty one beside one with messages |
| Filter | exports only newer; equal ID is left out; stops requesting pages once it meets an older message; with each of `-T time`, `id` and `last`, including a message above the cutoff but below the range's lower bound; with a filter and `--topic`; nothing new |
| Errors | missing file; invalid JSON; truncated JSON; no chat ID; another chat; no messages in any; a non-integer message ID such as `12.0`; `-o` equal to a file, by default name, relative against absolute path, and letter case. Each leaves an existing output file's bytes alone |
| Linked group | `--reply` in a channel: the file's ID is compared with the linked group's |
| Never looks complete | an error in the middle and a cancelled context: the output isn't valid JSON, and `--after` on it fails. Success writes complete JSON. A symlinked output updates its target. The same without `--after` |
| Unchanged **(R)** | the bytes of a successful export without `--after` |
