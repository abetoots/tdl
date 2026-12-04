# Download History Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `tdl dl` records every file it finishes, and `--skip-downloaded` and `tdl history` use that record.

**Architecture:** `app/internal/history` owns entries, on top of tdl's key-value storage. `app/dl` records through it, checks it before a run, and can read a saved resume list for `app/history`, which holds the `tdl history` commands.

**Tech Stack:** Go 1.25.8, cobra, gotd v0.166.1, bbolt, testify. No new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-01-download-history-design.md` (approved). Read it with your task. Where this plan is silent, the spec decides.

Tracking: #11

## Global Constraints

- **Anti-goal:** never record or skip a file that wasn't downloaded. When in doubt, download again.
- **Base:** PR A (`fix/dl-prereqs`) is merged first. Rebase onto it before Task 1.
- **Storage:** history works on the `bolt` and `legacy` storages, never on `file`.
- **Key:** `dl:history:<account>:<type>:<chat>:<message>`, decimal. Value: ASCII `1`.
- **Types:** `user`, `chat`, `channel`. Saved Messages is `user` plus the account's own ID.
- **Unchanged:** `sortDialogs`, `fingerprint`, `Total` and `GetInputPeerID`.
- **Tests:** each test fails without its change, unless marked **(R)**. Each "not recorded" test has a sibling that is recorded in the same run, unless the run can't start or has no history. Each "resume list untouched" test of `dl --skip-downloaded` or `history remove` starts with a saved list, and its storage fails the test on any `Get`, `Set` or `Delete` of that key. For `add --finished`, `Get` is expected and only `Set` and `Delete` fail the test. "Run fails" means an error from `runDownload`, which returns `context.Canceled` on Ctrl+C; the quiet exit belongs to `RunWithAuth` and isn't changed. Cancellation tests use a storage that returns `ctx.Err()` when its context is cancelled.
- **Caches:** `GOTOOLCHAIN=local GOCACHE=$PWD/.superpowers/gocache GOTMPDIR=$PWD/.superpowers/gotmp`, `go test -p 2`. Never `/tmp`. No repeated `-count` runs.
- **Comments:** short `//` comments, lowercase, only for why.

## Review Focus

1. **Ctrl+C during a long `history add`:** it stops between entries, keeps what was saved, and a repeat finishes the rest. 100,000 entries take minutes at 1.5 ms each. (Task 4)
2. **No terminal at a `history` question:** an error instead of a hang, and nothing changed. (Task 4)
3. **The same file through `--rewrite-ext`:** recorded under its message, whatever its final name. (Task 2)
4. **A photo with several sizes:** its completeness is checked against the size actually requested, so ordinary photos are recorded. (Task 2)
5. **`--skip-downloaded --continue` with a saved list:** no question, no change to the list, and nothing taken from it. (Task 3)

## Files

| File | Responsibility |
|---|---|
| `pkg/key/key.go` | `DLHistory` key |
| `app/internal/history/history.go` | Entry identity, reading and writing, collected write errors |
| `app/dl/progress.go` | Completeness, recording after the rename |
| `app/dl/iter.go` | Recording `--skip-same` matches; filtering and counting downloaded messages |
| `app/dl/resume.go` (new) | `prepare` and `finish` (split from `dl.go`), and reading a list for `history add --finished` |
| `app/dl/dl.go` | Wiring |
| `app/history/history.go` | `Add` and `Remove` |
| `cmd/dl.go`, `cmd/history.go`, `cmd/root.go` | Flags and commands |
| `docs/content/{en,zh}/...` | User docs |

---

### Task 1: The history store

**Files:** create `app/internal/history/history.go` and `history_test.go`; modify `pkg/key/key.go`.

**Interfaces:**
- Consumes: `storage.Storage`, `storage.ErrNotFound`, `keygen.New`.
- Produces:

