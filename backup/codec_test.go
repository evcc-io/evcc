package backup

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var sqliteContent = append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte("evcc"), 1000)...)

func TestCodec(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.db")
	enc := filepath.Join(dir, "backup")
	dst := filepath.Join(dir, "dst.db")

	require.NoError(t, os.WriteFile(src, sqliteContent, 0o644))
	require.NoError(t, Encode(src, enc))

	encoded, err := os.ReadFile(enc)
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(encoded, magicGzip))
	assert.Less(t, len(encoded), len(sqliteContent), "compressed")

	require.NoError(t, Decode(enc, dst))
	decoded, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, sqliteContent, decoded)
}

// decodeBytes runs decode on in-memory content
func decodeBytes(content []byte) ([]byte, error) {
	var out bytes.Buffer
	err := decode(&out, bytes.NewReader(content))
	return out.Bytes(), err
}

func TestDecodeRaw(t *testing.T) {
	// raw database, as created by the manual download
	res, err := decodeBytes(sqliteContent)
	require.NoError(t, err)
	assert.Equal(t, sqliteContent, res)
}

func TestDecodeInvalid(t *testing.T) {
	for name, content := range map[string][]byte{
		"empty":       nil,
		"text":        []byte("hello world"),
		"zip":         {0x50, 0x4b, 0x03, 0x04},
		"bad gzip":    {0x1f, 0x8b, 0x00},
		"gzip text":   gzipped(t, []byte("hello world")),
		"double gzip": gzipped(t, gzipped(t, sqliteContent)),
		"encrypted":   []byte("age-encryption.org/v1\n"),
	} {
		_, err := decodeBytes(content)
		assert.ErrorIs(t, err, ErrInvalidBackup, name)
	}
}

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(b)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}
