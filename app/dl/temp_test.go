package dl

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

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
	for _, tt := range []struct {
		name, first, second string
		rewrite             bool
	}{
		{name: "same path", first: "clip.bin", second: "clip.bin"},
		{name: "case alias", first: "Clip.bin", second: "clip.bin"},
		{name: "hard link", first: "clip.bin", second: "alias.bin"},
		{name: "directory symlink", first: "clip.bin", second: "linked/clip.bin"},
		{name: "rewrite extension", first: "clip.bin", second: "clip.bin", rewrite: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			it, p, _ := newTempTest(t, tt.rewrite)
			dir := it.opts.Dir
			first := queueTempTest(t, it, p, tt.first, 0)
			writeTempTest(t, first, "first payload")
			alias := filepath.Join(dir, tt.second+tempExt)
			switch tt.name {
			case "case alias":
				// force an identity collision on case-sensitive filesystems too.
				if _, err := os.Stat(alias); os.IsNotExist(err) {
					require.NoError(t, os.Link(first.to.Name(), alias))
				} else {
					require.NoError(t, err)
				}
			case "hard link":
				require.NoError(t, os.Link(first.to.Name(), alias))
			case "directory symlink":
				if err := os.Symlink(dir, filepath.Join(dir, "linked")); err != nil {
					t.Skipf("directory symlink unavailable: %v", err)
				}
			}
			second := queueTempTest(t, it, p, tt.second, 1)
			a, err := first.to.Stat()
			require.NoError(t, err)
			b, err := second.to.Stat()
			require.NoError(t, err)
			assert.False(t, os.SameFile(a, b), "downloads share a temporary file")
			assertTempContent(t, first.to.Name(), "first payload")
			assert.Contains(t, p.elemString(second), " -> "+filepath.Join(dir, tt.second))
			writeTempTest(t, second, "second payload")

			firstFinal, secondFinal := tt.first, tt.second
			if tt.rewrite {
				firstFinal, secondFinal = "clip.txt", "clip.txt"
			}
			p.OnDone(first, nil)
			assertTempContent(t, filepath.Join(dir, firstFinal), "first payload")
			p.OnDone(second, nil)
			assertTempContent(t, filepath.Join(dir, secondFinal), "second payload")
			assert.NoError(t, p.err())
			assert.Len(t, it.Finished(), 2)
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

func TestTempFileAvoidsOwnFinalPath(t *testing.T) {
	t.Run("preferred symlink", func(t *testing.T) {
		it, p, _ := newTempTest(t, false)
		path := filepath.Join(it.opts.Dir, "clip.bin")
		require.NoError(t, os.WriteFile(path, []byte("existing payload"), 0o644))
		if err := os.Symlink(path, path+tempExt); err != nil {
			t.Skipf("file symlink unavailable: %v", err)
		}
		e := queueTempTest(t, it, p, "clip.bin", 0)
		assertTempContent(t, path, "existing payload")
		writeTempTest(t, e, "replacement payload")
		p.OnDone(e, nil)
		assert.NoError(t, p.err())
		assertTempContent(t, path, "replacement payload")
	})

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
	first := queueTempTest(t, it, p, "clip.bin", 0)
	writeTempTest(t, first, "first payload")
	first.file.Date = 1
	original := chtimes
	t.Cleanup(func() { chtimes = original })
	renamed, finish := make(chan struct{}), make(chan struct{})
	chtimes = func(string, time.Time, time.Time) error {
		close(renamed)
		<-finish
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.OnDone(first, nil)
	}()
	select {
	case <-renamed:
	case <-done:
		t.Fatalf("worker finished before publication: %v", p.err())
	}

	message := topicTitleTestMessage(2, 0)
	message.Message = "clip.bin"
	result := make(chan bool, 1)
	go func() {
		ok, _ := it.processSingle(t.Context(), message, fakePeer{}, 1)
		result <- ok
	}()
	var ok bool
	early := false
	select {
	case ok = <-result:
		early = true
	case <-time.After(100 * time.Millisecond):
	}
	close(finish)
	<-done
	if !early {
		ok = <-result
	}
	require.NoError(t, it.Err())
	require.True(t, ok)
	assert.False(t, early, "the iterator reserved a temporary file during publication")

	second := it.Value().(*iterElem)
	t.Cleanup(func() { _ = second.to.Close() })
	p.OnAdd(second)
	writeTempTest(t, second, "second payload")
	path := filepath.Join(it.opts.Dir, "clip.bin")
	assertTempContent(t, path, "first payload")
	p.OnDone(second, nil)
	assertTempContent(t, path, "second payload")
	assert.NoError(t, p.err())
}

func TestTempFileRejectsFinalRenameOntoRunningTemp(t *testing.T) {
	for _, tt := range []struct {
		name, contender string
		rewrite         bool
	}{
		{name: "literal destination", contender: "clip.bin.tmp"},
		{name: "rewritten destination alias", contender: "report.bin", rewrite: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			it, p, w := newTempTest(t, tt.rewrite)
			first := queueTempTest(t, it, p, "clip.bin", 0)
			writeTempTest(t, first, "first payload")
			if tt.rewrite {
				require.NoError(t, os.Link(first.to.Name(), filepath.Join(it.opts.Dir, "report.txt")))
			}
			second := queueTempTest(t, it, p, tt.contender, 1)
			writeTempTest(t, second, "second payload")
			p.OnDone(second, nil)
			assert.NotContains(t, it.Finished(), 1)
			assert.ErrorContains(t, p.err(), "1 file(s) failed after download")
			if assert.Len(t, w.lines, 1) {
				assert.Contains(t, w.lines[0], "running download's temporary file")
			}
			assertTempContent(t, first.to.Name(), "first payload")
			assertTempContent(t, second.to.Name(), "second payload")
			p.OnDone(first, nil)
			assert.Contains(t, it.Finished(), 0)
		})
	}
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
