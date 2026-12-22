//go:build darwin || linux

package snapshot

import (
	"io/fs"
	"syscall"
)

type fileStatKey struct {
	Dev         uint64
	Ino         uint64
	SizeBytes   int64
	MtimeUnixNS int64
	Mode        uint32
}

func extractStatKey(info fs.FileInfo) (fileStatKey, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return fileStatKey{}, false
	}
	return fileStatKey{
		Dev:         uint64(st.Dev),
		Ino:         uint64(st.Ino),
		SizeBytes:   info.Size(),
		MtimeUnixNS: info.ModTime().UnixNano(),
		Mode:        uint32(info.Mode()),
	}, true
}