```go
// pkg/key
func DLHistory(account int64, kind string, chat int64, msg int) string

// app/internal/history
var ErrInvalid error // a stored value other than "1"
type Chat struct { Kind string; ID int64 }
func ChatOf(account int64, peer tg.InputPeerClass) (Chat, error)

type Store struct { /* kvd, account, mutex, errs */ }
func New(kvd storage.Storage, account int64) (*Store, error) // error if account <= 0
func (s *Store) Account() int64
func (s *Store) Has(ctx context.Context, peer tg.InputPeerClass, msg int) (bool, error)
func (s *Store) Add(ctx context.Context, peer tg.InputPeerClass, msg int) error
func (s *Store) Remove(ctx context.Context, peer tg.InputPeerClass, msg int) error
func (s *Store) Errs() []error // write errors from Add, in order
```

- [ ] **Step 1: Write the failing tests**

| Test | Asserts |
|---|---|
| `TestKey` | `DLHistory(1, "channel", 2, 3) == "dl:history:1:channel:2:3"` |
| `TestChatOf` | `InputPeerUser{UserID: 5}` is `{user 5}`, `InputPeerChat{ChatID: 5}` is `{chat 5}`, `InputPeerChannel{ChannelID: 5}` is `{channel 5}`, `InputPeerSelf` with account 9 is `{user 9}`; an error for `nil`, `InputPeerEmpty`, `InputPeerUserFromMessage`, `InputPeerChannelFromMessage`, and IDs of 0 and -1 |
| `TestEntriesAreSeparate` | an entry isn't seen by another account, chat type, chat or message, each with all other parts equal |
| `TestSavedMessages` | added as `InputPeerSelf`, found as `InputPeerUser` with the account's ID |
| `TestHas` | missing is `false, nil`; `"1"` is `true, nil`; `""`, `"0"` and `"11"` are `false` with `ErrInvalid`; a storage error is returned; a message ID of 0 or -1 is `false, nil` with no storage call |
| `TestAdd` | stores `"1"` under the exact key; overwrites a wrong value; a message ID of 0 or -1 does nothing; works on a cancelled context; a failure is returned and appears in `Errs` |
| `TestRemove` | removes an entry and a wrong value; a missing entry is no error; does nothing for IDs of 0 and -1 |
| `TestNew` | accounts of 0 and -1 are errors |
| `TestConcurrent` | parallel `Add`, `Has`, `Remove` and `Errs`, and reads of other keys, on a real `bolt` storage under `-race`; every added entry is there afterwards |
| `TestSurvivesReopening` | on a real `bolt` storage in `t.TempDir()`: add, close, reopen, `Has` is true |

- [ ] **Step 2: Run them.** `go test -p 2 ./app/internal/history/ ./pkg/key/`. Expected: build failure, `undefined: New`.
- [ ] **Step 3: Implement.** `Add` uses `context.WithoutCancel(ctx)`. `Errs` is safe for concurrent use.
- [ ] **Step 4: Run them again with `-race`.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(dl): add the download history store`.

### Task 2: Complete files and recording

**Files:** modify `app/dl/progress.go`, `app/dl/iter.go`, `app/dl/dl.go`, `cmd/dl.go`; tests in `app/dl/history_test.go` (new), `app/dl/progress_test.go`.

**Interfaces:**
- Consumes: Task 1; from PR A, the element's final path and the release of its temporary name.
- Produces:

```go
// Options
NoHistory bool // set by cmd for `file` storage

// iter
history *history.Store // nil: record nothing

// progress; the context is only for recording
func newProgress(ctx context.Context, p pw.Writer, it *iter, opts Options) *progress

// dl.go
func openHistory(ctx context.Context, kvd storage.Storage, opts Options, self func(context.Context) (int64, error)) (*history.Store, error) // nil, nil with NoHistory

