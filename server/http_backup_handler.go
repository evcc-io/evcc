package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/evcc-io/evcc/backup"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
)

var (
	backupService atomic.Pointer[backup.Service]

	backupMu   sync.Mutex
	backupConf backup.Config // effective configuration

	// backupSaveMu serializes configuration changes, so that the stored setting,
	// the effective configuration and the published state always agree
	backupSaveMu sync.Mutex
)

// SetBackupService registers the running automatic backup service
func SetBackupService(s *backup.Service) {
	backupService.Store(s)
}

// SetBackupConfig registers the effective backup configuration with defaults applied
func SetBackupConfig(conf backup.Config) {
	if conf.Configured() {
		conf = conf.WithDefaults()
	}

	backupMu.Lock()
	defer backupMu.Unlock()
	backupConf = conf
}

var backupLog = util.NewLogger("backup")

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

// BackupConfig returns the effective backup configuration, i.e. the last saved one
func BackupConfig() backup.Config {
	backupMu.Lock()
	defer backupMu.Unlock()
	return backupConf
}

func backupStatus() backup.Status {
	if svc := backupService.Load(); svc != nil {
		return svc.Status()
	}
	return backup.Status{}
}

// backupConfigFromRequest decodes and validates the configuration
func backupConfigFromRequest(r *http.Request) (backup.Config, error) {
	var conf backup.Config

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&conf); err != nil {
		return conf, err
	}

	conf.Path = strings.TrimSpace(conf.Path)

	return conf, conf.Validate()
}

// updateBackupHandler validates and stores the backup configuration, it becomes active after restart
func updateBackupHandler(pub publisher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conf, err := backupConfigFromRequest(r)
		if err != nil {
			backupError(w, http.StatusBadRequest, err)
			return
		}

		backupSaveMu.Lock()
		defer backupSaveMu.Unlock()

		if err := settings.SetJson(keys.Backup, conf); err != nil {
			backupError(w, http.StatusInternalServerError, err)
			return
		}
		SetBackupConfig(conf)
		setConfigDirty()

		pub(keys.Backup, globalconfig.ConfigStatus{Config: BackupConfig(), Status: backupStatus()})

		jsonWrite(w, true)
	}
}

// deleteBackupHandler disables automatic backups after restart
func deleteBackupHandler(pub publisher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		backupSaveMu.Lock()
		defer backupSaveMu.Unlock()

		settings.SetString(keys.Backup, "")
		SetBackupConfig(backup.Config{})
		setConfigDirty()

		pub(keys.Backup, globalconfig.ConfigStatus{Status: backupStatus()})

		jsonWrite(w, true)
	}
}

// backupTestHandler checks that the folder is writable
func backupTestHandler(w http.ResponseWriter, r *http.Request) {
	conf, err := backupConfigFromRequest(r)
	if err != nil {
		backupLog.WARN.Printf("folder test failed: %v", err)
		backupError(w, http.StatusBadRequest, err)
		return
	}

	if err := backup.Check(conf.Path); err != nil {
		backupLog.WARN.Printf("folder test for %s failed: %v", conf.Path, err)
		backupError(w, http.StatusBadRequest, err)
		return
	}

	backupLog.INFO.Printf("folder test for %s successful", conf.Path)
	jsonWrite(w, true)
}

// errBackupNotConfigured is returned when a backup is requested without configuration
var errBackupNotConfigured = errors.New("automatic backup not configured")

// backupRunHandler creates a backup immediately
func backupRunHandler(w http.ResponseWriter, r *http.Request) {
	svc := backupService.Load()
	if svc == nil {
		backupError(w, http.StatusBadRequest, errBackupNotConfigured)
		return
	}

	// the service picks up a changed configuration only after restart,
	// never silently back up to the previous folder
	if !svc.Uses(BackupConfig()) {
		backupError(w, http.StatusConflict, backup.ErrRestartRequired)
		return
	}

	// finish the backup even if the browser goes away
	name, err := svc.Backup(context.WithoutCancel(r.Context()))
	switch {
	case errors.Is(err, backup.ErrRunning):
		backupError(w, http.StatusConflict, err)
	case err != nil:
		backupError(w, http.StatusInternalServerError, err)
	default:
		jsonWrite(w, name)
	}
}
