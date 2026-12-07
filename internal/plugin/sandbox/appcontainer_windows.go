//go:build windows

// appcontainer_windows.go 封装 Windows 零 cgo AppContainer Profile/SID、最小权限 ACL、
// SECURITY_CAPABILITIES 与 PROC_THREAD_ATTRIBUTE_LIST 以及 Job Object 资源强限。
package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

const (
	// hrAlreadyExists 对应 Win32 HRESULT_FROM_WIN32(ERROR_ALREADY_EXISTS)。
	hrAlreadyExists uint32 = 0x800700B7

	// procThreadAttributeSecurityCapabilities 对应 Win32 PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES。
	procThreadAttributeSecurityCapabilities uintptr = 0x00020009

	// defaultWindowsMaxMemBytes 为 Windows 沙箱默认内存硬上限（256 MiB）。
	defaultWindowsMaxMemBytes int64 = int64(pluginapi.DefaultMemoryMB) * 1024 * 1024

	appContainerProfilePrefix = "Plume.Plugin."
	maxAppContainerSanitized  = 24
)

var (
	userenvDLL                                    = windows.NewLazySystemDLL("userenv.dll")
	procCreateAppContainerProfile                 = userenvDLL.NewProc("CreateAppContainerProfile")
	procDeriveAppContainerSidFromAppContainerName = userenvDLL.NewProc("DeriveAppContainerSidFromAppContainerName")

	kernel32DLL                           = windows.NewLazySystemDLL("kernel32.dll")
	procInitializeProcThreadAttributeList = kernel32DLL.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute         = kernel32DLL.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttributeList     = kernel32DLL.NewProc("DeleteProcThreadAttributeList")

	advapi32DLL              = windows.NewLazySystemDLL("advapi32.dll")
	procSetNamedSecurityInfo = advapi32DLL.NewProc("SetNamedSecurityInfoW")
	procSetEntriesInAcl      = advapi32DLL.NewProc("SetEntriesInAclW")
)

// probeAppContainerAPIs 探测宿主是否具备完整的 AppContainer、属性列表与 ACL Win32 API。
func probeAppContainerAPIs() error {
	procs := []*windows.LazyProc{
		procCreateAppContainerProfile,
		procDeriveAppContainerSidFromAppContainerName,
		procInitializeProcThreadAttributeList,
		procUpdateProcThreadAttribute,
		procDeleteProcThreadAttributeList,
		procSetNamedSecurityInfo,
		procSetEntriesInAcl,
	}
	for _, p := range procs {
		if err := p.Find(); err != nil {
			return fmt.Errorf("required Win32 API %s unavailable: %w", p.Name, err)
		}
	}
	return nil
}

// appContainerProfileName 按插件 ID 生成确定性、合规且长度 <= 64 的 AppContainer Profile 名称：
// Plume.Plugin.<sanitized>-<sha256-prefix16>。
func appContainerProfileName(pluginID string) string {
	trimmed := strings.TrimSpace(pluginID)
	var b strings.Builder
	b.Grow(maxAppContainerSanitized)
	for i := 0; i < len(trimmed) && b.Len() < maxAppContainerSanitized; i++ {
		ch := trimmed[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	sanitized := strings.Trim(b.String(), "_-")
	if sanitized == "" {
		sanitized = "plugin"
	}
	sum := sha256.Sum256([]byte(trimmed))
	return appContainerProfilePrefix + sanitized + "-" + hex.EncodeToString(sum[:8])
}

// deriveAppContainerProfile 创建或复用插件专属 AppContainer Profile 并返回其 SID。
// 调用方必须调用 freeAppContainerSID（内部调用 windows.FreeSid）释放返回的 SID。
func deriveAppContainerProfile(pluginID string) (profileName string, sid *windows.SID, err error) {
	if strings.TrimSpace(pluginID) == "" {
		return "", nil, errors.New("pluginID is required to derive AppContainer profile")
	}
	if err := probeAppContainerAPIs(); err != nil {
		return "", nil, err
	}
	profileName = appContainerProfileName(pluginID)
	namePtr, err := windows.UTF16PtrFromString(profileName)
	if err != nil {
		return "", nil, fmt.Errorf("encode AppContainer profile name: %w", err)
	}
	descPtr, err := windows.UTF16PtrFromString("Plume Plugin AppContainer Sandbox")
	if err != nil {
		return "", nil, fmt.Errorf("encode AppContainer profile description: %w", err)
	}

	var outSID *windows.SID
	r1, _, _ := procCreateAppContainerProfile.Call(
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(descPtr)),
		0, 0,
		uintptr(unsafe.Pointer(&outSID)),
	)
	runtime.KeepAlive(namePtr)
	runtime.KeepAlive(descPtr)

	if hr := uint32(r1); hr == 0 {
		if outSID == nil {
			return "", nil, errors.New("CreateAppContainerProfile returned nil SID")
		}
		return profileName, outSID, nil
	} else if hr != hrAlreadyExists && hr != uint32(windows.ERROR_ALREADY_EXISTS) {
		return "", nil, fmt.Errorf("CreateAppContainerProfile(%s) failed: HRESULT 0x%08X", profileName, hr)
	}

	// Profile 已存在时通过 DeriveAppContainerSidFromAppContainerName 获取既有 SID。
	r2, _, _ := procDeriveAppContainerSidFromAppContainerName.Call(
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(&outSID)),
	)
	runtime.KeepAlive(namePtr)
	if hr2 := uint32(r2); hr2 != 0 {
		return "", nil, fmt.Errorf("DeriveAppContainerSidFromAppContainerName(%s) failed: HRESULT 0x%08X", profileName, hr2)
	}
	if outSID == nil {
		return "", nil, errors.New("DeriveAppContainerSidFromAppContainerName returned nil SID")
	}
	return profileName, outSID, nil
}

