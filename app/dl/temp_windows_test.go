package dl

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWindowsTempFileAliases(t *testing.T) {
	for _, tc := range []struct{ name, alias string }{
		{name: "trailing dot", alias: "clip.bin.tmp."},
		{name: "trailing space", alias: "clip.bin.tmp "},
		{name: "case", alias: "CLIP.BIN.TMP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it, p, w := newTempTest(t, false)
			first := queueTempTest(t, it, p, "clip.bin", 0)
			writeTempTest(t, first, "original bytes")
			info, err := first.to.Stat()
			require.NoError(t, err)
			alias, err := os.Stat(filepath.Join(it.opts.Dir, tc.alias))
			if os.IsNotExist(err) || (err == nil && !os.SameFile(info, alias)) {
				t.Skip("the test filesystem does not alias this path spelling")
			}
			require.NoError(t, err)

			second := queueTempTest(t, it, p, tc.alias, 1)
			writeTempTest(t, second, "contender bytes")
			p.OnDone(second, nil)
			require.Len(t, w.lines, 1)
			assert.Contains(t, w.lines[0], "running download's temporary file")
			assertTempContent(t, second.to.Name(), "contender bytes")
			assertTempContent(t, first.to.Name(), "original bytes")
			p.OnDone(first, nil)
			assertTempContent(t, first.finalPath, "original bytes")
		})
	}
}

func TestWindowsTempFileReplacesExistingDestination(t *testing.T) {
	it, p, _ := newTempTest(t, false)
	elem := queueTempTest(t, it, p, "clip.bin", 0)
	require.NoError(t, os.WriteFile(elem.finalPath, []byte("old bytes"), 0o644))
	writeTempTest(t, elem, "new bytes")
	p.OnDone(elem, nil)
	assert.NoError(t, p.err())
	assertTempContent(t, elem.finalPath, "new bytes")
	assert.NoFileExists(t, elem.to.Name())
}
