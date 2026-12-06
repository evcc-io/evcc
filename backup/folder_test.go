package backup

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func content(s string) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := io.WriteString(w, s)
		return err
	}
}

func TestFolder(t *testing.T) {
	dir := folder(t.TempDir())

	require.NoError(t, dir.put("a.db.gz", content("first")))
	require.NoError(t, dir.put("b.db.gz", content("second")))

	// replacing an existing file
	require.NoError(t, dir.put("a.db.gz", content("replaced")))

	files, err := dir.list()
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

func TestFolderMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not", "mounted")
	dir := folder(path)

	// listing a folder that does not exist is not an error
	files, err := dir.list()
	require.NoError(t, err)
	assert.Empty(t, files)

	// writing never creates the folder, e.g. on the root filesystem instead of a missing mount
	assert.ErrorIs(t, dir.put("a.db.gz", content("x")), os.ErrNotExist)
	_, err = os.Stat(path)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestFolderWriteError(t *testing.T) {
	dir := folder(t.TempDir())

	require.Error(t, dir.put("a.db.gz", func(io.Writer) error { return io.ErrUnexpectedEOF }))

	files, err := dir.list()
	require.NoError(t, err)
	assert.Empty(t, files, "no partial file left behind")
}

func TestFolderPathTraversal(t *testing.T) {
	base := t.TempDir()
	dir := folder(filepath.Join(base, "backups"))
	require.NoError(t, os.Mkdir(string(dir), 0o755))

	require.NoError(t, dir.put("../escape.db", content("x")))
	_, err := os.Stat(filepath.Join(base, "escape.db"))
	assert.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Join(base, "backups", "escape.db"))
	assert.NoError(t, err)
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, Check(dir))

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

	// the folder is never created as a side effect
	missing := filepath.Join(dir, "typo")
	assert.ErrorIs(t, Check(missing), os.ErrNotExist)
	_, err = os.Stat(missing)
	assert.ErrorIs(t, err, os.ErrNotExist)

	assert.ErrorIs(t, Check(""), ErrMissingPath)
	assert.ErrorIs(t, Check("evcc"), ErrRelativePath)
}
