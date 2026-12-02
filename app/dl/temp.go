package dl

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type tempPaths struct {
	temp, final string
}

func tempPathKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

func (i *iter) openTemp(elem *iterElem) error {
	i.tempMu.Lock()
	defer i.tempMu.Unlock()

	for n := 0; ; n++ {
		path := elem.finalPath + tempExt
		if n > 0 {
			path = fmt.Sprintf("%s.%d%s", elem.finalPath, n, tempExt)
		}
		key := tempPathKey(path)
		if i.tempNameTaken(key) {
			continue
		}
		file, err := os.Create(path)
		if err != nil {
			return err
		}
		elem.to = file
		i.temps[elem] = tempPaths{temp: key, final: tempPathKey(elem.finalPath)}
		return nil
	}
}

func (i *iter) tempNameTaken(key string) bool {
	for _, paths := range i.temps {
		if key == paths.temp || key == paths.final {
			return true
		}
	}
	return false
}

func (i *iter) removeTemp(elem *iterElem) {
	i.tempMu.Lock()
	defer i.tempMu.Unlock()

	// remove the file before releasing its name, so a new download can't take the name first
	_ = os.Remove(elem.to.Name())
	delete(i.temps, elem)
}
