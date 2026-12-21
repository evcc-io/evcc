//go:build !linux && !darwin

package backup

import "os"

// mounts returns the drive letters of Windows, nothing on other systems
func mounts() []string {
	var res []string
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if fi, err := os.Stat(root); err == nil && fi.IsDir() {
			res = append(res, root)
		}
	}
	return res
}

// driveInfo returns the drive and the write access of the folder
func driveInfo(path string) (uint64, bool) {
	if len(path) < 2 || path[1] != ':' {
		return 0, false
	}
	// write access is not determined
	return uint64(path[0] &^ 0x20), true
}
