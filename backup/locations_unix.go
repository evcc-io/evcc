//go:build linux || darwin

package backup

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// mountTypes are the file systems of drives, network shares and container volumes
var mountTypes = []string{
	"vfat", "exfat", "ntfs", "ntfs3", "fuseblk", "ext2", "ext3", "ext4", "btrfs", "xfs", "f2fs", "zfs",
	"nfs", "nfs4", "cifs", "smb3", "fuse.sshfs", "fuse.rclone", "fuse.mergerfs", "virtiofs", "9p",
}

// systemPaths are never suggested
var systemPaths = []string{
	"/boot", "/etc", "/proc", "/sys", "/dev", "/usr", "/snap", "/nix", "/tmp",
	"/var/log", "/var/lib/docker", "/var/lib/kubelet",
}

var mountEscapes = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// mounts returns the mount points of drives that may hold backups
func mounts() []string {
	if runtime.GOOS == "darwin" {
		return volumes("/Volumes")
	}

	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer f.Close()

	return slices.DeleteFunc(parseMountInfo(f), func(m string) bool {
		fi, err := os.Stat(m)
		return err != nil || !fi.IsDir()
	})
}

// volumes returns the folders in dir, the system volume is a symlink and skipped
func volumes(dir string) []string {
	entries, _ := os.ReadDir(dir)

	var res []string
	for _, e := range entries {
		if e.IsDir() {
			res = append(res, filepath.Join(dir, e.Name()))
		}
	}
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
		if m == "/" || slices.ContainsFunc(systemPaths, func(p string) bool { return below(m, p) }) {
			continue
		}
		if below(m, "/run") && !below(m, "/run/media") {
			continue
		}

		if !slices.Contains(res, m) {
			res = append(res, m)
		}
	}

	return res
}

func below(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+"/")
}

// driveInfo returns the drive and the write access of the folder
func driveInfo(path string) (uint64, bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return 0, false
	}

	const writeAccess = 2 // W_OK
	return uint64(st.Dev), syscall.Access(path, writeAccess) == nil
}
