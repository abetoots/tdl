# Download history: design

Tracking: #11

Status: draft, awaiting the owner's approval

Decisions marked **(owner)** were settled with the owner on 2026-12-01. Decisions marked **(call)** are the author's and open to correction.

## Intent

The owner downloads large chats over many runs, and moves or deletes the files as they go. They want to download what came after an existing list, whether or not that list was finished, without downloading again what they already have.

Today's resume list ([`app/dl/dl.go`](../../../app/dl/dl.go), [`app/dl/iter.go`](../../../app/dl/iter.go)) can't do this:

- It stores positions in one exact, ordered set of messages, so a longer export starts from zero.
- A run that ends without errors deletes it, so a finished list looks like one that was never started.
- It is saved only when the run ends with an error or Ctrl+C. A crash saves nothing.

## Goals

- Any later export downloads only the messages that aren't in the history.
- Files can be moved or deleted freely.
- What was downloaded before this feature can be carried over.
- A crash or force-kill of tdl loses at most the entries of files in progress or just renamed.
- Without the new flag, `dl` downloads the same files as before.

## Non-goals

- Recognising the same file in another message or chat **(owner)**.
- Sharing one history between machines or namespaces **(owner)**.
- `chat export --after` **(owner)**.
- Listing, searching or clearing the history **(owner)**.
- Support for tdl's `file` storage **(owner)**.

**Anti-goal:** skipping a file that was never downloaded. A repeat download costs time; a wrong skip loses a file silently. When the two conflict, download again.

## Approaches

| Approach | Trade-off |
|---|---|
| **Permanent history, checked by `dl` (chosen by the owner)** | Covers finished and unfinished lists, changed filters and `--desc`, and crashes. The largest change. |
| `chat export --after old.json` | Small, but covers only newer messages, and the old list has to be finished separately. |
| `dl --continue-from old.json` | Fails for finished lists, whose record is gone. |

## Entries

- An entry means "this message's file was downloaded". It is keyed by account ID, chat type (`user`, `chat` or `channel`), chat ID and message ID **(owner)**.
- Saved Messages is `user` with the account's own ID. `tutil.GetInputPeerID` returns 0 for `InputPeerSelf`, so its result must not be used there. Any other kind of input peer, or a zero ID, is an error **(call)**.
- The key used to skip a message and the key used to record it must be equal for every chat type.
- One storage key per message, in the current namespace, with the value `1`. Only that value is a hit; any other value is an error **(call)**.
- On the default storage, a write measured about 1.5 ms, a lookup under 1 µs, and an entry about 130 bytes.
- **`file` storage:** `dl` records nothing, prints no hint, and works as today. `dl --skip-downloaded` and `tdl history` stop with a clear message **(owner)**. Its saves aren't atomic, concurrent saves can lose each other's changes, and each lookup parses the whole file.

## Recording

- Every `dl` run records, with or without the flag, except `--serve` **(owner)**.
- A file is recorded right after its final rename, including when another file's failure or Ctrl+C has cancelled the run **(owner)**.
- Before the rename, the temporary file is flushed to disk and its size compared with Telegram's. If the flush fails or the sizes differ, the file is still renamed and finished as today, but tdl warns and doesn't record it **(owner for the size; call for the flush)**. Nothing in the download path compares sizes today, and the downloader takes a short reply as the end of the file.
- A `--skip-same` match is recorded if it is a regular file **(owner; the regular-file rule is a call)**. What `--skip-same` skips doesn't change.
- With `--group`, each album item is recorded under its own message ID.
- Not recorded: failed or cancelled downloads, a failed close, type detection or rename, messages with no media, deleted messages, and files dropped by `--include` or `--exclude` **(owner)**.
- A failed timestamp change doesn't stop a file being recorded.
- `dl` learns its account ID once at the start, after the `--serve` branch, and stops with an error if it can't **(owner)**. On `file` storage it doesn't ask.

If an entry can't be saved:

- **After a download:** the file stays, its progress bar shows an error, other files go on, and the run exits with an error **(owner)**. Without the flag, the file is still marked finished in the resume list **(call)**. With the flag, the next run downloads it again.
- **For a `--skip-same` match:** the run stops with the error **(call)**.
- If Ctrl+C follows, the error has been printed, but the exit is quiet, as Ctrl+C is today **(owner)**.

## `dl --skip-downloaded`

