//go:build unix

package backup

import "syscall"

func writable(path string) bool {
	const writeAccess = 2 // W_OK
	return syscall.Access(path, writeAccess) == nil
}
