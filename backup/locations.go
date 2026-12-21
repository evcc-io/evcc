package backup

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
)

// Location is a suggested backup folder
type Location struct {
	Path       string
	OtherDrive bool // not on the drive of the database
}

// Locations suggests the mounted drives that are writable as backup folders,
// drives other than the one of the database first
func Locations(dbFile string) []Location {
	dbDir := filepath.Dir(dbFile)
	dbDrive, _ := driveInfo(dbDir)

	res := make([]Location, 0)
	for _, m := range mounts() {
		// the folder of the database is no backup location
		if rel, err := filepath.Rel(m, dbDir); err == nil && !strings.HasPrefix(rel, "..") {
			continue
		}

		drive, writable := driveInfo(m)
		if !writable {
			continue
		}

		res = append(res, Location{
			Path:       m,
			OtherDrive: drive != dbDrive,
		})
	}

	slices.SortFunc(res, func(a, b Location) int {
		if a.OtherDrive != b.OtherDrive {
			if a.OtherDrive {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Path, b.Path)
	})

	return res
}
