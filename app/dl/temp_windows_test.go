package dl

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWindowsTempFileCaseAlias(t *testing.T) {
	it, p, w := newTempTest(t, false)
	first := queueTempTest(t, it, p, tempTestFilename, 0)
	writeTempTest(t, first, "original bytes")

	second := queueTempTest(t, it, p, "CLIP.BIN.TMP", 1)
	writeTempTest(t, second, "contender bytes")
	p.OnDone(second, nil)
	require.Len(t, w.lines, 1)
	assert.Contains(t, w.lines[0], "running download's temporary file")
	assertTempContent(t, second.to.Name(), "contender bytes")
	assertTempContent(t, first.to.Name(), "original bytes")
	p.OnDone(first, nil)
	assertTempContent(t, first.finalPath, "original bytes")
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
