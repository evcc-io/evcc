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
	return httptest.NewRequest(http.MethodPost, "/api/db/autobackup", strings.NewReader(string(b)))
}

func backupConfig(path string) backup.Config {
	return backup.Config{Schedule: backup.Daily, Time: "03:00", Keep: 7, Path: path}
}

func TestBackupConfigFromRequest(t *testing.T) {
	conf, err := backupConfigFromRequest(backupRequest(t, backupConfig(" /media/usb/evcc ")), backup.Config{})
	require.NoError(t, err)
	assert.Equal(t, "/media/usb/evcc", conf.Path, "trimmed")

	_, err = backupConfigFromRequest(backupRequest(t, backupConfig("")), backup.Config{})
	assert.ErrorIs(t, err, backup.ErrMissingPath)

	_, err = backupConfigFromRequest(backupRequest(t, backup.Config{Path: "/media/usb/evcc"}), backup.Config{})
	assert.Error(t, err, "all fields required")

	_, err = backupConfigFromRequest(backupRequest(t, map[string]any{"unknown": true}), backup.Config{})
	assert.Error(t, err, "unknown field")

	encrypted := backupConfig("/media/usb/evcc")
	encrypted.Encrypt = true
	_, err = backupConfigFromRequest(backupRequest(t, encrypted), backup.Config{})
	assert.ErrorIs(t, err, backup.ErrMissingPassword)

	conf, err = backupConfigFromRequest(backupRequest(t, encrypted), backup.Config{Password: "secret"})
	require.NoError(t, err)
	assert.Equal(t, "secret", conf.Password, "kept without a new password")

	encrypted.Password = "***"
	conf, err = backupConfigFromRequest(backupRequest(t, encrypted), backup.Config{Password: "secret"})
	require.NoError(t, err)
	assert.Equal(t, "secret", conf.Password, "kept with masked password")

	plain := backupConfig("/media/usb/evcc")
	plain.Password = "secret"
	conf, err = backupConfigFromRequest(backupRequest(t, plain), backup.Config{})
	require.NoError(t, err)
	assert.Empty(t, conf.Password, "dropped without encryption")
}

func TestUpdateBackupHandlerChecksFolder(t *testing.T) {
	m := backup.NewManager(nil)
	SetBackupManager(m)
	t.Cleanup(func() { backupManager.Store(nil) })

	var res struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}

	// relative path
	rec := httptest.NewRecorder()
	updateBackupHandler(rec, backupRequest(t, backupConfig("backups")))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Contains(t, res.Error, "absolute")
	assert.Equal(t, backup.CodeConfig, res.Code, "classified for the ui")

	// missing folder is not created
	missing := t.TempDir() + "/usb"
	rec = httptest.NewRecorder()
	updateBackupHandler(rec, backupRequest(t, backupConfig(missing)))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, backup.CodeNotFound, res.Code)
	_, err := os.Stat(missing)
	assert.True(t, os.IsNotExist(err))

	assert.Equal(t, backup.Config{}, m.Config(), "nothing applied")
}

func TestBackupRunNotConfigured(t *testing.T) {
	SetBackupManager(backup.NewManager(nil))
	t.Cleanup(func() { backupManager.Store(nil) })

	rec := httptest.NewRecorder()
	backupRunHandler(rec, httptest.NewRequest(http.MethodPost, "/api/db/autobackup/run", nil))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}
