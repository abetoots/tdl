package dl

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/go-faster/errors"

	"github.com/iyear/tdl/core/util/fsutil"
)

func (i *iter) openTemp(elem *iterElem, preferred string) error {
	i.tempMu.Lock()
	defer i.tempMu.Unlock()

	for n := 0; ; n++ {
		path := preferred
		if n > 0 {
			path = filepath.Join(filepath.Dir(preferred), fmt.Sprintf(".tdl-%d%s", n, tempExt))
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		created := err == nil
		if errors.Is(err, os.ErrExist) {
			if n > 0 {
				continue
			}
			f, err = os.OpenFile(path, os.O_WRONLY, 0)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		if err != nil {
			if info, statErr := os.Stat(path); statErr == nil && i.tempCollision(elem, info) {
				continue
			}
			return err
		}

		info, err := f.Stat()
		if err == nil && !i.tempCollision(elem, info) {
			if !created {
				err = f.Truncate(0)
			}
			if err == nil {
				elem.to = f
				i.temps[elem] = info
				return nil
			}
		}

		err = errors.Join(err, f.Close())
		if created {
			err = errors.Join(err, os.Remove(path))
		}
		if err != nil {
			return err
		}
	}
}

func (i *iter) tempCollision(elem *iterElem, info os.FileInfo) bool {
	if i.runningTemp(info, nil) || sameFileAtPath(info, elem.finalPath) {
		return true
	}
	for other := range i.temps {
		if sameFileAtPath(info, other.finalPath) {
			return true
		}
	}
	return false
}

func sameFileAtPath(info os.FileInfo, path string) bool {
	stat, err := os.Stat(path)
	return err == nil && os.SameFile(info, stat)
}

func (i *iter) runningTemp(info os.FileInfo, except *iterElem) bool {
	for elem, temp := range i.temps {
		if elem != except && os.SameFile(info, temp) {
			return true
		}
	}
	return false
}

func (i *iter) skipSame(name string, size int64) bool {
	i.tempMu.Lock()
	defer i.tempMu.Unlock()

	stat, err := os.Stat(filepath.Join(i.opts.Dir, name))
	return err == nil && stat.Size() == size &&
		fsutil.GetNameWithoutExt(name) == fsutil.GetNameWithoutExt(stat.Name()) && !i.runningTemp(stat, nil)
}

func (i *iter) removeTemp(elem *iterElem) {
	i.tempMu.Lock()
	defer i.tempMu.Unlock()

	_ = os.Remove(elem.to.Name())
	delete(i.temps, elem)
}
