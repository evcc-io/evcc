package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/backup"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func backupRequest(t *testing.T, conf any) *http.Request {
	t.Helper()
	b, err := json.Marshal(conf)
	require.NoError(t, err)
	return httptest.NewRequest(http.MethodPost, "/api/config/backup", strings.NewReader(string(b)))
}

func TestBackupConfigFromRequest(t *testing.T) {
	conf, err := backupConfigFromRequest(backupRequest(t, backup.Config{Path: " /media/usb/evcc "}))
	require.NoError(t, err)
	assert.Equal(t, "/media/usb/evcc", conf.Path, "trimmed")

	_, err = backupConfigFromRequest(backupRequest(t, backup.Config{}))
	assert.ErrorIs(t, err, backup.ErrMissingPath)

	_, err = backupConfigFromRequest(backupRequest(t, map[string]any{"unknown": true}))
	assert.Error(t, err, "unknown field")
}

func TestBackupTestHandler(t *testing.T) {
	rec := httptest.NewRecorder()
	backupTestHandler(rec, backupRequest(t, backup.Config{Path: t.TempDir()}))
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// relative path
	rec = httptest.NewRecorder()
	backupTestHandler(rec, backupRequest(t, backup.Config{Path: "backups"}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	var res struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Contains(t, res.Error, "absolute")
	assert.Equal(t, backup.CodeConfig, res.Code, "classified for the ui")
}

func TestBackupRunRequiresRestartAfterChange(t *testing.T) {
	running := backup.Config{Path: t.TempDir()}
	svc, err := backup.New(running, nil)
	require.NoError(t, err)

	SetBackupService(svc)
	t.Cleanup(func() {
		backupService.Store(nil)
		SetBackupConfig(backup.Config{})
	})

	// saved configuration points to a different folder than the running service
	saved := backup.Config{Path: t.TempDir()}
	SetBackupConfig(saved)

	rec := httptest.NewRecorder()
	backupRunHandler(rec, httptest.NewRequest(http.MethodPost, "/api/config/backup/run", nil))
	assert.Equal(t, http.StatusConflict, rec.Code)

	var res struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, errBackupRestartRequired.Error(), res.Error)

	entries, err := os.ReadDir(running.Path)
	require.NoError(t, err)
	assert.Empty(t, entries, "no backup to the previous folder")

	assert.Equal(t, saved.WithDefaults(), BackupConfig(), "published config is the saved one with defaults")
}
