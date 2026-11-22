package backup

import (
	"errors"
	"io/fs"
	"syscall"

	"github.com/evcc-io/evcc/util/locale"
)

// Configuration errors
var (
	ErrMissingPath  = errors.New("missing folder path")
	ErrRelativePath = errors.New("folder path must be absolute")
)

// Error codes identify common problems so the UI can explain them
const (
	CodeConfig       = "config"       // incomplete or invalid configuration
	CodeAccessDenied = "accessDenied" // no write permission
	CodeNotFound     = "notFound"     // folder does not exist
)

// ErrorCode classifies err into one of the Code constants, empty if unknown
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrMissingPath), errors.Is(err, ErrRelativePath):
		return CodeConfig
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return CodeAccessDenied
	case errors.Is(err, fs.ErrNotExist):
		return CodeNotFound
	}

	return ""
}

// Reason explains err in the configured language, e.g. for notifications.
// Unknown errors are returned as they are.
func Reason(err error) string {
	code := ErrorCode(err)
	if code == "" || locale.Localizer == nil {
		return err.Error()
	}

	msg, lerr := locale.Localizer.Localize(&locale.Config{MessageID: "config.backup.error." + code})
	if lerr != nil || msg == "" {
		return err.Error()
	}

	return msg
}