// seams in progress.go, like the existing chtimes
var syncFile = (*os.File).Sync
var statFile = (*os.File).Stat
```

**Order in `OnDone`:** after a successful transfer: `syncFile`, `statFile`, close, existing rename and timestamp code, then finish and record. Complete means no sync error, no stat error, and received bytes and file size both equal to `elem.file.Size`. A missing progress report is 0 bytes.

- [ ] **Step 1: Write the failing tests** for `OnDone`. "Finished" is the resume position and "recorded" is `history.Has`.

| Case | Renamed | Finished | Recorded | Run fails | Warned |
|---|---|---|---|---|---|
| complete | yes | yes | yes | no | no |
| complete, with `RewriteExt` changing the name | yes | yes | yes | no | no |
| complete, timestamp failure | yes | yes | yes | no | yes |
| size 0, no report, 0 bytes on disk | yes | yes | yes | no | no |
| short: fewer bytes and a smaller file | yes | no | no | no | yes |
| long: more bytes and a larger file | yes | no | no | no | yes |
| hole: file size right, fewer bytes received | yes | no | no | no | yes |
| bytes right, file size smaller | yes | no | no | no | yes |
| size positive, nothing received | yes | no | no | no | yes |
| sync failure | yes | no | no | no | yes |
| stat failure | yes | no | no | no | yes |
| sync and close failure | no | no | no | yes | error |
| close, type detection or rename failure | no | no | no | yes | error |
| transfer failure | no | no | no | by the downloader | error |
| cancelled | no | no | no | `context.Canceled` | no |
| history write failure | yes | yes | no | yes | error; bar errored |
| `history` nil, complete **(R)** | yes | yes | no | no | no |
| `history` nil, short | yes | no | no | no | yes |

Further tests:
- `TestRecordAfterCancel`: the context given to `newProgress` is cancelled in the timestamp seam, after the rename and before the save, on a storage that refuses cancelled contexts. The entry is saved.
- A history write failure leaves the renamed file in place. The two nil rows have no recorded sibling.
- `TestHoleThroughDownloader`: a real `downloader.Download` of a 2 MiB file with 2 threads. The invoker holds both requests at a barrier, then answers the first part short and the second in full, and any later request with no bytes. The file has the right size and isn't recorded; a complete sibling is.
- `TestPhotoSizes`: two photos, one whose last size is a `PhotoSize` and one whose last is a `PhotoSizeProgressive`, each with other, different sizes before it. The request's `ThumbSize` is the last one's, and a full transfer of it is recorded.
- `TestSkipSameRecords`: through `iter.process`: a regular file with the same size is recorded and not finished; a symlink to one is recorded (skipped where the system refuses symlinks); a directory whose `Stat().Size()` equals the message's size is skipped and not recorded; a write failure sets `i.err` and emits no element.
- `TestSkipSameFailureInAlbum`: item 10 is queued and recording the match for item 11 fails. Item 10 never starts, its file is closed, its temporary file removed and its name released, while a transfer already running finishes and is recorded.
- `TestProcessNotRecorded`: no media, deleted and filtered messages, each beside a message that is recorded.
- `TestGroupRecordsEachItem`: an album of 10 and 11 where only 10 is in the input: both IDs are recorded.
- `TestSkipKeyEqualsRecordKey`: for a user, chat, channel and Saved Messages: after recording through an element, `Has` with the dialog's input peer is true.
- `TestOpenHistory`: `NoHistory` returns nil without calling `self`; a `self` error is returned.
- `TestServeSkipsHistory`: a run with `Serve` never calls `self`, records nothing and prints no hint. If `Run` can't be driven in a test, put the choice between serving and opening the history in one helper, and test that.
- `TestNoHistoryForFileStorage` in `cmd`: `dl` sets `NoHistory` for the `file` driver, and not for `bolt` or `legacy`, through one helper that the command uses.
- `TestFileStorageRun`: on a real `file` storage, a download finishes its file, saves its resume list on an error, calls no `self`, prints no hint, and leaves no `dl:history:` key in the storage. A short file is renamed and not finished.
- Update existing tests whose fake transfers leave the file shorter than its declared size: write the bytes and report them. `TestOnDoneSuccessUsesDownloadedBytes` declares 1 MiB, reports 5 bytes, and expects the file to be finished, which the spec reverses: keep its setup and tracker assertions, and expect not finished. List each changed test in the report. Change no other assertion.

- [ ] **Step 2: Run** `go test -p 2 ./app/dl/`. Expected: the new tests fail on the missing seams, then, with stubs in place, on their assertions.
- [ ] **Step 3: Implement.** In `Run`, `openHistory` comes after the `Serve` return, with `self` as `manager.Self` mapped to its ID. `cmd/dl.go` sets `NoHistory` when `kv.From(ctx).Name()` is the `file` driver. Record with `elem.from.InputPeer()` and `elem.fromMsg.ID`. Queued elements that were never handed out are closed and released by PR A's drain after `Download`; extend it only if a test shows a gap.
- [ ] **Step 4: Errors after the display.** In `Run`, if `history.Errs()` isn't empty when the download ends, don't call `prog.Wait`. Instead call `go dlProgress.Stop()` every 100 ms until the renderer has stopped, for at most 2 seconds in all (a `Stop` that blocks inside go-pretty is left behind, as `prog.Wait` does today: the process is ending), then print each error to stderr. Without history errors, `prog.Wait` is used as today. Put both in a helper, `waitDisplay(ctx, pw, errs, stderr)`, and test it with: no errors; errors with a running renderer, with a live and with a cancelled context; a tracker still active; a renderer that hasn't started yet; and one that never stops. The error is in the output each time, within 3 seconds.
- [ ] **Step 5: Run** `go test -p 2 -race ./app/dl/ ./core/...`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(dl): record finished files in the download history`.

