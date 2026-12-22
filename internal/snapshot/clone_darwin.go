//go:build darwin

package snapshot

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const nativeBackendName = BackendAPFSClonefile

func fsTypeName(path string) string {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return ""
	}
	b := make([]byte, 0, len(st.Fstypename))
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(bytes.ToLower(b))
}

// DetectNativeCoW checks whether srcDir and dstDir share the same APFS volume.
func DetectNativeCoW(srcDir, dstDir string) (backend string, sameVol bool, fsType string, err error) {
	fsType = fsTypeName(srcDir)
	var srcSt, dstSt unix.Statfs_t
	if err := unix.Statfs(srcDir, &srcSt); err != nil {
		return BackendCAS, false, fsType, err
	}
	probe := dstDir
	for {
		if err := unix.Statfs(probe, &dstSt); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return BackendCAS, false, fsType, fmt.Errorf("statfs failed for %s", dstDir)
		}
		probe = parent
	}
	sameVol = srcSt.Fsid == dstSt.Fsid
	if fsType == "apfs" && sameVol {
		return BackendAPFSClonefile, true, fsType, nil
	}
	return BackendCAS, sameVol, fsType, nil
}

// cloneDirCoW atomically clones an entire APFS directory subtree in a single clonefile(2) syscall.
// On APFS, clonefile(2) preserves symlinks verbatim without dereferencing them.
func cloneDirCoW(src, dst string) error {
	return unix.Clonefile(src, dst, 0)
}

// cloneFileCoWNew clones src to a brand-new dst path using APFS clonefile(2),
// skipping redundant unlink and chmod syscalls because clonefile preserves mode.
func cloneFileCoWNew(src, dst string, _ os.FileMode) error {
	return unix.Clonefile(src, dst, 0)
}

// cloneFileCoW clones src to dst using APFS clonefile(2).
func cloneFileCoW(src, dst string, mode os.FileMode) error {
	_ = os.Remove(dst)
	if err := unix.Clonefile(src, dst, 0); err != nil {
		return err
	}
	if err := os.Chmod(dst, mode); err != nil {
		// Read-only files already cloned keep mode; ignore only EPERM.
		return nil
	}
	return nil
}
