package dl

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/go-faster/errors"
)

var sameFile = os.SameFile

var alternateTempName = func() string {
	var random [8]byte
	rand.Read(random[:])
	return fmt.Sprintf(".tdl-%x%s", random, tempExt)
}

func (i *iter) openTemp(elem *iterElem, preferred string) error {
	i.tempMu.Lock()
	defer i.tempMu.Unlock()

	file, info, err := i.openPreferredTemp(elem, preferred)
	if err != nil {
		return err
	}
	if file == nil {
		for range 10 {
			path := filepath.Join(filepath.Dir(preferred), alternateTempName())
			file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
			if !errors.Is(err, os.ErrExist) {
				break
			}
		}
		if err != nil {
			return err
		}
		info, _ = file.Stat()
	}
	elem.to = file
	i.temps[elem] = info
	return nil
}

func (i *iter) openPreferredTemp(elem *iterElem, path string) (*os.File, os.FileInfo, error) {
	entry, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	var existing os.FileInfo
	if entry != nil {
		if entry.IsDir() {
			return nil, nil, errors.Errorf("temporary path %q is a directory", path)
		}
		isLink := entry.Mode()&os.ModeSymlink != 0
		if !entry.Mode().IsRegular() && !isLink {
			return nil, nil, nil
		}
		existing, err = os.Stat(path)
		if err != nil && (!isLink || !errors.Is(err, os.ErrNotExist)) {
			return nil, nil, nil
		}
	}

	resolved := resolvedTempPath(path)
	conflicts := func(other string) bool {
		return strings.EqualFold(resolved, resolvedTempPath(other)) || tempMatchOrUncertain(other, existing)
	}
	if conflicts(elem.finalPath) {
		return nil, nil, nil
	}
	for other, openInfo := range i.temps {
		if existing != nil && openInfo != nil && sameFile(existing, openInfo) {
			return nil, nil, nil
		}
		if conflicts(other.to.Name()) || conflicts(other.finalPath) {
			return nil, nil, nil
		}
	}
	// windows can miss long aliases, but will not unlink an open temp.
	if entry != nil {
		if err := syscall.Unlink(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if errors.Is(err, os.ErrExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	info, _ := file.Stat()
	for other := range i.temps {
		if tempMatchOrUncertain(other.finalPath, info) {
			_ = file.Close()
			_ = syscall.Unlink(path)
			return nil, nil, nil
		}
	}
	return file, info, nil
}

func tempMatchOrUncertain(path string, file os.FileInfo) bool {
	other, err := os.Stat(path)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	return file != nil && sameFile(file, other)
}

func resolvedTempPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	name := filepath.Base(path)
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, name)
	}
	return filepath.Clean(path)
}

func (i *iter) removeTemp(elem *iterElem) {
	i.tempMu.Lock()
	defer i.tempMu.Unlock()

	_ = os.Remove(elem.to.Name())
	delete(i.temps, elem)
}
