//go:build linux

package oscollect

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

type fsStats struct {
	total      int64
	used       int64
	available  int64
	inodes     int64
	inodesUsed int64
}

func statFS(root, mount string) (fsStats, error) {
	path := root
	if mount != "/" {
		path = filepath.Join(root, mount)
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return fsStats{}, err
	}
	blockSize := int64(stat.Bsize)
	total := int64(stat.Blocks) * blockSize
	available := int64(stat.Bavail) * blockSize
	used := total - int64(stat.Bfree)*blockSize
	if used < 0 {
		used = 0
	}
	return fsStats{
		total:      total,
		used:       used,
		available:  available,
		inodes:     int64(stat.Files),
		inodesUsed: int64(stat.Files - stat.Ffree),
	}, nil
}

func hostname() (string, error) {
	return os.Hostname()
}

func runtimeArch() string {
	return runtime.GOARCH
}
