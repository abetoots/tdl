# `tdl chat export --after`: design

Tracking: #11

Status: approved by the owner, 2026-12-01, except the part marked **(call)**

## Use case

The owner downloads large chats over many runs, and moves or deletes the files. Later they want only what came after an existing list, whether or not that list was finished. Older gaps are not part of it: they are reached through the old list itself.

```
tdl chat export -c CHAT --after old.json -o new.json
tdl dl -f new.json
```

## Behaviour

- `--after FILE`, repeatable. Exports only messages whose ID is higher than the highest message ID in all the files together.
- A file with no messages is accepted, as long as another has some. So `--after old.json --after new.json` works when nothing was new last time.
- Every message object in a file counts, media or not, if its `type` is `message` and its ID is positive. Exports from Telegram Desktop work too.
- It combines with `-T`, `-i`, `--topic`, `--reply`, `-f` and `--all`: a message must pass all of them. The export stops at the first message that isn't newer, because messages come newest first.
- Nothing new: the export is written with no messages, tdl says so, and exits successfully.
- The files are only read. The old list, its resume list and its downloads aren't touched.

It is an error, before the output file is touched, if:

- a file can't be read, isn't valid JSON, or has no chat ID;
- a file's chat ID isn't the ID that this export would write;
- no file has a message;
- `-o`, or its default `tdl-export.json`, names one of the files. Names are compared as absolute, cleaned paths, ignoring letter case.

## An interrupted export never looks complete **(call)**

Today, an export that fails or is cancelled leaves valid JSON with only the newest messages. `--after` on such a file would skip everything the export hadn't reached, so for every export, with or without `--after`:

- it is written to `<output>.tmp`, and renamed to `<output>` only after it was finished, closed without an error, and not cancelled;
- otherwise `<output>.tmp` is removed and an existing `<output>` stays as it was;
- if `<output>` exists and isn't a regular file, such as `/dev/stdout`, it is written directly, as today.

Partial exports made by older versions can't be recognised. The docs say so.

## Alternatives

- **A permanent download history** (`feat/dl-history`): dropped by the owner. It also fills older gaps, which isn't wanted, at many times the size.
- **The manual way** (`-T id -i LAST+1`): works today, without the checks above.

## Tests

| Area | Cases |
|---|---|
| Highest ID | one file; several; order in the file doesn't matter; non-media; non-`message` types; IDs of 0 and below; Telegram Desktop shape; an empty one beside one with messages |
| Filter | exports only newer; equal ID is left out; stops requesting pages once it meets an older message; with each of `-T time`, `id` and `last`; with a filter and `--topic`; nothing new |
| Errors | missing file; invalid JSON; truncated JSON; no chat ID; another chat; no messages in any; `-o` equal to a file, by default name, relative against absolute path, and letter case. Each leaves an existing output file's bytes alone |
| Linked group | `--reply` in a channel: the file's ID is compared with the linked group's |
| Complete or nothing | an error in the middle, a cancelled context, and a close or rename failure: no new output, an existing one unchanged, no `.tmp` left. Success replaces an existing one. A non-regular output is written directly. The same without `--after` |
| Unchanged **(R)** | the bytes of a successful export without `--after` |
