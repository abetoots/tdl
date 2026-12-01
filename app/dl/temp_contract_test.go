package dl

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/core/downloader"
	"github.com/iyear/tdl/core/tmedia"
)

const (
	tempTestFilename = "clip.bin"
	windowsOS        = "windows"
)

func setTestSameFile(t *testing.T, compare func(os.FileInfo, os.FileInfo) bool) {
	t.Helper()
	original := sameFile
	t.Cleanup(func() { sameFile = original })
	sameFile = compare
}

func withinTempTimeout(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("temporary file operation timed out")
	}
}

func openTempWithinTimeout(t *testing.T, it *iter, final string) *iterElem {
	t.Helper()
	elem := &iterElem{finalPath: final, file: &tmedia.Media{}}
	var err error
	withinTempTimeout(t, func() { err = it.openTemp(elem, final+tempExt) })
	require.NoError(t, err)
	t.Cleanup(func() { _ = elem.to.Close() })
	return elem
}

func TestTempFileBadIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		same bool
	}{
		{name: "always true", same: true},
		{name: "always false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestSameFile(t, func(os.FileInfo, os.FileInfo) bool { return tc.same })
			it, p, _ := newTempTest(t, false)
			final := filepath.Join(it.opts.Dir, tempTestFilename)
			require.NoError(t, os.WriteFile(final, []byte("existing"), 0o644))
			first := openTempWithinTimeout(t, it, final)
			second := openTempWithinTimeout(t, it, final)
			assert.NotEqual(t, first.to.Name(), second.to.Name())
			assertTempContent(t, final, "existing")
			writeTempTest(t, first, "first")
			writeTempTest(t, second, "second")
			require.NoError(t, first.to.Close())
			finished := make(chan error, 1)
			go func() { finished <- p.donePost(first) }()
			third := openTempWithinTimeout(t, it, filepath.Join(it.opts.Dir, "third.bin"))
			select {
			case err := <-finished:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("publishing over an existing file timed out")
			}
			assertTempContent(t, final, "first")
			assertTempContent(t, second.to.Name(), "second")
			require.NoError(t, second.to.Close())
			var err error
			withinTempTimeout(t, func() { err = p.donePost(second) })
			require.NoError(t, err)
			assertTempContent(t, final, "second")
			require.NoError(t, third.to.Close())
			it.removeTemp(third)
		})
	}
}

func TestTempFileIdentityFalsePaths(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(fmt.Sprintf("directory link %t", linked), func(t *testing.T) {
			setTestSameFile(t, func(os.FileInfo, os.FileInfo) bool { return false })
			it, p, _ := newTempTest(t, false)
			dir := it.opts.Dir
			alias := dir
			if linked {
				alias = filepath.Join(dir, "link")
				if err := os.Symlink(dir, alias); err != nil {
					t.Skipf("directory symlink unavailable: %v", err)
				}
			}
			final := filepath.Join(dir, tempTestFilename)
			first := openTempWithinTimeout(t, it, final)
			writeTempTest(t, first, "first")
			second := openTempWithinTimeout(t, it, filepath.Join(alias, tempTestFilename))
			assertTempContent(t, first.to.Name(), "first")
			assert.Regexp(t, `^\.tdl-[0-9a-f]{16}\.tmp$`, filepath.Base(second.to.Name()))
			contender := openTempWithinTimeout(t, it, filepath.Join(alias, "clip.bin.tmp"))
			writeTempTest(t, contender, "contender")
			require.NoError(t, contender.to.Close())
			require.ErrorContains(t, p.donePost(contender), "running download's temporary file")
			assertTempContent(t, contender.to.Name(), "contender")
			assertTempContent(t, first.to.Name(), "first")
			require.NoError(t, first.to.Close())
			require.NoError(t, p.donePost(first))
			assertTempContent(t, final, "first")
		})
	}
}

func TestTempFileMixedIdentityKeepsBoth(t *testing.T) {
	it, p, w := newTempTest(t, false)
	first := queueTempTest(t, it, p, "first.bin", 0)
	second := queueTempTest(t, it, p, "second.bin", 1)
	writeTempTest(t, first, "first")
	writeTempTest(t, second, "second")
	require.NoError(t, os.WriteFile(second.finalPath, []byte("published"), 0o644))
	setTestSameFile(t, func(a, b os.FileInfo) bool {
		return a.Name() == "second.bin" && b.Name() == "first.bin.tmp"
	})
	p.OnDone(second, nil)
	require.Len(t, w.lines, 1)
	assert.Contains(t, w.lines[0], "running download's temporary file")
	assert.NotContains(t, it.Finished(), second.logicalPos)
	assertTempContent(t, second.finalPath, "published")
	assertTempContent(t, second.to.Name(), "second")
	assertTempContent(t, first.to.Name(), "first")
	p.OnDone(first, nil)
	assert.Contains(t, it.Finished(), first.logicalPos)
	assertTempContent(t, first.finalPath, "first")
}

