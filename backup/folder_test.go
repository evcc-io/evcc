package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFolder(t *testing.T) {
	dir := folder(filepath.Join(t.TempDir(), "sub", "dir"))

	// listing a directory that does not exist yet is not an error
	files, err := dir.list()
	require.NoError(t, err)
	assert.Empty(t, files)

	require.NoError(t, dir.put("a.db.gz", strings.NewReader("first")))
	require.NoError(t, dir.put("b.db.gz", strings.NewReader("second")))

	// replacing an existing file
	require.NoError(t, dir.put("a.db.gz", strings.NewReader("replaced")))

	files, err = dir.list()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a.db.gz", "b.db.gz"}, files, "no temp files left behind")

	b, err := os.ReadFile(dir.path("a.db.gz"))
	require.NoError(t, err)
	assert.Equal(t, "replaced", string(b))

	require.NoError(t, dir.delete("a.db.gz"))

	files, err = dir.list()
	require.NoError(t, err)
	assert.Equal(t, []string{"b.db.gz"}, files)
}

func TestFolderPathTraversal(t *testing.T) {
	base := t.TempDir()
	dir := folder(filepath.Join(base, "backups"))

	require.NoError(t, dir.put("../escape.db", strings.NewReader("x")))
	_, err := os.Stat(filepath.Join(base, "escape.db"))
	assert.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Join(base, "backups", "escape.db"))
	assert.NoError(t, err)
}

func TestCheck(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	require.NoError(t, Check(dir), "creates missing folder")

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "test file removed")

	// an existing file with the old probe name is never touched
	existing := filepath.Join(dir, ".evcc-write-test")
	require.NoError(t, os.WriteFile(existing, []byte("user data"), 0o600))
	require.NoError(t, Check(dir))
	b, err := os.ReadFile(existing)
	require.NoError(t, err)
	assert.Equal(t, "user data", string(b))

	entries, err = os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "only the existing file left")

	assert.ErrorIs(t, Check(""), ErrMissingPath)
	assert.ErrorIs(t, Check("evcc"), ErrRelativePath)
}
