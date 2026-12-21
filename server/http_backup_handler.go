package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/evcc-io/evcc/backup"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
)

var (
	backupManager atomic.Pointer[backup.Manager]

	// backupSaveMu serializes configuration changes, so that the stored setting
	// and the running service always agree
	backupSaveMu sync.Mutex

	backupLog = util.NewLogger("backup")
)

// SetBackupManager registers the automatic backup manager
func SetBackupManager(m *backup.Manager) {
	backupManager.Store(m)
}

// backupError writes the error together with its backup.ErrorCode, which the UI translates
func backupError(w http.ResponseWriter, status int, err error) {
	w.WriteHeader(status)
	jsonWrite(w, struct {
		Error string `json:"error"`
		Code  string `json:"code,omitempty"`
	}{
		Error: err.Error(),
		Code:  backup.ErrorCode(err),
	})
}

// backupConfigFromRequest decodes and validates the configuration.
// The backup password is write-only, empty or masked keeps the current password.
func backupConfigFromRequest(r *http.Request, current backup.Config) (backup.Config, error) {
	var conf backup.Config

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&conf); err != nil {
		return conf, err
	}

	conf.Path = strings.TrimSpace(conf.Path)
	if !conf.Encrypt {
		conf.Password = ""
	} else if conf.Password == "" || conf.Password == util.Masked(conf.Password) {
		conf.Password = current.Password
	}

	return conf, conf.Validate()
}

// updateBackupHandler checks the folder, stores the configuration and applies it immediately
func updateBackupHandler(w http.ResponseWriter, r *http.Request) {
	m := backupManager.Load()
	if m == nil {
		backupError(w, http.StatusServiceUnavailable, backup.ErrNotConfigured)
		return
	}

	backupSaveMu.Lock()
	defer backupSaveMu.Unlock()

	conf, err := backupConfigFromRequest(r, m.Config())
	if err != nil {
		backupError(w, http.StatusBadRequest, err)
		return
	}

	if err := backup.Check(conf.Path); err != nil {
		backupLog.WARN.Printf("folder test for %s failed: %v", conf.Path, err)
		backupError(w, http.StatusBadRequest, err)
		return
	}

	if err := settings.SetJson(keys.Backup, conf); err != nil {
		backupError(w, http.StatusInternalServerError, err)
		return
	}

	if err := m.Apply(conf); err != nil {
		backupError(w, http.StatusBadRequest, err)
		return
	}

	jsonWrite(w, true)
}

// deleteBackupHandler disables automatic backups immediately
func deleteBackupHandler(w http.ResponseWriter, r *http.Request) {
	m := backupManager.Load()
	if m == nil {
		backupError(w, http.StatusServiceUnavailable, backup.ErrNotConfigured)
		return
	}

	backupSaveMu.Lock()
	defer backupSaveMu.Unlock()

	settings.SetString(keys.Backup, "")
	_ = m.Apply(backup.Config{})

	jsonWrite(w, true)
}

// backupRunHandler creates a backup immediately
func backupRunHandler(w http.ResponseWriter, r *http.Request) {
	m := backupManager.Load()
	if m == nil {
		backupError(w, http.StatusBadRequest, backup.ErrNotConfigured)
		return
	}

	// finish the backup even if the browser goes away
	name, err := m.Backup(context.WithoutCancel(r.Context()))
	switch {
	case errors.Is(err, backup.ErrNotConfigured):
		backupError(w, http.StatusBadRequest, err)
	case errors.Is(err, backup.ErrRunning):
		backupError(w, http.StatusConflict, err)
	case err != nil:
		backupError(w, http.StatusInternalServerError, err)
	default:
		jsonWrite(w, name)
	}
}
