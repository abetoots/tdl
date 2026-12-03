package dl

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gabriel-vasile/mimetype"
	"github.com/gotd/td/tg"
	pw "github.com/jedib0t/go-pretty/v6/progress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/core/downloader"
	"github.com/iyear/tdl/pkg/tmessage"
)

func newTempTest(t *testing.T, rewrite bool) (*iter, *progress, *logWriter) {
	t.Helper()
	opts := Options{Dir: t.TempDir(), Template: "{{.FileCaption}}", RewriteExt: rewrite}
	it, err := newIter(nil, nil, [][]*tmessage.Dialog{{{Peer: &tg.InputPeerChat{ChatID: 1}}}}, opts, 0)
	require.NoError(t, err)
	w := &logWriter{Writer: pw.NewWriter()}
	return it, newProgress(w, it, opts), w
}

func submitTempTest(t *testing.T, it *iter, name string, pos int) {
	t.Helper()
	message := topicTitleTestMessage(pos+1, 0)
	message.Message = name
	ok, skip := it.processSingle(t.Context(), message, fakePeer{}, pos)
	require.NoError(t, it.Err())
	require.True(t, ok)
	require.False(t, skip)
}

func queueTempTest(t *testing.T, it *iter, p *progress, name string, pos int) *iterElem {
	t.Helper()
	submitTempTest(t, it, name, pos)
	e := it.Value().(*iterElem)
	t.Cleanup(func() { _ = e.to.Close() })
	p.OnAdd(e)
	return e
}

func writeTempTest(t *testing.T, e *iterElem, content string) {
	t.Helper()
	_, err := e.to.WriteAt([]byte(content), 0)
	require.NoError(t, err)
}

func assertTempContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if assert.NoError(t, err) {
		assert.Equal(t, want, string(got), path)
	}
}

func TestTempFilesPublishDistinctBytes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		count    int
		foldCase bool
		nested   bool
		rewrite  bool
	}{
		{name: "two", count: 2},
		{name: "three", count: 3},
		{name: "four in a subdirectory", count: 4, nested: true},
		{name: "case variants", count: 2, foldCase: true},
		{name: "rewrite extension", count: 2, rewrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it, p, _ := newTempTest(t, tc.rewrite)
			var elems []*iterElem
			for pos := range tc.count {
				name := tempTestFilename
				if tc.foldCase && pos > 0 {
					name = strings.ToUpper(name)
				}
				if tc.nested {
					name = filepath.Join("sub", name)
				}
				e := queueTempTest(t, it, p, name, pos)
				wantTemp := e.finalPath + tempExt
				if pos > 0 {
					wantTemp = fmt.Sprintf("%s.%d%s", e.finalPath, pos, tempExt)
				}
				assert.Equal(t, wantTemp, e.to.Name())
				assert.Contains(t, p.elemString(e), " -> "+e.finalPath)
				writeTempTest(t, e, fmt.Sprintf("payload %d", pos))
				elems = append(elems, e)
			}
			for pos, e := range elems {
				wantFinal := e.finalPath
				if tc.rewrite {
					wantFinal = filepath.Join(it.opts.Dir, "clip.txt")
				}
				p.OnDone(e, nil)
				assertTempContent(t, wantFinal, fmt.Sprintf("payload %d", pos))
			}
			assert.NoError(t, p.err())
			assert.Len(t, it.Finished(), tc.count)
		})
	}
}

func TestTempFileAvoidsRunningFinalPath(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	dir := it.opts.Dir
	first := queueTempTest(t, it, p, "clip.bin.tmp", 0)
	writeTempTest(t, first, "first payload")
	second := queueTempTest(t, it, p, "clip.bin", 1)
	writeTempTest(t, second, "second payload")
	assert.NoFileExists(t, filepath.Join(dir, "clip.bin.tmp"), "probing left a file at the reserved final path")
	p.OnDone(first, nil)
	p.OnDone(second, nil)
	assertTempContent(t, filepath.Join(dir, "clip.bin.tmp"), "first payload")
	assertTempContent(t, filepath.Join(dir, "clip.bin"), "second payload")
	assert.NoError(t, p.err())
}

func TestTempFileAvoidsReadOnlyRunningFinalPath(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	path := filepath.Join(it.opts.Dir, "clip.bin.tmp")
	require.NoError(t, os.WriteFile(path, []byte("existing payload"), 0o444))
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	first := queueTempTest(t, it, p, "clip.bin.tmp", 0)
	writeTempTest(t, first, "first payload")
	second := queueTempTest(t, it, p, "clip.bin", 1)
	writeTempTest(t, second, "second payload")
	assertTempContent(t, path, "existing payload")
	p.OnDone(second, nil)
	assertTempContent(t, filepath.Join(it.opts.Dir, "clip.bin"), "second payload")
	p.OnDone(first, context.Canceled)
}

