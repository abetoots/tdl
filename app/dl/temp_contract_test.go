package dl

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/core/downloader"
)

const (
	tempTestFilename = "clip.bin"
	windowsOS        = "windows"
)

func TestTempFileClosedPathDisappears(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	first := queueTempTest(t, it, p, tempTestFilename, 0)
	require.NoError(t, first.to.Close())
	// moving the closed file simulates a missing entry without deleting it.
	require.NoError(t, os.Rename(first.to.Name(), filepath.Join(it.opts.Dir, "moved.tmp")))
	second := queueTempTest(t, it, p, tempTestFilename, 1)
	assert.Equal(t, first.finalPath+".1"+tempExt, second.to.Name())
	require.ErrorContains(t, p.donePost(first), "rename file")
	assert.NotContains(t, it.temps, first)
	p.OnDone(second, context.Canceled)
}

func TestTempFileCreationMode(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("windows permission bits do not distinguish mode 0600 from 0666")
	}
	it, p, _ := newTempTest(t, false)
	reference, err := os.Create(filepath.Join(it.opts.Dir, "reference.bin"))
	require.NoError(t, err)
	info, err := reference.Stat()
	require.NoError(t, reference.Close())
	require.NoError(t, err)
	for pos := range 2 {
		elem := queueTempTest(t, it, p, tempTestFilename, pos)
		actual, err := elem.to.Stat()
		require.NoError(t, err)
		assert.Equal(t, info.Mode().Perm(), actual.Mode().Perm())
	}
}

func TestTempFilePublishesOverDestinationSymlink(t *testing.T) {
	for _, kind := range []string{"running temp", "loop", "unreadable target"} {
		t.Run(kind, func(t *testing.T) {
			it, p, _ := newTempTest(t, false)
			victim := queueTempTest(t, it, p, "active.bin", 0)
			writeTempTest(t, victim, "active payload")
			elem := queueTempTest(t, it, p, tempTestFilename, 1)
			writeTempTest(t, elem, "new payload")
			target := victim.to.Name()
			switch kind {
			case "loop":
				target = elem.finalPath
			case "unreadable target":
				if runtime.GOOS == windowsOS || os.Geteuid() == 0 {
					t.Skip("requires unix permission bits and an unprivileged user")
				}
				unreadable := filepath.Join(it.opts.Dir, "unreadable")
				require.NoError(t, os.Mkdir(unreadable, 0o700))
				target = filepath.Join(unreadable, "target")
				require.NoError(t, os.WriteFile(target, nil, 0o644))
				require.NoError(t, os.Chmod(unreadable, 0))
				t.Cleanup(func() { _ = os.Chmod(unreadable, 0o700) })
			}
			if err := os.Symlink(target, elem.finalPath); err != nil {
				t.Skipf("file symlink unavailable: %v", err)
			}
			p.OnDone(elem, nil)
			assert.NoError(t, p.err())
			assertTempContent(t, elem.finalPath, "new payload")
			assertTempContent(t, victim.to.Name(), "active payload")
			p.OnDone(victim, nil)
		})
	}
}

func TestTempFileMIMEFailureDoesNotFinish(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("windows cannot move a file while its download handle is open")
	}
	it, p, w := newTempTest(t, true)
	elem := queueTempTest(t, it, p, tempTestFilename, 0)
	require.NoError(t, os.Rename(elem.to.Name(), elem.to.Name()+".moved"))
	require.NoError(t, os.Mkdir(elem.to.Name(), 0o755))
	p.OnDone(elem, nil)
	assert.NotContains(t, it.Finished(), elem.logicalPos)
	assert.NotContains(t, it.temps, elem)
	assert.ErrorContains(t, p.err(), "1 file(s) failed after download")
	require.Len(t, w.lines, 1)
	assert.Contains(t, w.lines[0], "detect mime")
	assert.NoDirExists(t, elem.finalPath)
}

