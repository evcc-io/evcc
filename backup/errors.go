package backup

import (
	"errors"
	"io/fs"
	"syscall"
)

// Configuration errors
var (
	ErrMissingPath     = errors.New("missing folder path")
	ErrRelativePath    = errors.New("folder path must be absolute")
	ErrMissingPassword = errors.New("missing backup password")
)

// Error codes identify common problems so the UI can explain them
const (
	CodeConfig        = "config"        // incomplete or invalid configuration
	CodeAccessDenied  = "accessDenied"  // no write permission
	CodeNotFound      = "notFound"      // folder does not exist
	CodeInvalidBackup = "invalidBackup" // restored file is not a backup
)

// ErrorCode classifies err into one of the Code constants, empty if unknown
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrMissingPath), errors.Is(err, ErrRelativePath), errors.Is(err, ErrMissingPassword):
		return CodeConfig
	case errors.Is(err, ErrInvalidBackup):
		return CodeInvalidBackup
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return CodeAccessDenied
	case errors.Is(err, fs.ErrNotExist):
		return CodeNotFound
	}

	return ""
}