func TestTempFileRewriteKeepsRenderedDirectory(t *testing.T) {
	for _, name := range []string{"", "nested/"} {
		t.Run(name, func(t *testing.T) {
			it, p, _ := newTempTest(t, true)
			dir := filepath.Join(it.opts.Dir, name)
			sibling := dir + ".txt"
			require.NoError(t, os.WriteFile(sibling, []byte("existing payload"), 0o644))
			e := queueTempTest(t, it, p, name, 0)
			writeTempTest(t, e, "downloaded payload")
			p.OnDone(e, nil)
			assert.NoError(t, p.err())
			assertTempContent(t, sibling, "existing payload")
			assertTempContent(t, filepath.Join(dir, "..txt"), "downloaded payload")
		})
	}
}

func TestSkipSameOriginalBehavior(t *testing.T) {
	for _, tc := range []struct {
		name, storedName, data string
		wantSkip               bool
	}{
		{name: "match", storedName: "clip.bin", wantSkip: true},
		{name: "different size", storedName: "clip.bin", data: "data"},
		{name: "different name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it, p, _ := newTempTest(t, false)
			it.opts.SkipSame = true
			message := topicTitleTestMessage(1, 0)
			message.Message = "clip.bin"
			if tc.storedName == "" {
				// stat returns the directory's name, which differs from the rendered dot.
				message.Message = "."
				info, err := os.Stat(it.opts.Dir)
				require.NoError(t, err)
				message.Media.(*tg.MessageMediaDocument).Document.(*tg.Document).Size = info.Size()
			} else {
				require.NoError(t, os.WriteFile(filepath.Join(it.opts.Dir, tc.storedName), []byte(tc.data), 0o644))
			}
			ok, skip := it.processSingle(t.Context(), message, fakePeer{}, 0)
			require.NoError(t, it.Err())
			require.Equal(t, tc.wantSkip, skip)
			require.Equal(t, !tc.wantSkip, ok)
			if ok {
				elem := it.Value()
				p.OnAdd(elem)
				p.OnDone(elem, context.Canceled)
			}
		})
	}
}

func TestTempFileKeepsPublicationLockedThroughTimestamp(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	first := queueTempTest(t, it, p, tempTestFilename, 0)
	second := queueTempTest(t, it, p, tempTestFilename, 1)
	writeTempTest(t, first, "first payload")
	writeTempTest(t, second, "second payload")
	first.file.Date, second.file.Date = 1700000000, 1700000100

	original := chtimes
	t.Cleanup(func() { chtimes = original })
	stampingFirst, releaseFirst := make(chan bool, 1), make(chan struct{})
	chtimes = func(path string, access, modification time.Time) error {
		if modification.Unix() == first.file.Date {
			unlocked := it.tempMu.TryLock()
			if unlocked {
				it.tempMu.Unlock()
			}
			stampingFirst <- unlocked
			<-releaseFirst
		}
		return original(path, access, modification)
	}
	firstDone, secondDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(firstDone)
		p.OnDone(first, nil)
	}()
	var unlocked bool
	select {
	case unlocked = <-stampingFirst:
	case <-firstDone:
		t.Fatalf("worker finished before setting its timestamp: %v", p.err())
	}
	go func() {
		defer close(secondDone)
		p.OnDone(second, nil)
	}()
	// if publication unlocked early, force the second timestamp to land first.
	if unlocked {
		select {
		case <-secondDone:
		case <-time.After(time.Second):
			// the second call is blocked, so something else serialises publication
		}
	}
	close(releaseFirst)
	<-firstDone
	<-secondDone
	require.NoError(t, p.err())
	assertTempContent(t, second.finalPath, "second payload")
	info, err := os.Stat(second.finalPath)
	require.NoError(t, err)
	assert.Equal(t, second.file.Date, info.ModTime().Unix())
}