type tempDownloadIter struct {
	*iter
	next int
}

func (it *tempDownloadIter) Next(ctx context.Context) bool {
	if it.next == 12 || ctx.Err() != nil {
		return false
	}
	message := topicTitleTestMessage(it.next+1, 0)
	message.Message = tempTestFilename
	ok, _ := it.processSingle(ctx, message, fakePeer{}, it.next)
	it.next++
	return ok
}

func (it *tempDownloadIter) Value() downloader.Elem {
	elem := it.iter.Value().(*iterElem)
	elem.file.Size = int64(len(downloadTestContent))
	elem.file.InputFileLoc = &tg.InputDocumentFileLocation{}
	elem.file.DC = 2
	if elem.logicalPos%3 == 0 {
		elem.file.DC = 3
	}
	return elem
}

func TestTempFileConcurrentDownloader(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	pool := downloadTestPool{invokers: map[int]tg.Invoker{3: downloadTestInvoker{err: fmt.Errorf("mock download failure")}}}
	d := downloader.New(downloader.Options{Pool: pool, Threads: 1, Iter: &tempDownloadIter{iter: it}, Progress: p})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	assert.ErrorContains(t, d.Download(ctx, 4), "4 file(s) failed to download")
	assert.NoError(t, p.err())
	assert.Len(t, it.Finished(), 8)
	assert.Empty(t, it.temps)
	assertTempContent(t, filepath.Join(it.opts.Dir, tempTestFilename), downloadTestContent)
}

func TestTempFileChecksAllRunningElements(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	for pos, name := range []string{tempTestFilename + tempExt, tempTestFilename + ".1" + tempExt, tempTestFilename + ".2" + tempExt} {
		elem := queueTempTest(t, it, p, name, pos)
		writeTempTest(t, elem, name)
	}
	contender := queueTempTest(t, it, p, tempTestFilename, 3)
	assert.Equal(t, contender.finalPath+".3"+tempExt, contender.to.Name())
}

func TestTempFileCleansPathBeforeComparing(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	first := queueTempTest(t, it, p, tempTestFilename, 0)
	writeTempTest(t, first, "first payload")
	require.NoError(t, os.Mkdir(filepath.Join(it.opts.Dir, "sub"), 0o755))
	sep := string(os.PathSeparator)
	unclean := it.opts.Dir + sep + "sub" + sep + ".." + sep + tempTestFilename
	second := &iterElem{finalPath: unclean}
	require.NoError(t, it.openTemp(second, unclean+tempExt))
	t.Cleanup(func() { _ = second.to.Close() })
	assert.Equal(t, first.finalPath+".1"+tempExt, filepath.Clean(second.to.Name()))
	assertTempContent(t, first.to.Name(), "first payload")
	require.NoError(t, second.to.Close())
	it.removeTemp(second)
	p.OnDone(first, context.Canceled)
}

func TestTempFileCreationErrorStopsBeforeTransfer(t *testing.T) {
	for _, tc := range []struct {
		name, final string
		directory   bool
	}{
		{name: "directory", final: tempTestFilename, directory: true},
		{name: "too long", final: strings.Repeat("x", 256)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it, _, _ := newTempTest(t, false)
			preferred := filepath.Join(it.opts.Dir, tc.final+tempExt)
			if tc.directory {
				require.NoError(t, os.Mkdir(preferred, 0o755))
			}
			message := topicTitleTestMessage(1, 0)
			message.Message = tc.final
			ok, skip := it.processSingle(t.Context(), message, fakePeer{}, 0)
			assert.False(t, ok)
			assert.False(t, skip)
			assert.ErrorContains(t, it.Err(), "create file")
			assert.Empty(t, it.elem)
			assert.Empty(t, it.temps)
			if tc.directory {
				assert.DirExists(t, preferred)
			}
			for len(it.elem) > 0 {
				require.NoError(t, it.Value().(*iterElem).to.Close())
			}
		})
	}
}