### Task 3: `--skip-downloaded` and the hint

**Files:** create `app/dl/resume.go`; modify `app/dl/iter.go`, `app/dl/dl.go`, `cmd/dl.go`; tests in `app/dl/skip_test.go` and `cmd/dl_test.go`.

**Interfaces:**
- Consumes: Tasks 1 and 2.
- Produces:

```go
// Options
SkipDownloaded bool

// iter.go
func (i *iter) skipDownloaded(ctx context.Context) (skipped, left int, err error)
func (i *iter) countDownloaded(ctx context.Context) (int, error)

// resume.go; resume, saveProgress and finishResume move here. Two changes: the
// question goes through a seam, and saving uses context.WithoutCancel
var confirm = func(message string) (bool, error) // survey, as today
func prepare(ctx context.Context, kvd storage.Storage, it *iter, opts Options) (done bool, err error)
func finish(ctx context.Context, kvd storage.Storage, it *iter, opts Options, rerr error) error
```

- `skipDownloaded` removes hits and repeats from `i.dialogs`, keeping order, and checks every message before changing anything. A message whose ID is 0 or less counts as left, and repeats of it are dropped. It is an error if `history` is nil.
- `prepare` with the flag: filter; print the `Skipped` line only when something was skipped; when nothing is left, also print `Nothing left to download` and return `done`, including when every export is empty. It touches no resume list. Without the flag: today's restart or resume step, then the hint.
- `finish` with the flag returns nil. Otherwise it is today's `finishResume`. As today, it is deferred only once `prepare` has succeeded. Without the flag, `done` is never true, so an all-empty run still deletes its list.
- `countDownloaded` counts a message once, if any of its positions isn't in `finished`. With `Group`, every position counts. It looks positions up in `finished`, never the other way round.

- [ ] **Step 1: Write the failing tests**

| Test | Asserts |
|---|---|
| `TestSkipDownloaded` | none, some and all in the history; repeats in one dialog, in two dialogs of one chat, and of hits; `desc`; several chats; two types with one ID, only one in the history; Saved Messages. Each checks `skipped`, `left`, the remaining messages in order, and `Total` |
| `TestSkipDownloadedMakesNoRequest` | a run over a hit and a miss makes no message and no file request for the hit, whose file isn't on disk, and both for the miss |
| `TestSkipDownloadedFailsBeforeChange` | hit, wrong value, miss: `ErrInvalid`, unchanged dialogs, and no message or file request in the run; a storage error likewise |
| `TestRepeatAttemptedOnce` | a repeated message whose transfer fails is requested once |
| `TestPrepareFlagged` | printed line `Skipped 2 already downloaded; 1 to check`; nothing printed when none skipped and some left; all skipped, and all empty: `Nothing left to download` and `done`; a miss after an empty export is reached; a file and a link to the same message are one; the hint is never printed |
| `TestFlaggedRecords` | a miss is recorded; a write failure fails the run, keeps the file and leaves the resume list untouched, and the next run attempts the message again |
| `TestFlaggedLeavesResumeList` | after clean, failed, cancelled, all-skipped and all-empty runs, with `Continue`, and with a corrupt list |
| `TestUnflaggedResume` **(R)** | saves on error and cancel, deletes on clean, continues, while recording |
| `TestHint` | none, some, all; a repeat with one position finished and one not counts; with both finished doesn't; after answering no; `Restart`; `Group`; out-of-range position doesn't panic; a wrong value or a read error warns once, prints no count and carries on; not printed when `history` is nil |
| `TestDownloadFlags` in `cmd` | `--skip-downloaded` refused with each of `--group`, `--serve`, `--restart`; accepted with `--continue`; **(R)** `--group --restart`, `--group --continue`, `--serve --group`, `--serve --restart` accepted; refused on `file` storage before connecting |