// freeAppContainerSID 释放由 userenv.dll 分配的 AppContainer SID。
func freeAppContainerSID(sid *windows.SID) {
	if sid != nil {
		_ = windows.FreeSid(sid)
	}
}

// accessMaskForAppContainer 返回 AppContainer 目录最小权限掩码：
// 只读目录仅 GENERIC_READ|GENERIC_EXECUTE，可写目录为 GENERIC_READ|GENERIC_WRITE|GENERIC_EXECUTE。
func accessMaskForAppContainer(write bool) windows.ACCESS_MASK {
	if write {
		return windows.GENERIC_READ | windows.GENERIC_WRITE | windows.GENERIC_EXECUTE
	}
	return windows.GENERIC_READ | windows.GENERIC_EXECUTE
}

// grantAppContainerACL 向指定目录 DACL 精确设置给定 AppContainer SID 的最小访问权限。
// 使用 SET_ACCESS 覆写同 SID 旧项防止只读目录残留写权限，同时保留宿主与系统既有 ACE。
func grantAppContainerACL(path string, sid *windows.SID, write bool) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("AppContainer ACL target path is empty")
	}
	if sid == nil {
		return errors.New("AppContainer SID is nil")
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("get security info for %s: %w", path, err)
	}
	var existingDACL *windows.ACL
	if sd != nil {
		dacl, _, daclErr := sd.DACL()
		if daclErr != nil && !errors.Is(daclErr, windows.ERROR_OBJECT_NOT_FOUND) {
			return fmt.Errorf("read DACL for %s: %w", path, daclErr)
		}
		existingDACL = dacl
	}

	var pinner runtime.Pinner
	defer pinner.Unpin()
	pinner.Pin(sid)

	entries := []windows.EXPLICIT_ACCESS{{
		AccessPermissions: accessMaskForAppContainer(write),
		AccessMode:        windows.SET_ACCESS,
		Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{
			MultipleTrusteeOperation: windows.NO_MULTIPLE_TRUSTEE,
			TrusteeForm:              windows.TRUSTEE_IS_SID,
			TrusteeType:              windows.TRUSTEE_IS_UNKNOWN,
			TrusteeValue:             windows.TrusteeValueFromSID(sid),
		},
	}}
	newACL, err := windows.ACLFromEntries(entries, existingDACL)
	runtime.KeepAlive(sd)
	if err != nil {
		return fmt.Errorf("build AppContainer ACL for %s: %w", path, err)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, newACL, nil)
	runtime.KeepAlive(newACL)
	if err != nil {
		return fmt.Errorf("set AppContainer ACL for %s: %w", path, err)
	}
	return nil
}

// winSecurityCapabilities 精确匹配 Win32 SECURITY_CAPABILITIES ABI 内存布局。
type winSecurityCapabilities struct {
	AppContainerSid *windows.SID
	Capabilities    *windows.SIDAndAttributes
	CapabilityCount uint32
	Reserved        uint32
}

// securityCapabilities 持有 SECURITY_CAPABILITIES、Capability SID 列表、
// PROC_THREAD_ATTRIBUTE_LIST 与指针钉住器，保证跨 CreateProcessW 期间内存有效。
type securityCapabilities struct {
	raw            winSecurityCapabilities
	caps           []windows.SIDAndAttributes
	capSIDTypes    []windows.WELL_KNOWN_SID_TYPE
	inheritHandles []windows.Handle
	attrList       *windows.ProcThreadAttributeListContainer
	pinner         runtime.Pinner
}

func (sc *securityCapabilities) hasInternetClient() bool {
	if sc == nil {
		return false
	}
	for _, st := range sc.capSIDTypes {
		if st == windows.WinCapabilityInternetClientSid {
			return true
		}
	}
	return false
}

// attachInheritHandles 向属性列表附加句柄白名单，确保子进程仅继承指定 stdio 管道句柄。
func (sc *securityCapabilities) attachInheritHandles(handles []windows.Handle) error {
	if sc == nil || sc.attrList == nil {
		return errors.New("ProcThreadAttributeList is not initialized")
	}
	if len(handles) == 0 {
		return nil
	}
	sc.inheritHandles = append([]windows.Handle(nil), handles...)
	sc.pinner.Pin(&sc.inheritHandles[0])
	return sc.attrList.Update(
		windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
		unsafe.Pointer(&sc.inheritHandles[0]),
		uintptr(len(sc.inheritHandles))*unsafe.Sizeof(sc.inheritHandles[0]),
	)
}

