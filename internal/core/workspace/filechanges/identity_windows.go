//go:build windows

// identity_windows.go 在 Windows 平台以纯 Go 零 cgo 采集文件大小、纳秒 mtime、权限、卷序列号、文件号与硬链接数。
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
	// 文件号和链接数只能从打开的句柄读。文件被其他程序独占时打不开，此时留空：
	// 记录写入不该因此失败，而撤回前还要读一遍全文，照样会因为打不开而拒绝。
	f, err := os.Open(path)
	if err != nil {
		return id, nil
	}
	defer func() { _ = f.Close() }() // 只读句柄，关闭失败没有影响
	var data syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &data); err != nil {
		return id, nil
	}
	id.Dev = uint64(data.VolumeSerialNumber)
	id.Ino = uint64(data.FileIndexHigh)<<32 | uint64(data.FileIndexLow)
	id.Nlink = uint64(data.NumberOfLinks)
	return id, nil
}