func TestTempFileClosedPathDisappears(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	final := filepath.Join(it.opts.Dir, tempTestFilename)
	first := openTempWithinTimeout(t, it, final)
	require.NoError(t, first.to.Close())
	// move the closed file away so the iterator sees the same missing entry as an unlink.
	require.NoError(t, os.Rename(first.to.Name(), filepath.Join(it.opts.Dir, "moved.tmp")))
	setTestSameFile(t, func(os.FileInfo, os.FileInfo) bool { return true })
	second := openTempWithinTimeout(t, it, final)
	require.Error(t, p.donePost(first))
	require.NoError(t, second.to.Close())
	it.removeTemp(second)
}

func TestTempFilePreservesMovedActiveBytes(t *testing.T) {
	it, _, _ := newTempTest(t, false)
	first := openTempWithinTimeout(t, it, filepath.Join(it.opts.Dir, tempTestFilename))
	writeTempTest(t, first, "first payload")
	require.NoError(t, first.to.Close())
	final := filepath.Join(it.opts.Dir, "moved.bin")
	preferred := final + tempExt
	require.NoError(t, os.Rename(first.to.Name(), preferred))
	second := openTempWithinTimeout(t, it, final)
	assert.NotEqual(t, preferred, second.to.Name())
	assertTempContent(t, preferred, "first payload")
}

func TestTempFileReplacesLeftoversSafely(t *testing.T) {
	const dangling = "dangling"
	for _, kind := range []string{"hard link", "symlink", dangling, "directory", "read only"} {
		t.Run(kind, func(t *testing.T) {
			it, p, _ := newTempTest(t, false)
			final := filepath.Join(it.opts.Dir, tempTestFilename)
			preferred := final + tempExt
			userFile := filepath.Join(it.opts.Dir, "user.bin")
			if kind != dangling {
				require.NoError(t, os.WriteFile(userFile, []byte("user data"), 0o644))
			}
			switch kind {
			case "hard link":
				require.NoError(t, os.Link(userFile, preferred))
			case "symlink", dangling:
				if err := os.Symlink(userFile, preferred); err != nil {
					t.Skipf("file symlink unavailable: %v", err)
				}
			case "directory":
				require.NoError(t, os.Mkdir(preferred, 0o755))
				elem := &iterElem{finalPath: final}
				err := it.openTemp(elem, preferred)
				if elem.to != nil {
					require.NoError(t, elem.to.Close())
				}
				assert.Error(t, err)
				assert.DirExists(t, preferred)
				return
			case "read only":
				require.NoError(t, os.WriteFile(preferred, []byte("leftover"), 0o444))
				t.Cleanup(func() { _ = os.Chmod(preferred, 0o644) })
			}
			elem := openTempWithinTimeout(t, it, final)
			if kind != "read only" {
				assert.Equal(t, preferred, elem.to.Name())
			}
			writeTempTest(t, elem, "new data")
			require.NoError(t, elem.to.Close())
			require.NoError(t, p.donePost(elem))
			assertTempContent(t, final, "new data")
			if kind == dangling {
				assert.NoFileExists(t, userFile)
			} else {
				assertTempContent(t, userFile, "user data")
			}
		})
	}
}

func TestTempFileAlternatesRetryExclusiveInDirectory(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	dir := filepath.Join(it.opts.Dir, "nested")
	require.NoError(t, os.Mkdir(dir, 0o755))
	occupied := filepath.Join(dir, ".tdl-0000000000000001.tmp")
	require.NoError(t, os.WriteFile(occupied, []byte("existing"), 0o644))
	old := alternateTempName
	t.Cleanup(func() { alternateTempName = old })
	attempt := 0
	alternateTempName = func() string {
		attempt++
		return fmt.Sprintf(".tdl-%016x.tmp", attempt)
	}
	var elements []*iterElem
	for pos := range 4 {
		elem := queueTempTest(t, it, p, filepath.Join("nested", tempTestFilename), pos)
		assert.Equal(t, dir, filepath.Dir(elem.to.Name()))
		if pos > 0 {
			assert.Equal(t, fmt.Sprintf(".tdl-%016x.tmp", pos+1), filepath.Base(elem.to.Name()))
		}
		writeTempTest(t, elem, fmt.Sprint(pos))
		elements = append(elements, elem)
	}
	p.OnDone(elements[1], context.Canceled)
	assert.NoFileExists(t, elements[1].to.Name())
	assertTempContent(t, elements[0].to.Name(), "0")
	assertTempContent(t, occupied, "existing")
	for _, pos := range []int{0, 2, 3} {
		p.OnDone(elements[pos], nil)
		assertTempContent(t, elements[pos].finalPath, fmt.Sprint(pos))
	}
}

