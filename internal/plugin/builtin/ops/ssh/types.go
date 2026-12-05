// Package ssh 提供 plume.ssh SSH/SFTP 运维台与 AI 运维助手的纯 Go 领域核心（零 GUI、零 cgo）。
// 涵盖加密主机库、纯 Go Excel 模板导入导出、严格 TOFU 连接池、SFTP v3 客户端、失焦暂停监控、批量二次核验与强制审批工具。
//
// types.go 定义主机库、KnownHosts、会话、SFTP、监控指标、批量快照与 ssh_run 强制审批纯值模型及哨兵错误。
package sshops

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	// PluginID 为 SSH 运维台内置插件保留标识。
	PluginID = "plume.ssh"
	// RailPageID 为左侧活动栏「SSH 主机」独立页标识。
	RailPageID = "ssh"
	// AssistantOwnerID 为独立 AI 运维助手会话的归属插件标识。
	AssistantOwnerID = "plume.ssh"
	// ToolNameSessions 为列举 SSH 会话与主机摘要的只读工具名。
	ToolNameSessions = "ssh_sessions"
	// ToolNameRun 为在远端主机执行命令的强制审批工具名。
	ToolNameRun = "ssh_run"
	// DefaultSSHPort 为默认 SSH 端口。
	DefaultSSHPort = 22
	// DefaultExecOutputLimit 为单次远端命令输出截断上限（64 KiB）。
	DefaultExecOutputLimit = 64 * 1024
	// DefaultExecTimeout 为单次远端命令默认超时时间。
	DefaultExecTimeout = 60 * time.Second
)

var (
	// ErrHostNotFound 表示目标主机 ID 在主机库中不存在。
	ErrHostNotFound = errors.New("ssh: host not found")
	// ErrSessionNotFound 表示目标 SSH 活跃会话不存在或已断开。
	ErrSessionNotFound = errors.New("ssh: session not found")
	// ErrInvalidHost 表示主机必填字段或端口非法。
	ErrInvalidHost = errors.New("ssh: invalid host config")
	// ErrHostKeyUnknown 表示首次连接尚未在 KnownHosts 中登记指纹。
	ErrHostKeyUnknown = errors.New("ssh: unknown host key fingerprint")
	// ErrHostKeyMismatch 表示远端主机密钥指纹与 KnownHosts 既有记录不符，拒绝连接。
	ErrHostKeyMismatch = errors.New("ssh: host key fingerprint mismatch")
	// ErrIdentityChanged 表示二次确认后目标主机账号、地址或指纹已发生变更，中止执行。
	ErrIdentityChanged = errors.New("ssh: target identity changed after confirmation")
	// ErrFolderUploadBlocked 表示 SFTP 上传拒绝目录。
	ErrFolderUploadBlocked = errors.New("ssh: uploading directories is not allowed")
	// ErrNonRegularUploadBlocked 表示 SFTP 上传拒绝 FIFO、设备文件等非常规文件。
	ErrNonRegularUploadBlocked = errors.New("ssh: uploading non-regular files is not allowed")
	// ErrUnsafePath 表示 SFTP 文件名或路径包含 ..、路径分隔符或控制字符。
	ErrUnsafePath = errors.New("ssh: unsafe sftp path or filename")
	// ErrSFTPReqIDMismatch 表示 SFTP 响应包的 reqID 与请求 ID 不匹配。
	ErrSFTPReqIDMismatch = errors.New("sftp: response request id mismatch")
	// ErrNotEmptyDir 表示 SFTP 仅允许删除文件或空目录。
	ErrNotEmptyDir = errors.New("ssh: directory is not empty")
	// ErrApprovalUnavailable 表示强制审批通道不可用，拒绝绕过直接执行。
	ErrApprovalUnavailable = errors.New("ssh: mandatory approval gate unavailable")
	// ErrApprovalDenied 表示用户拒绝了 ssh_run 命令审批。
	ErrApprovalDenied = errors.New("ssh: command denied by operator")
)

