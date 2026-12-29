package safepath

import (
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func outputDirectoryIdentity(root *os.Root) (string, error) {
	file, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer file.Close()
	var filesystem [32]uint16
	if err := windows.GetVolumeInformationByHandle(windows.Handle(file.Fd()), nil, 0, nil, nil, nil, &filesystem[0], uint32(len(filesystem))); err != nil {
		return "", err
	}
	switch fs := windows.UTF16ToString(filesystem[:]); {
	case strings.EqualFold(fs, "ReFS"):
		var info struct {
			Volume uint64
			ID     [16]byte
		}
		err := windows.GetFileInformationByHandleEx(windows.Handle(file.Fd()), windows.FileIdInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%016x%x", info.Volume, info.ID), nil
	case strings.HasPrefix(strings.ToUpper(fs), "FAT") || strings.EqualFold(fs, "exFAT"):
		// FAT IDs depend on the containing directory's cluster and the
		// entry offset. Moving the tree preserves the marker file's entry
		// inside it even though the directory's own entry changes.
		marker, err := OpenAt(root, PublicationOutputMarker)
		if err != nil {
			return "", err
		}
		defer marker.Close()
		return windowsFileIdentity(marker)
	default:
		return windowsFileIdentity(file)
	}
}

func windowsFileIdentity(file *os.File) (string, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return "", err
	}
	return fmt.Sprintf("%016x%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}
