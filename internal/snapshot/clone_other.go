//go:build !darwin && !linux && !windows

package snapshot

import (
	"errors"
	"os"
)

const nativeBackendName = BackendCAS

func fsTypeName(_ string) string { return "unknown" }

func DetectNativeCoW(_, _ string) (string, bool, string, error) {
	return BackendCAS, false, "unknown", nil
}

func cloneDirCoW(_, _ string) error {
	return errors.New("directory clone unsupported")
}

func cloneFileCoWNew(src, dst string, mode os.FileMode) error {
	return cloneFileCoW(src, dst, mode)
}

func cloneFileCoW(_, _ string, _ os.FileMode) error {
	return errors.New("native CoW clone not supported on this platform")
}
