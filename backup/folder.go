package backup

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// tmpPrefix marks incomplete files. Files are renamed to their final name once complete,
// so an interrupted write never looks like a valid backup.
const tmpPrefix = ".evcc-upload-"

// checkFile is written and removed to verify that the folder is writable
const checkFile = ".evcc-write-test"

// folder stores backups in a local directory, e.g. a USB stick or a network share mounted by the OS
type folder string

func (dir folder) path(name string) string {
	// never escape the configured directory
	return filepath.Join(string(dir), filepath.Base(name))
}

// put stores the content under the given file name, replacing an existing file
func (dir folder) put(name string, r io.Reader) error {
	if err := os.MkdirAll(string(dir), 0o755); err != nil {
		return err
	}

	// write to a temp file first so that an interrupted write never leaves a truncated backup
	tmp, err := os.CreateTemp(string(dir), tmpPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmp.Name(), dir.path(name))
}

// list returns the names of all files in the folder
func (dir folder) list() ([]string, error) {
	entries, err := os.ReadDir(string(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var res []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			res = append(res, e.Name())
		}
	}
	return res, nil
}

// delete removes the file with the given name
func (dir folder) delete(name string) error {
	return os.Remove(dir.path(name))
}

// Check verifies that the backup folder is writable
func Check(path string) error {
	if err := validatePath(path); err != nil {
		return err
	}

	dir := folder(path)
	if err := dir.put(checkFile, strings.NewReader("evcc")); err != nil {
		return err
	}

	return dir.delete(checkFile)
}