// HostKeyUnknownError 携带首次连接时的目标地址、密钥算法与 SHA256 指纹，供界面核对后决定是否信任。
type HostKeyUnknownError struct {
	Addr        string
	KeyType     string
	Fingerprint string
}

func (e *HostKeyUnknownError) Error() string {
	return fmt.Sprintf("首次连接主机 %s（%s），请核对指纹：%s", e.Addr, e.KeyType, e.Fingerprint)
}

func (e *HostKeyUnknownError) Unwrap() error { return ErrHostKeyUnknown }

// HostKeyMismatchError 携带历史已信任指纹与当前远端指纹，严格阻断潜在中间人攻击。
type HostKeyMismatchError struct {
	Addr       string
	KeyType    string
	ExpectedFP string
	ActualFP   string
}

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf("主机 %s 指纹发生变更（已信任 %s，当前 %s），已拒绝连接", e.Addr, e.ExpectedFP, e.ActualFP)
}

func (e *HostKeyMismatchError) Unwrap() error { return ErrHostKeyMismatch }

// Host 保存主机库内部记录（含仅用于连接认证的密码，对外严禁直接暴露）。
type Host struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Group           string   `json:"group,omitempty"`
	Address         string   `json:"address"`
	Port            int      `json:"port"`
	User            string   `json:"user"`
	Password        string   `json:"password,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Favorite        bool     `json:"favorite,omitempty"`
	Notes           string   `json:"notes,omitempty"`
	LastConnectedAt int64    `json:"lastConnectedAt,omitempty"`
	CreatedAt       int64    `json:"createdAt"`
	UpdatedAt       int64    `json:"updatedAt"`
}

// JoinEndpoint 规范化拼装 host:port，兼容 IPv4、域名与带/不带方括号的 IPv6 地址。
func JoinEndpoint(address string, port int) string {
	if port <= 0 {
		port = DefaultSSHPort
	}
	addr := strings.TrimSpace(address)
	if strings.HasPrefix(addr, "[") && strings.HasSuffix(addr, "]") {
		addr = addr[1 : len(addr)-1]
	}
	return net.JoinHostPort(addr, strconv.Itoa(port))
}

// Endpoint 返回规范化 host:port 地址。
func (h Host) Endpoint() string {
	return JoinEndpoint(h.Address, h.Port)
}

// PublicHost 是面向界面展示与 AI 工具的脱敏主机视图，结构上彻底不含 Password 字段。
type PublicHost struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Group           string   `json:"group,omitempty"`
	Address         string   `json:"address"`
	Port            int      `json:"port"`
	User            string   `json:"user"`
	HasPassword     bool     `json:"hasPassword"`
	Tags            []string `json:"tags,omitempty"`
	Favorite        bool     `json:"favorite,omitempty"`
	Notes           string   `json:"notes,omitempty"`
	LastConnectedAt int64    `json:"lastConnectedAt,omitempty"`
	Fingerprint     string   `json:"fingerprint,omitempty"`
}

// Endpoint 返回脱敏主机的规范化 host:port 地址（兼容 IPv6 方括号格式）。
func (h PublicHost) Endpoint() string {
	return JoinEndpoint(h.Address, h.Port)
}

// KnownHost 记录经 TOFU 核验信任的远端主机公钥指纹。
type KnownHost struct {
	Addr        string `json:"addr"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	AddedAt     int64  `json:"addedAt"`
}

// HostInput 描述新建或编辑主机的提交表单（编辑时 Password 为空表示保持原密码不变）。
type HostInput struct {
	ID       string
	Name     string
	Group    string
	Address  string
	Port     int
	User     string
	Password string
	Tags     []string
	Favorite bool
	Notes    string
}

