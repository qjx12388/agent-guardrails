//go:build linux

package snapshot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

const nativeBackendName = BackendReflink

func fsTypeName(path string) string {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return ""
	}
	switch uint64(st.Type) {
	case 0x9123683e:
		return "btrfs"
	case 0x58465342:
		return "xfs"
	case 0xef53:
		return "ext4"
	case 0x01021994:
		return "tmpfs"
	default:
		return fmt.Sprintf("0x%x", uint64(st.Type))
	}
}

// DetectNativeCoW checks whether srcDir and dstDir share a reflink-capable filesystem and device.
func DetectNativeCoW(srcDir, dstDir string) (backend string, sameVol bool, fsType string, err error) {
	fsType = fsTypeName(srcDir)
	srcInfo, err := os.Stat(srcDir)
	if err != nil {
		return BackendCAS, false, fsType, err
	}
	probe := dstDir
	var dstInfo os.FileInfo
	for {
		dstInfo, err = os.Stat(probe)
		if err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return BackendCAS, false, fsType, err
		}
		probe = parent
	}
	srcStat, ok1 := srcInfo.Sys().(*syscall.Stat_t)
	dstStat, ok2 := dstInfo.Sys().(*syscall.Stat_t)
	sameVol = ok1 && ok2 && srcStat.Dev == dstStat.Dev
	if sameVol && (fsType == "btrfs" || fsType == "xfs") {
		return BackendReflink, true, fsType, nil
	}
	return BackendCAS, sameVol, fsType, nil
}

var errDirCloneUnsupported = errors.New("directory clone unsupported")

func cloneDirCoW(_, _ string) error { return errDirCloneUnsupported }

// cloneFileCoWNew clones src to a brand-new dst path using Linux FICLONE ioctl.
func cloneFileCoWNew(src, dst string, mode os.FileMode) error {
	return cloneFileCoW(src, dst, mode)
}

// cloneFileCoW clones src to dst using Linux FICLONE ioctl.
func cloneFileCoW(src, dst string, mode os.FileMode) error {
	sf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sf.Close()

	df, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if err := unix.IoctlFileClone(int(df.Fd()), int(sf.Fd())); err != nil {
		_ = df.Close()
		_ = os.Remove(dst)
		return err
	}
	return df.Close()
}
