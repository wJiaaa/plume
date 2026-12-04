//go:build windows

// endpoints_windows.go 在 Windows 以纯 Go 零 cgo 方式经 iphlpapi.dll GetExtendedTcpTable 与 Toolhelp32 采集监听端口与进程树。
package bgjobs

import (
	"context"
	"encoding/binary"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modIPHlpAPI             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIPHlpAPI.NewProc("GetExtendedTcpTable")
)

const (
	afInet                 = 2
	afInet6                = 23
	tcpTableOwnerPIDListen = 3
	errInsufficientBuffer  = 122
)

type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPID  uint32
}

type mibTCP6RowOwnerPID struct {
	LocalAddr     [16]byte
	LocalScopeID  uint32
	LocalPort     uint32
	RemoteAddr    [16]byte
	RemoteScopeID uint32
	RemotePort    uint32
	State         uint32
	OwningPID     uint32
}

func snapshotOSListeners(ctx context.Context) (map[int]int, []tcpListener, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	parents, err := snapshotWindowsParents()
	if err != nil {
		return nil, nil, err
	}
	var listeners []tcpListener
	if v4, err := queryWindowsTCPListeners(afInet); err == nil {
		listeners = append(listeners, v4...)
	}
	if v6, err := queryWindowsTCPListeners(afInet6); err == nil {
		listeners = append(listeners, v6...)
	}
	return parents, listeners, nil
}

func snapshotWindowsParents() (map[int]int, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	parents := map[int]int{}
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return parents, nil
	}
	for {
		parents[int(pe.ProcessID)] = int(pe.ParentProcessID)
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return parents, nil
}

func queryWindowsTCPListeners(family uintptr) ([]tcpListener, error) {
	var size uint32
	r, _, _ := procGetExtendedTcpTable.Call(
		0,
		uintptr(unsafe.Pointer(&size)),
		0,
		family,
		tcpTableOwnerPIDListen,
		0,
	)
	if r != errInsufficientBuffer && r != 0 {
		return nil, windows.Errno(r)
	}
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	r, _, _ = procGetExtendedTcpTable.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		0,
		family,
		tcpTableOwnerPIDListen,
		0,
	)
	if r != 0 {
		return nil, windows.Errno(r)
	}
	if len(buf) < 4 {
		return nil, nil
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	var out []tcpListener
	if family == afInet {
		rowSize := int(unsafe.Sizeof(mibTCPRowOwnerPID{}))
		for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
			row := (*mibTCPRowOwnerPID)(unsafe.Pointer(&buf[4+i*rowSize]))
			port := int(ntohs(uint16(row.LocalPort)))
			var ipBytes [4]byte
			binary.LittleEndian.PutUint32(ipBytes[:], row.LocalAddr)
			out = append(out, tcpListener{
				PID:  int(row.OwningPID),
				Host: net.IPv4(ipBytes[0], ipBytes[1], ipBytes[2], ipBytes[3]).String(),
				Port: port,
			})
		}
		return out, nil
	}
	rowSize := int(unsafe.Sizeof(mibTCP6RowOwnerPID{}))
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := (*mibTCP6RowOwnerPID)(unsafe.Pointer(&buf[4+i*rowSize]))
		port := int(ntohs(uint16(row.LocalPort)))
		out = append(out, tcpListener{
			PID:  int(row.OwningPID),
			Host: net.IP(row.LocalAddr[:]).String(),
			Port: port,
		})
	}
	return out, nil
}

func ntohs(v uint16) uint16 {
	return (v>>8)&0xff | (v&0xff)<<8
}
