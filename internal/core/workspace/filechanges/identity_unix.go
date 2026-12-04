//go:build !windows

// identity_unix.go 在 Unix 平台采集包含 dev/ino/nlink 的完整文件身份印记，用于精准检测外部修改与硬链接。
package filechanges

import (
	"os"
	"syscall"
)

func statFileIdentity(path string) (*FileIdentity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errNonRegularFile
	}
	id := &FileIdentity{
		Size:    info.Size(),
		MtimeNs: info.ModTime().UnixNano(),
		Mode:    uint32(info.Mode().Perm()),
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		id.Dev = uint64(st.Dev)
		id.Ino = uint64(st.Ino)
		id.Nlink = uint64(st.Nlink)
	}
	return id, nil
}