- Messages in the history are skipped before any request is made for them **(owner)**. Looking up the chats themselves still makes requests.
- The disk is not consulted: a deleted file stays skipped **(owner)**.
- A message that appears more than once in the run, in any mix of files and links, is attempted once **(owner)**.
- tdl prints one line, such as `Skipped 9812 already downloaded; 188 to check`, whenever it skipped something. The progress total counts only the rest. If nothing is left, it says so and exits successfully **(owner)**. Both numbers count unique messages **(call)**.
- If the history can't be read, the run stops with an error before downloading **(call)**.
- It can't be combined with `--group`, `--serve` or `--restart` **(owner)**. Combinations allowed today stay allowed, so the three refusals are separate pairs.
- It ignores resume lists: it doesn't read, write, delete or ask about them, on any kind of exit **(owner)**. `--continue` has no effect with it **(call)**.

## Without the flag

- If some of the run's messages are in the history, tdl prints one line with the count and the flag's name, then carries on **(owner)**. It comes after the resume question, counts unique messages, and leaves out those the resume list already skips **(call)**. With `--group`, where positions can't be matched to messages, it counts every message in the history **(call)**.
- If the history can't be read for the hint, tdl warns and carries on **(call)**.
- Resume lists work as they do now.

## `tdl history`

None of these downloads anything **(owner)**:

| Command | What it does |
|---|---|
| `tdl history add -f FILE...` | Records every media message in the files |
| `tdl history add --finished -f FILE... [--desc]` | Records only the messages a saved resume list marks finished |
| `tdl history remove -f FILE...` and/or `-u LINK...` | Forgets every message listed, media or not |

All three:

- look the chats up, so they need a logged-in account with access to them;
- need at least one input;
- count unique messages that would change, then show the account, each chat's name, type and ID, and the count, and ask;
- ask nothing and exit successfully if nothing would change;
- save one entry at a time. If one fails, they stop with an error, and what was already changed stays. Running them again is safe **(call)**.

`--yes` skips the question for the first and third **(owner)**.

- **`add`** says that anything in the files that wasn't downloaded will be skipped from then on. It takes only positive message IDs.
- **`remove`** doesn't edit resume lists, so a run without the flag can still skip the message. Running `add --finished` again can put it back. The docs say both.

### `add --finished`

It exists because a resume list can't be trusted on its own **(owner)**. The fingerprint that matches a list to an export holds bare chat and message IDs. It doesn't hold the account, the chat type or whether `--group` was used, and tdl can't recover those.

- It finds the list as `dl` would: same files, same `--desc`, same sorting, repeats included.
- It always asks, and `--yes` with it is refused. The question has the user confirm that the original run was on the account shown and without `--group`.
- It only reads the list. It doesn't change or delete it.
- A missing or empty list is an error that names the likely causes: other files, another order, a clean finish, or a crash.
- A list that isn't valid, or has a position below 0 or past the last message, is an error.
- Messages that were skipped as deleted, filtered, without media or by `--skip-same` aren't in the list, so they aren't recorded.

## First pull request: existing bugs **(owner)**

1. **Empty exports.** In `iter.process`, a chat with no messages ends the iteration, so `-f` files after it in the sorted order are ignored without an error. Empty chats are skipped there, not removed earlier: removing them would change fingerprints and make an all-empty run fail, where a single empty export succeeds today.
2. **Shared temporary file.** Two elements with the same output path, in progress at once, write one `.tmp` file. The second gets a different temporary name while the first is in use. Paths that differ only in letter case count as the same. A path not in use keeps today's `.tmp` name, so leftovers from a crash are still overwritten. Both files still end up with the same final name, and the later rename wins.
3. **Mixed-up links.** `tmessage.FromURL` groups links by bare chat ID. It must group by type and ID. `sortDialogs` breaks ties between types only. For two dialogs with the same type and ID it must compare exactly as today, so existing fingerprints don't change.

Numeric chat IDs in export files are still looked up as channel, then user, then basic group, as today. The `tdl history` question shows which chat that was.

## State tables

### Message, after its chat is resolved

| Message | Without the flag | With the flag |
|---|---|---|
| In the history | Hint only; handled as today | Skipped; counted once |
| New, downloaded, right size | Recorded | Recorded |
| New, downloaded, wrong size or flush failed | Finished as today; warned; not recorded | Same; downloads again next run |
| New, matched by `--skip-same` | Recorded; resume list untouched | Recorded |
| New, failed or cancelled | As today; not recorded | Not recorded; retried next run |
| New, deleted, no media or filtered | As today; not recorded | Same |
| Repeated | Each handled as today | Attempted once |
| Renamed, entry not saved | Finished in the resume list; run fails | Run fails; downloads again next run |