- [ ] **Step 2: Run** `go test -p 2 ./app/dl/ ./cmd/`. Expected: FAIL on missing functions and the flag. The cancelled row of `TestUnflaggedResume` also fails today, so it isn't **(R)**.
- [ ] **Step 3: Implement.** Use three separate `MarkFlagsMutuallyExclusive` pairs. Flag help: `skip messages in the download history, even if their files were moved or deleted`. Keep `newIter` before `prepare`, so the fingerprint is taken from the full list.
- [ ] **Step 4: Run** `go test -p 2 -race ./app/dl/ ./cmd/`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(dl): add --skip-downloaded`.

### Task 4: `tdl history`

**Files:** create `app/history/history.go`, `app/history/history_test.go`, `app/migrate/backup_test.go`, `cmd/history.go`, `cmd/history_test.go`; modify `app/dl/resume.go`, `cmd/root.go`.

**Interfaces:**
- Consumes: Tasks 1 and 3; `tmessage.FromFile`, `tmessage.FromURL`.
- Produces:

```go
// app/dl/resume.go
// finished messages of the saved list for these dialogs; doesn't change it
func FinishedMessages(ctx context.Context, kvd storage.Storage, dialogs []*tmessage.Dialog, desc bool) ([]*tmessage.Dialog, error)
var ErrNoResume error

// app/history
type AddOptions struct { Files []string; Finished, Desc, Yes bool }
type RemoveOptions struct { Files, URLs []string; Yes bool }
func Add(ctx context.Context, c *telegram.Client, kvd storage.Storage, opts AddOptions) error
func Remove(ctx context.Context, c *telegram.Client, kvd storage.Storage, opts RemoveOptions) error
```

- `Add` parses with `onlyMedia` true, as `dl` does, so fingerprints match. `Remove` parses with false.
- `FinishedMessages` sorts and fingerprints as `newIter` does. It accepts only a JSON object whose values are all `{}`. It validates every position, and that each marked message has a positive ID, before returning anything. No list, `{}`, `null` and an empty value are `ErrNoResume`.
- Both commands share one inner function over parsed dialogs, with the question and the chat lookup passed in, so tests need no terminal or Telegram.
- The real question checks that stdin and stdout are terminals before it calls survey, and returns an error otherwise: survey can hang without one. Use `golang.org/x/term` or `go-isatty`, whichever `go.mod` already has. When nothing would change, no terminal is needed.
- `ErrNoResume`'s message names other files, another order, a clean finish and a crash as likely causes.
- The count is of unique messages that would change. A wrong value (`ErrInvalid`) counts as a change for both, and any other read error stops before the question. Messages with an ID of 0 or less are left out before anything is looked up. The loop checks `ctx.Err()` before each entry.
- **Question for `add`:** lists account, chats and count, and says `Anything in these files that wasn't downloaded will be skipped from now on.`
- **Question for `add --finished`:** also asks to confirm `that download used exactly these files, on this account, without --group`.

- [ ] **Step 1: Write the failing tests**

