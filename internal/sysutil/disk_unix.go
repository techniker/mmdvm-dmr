//go:build unix

package sysutil

import "golang.org/x/sys/unix"

func diskFreeMB(path string) int {
	var st unix.Statfs_t
	if unix.Statfs(path, &st) != nil {
		return 0
	}
	return int(uint64(st.Bavail) * uint64(st.Bsize) / (1 << 20))
}
