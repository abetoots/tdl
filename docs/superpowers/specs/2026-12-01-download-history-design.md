# Download history: design

Tracking: #11

Status: draft, awaiting the owner's approval

Decisions marked **(owner)** were settled with the owner on 2026-12-01. Decisions marked **(call)** are the author's and open to correction.

## Intent

The owner downloads large chats over many runs, and moves or deletes the files as they go. They want to download what came after an existing list, whether or not that list was finished, without downloading again what they already have.

Today's resume list ([`app/dl/dl.go`](../../../app/dl/dl.go), [`app/dl/iter.go`](../../../app/dl/iter.go)) can't do this:

- It stores positions in one exact set of messages, so a longer export starts from zero.
- A run that ends without errors deletes it, so a finished list looks like one that was never started.
- It is saved only when the run exits normally or with Ctrl+C.

## Goals

- Any later export downloads only the messages that aren't in the history.
- Files can be moved or deleted freely.
- What was downloaded before this feature can be carried over.
- A crash loses at most the files in progress and any that had just been renamed.
- Without the new flag, `dl` downloads the same files as before.

## Non-goals

- Recognising the same file in another message or chat **(owner)**.
- Sharing one history between machines or namespaces **(owner)**.
- `chat export --after` **(owner)**.
- Listing, searching or clearing the history **(owner)**.

**Anti-goal:** skipping a file that was never downloaded. A repeat download costs time; a wrong skip loses a file silently. When the two conflict, download again.

## Approaches

| Approach | Trade-off |
|---|---|
| **Permanent history, checked by `dl` (chosen by the owner)** | Covers finished and unfinished lists, changed filters and `--desc`, and crashes. The largest change. |
| `chat export --after old.json` | Small, but covers only newer messages, and the old list has to be finished separately. |
| `dl --continue-from old.json` | Fails for finished lists, whose record is gone. |

## Behaviour

### What an entry is

- An entry means "this message's file was downloaded". It is keyed by account ID, chat type, chat ID and message ID **(owner)**.
- Account ID and chat type keep apart private chats of different accounts and IDs of different chat types. Logging in to another account doesn't clear a namespace. Telegram numbers private messages per account.
- Saved Messages uses the account's own user ID as its chat ID. `tutil.GetInputPeerID` returns 0 for it, so the history must not use that function's result for `InputPeerSelf`.
- Entries live in tdl's existing storage, in the current namespace, one key per message **(call)**. Measured on the default storage: about 1.5 ms per write, under 1 µs per lookup, about 130 bytes per entry.
- The `file` storage rewrites its whole file on every save. That slowdown is accepted **(owner)**.

### Recording

- Every `dl` run records, with or without the flag **(owner)**. `--serve` records nothing.
- A file is recorded right after its final rename, in the same place that marks it finished for the resume list **(owner)**.
- A file that `--skip-same` finds on disk is recorded too **(owner)**.
- Not recorded: failed or cancelled downloads, messages with no media, deleted messages, and files dropped by `--include` or `--exclude` **(owner)**.
- If a record can't be written, the file stays, the error is reported, and the run exits with an error **(owner)**. The file is still marked finished in the resume list, so a later conversion can recover the entry **(call)**. For a `--skip-same` match, the run stops with the error **(call)**.
- `dl` asks Telegram for its account ID once at the start, and stops with an error if that fails **(owner)**.

### `dl --skip-downloaded`

- Messages in the history are skipped before any request is made for them **(owner)**.
- The disk is not consulted: a deleted file stays skipped **(owner)**.
- A message that appears more than once in the run is downloaded once **(owner)**.
- After skipping, tdl prints one line, such as `Skipped 9812 already downloaded; 188 to check`. The progress total counts only the rest. If nothing is left, it says so and exits successfully **(owner)**. Repeats within the run are in neither number **(call)**.
- It can't be combined with `--group`, `--serve` or `--restart` **(owner)**.

### Resume lists with the flag

If the run's messages have a saved resume list **(owner)**:

1. tdl asks the usual "continue from X/Y?" question, or skips it with `--continue`.
2. On yes, every finished position is turned into its message and recorded. The list is deleted only once all entries are saved, so an interrupted conversion can be repeated.
3. On no, the list is deleted, as today.

Rules for the conversion:

- It uses the full, sorted message list, before history skips and repeats are removed, because positions refer to that list.
- A list with a position outside the message list is refused with an error, and nothing is recorded or deleted **(call)**.
- A run with the flag never writes a resume list **(owner)**.
- A list saved by a `--group` run has positions that don't match the messages, and tdl can't detect that. The docs warn about it **(owner)**.
- A list also marks no messages that were skipped as deleted, filtered or without media, so those aren't recorded.

### Without the flag

- If some of the run's messages are in the history, tdl prints a one-line hint with the count and the flag's name, then carries on **(owner)**.
- Resume lists work as they do now.

### `tdl history`

Two subcommands, neither of which downloads anything **(owner)**:

- `tdl history add -f FILE...` records every media message in the files.
- `tdl history remove -f FILE...` and/or `-u LINK...` forgets those messages.

Both:

- look the chat up, so they need a logged-in account with access to it;
- count first, print what will change, ask, and accept `--yes` to skip the question;
- can be repeated safely: adding an existing entry or removing a missing one changes nothing;
- report how many changed. If one fails, they stop with an error, and what was already changed stays **(call)**.

`add`'s question says that anything in the file that wasn't downloaded will be skipped from then on.

`remove` doesn't edit resume lists. A saved list can still skip the message in a run without the flag; the docs say so **(call)**.

### Empty exports (separate pull request, first)

In `iter.process`, a chat with no messages ends the iteration, so later `-f` files are ignored without an error. Empty chats are to be skipped **(owner)**. A run whose exports are all empty ends successfully, as a single empty export does now **(call)**.

## Known limits, for the docs

- A message whose file was later replaced stays skipped.
- If the template gives two messages the same file name, the second overwrites the first, and both are recorded. Keep `{{ .MessageID }}` in the template.
- A `--skip-same` match is by name and size, so a different file with both the same would be recorded.
- Two tdl runs can't share a namespace at the same time, as now.

## Tests

Each row needs a test that fails without the change.

| Area | Cases |
|---|---|
| Key | each chat type; two accounts; two chat types with the same ID; Saved Messages |
| Recording | success; failed; cancelled; rename failure; timestamp failure; `--skip-same` match; no media; deleted; filtered; with `--group`; write failure |
| Skipping | history hit makes no request; mixed; all skipped; repeats in one file and across files; `--desc`; several chats |
| Conversion | yes; `--continue`; no; no list; `--desc`; failure part-way keeps the list; repeat after failure; position out of range |
| Resume | a flagged run writes and deletes no list apart from the conversion; an unflagged run is unchanged |
| Hint | none, some and all in the history |
| `history` | add and remove, by file and by link; `--yes`; answered no; repeated; empty file; failure part-way |
| Flags | each refused combination |
| Storage | round trip on the default and `file` storages; survives reopening; included in `tdl backup` and `recover` |
| Empty exports | first, middle, last, several in a row, and all empty |

## Delivery

- PR A: empty exports. PR B: the history, with English and Chinese docs and the fork page. Both target `abetoots/tdl:master` **(owner)**.
- Codex implements test-first, then the full review **(owner)**.
- Before PR B merges, the owner tries a Windows build on a small chat, after copying the `.tdl` folder **(owner)**. Their running download isn't touched.
- Nothing is posted upstream **(owner)**.
- File layout, names of internal types, and message wording are left to the builder.