// MetricsSnapshot 保存单台远端主机最近一次采集的 CPU/内存/磁盘/网速快照。
type MetricsSnapshot struct {
	CPUPercent     float64 `json:"cpuPercent"`
	MemUsedBytes   uint64  `json:"memUsedBytes"`
	MemTotalBytes  uint64  `json:"memTotalBytes"`
	DiskUsedBytes  uint64  `json:"diskUsedBytes"`
	DiskTotalBytes uint64  `json:"diskTotalBytes"`
	NetRxBps       float64 `json:"netRxBps"`
	NetTxBps       float64 `json:"netTxBps"`
	UpdatedAt      int64   `json:"updatedAt"`
	Err            string  `json:"err,omitempty"`
}

// SFTPEntry 描述 SFTP 目录列表中的单个文件或目录条目。
type SFTPEntry struct {
	Name    string
	Path    string
	Size    uint64
	IsDir   bool
	Mode    uint32
	ModTime time.Time
}

// ImportRow 描述 Excel 批量导入预览中的单行校验结果。
type ImportRow struct {
	RowNum     int
	Name       string
	Address    string
	Port       int
	User       string
	Password   string
	Group      string
	Tags       []string
	Notes      string
	HasFormula bool   // 含公式单元格行禁止勾选导入
	Duplicate  bool   // 与主机库或表内前序行重复
	Selectable bool   // 仅无错误、非重复且无公式行允许勾选
	Selected   bool   // 预览默认勾选状态
	Reason     string // 不可导入或警告原因
}

// ImportPreview 汇总一次 .xlsx 解析预览结果。
type ImportPreview struct {
	Path         string
	Rows         []ImportRow
	ValidCount   int
	FormulaCount int
	ErrorCount   int
	DuplicateCnt int
}

// SessionSnapshot 描述一条活跃 SSH 会话的只读脱敏快照（供界面与 ssh_sessions 工具使用）。
type SessionSnapshot struct {
	SessionID   string          `json:"sessionId"`
	HostID      string          `json:"hostId"`
	Name        string          `json:"name"`
	Group       string          `json:"group,omitempty"`
	User        string          `json:"user"`
	Addr        string          `json:"addr"`
	Fingerprint string          `json:"fingerprint"`
	Connected   bool            `json:"connected"`
	ConnectedAt int64           `json:"connectedAt"`
	Metrics     MetricsSnapshot `json:"metrics,omitempty"`
}

// BatchTargetSnapshot 冻结批量执行确认瞬间单台主机的身份与命令，发前逐项二次核验。
type BatchTargetSnapshot struct {
	HostID      string
	Name        string
	User        string
	Addr        string
	Fingerprint string
	Command     string
}

// BatchSnapshot 冻结整批多机执行的确认快照。
type BatchSnapshot struct {
	ID        string
	Command   string
	CreatedAt int64
	Targets   []BatchTargetSnapshot
}

// BatchResult 描述批量执行中单台主机的执行结果（独立于 AI 对话历史）。
type BatchResult struct {
	HostID     string
	Name       string
	Addr       string
	Status     string // "ok" | "error" | "aborted" | "unknown"
	ExitCode   int
	Output     string
	Err        string
	DurationMS int64
}

// ApprovalRequest 描述一条等待人工在运维助手输入框上方确认的 ssh_run 命令审批单。
type ApprovalRequest struct {
	ID              string
	SessionID       string // AI 运维助手会话 ID
	TargetSessionID string // 目标 SSH 终端会话 ID
	HostID          string
	HostName        string
	User            string
	Addr            string
	Fingerprint     string
	Command         string
	CreatedAt       int64
}

// ApprovalDecision 描述人工在审批卡上提交的决策（批准时允许修改实际执行命令）。
type ApprovalDecision struct {
	Approved      bool
	EditedCommand string
	RejectReason  string
}

// ExecOutcome 描述单次远端命令执行结果，精确区分明确完成与「未知（unknown）」状态。
type ExecOutcome struct {
	Output     string
	ExitCode   int
	Unknown    bool   // 超时、断线或输出超限截断时置真，严禁自动重试
	UnknownWhy string // "timeout" | "disconnected" | "output_limit"
	Truncated  bool
	DurationMS int64
	Err        error
}