func TestTempFileRejectsFinalRenameOntoRunningTemp(t *testing.T) {
	const magic = "tdl test content with a temporary extension"
	mimetype.Extend(func(raw []byte, _ uint32) bool {
		return string(raw) == magic
	}, "application/x-tdl-test-temp", tempExt)
	for _, tc := range []struct {
		name, contender, payload string
		rewrite                  bool
	}{
		{name: "literal destination", contender: tempTestFilename + tempExt, payload: "second payload"},
		{name: "rewritten destination", contender: tempTestFilename + ".data", payload: magic, rewrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it, p, w := newTempTest(t, tc.rewrite)
			unrelated := []*iterElem{
				queueTempTest(t, it, p, "unrelated-first.bin", 0),
				queueTempTest(t, it, p, "unrelated-second.bin", 1),
			}
			victim := queueTempTest(t, it, p, tempTestFilename, 2)
			writeTempTest(t, victim, "first payload")
			contender := queueTempTest(t, it, p, tc.contender, 3)
			writeTempTest(t, contender, tc.payload)
			p.OnDone(contender, nil)
			assert.NotContains(t, it.Finished(), contender.logicalPos)
			assert.ErrorContains(t, p.err(), "1 file(s) failed after download")
			if assert.Len(t, w.lines, 1) {
				assert.Contains(t, w.lines[0], "running download's temporary file")
			}
			assertTempContent(t, victim.to.Name(), "first payload")
			assertTempContent(t, contender.to.Name(), tc.payload)
			// a rejected download releases its name
			again := queueTempTest(t, it, p, tc.contender, 4)
			assert.Equal(t, contender.to.Name(), again.to.Name())
			p.OnDone(again, context.Canceled)
			p.OnDone(victim, nil)
			assert.Contains(t, it.Finished(), victim.logicalPos)
			for _, elem := range unrelated {
				p.OnDone(elem, context.Canceled)
			}
		})
	}
}

func TestTempFileCancellationOnlyRemovesItsTemp(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	first := queueTempTest(t, it, p, tempTestFilename, 0)
	second := queueTempTest(t, it, p, tempTestFilename, 1)
	writeTempTest(t, first, "first payload")
	p.OnDone(second, context.Canceled)
	assert.NoFileExists(t, second.to.Name())
	assertTempContent(t, first.to.Name(), "first payload")
	p.OnDone(first, nil)
}

func TestTempFileReleasesNameAfterDone(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{name: "success"},
		{name: "transfer failure", err: io.ErrUnexpectedEOF},
		{name: "cancellation", err: context.Canceled},
		{name: "close failure"},
		{name: "rename failure"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			it, p, _ := newTempTest(t, false)
			first := queueTempTest(t, it, p, "clip.bin", 0)
			writeTempTest(t, first, "first payload")
			second := queueTempTest(t, it, p, "clip.bin", 1)
			writeTempTest(t, second, "second payload")
			switch tt.name {
			case "close failure":
				require.NoError(t, first.to.Close())
			case "rename failure":
				require.NoError(t, os.Mkdir(filepath.Join(it.opts.Dir, "clip.bin"), 0o755))
			}
			p.OnDone(first, tt.err)
			if tt.name == "rename failure" {
				assertTempContent(t, first.to.Name(), "first payload")
			} else {
				assert.NoFileExists(t, first.to.Name())
			}
			assertTempContent(t, second.to.Name(), "second payload")
			third := queueTempTest(t, it, p, "clip.bin", 2)
			assert.Equal(t, first.to.Name(), third.to.Name(), "released temporary path should be reusable")
			p.OnDone(third, context.Canceled)
			p.OnDone(second, context.Canceled)
		})
	}
}

func TestTempFileCleansQueuedElementsOnCancellation(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	var queued []*iterElem
	for pos := range 3 {
		submitTempTest(t, it, "queued.bin", pos)
		elem := it.Value().(*iterElem)
		t.Cleanup(func() { _ = elem.to.Close() })
		queued = append(queued, elem)
	}
	for _, elem := range queued {
		it.elem <- elem
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d := downloader.New(downloader.Options{Iter: it, Progress: p})
	require.ErrorIs(t, runDownload(ctx, d, p, 1), context.Canceled)
	assert.Empty(t, it.elem)
	for _, elem := range queued {
		assert.ErrorIs(t, elem.to.Close(), os.ErrClosed)
		assert.NoFileExists(t, elem.to.Name())
	}
	assert.Empty(t, it.temps)
}

func TestTempFileOverwritesLeftover(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	path := filepath.Join(it.opts.Dir, "clip.bin.tmp")
	require.NoError(t, os.WriteFile(path, []byte("stale data from a crash"), 0o644))
	e := queueTempTest(t, it, p, "clip.bin", 0)
	assert.Equal(t, path, e.to.Name())
	writeTempTest(t, e, "new")
	p.OnDone(e, nil)
	assert.NoError(t, p.err())
	assertTempContent(t, filepath.Join(it.opts.Dir, "clip.bin"), "new")
}
