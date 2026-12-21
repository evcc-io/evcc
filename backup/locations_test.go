//go:build linux || darwin

package backup

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseMountInfo(t *testing.T) {
	const info = `23 1 179:2 / / rw,relatime shared:1 - ext4 /dev/mmcblk0p2 rw
24 23 0:21 / /proc rw shared:2 - proc proc rw
30 23 179:1 / /boot/firmware rw shared:9 - vfat /dev/mmcblk0p1 rw
41 23 8:1 / /media/usb/PRUSA rw,nosuid shared:20 - vfat /dev/sda1 rw
42 23 8:17 / /media/usb/My\040Disk rw shared:21 - exfat /dev/sdb1 rw
43 23 0:44 / /mnt/nas rw shared:22 - cifs //nas/share rw
44 23 0:45 / /run/user/1000 rw shared:23 - tmpfs tmpfs rw
45 23 8:33 / /run/media/admin/STICK rw shared:24 - ext4 /dev/sdc1 rw
46 23 179:2 /var/lib/docker/x /etc/hosts rw - ext4 /dev/mmcblk0p2 rw
47 23 0:50 / /sys/fs/fuse/connections rw - fusectl fusectl rw
48 23 8:1 / /media/usb/PRUSA rw,nosuid shared:20 - vfat /dev/sda1 rw`

	assert.Equal(t, []string{
		"/media/usb/PRUSA",
		"/media/usb/My Disk",
		"/mnt/nas",
		"/run/media/admin/STICK",
	}, parseMountInfo(strings.NewReader(info)))
}
