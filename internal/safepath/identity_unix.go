//go:build unix

package safepath

import (
	"fmt"
	"os"
	"syscall"
)

func outputDirectoryIdentity(root *os.Root) (string, error) {
	info, err := root.Stat(".")
	if err != nil {
		return "", err
	}
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%016x%016x", uint64(stat.Dev), uint64(stat.Ino)), nil
}