func TestTempFileAlternatesBounded(t *testing.T) {
	it, _, _ := newTempTest(t, false)
	final := filepath.Join(it.opts.Dir, tempTestFilename)
	openTempWithinTimeout(t, it, final)
	const name = ".tdl-0000000000000001.tmp"
	require.NoError(t, os.WriteFile(filepath.Join(it.opts.Dir, name), nil, 0o644))
	old := alternateTempName
	t.Cleanup(func() { alternateTempName = old })
	attempts := 0
	alternateTempName = func() string { attempts++; return name }
	var err error
	withinTempTimeout(t, func() { err = it.openTemp(&iterElem{finalPath: final}, final+tempExt) })
	require.Error(t, err)
	assert.Equal(t, 10, attempts)
}

func TestTempFileCreationMode(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("windows permission bits do not distinguish mode 0600 from 0666")
	}
	it, _, _ := newTempTest(t, false)
	reference, err := os.Create(filepath.Join(it.opts.Dir, "reference.bin"))
	require.NoError(t, err)
	info, err := reference.Stat()
	require.NoError(t, reference.Close())
	require.NoError(t, err)
	final := filepath.Join(it.opts.Dir, tempTestFilename)
	for range 2 {
		elem := openTempWithinTimeout(t, it, final)
		actual, err := elem.to.Stat()
		require.NoError(t, err)
		assert.Equal(t, info.Mode().Perm(), actual.Mode().Perm())
	}
}

func TestTempFileUncertainIdentityPreservesLeftover(t *testing.T) {
	const preferredLookup = "preferred lookup"
	for _, kind := range []string{"false positive", "running final lookup", preferredLookup} {
		t.Run(kind, func(t *testing.T) {
			it, _, _ := newTempTest(t, false)
			final := filepath.Join(it.opts.Dir, tempTestFilename)
			preferred := final + tempExt
			if kind != preferredLookup {
				require.NoError(t, os.WriteFile(preferred, []byte("leftover"), 0o644))
			}
			var loop string
			switch kind {
			case "false positive":
				require.NoError(t, os.WriteFile(final, []byte("existing"), 0o644))
				setTestSameFile(t, func(os.FileInfo, os.FileInfo) bool { return true })
			case "running final lookup":
				other := openTempWithinTimeout(t, it, filepath.Join(it.opts.Dir, "other.bin"))
				loop = other.finalPath
			case preferredLookup:
				loop = preferred
			}
			if loop != "" {
				if err := os.Symlink(loop, loop); err != nil {
					t.Skipf("file symlink unavailable: %v", err)
				}
			}
			elem := openTempWithinTimeout(t, it, final)
			assert.NotEqual(t, preferred, elem.to.Name())
			if kind == preferredLookup {
				target, err := os.Readlink(preferred)
				require.NoError(t, err)
				assert.Equal(t, loop, target)
			} else {
				assertTempContent(t, preferred, "leftover")
			}
		})
	}
}

func TestTempFileNeverUnlinksDirectory(t *testing.T) {
	it, _, _ := newTempTest(t, false)
	final := filepath.Join(it.opts.Dir, tempTestFilename)
	preferred := final + tempExt
	require.NoError(t, os.WriteFile(final, []byte("final"), 0o644))
	require.NoError(t, os.WriteFile(preferred, []byte("leftover"), 0o644))
	var swapErr error
	setTestSameFile(t, func(os.FileInfo, os.FileInfo) bool {
		// swap the inspected entry between stat and unlink.
		swapErr = os.Rename(preferred, preferred+".moved")
		if swapErr == nil {
			swapErr = os.Mkdir(preferred, 0o755)
		}
		return false
	})
	elem := openTempWithinTimeout(t, it, final)
	require.NoError(t, swapErr)
	assert.DirExists(t, preferred)
	assert.NotEqual(t, preferred, elem.to.Name())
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
	for _, name := range []string{"first.bin", "second.bin", "last.bin"} {
		elem := queueTempTest(t, it, p, name, len(it.temps))
		writeTempTest(t, elem, name)
	}
	// force a miss before the hit regardless of map iteration order.
	otherCalls := 0
	setTestSameFile(t, func(a, b os.FileInfo) bool {
		if a.Name() != "destination.bin" || b.Name() == "destination.bin.tmp" {
			return false
		}
		otherCalls++
		return otherCalls == 3
	})
	contender := queueTempTest(t, it, p, "destination.bin", 3)
	writeTempTest(t, contender, "contender")
	require.NoError(t, os.WriteFile(contender.finalPath, []byte("existing"), 0o644))
	p.OnDone(contender, nil)
	assert.Equal(t, 3, otherCalls)
	assert.ErrorContains(t, p.err(), "1 file(s) failed after download")
	assertTempContent(t, contender.to.Name(), "contender")
}
