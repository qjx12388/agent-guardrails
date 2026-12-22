//go:build !darwin && !linux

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

func cloneFileCoW(_, _ string, _ os.FileMode) error {
	return errors.New("native CoW clone not supported on this platform")
}
