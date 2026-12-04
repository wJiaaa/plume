//go:build windows

// identity_windows.go 在 Windows 平台以纯 Go 零 cgo 采集文件大小、纳秒 mtime 与权限印记。
package filechanges

import "os"

func statFileIdentity(path string) (*FileIdentity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errNonRegularFile
	}
	return &FileIdentity{
		Size:    info.Size(),
		MtimeNs: info.ModTime().UnixNano(),
		Mode:    uint32(info.Mode().Perm()),
	}, nil
}