| Test | Asserts |
|---|---|
| `TestAdd` | several files and chats; an empty export; repeats; already present; IDs of 0; wrong value repaired; Saved Messages; non-media left out; `Yes` asks nothing; answered no changes nothing; nothing to change asks nothing and succeeds; question text holds the account, and each changed chat's name, type and ID, but no unchanged chat |
| `TestAddStops` | write failure after 2 of 3: error, 2 kept, a repeat completes; context cancelled after 2 of 3: the same; question error: nothing changed |
| `TestConfirmNeedsTerminal` | the real question, with a pipe as stdin, returns an error within a second, for `add`, `add --finished` and `remove` |
| `TestAddFinished` | ascending and `desc`; several files; repeats; an ID of 0 that keeps later positions right; an empty export beside another; only marked messages recorded; list byte-for-byte unchanged; nothing to change; answered no; failure part-way and again; the question asks for the same files, this account and no `--group` |
| `TestFinishedMessagesRejects` | no list; `{}`; `null`; empty value; bad JSON; `[]`; `{"0":null}`; `{"0":1}`; `{"0":{"a":1}}`; -1; one past the end, also when the valid ones are already recorded; a marked ID of 0; storage read error. Nothing recorded, list unchanged |
| `TestFinishedMatchesDl` | a list saved by `finish` after a run with one finished and one failed message is read back as exactly the messages that run finished |
| `TestRemove` | by file, by link, by both; non-media; repeats; absent; wrong value; two types with one ID, only one removed; `Yes`; answered no; failure part-way and again; a saved resume list unchanged |
| `TestHistoryFlags` in `cmd` | no input; `add --desc` without `--finished`; `add --finished --yes`; `add -u`; each refused on `file` storage before connecting; `-f` and `-u` accept several values |
| `TestBackupRecover` in `app/migrate/backup_test.go` **(R)** | a raw history key and value survive `Backup` and `Recover` into a new `bolt` storage |

- [ ] **Step 2: Run** `go test -p 2 ./app/history/ ./app/dl/ ./cmd/ ./app/migrate/`. Expected: FAIL on missing packages.
- [ ] **Step 3: Implement.** `NewHistory()` in group `groupTools`, with `add` and `remove`. Flags: `--file`/`-f`, `--url`/`-u`, `--finished`, `--desc`, `--yes` with no shorthand.
- [ ] **Step 4: Run** the same with `-race`, then `go build ./... && go vet ./... && go test -p 2 ./...` and `GOOS=windows go vet ./app/... ./cmd/ ./pkg/...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: add tdl history`.

### Task 5: Docs

**Files:** modify `docs/content/{en,zh}/guide/download.md` and `docs/content/{en,zh}/fork.md`.

- [ ] **Step 1: Write `## Download History`** after `## Resume/Restart`, in both languages:
  - what is recorded, and that moved or deleted files stay skipped;
  - the repeated-export workflow: `tdl chat export -c CHAT -o all.json`, then `tdl dl -f all.json --skip-downloaded`;
  - carrying old lists over, with `history add` and `history add --finished`, and to run the second **before** an unflagged `--continue`;
  - getting a file back: `tdl history remove -u LINK`, then `tdl dl -u LINK --skip-downloaded`, which ignores any resume list;
  - that `remove` doesn't edit resume lists, so a run without the flag can still skip the message, and `add --finished` can put it back;
  - that a list started by an older tdl can include incomplete files, and continuing it keeps them;
  - every item of the spec's "Known limits", and that it doesn't work on `file` storage.
- [ ] **Step 2: Update** `## Resume/Restart` (incomplete files are retried), `## Failed Downloads` (the incomplete-file warning) and `## Auto Skip` (matches are recorded, and a pointer to the history).
- [ ] **Step 3: Update `fork.md`:** a section for this pull request, and the four fixes of PR A.
- [ ] **Step 4: Build** with Hugo 0.119.0 and check that each new link's anchor exists in both languages. Run every documented command with `--help` and check its flags.
- [ ] **Step 5: Commit** `docs: download history`.

## After the tasks

- Full gauntlet on the branch: code-reviewer, test-quality-assessor, Codex, Antigravity.
- A Windows build for the owner to try on a small chat, after they copy their `.tdl` folder. `gh pr ready` comes only after sign-off, and merging after their trial.
