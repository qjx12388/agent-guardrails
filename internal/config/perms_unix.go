//go:build !windows

package config

import (
	"fmt"
	"os"
)

func ensureSecureDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create dir %s: %w", path, err)
	}
	_ = os.Chmod(path, 0o700)
	return nil
}

func ensureSecureFile(path string, perm os.FileMode) error {
	return os.Chmod(path, perm)
}

// CheckSecureDir returns mode string and whether the directory is owner-only.
func CheckSecureDir(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "not_initialized", true
		}
		return "error", false
	}
	return fmt.Sprintf("%04o", info.Mode().Perm()), info.Mode().Perm()&0o077 == 0
}

// MakeWritable clears read-only barriers before overwriting or removing a file.
func MakeWritable(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if info.Mode().Perm()&0o200 == 0 {
		return os.Chmod(path, info.Mode().Perm()|0o200)
	}
	return nil
}
