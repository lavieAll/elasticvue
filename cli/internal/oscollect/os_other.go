//go:build !linux

package oscollect

import (
	"errors"
	"os"
	"runtime"
)

type fsStats struct {
	total      int64
	used       int64
	available  int64
	inodes     int64
	inodesUsed int64
}

func statFS(root, mount string) (fsStats, error) {
	return fsStats{}, errors.New("filesystem statistics are only supported on linux")
}

func hostname() (string, error) {
	return os.Hostname()
}

func runtimeArch() string {
	return runtime.GOARCH
}