// buildSecurityCapabilities 构造 AppContainer SECURITY_CAPABILITIES 与 PROC_THREAD_ATTRIBUTE_LIST。
// 默认 allowNetwork == false 传零 Capability（彻底断网，无 INTERNET_CLIENT）；
// 仅当 allowNetwork == true 附加 WinCapabilityInternetClientSid。
func buildSecurityCapabilities(sid *windows.SID, allowNetwork bool) (*securityCapabilities, func(), error) {
	if sid == nil {
		return nil, nil, errors.New("AppContainer SID is nil")
	}
	sc := &securityCapabilities{raw: winSecurityCapabilities{AppContainerSid: sid}}
	var closeOnce sync.Once
	cleanup := func() {
		closeOnce.Do(func() {
			if sc.attrList != nil {
				sc.attrList.Delete()
				sc.attrList = nil
			}
			sc.pinner.Unpin()
			sc.caps = nil
			sc.capSIDTypes = nil
			sc.inheritHandles = nil
			sc.raw = winSecurityCapabilities{}
		})
	}

	sc.pinner.Pin(sid)
	if allowNetwork {
		inetSID, err := windows.CreateWellKnownSid(windows.WinCapabilityInternetClientSid)
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("create WinCapabilityInternetClientSid: %w", err)
		}
		sc.caps = []windows.SIDAndAttributes{{Sid: inetSID, Attributes: windows.SE_GROUP_ENABLED}}
		sc.capSIDTypes = []windows.WELL_KNOWN_SID_TYPE{windows.WinCapabilityInternetClientSid}
		sc.pinner.Pin(inetSID)
		sc.pinner.Pin(&sc.caps[0])
		sc.raw.Capabilities = &sc.caps[0]
		sc.raw.CapabilityCount = 1
	}

	// 预留 2 个槽位：SECURITY_CAPABILITIES 与启动时附加的 HANDLE_LIST。
	attrList, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("initialize ProcThreadAttributeList: %w", err)
	}
	sc.attrList = attrList
	sc.pinner.Pin(&sc.raw)
	if err := sc.attrList.Update(procThreadAttributeSecurityCapabilities, unsafe.Pointer(&sc.raw), unsafe.Sizeof(sc.raw)); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("update SECURITY_CAPABILITIES attribute: %w", err)
	}
	return sc, cleanup, nil
}

func resolveWindowsMemoryBytes(policy pluginhost.LaunchPolicy) int64 {
	if policy.MaxMemoryBytes > 0 {
		return policy.MaxMemoryBytes
	}
	return defaultWindowsMaxMemBytes
}

func resolveWindowsMemoryMB(policy pluginhost.LaunchPolicy) int {
	if mb := int(resolveWindowsMemoryBytes(policy) / (1024 * 1024)); mb >= 1 {
		return mb
	}
	return 1
}

// buildWindowsJobLimitInfo 构造 Job Object 限额：默认 256 MiB、KILL_ON_JOB_CLOSE、
// 禁用未处理异常弹窗，且 !policy.AllowSubprocs 时强制 ActiveProcessLimit = 1。
func buildWindowsJobLimitInfo(policy pluginhost.LaunchPolicy) windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION {
	memBytes := resolveWindowsMemoryBytes(policy)
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION |
		windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY |
		windows.JOB_OBJECT_LIMIT_JOB_MEMORY
	info.ProcessMemoryLimit = uintptr(memBytes)
	info.JobMemoryLimit = uintptr(memBytes)
	if !policy.AllowSubprocs {
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
		info.BasicLimitInformation.ActiveProcessLimit = 1
	}
	return info
}

// safeJobHandle 以互斥锁保证 Windows Job Object 的 AssignProcess、Terminate 与 Close
// 严格互斥且仅关闭一次，杜绝 Double-CloseHandle 与句柄复用 UAF。
type safeJobHandle struct {
	mu     sync.Mutex
	handle windows.Handle
	closed bool
}

func newWindowsSandboxJob(policy pluginhost.LaunchPolicy) (*safeJobHandle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	info := buildWindowsJobLimitInfo(policy)
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	return &safeJobHandle{handle: job}, nil
}

func (j *safeJobHandle) AssignProcess(proc windows.Handle) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return errors.New("Windows Job Object handle is closed")
	}
	return windows.AssignProcessToJobObject(j.handle, proc)
}

func (j *safeJobHandle) Terminate(exitCode uint32) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return nil
	}
	return windows.TerminateJobObject(j.handle, exitCode)
}

func (j *safeJobHandle) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return nil
	}
	j.closed = true
	h := j.handle
	j.handle = 0
	return windows.CloseHandle(h)
}