### Run ending

| Ending | Without the flag | With the flag |
|---|---|---|
| Clean, all skipped, or all empty | Resume list deleted | Resume list untouched |
| Errors | Resume list saved | Untouched |
| Ctrl+C | Resume list saved, quiet exit | Untouched, quiet exit |
| Crash | Resume list not saved; entries kept | Entries kept |

### Saved resume list

| List | Without the flag | With the flag | `add --finished` |
|---|---|---|---|
| None, or no finished positions | As today | Ignored | Error |
| Valid | As today | Ignored | Asks, then records |
| Not valid JSON, or a position out of range | As today | Ignored | Error, nothing changed |
| Storage read error | As today | List isn't read | Error, nothing changed |

## Known limits, for the docs

- A message whose file was later replaced stays skipped.
- If the template gives two messages the same file name, the later one overwrites the earlier, and both are recorded. Keep `{{ .MessageID }}` in the template.
- A `--skip-same` match is by name (without extension) and size, so a different file with both the same would be recorded.
- A file whose real size differs from the one Telegram reports is never recorded, so it downloads on every run.
- After a power loss or system crash, the last few renames may be missing from disk although they were recorded. `tdl history remove -u` brings them back.
- On the default storage, two tdl runs can't share a namespace at the same time, as now.
- `tdl backup` includes the history, so backups grow with it.

## Tests

Each row needs a test that fails without the change, or a regression test where marked **(R)**. Every "not recorded" case needs a sibling file in the same run that is recorded. Every "list untouched" case starts with a saved list.

| Area | Cases |
|---|---|
| Key | each chat type; two accounts; two chat types with the same ID; Saved Messages equals `user` plus own ID; other peer kinds and zero IDs are errors; skip key equals record key for each type |
| Recording | success, with and without the flag; failed; cancelled; close, type detection and rename failures; timestamp failure; short, long and empty file; flush failure; Ctrl+C after the rename; `--skip-same` match, directory of the same size, and write failure; no media; deleted; filtered; `--group` with an album item that isn't in the input; write failure, with and without the flag; account lookup failure; `--serve` |
| Skipping | a hit makes no message or file request; file gone from disk; mixed; all skipped; none skipped; repeats within a file, across files, and across files and links; repeats that are hits; a failed repeat is attempted once; `--desc`; several chats; line and progress counts; read error; unknown value |
| Resume | flagged run leaves a saved list as it was after a clean, failed and cancelled run, and with `--continue`; unflagged save, delete and continue while recording **(R)** |
| Hint | none, some and all; repeats; with a resume list; `--group`; `--restart`; not with the flag or `--serve`; read error |
| `history add` | `--yes`; answered no; repeated entries and files; already present; non-media; IDs of 0; empty file; no input; failure part-way and again |
| `add --finished` | ascending and `--desc`; several files; repeats; list kept; no list; `{}`; `null`; bad JSON; positions -1 and past the end; `--yes` refused; answered no; failure part-way and again |
| `history remove` | by file, by link, and both; non-media; not present; resume list kept; two chat types with the same ID; `--yes`; answered no |
| Flags | each refused pair; `--skip-downloaded --continue`; today's `--group --restart` and `--group --continue` **(R)** |
| Storage | entries survive reopening, and `tdl backup` and `recover` into a new store, on the default storage; on `file` storage, `dl` works and records nothing, and the flag and `history` refuse |
| Empty exports | first and middle, several in a row, each followed by a chat with messages; with `--skip-downloaded`; last **(R)**; all empty **(R)**; a list saved with an empty export still matches **(R)** |
| Temporary files | two elements with the same path at once, and with paths differing in case: each final rename publishes its own bytes; a leftover `.tmp` is overwritten **(R)** |
| Links | a user and a channel with the same ID stay apart; same order on every run; fingerprint for ordinary input unchanged **(R)** |

## Delivery

- PR A: the three bugs. PR B: the history, with English and Chinese docs and the fork page. Both target `abetoots/tdl:master` **(owner)**.
- Codex implements test-first, then the full review **(owner)**.
- Before PR B merges, the owner tries a Windows build on a small chat, after copying the `.tdl` folder **(owner)**. Their running download isn't touched.
- Nothing is posted upstream **(owner)**.
- File layout, names of internal types, and message wording are left to the builder.
