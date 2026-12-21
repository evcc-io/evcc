//go:build !unix

package backup

func writable(string) bool {
	return true
}
