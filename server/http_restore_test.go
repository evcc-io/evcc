package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/backup"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRestoreRejectsInvalidFile(t *testing.T) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	fw, err := mw.CreateFormFile("file", "backup")
	require.NoError(t, err)
	_, err = fw.Write([]byte("not a database"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/db/restore", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	rec := httptest.NewRecorder()
	restoreDatabase(func() { t.Fatal("restore must not proceed") })(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	var res struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, backup.ErrInvalidBackup.Error(), res.Error)
}

func restoreFolderRequest(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/db/restore/folder", strings.NewReader(body))
	shutdown := func() { t.Fatal("restore must not proceed") }

	rec := httptest.NewRecorder()
	restoreBackupFolder(shutdown)(rec, req)

	return rec
}

func TestRestoreFolderRejectsBadInput(t *testing.T) {
	dir := t.TempDir()
	name := "evcc-backup-2026-11-22--03-00-00.db.gz"
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("corrupt"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600))

	SetBackupConfig(backup.Config{})
	rec := restoreFolderRequest(t, `{"file":"`+name+`"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "not configured")

	SetBackupConfig(backup.Config{Path: dir})
	t.Cleanup(func() { SetBackupConfig(backup.Config{}) })

	for _, tc := range []struct {
		name   string
		body   string
		status int
		err    string
	}{
		{"corrupt backup", `{"file":"` + name + `"}`, http.StatusBadRequest, backup.ErrInvalidBackup.Error()},
		{"unrelated file", `{"file":"notes.txt"}`, http.StatusNotFound, backup.ErrNotFound.Error()},
		{"path traversal", `{"file":"../` + name + `"}`, http.StatusNotFound, backup.ErrNotFound.Error()},
		{"missing file", `{"file":"evcc-backup-2026-01-01--03-00-00.db.gz"}`, http.StatusNotFound, backup.ErrNotFound.Error()},
		{"password no longer supported", `{"file":"` + name + `","password":"x"}`, http.StatusBadRequest, `json: unknown field "password"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := restoreFolderRequest(t, tc.body)
			assert.Equal(t, tc.status, rec.Code)

			var res struct {
				Error string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
			assert.Equal(t, tc.err, res.Error)
		})
	}
}

func TestRestoreFolderReadOnly(t *testing.T) {
	dir := t.TempDir()
	name := "evcc-backup-2026-11-22--03-00-00.db.gz"
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("corrupt"), 0o600))

	// e.g. a network share mounted read-only
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	SetBackupConfig(backup.Config{Path: dir})
	t.Cleanup(func() { SetBackupConfig(backup.Config{}) })

	rec := restoreFolderRequest(t, `{"file":"`+name+`"}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "decoded outside the folder")

	var res struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, backup.ErrInvalidBackup.Error(), res.Error)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "nothing written to the folder")
}
