//go:build windows

package snapshot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	nativeBackendName = BackendCAS

	// FSCTL_DUPLICATE_EXTENTS_TO_FILE = CTL_CODE(FILE_DEVICE_FILE_SYSTEM=9, 209, METHOD_BUFFERED=0, FILE_WRITE_DATA=2)
	fsctlDuplicateExtentsToFile = uint32(0x00098344)
)

type duplicateExtentsData struct {
	FileHandle       windows.Handle
	SourceFileOffset int64
	TargetFileOffset int64
	ByteCount        int64
}

// windowsLongPath prepends \\?\ for paths > 240 characters so NTFS long paths work reliably.
func windowsLongPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if strings.HasPrefix(abs, `\\?\`) || len(abs) <= 240 {
		return abs
	}
	if strings.HasPrefix(abs, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(abs, `\\`)
	}
	return `\\?\` + abs
}

func volumeRoot(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.VolumeName(path) + `\`
	}
	vol := filepath.VolumeName(abs)
	if vol == "" {
		return `\`
	}
	return vol + `\`
}

func fsTypeName(path string) string {
	rootPtr, err := windows.UTF16PtrFromString(volumeRoot(path))
	if err != nil {
		return "unknown"
	}
	var fsNameBuf [64]uint16
	if err := windows.GetVolumeInformation(
		rootPtr,
		nil, 0,
		nil, nil, nil,
		&fsNameBuf[0], uint32(len(fsNameBuf)),
	); err != nil {
		return "unknown"
	}
	return strings.ToLower(windows.UTF16ToString(fsNameBuf[:]))
}

// DetectNativeCoW checks volume filesystem type on Windows.
// Default remains BackendCAS in v0.5 alpha; ReFS volumes report BackendReFSClone
// when explicitly requested via --cow-backend=refs_clone.
func DetectNativeCoW(srcDir, dstDir string) (string, bool, string, error) {
	fsType := fsTypeName(srcDir)
	sameVol := strings.EqualFold(volumeRoot(srcDir), volumeRoot(dstDir))
	if fsType == "refs" && sameVol {
		return BackendReFSClone, true, fsType, nil
	}
	return BackendCAS, sameVol, fsType, nil
}

func cloneDirCoW(_, _ string) error {
	return errors.New("directory clone unsupported on Windows")
}

func cloneFileCoWNew(src, dst string, mode os.FileMode) error {
	return cloneFileCoW(src, dst, mode)
}

// cloneFileCoW attempts experimental ReFS block cloning via FSCTL_DUPLICATE_EXTENTS_TO_FILE
// (requires ReFS Dev Drive / Server ReFS on matching volume). On classic NTFS it returns
// an error so callers fall back cleanly to CAS copy.
func cloneFileCoW(src, dst string, _ os.FileMode) error {
	srcLong := windowsLongPath(src)
	dstLong := windowsLongPath(dst)

	if !strings.EqualFold(fsTypeName(src), "refs") || !strings.EqualFold(volumeRoot(src), volumeRoot(dst)) {
		return errors.New("refs_clone requires both source and destination on the same ReFS volume")
	}

	srcPtr, err := windows.UTF16PtrFromString(srcLong)
	if err != nil {
		return err
	}
	dstPtr, err := windows.UTF16PtrFromString(dstLong)
	if err != nil {
		return err
	}

	srcH, err := windows.CreateFile(srcPtr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(srcH)

	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(srcH, &fi); err != nil {
		return err
	}
	size := (int64(fi.FileSizeHigh) << 32) | int64(fi.FileSizeLow)

	dstH, err := windows.CreateFile(dstPtr, windows.GENERIC_WRITE|windows.GENERIC_READ, 0, nil, windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(dstH)

	// ReFS block clone requires destination file size >= ByteCount rounded to cluster size.
	const clusterSize int64 = 4096
	if size == 0 {
		return nil
	}
	aligned := ((size + clusterSize - 1) / clusterSize) * clusterSize
	alignedHi := int32(aligned >> 32)
	if _, err := windows.SetFilePointer(dstH, int32(aligned&0xffffffff), &alignedHi, windows.FILE_BEGIN); err != nil {
		_ = os.Remove(dstLong)
		return fmt.Errorf("refs_clone size seek: %w", err)
	}
	if err := windows.SetEndOfFile(dstH); err != nil {
		_ = os.Remove(dstLong)
		return fmt.Errorf("refs_clone set eof: %w", err)
	}

	req := duplicateExtentsData{
		FileHandle:       srcH,
		SourceFileOffset: 0,
		TargetFileOffset: 0,
		ByteCount:        aligned,
	}
	var bytesReturned uint32
	if err := windows.DeviceIoControl(
		dstH,
		fsctlDuplicateExtentsToFile,
		(*byte)(unsafe.Pointer(&req)),
		uint32(unsafe.Sizeof(req)),
		nil,
		0,
		&bytesReturned,
		nil,
	); err != nil {
		_ = os.Remove(dstLong)
		return fmt.Errorf("FSCTL_DUPLICATE_EXTENTS_TO_FILE failed: %w", err)
	}
	// Truncate back to exact byte length if file size wasn't cluster-aligned.
	if aligned != size {
		sizeHi := int32(size >> 32)
		if _, err := windows.SetFilePointer(dstH, int32(size&0xffffffff), &sizeHi, windows.FILE_BEGIN); err == nil {
			_ = windows.SetEndOfFile(dstH)
		}
	}
	return nil
}
