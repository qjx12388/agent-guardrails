//go:build !darwin && !linux

package snapshot

import "io/fs"

type fileStatKey struct {
	Dev         uint64
	Ino         uint64
	SizeBytes   int64
	MtimeUnixNS int64
	Mode        uint32
}

func extractStatKey(_ fs.FileInfo) (fileStatKey, bool) {
	return fileStatKey{}, false
}
