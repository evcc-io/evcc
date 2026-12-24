package backup

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// mountTypes are the common file systems of drives and network shares
var mountTypes = []string{
	"vfat", "exfat", "ntfs", "ntfs3", "fuseblk", "ext4", "btrfs", "xfs", "nfs", "nfs4", "cifs",
}

// systemPaths are never suggested
var systemPaths = []string{
	"/boot", "/etc", "/usr", "/nix", "/var/log", "/var/lib/docker", "/var/lib/kubelet",
}

var mountEscapes = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// Locations suggests the writable mounted drives as backup folders, except the one holding the database.
// Linux only, other systems have no suggestions.
func Locations(dbFile string) []string {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer f.Close()

	dbDir := filepath.Dir(dbFile)

	res := slices.DeleteFunc(parseMountInfo(f), func(m string) bool {
		if rel, err := filepath.Rel(m, dbDir); err == nil && !strings.HasPrefix(rel, "..") {
			return true
		}
		// single files are mounted into containers
		fi, err := os.Stat(m)
		return err != nil || !fi.IsDir() || !writable(m)
	})
	slices.Sort(res)

	return res
}

// parseMountInfo returns the mount points of /proc/self/mountinfo outside the system
func parseMountInfo(r io.Reader) []string {
	var res []string

	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		// 36 35 98:0 /root /mount/point rw,noatime shared:1 - ext4 /dev/sda1 rw
		head, tail, ok := strings.Cut(scanner.Text(), " - ")
		fields, fs := strings.Fields(head), strings.Fields(tail)
		if !ok || len(fields) < 5 || len(fs) < 1 || !slices.Contains(mountTypes, fs[0]) {
			continue
		}

		m := mountEscapes.Replace(fields[4])
		if m == "/" || slices.ContainsFunc(systemPaths, func(p string) bool { return m == p || strings.HasPrefix(m, p+"/") }) {
			continue
		}

		if !slices.Contains(res, m) {
			res = append(res, m)
		}
	}

	return res
}
