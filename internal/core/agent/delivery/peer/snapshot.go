// snapshot.go 定义同伴会话互通的纯值快照结构、属性驱动可发现性规则、标签地址格式化与同工作区判定。
package peer

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// 会话结构形态与跨会话入站策略的规范常量（纯值定义，零 session/pluginapi 依赖）。
const (
	// KindTop 表示顶层用户会话或顶层派生会话。
	KindTop = "top"
	// KindChild 表示同时带有父会话与归属插件的隐藏子会话。
	KindChild = "child"
	// KindStandalone 表示无父会话但归属特定模块或插件的独立会话。
	KindStandalone = "standalone"

	// InboundDefault 表示未显式声明入站策略（独立会话默认不可发现）。
	InboundDefault = ""
	// InboundModeParity 表示按双端权限档位对等放行入站来信。
	InboundModeParity = "mode_parity"
	// InboundHold 表示允许发现但入站来信一律扣留待人工确认。
	InboundHold = "hold"
	// InboundRefuse 表示显式拒收跨会话来信，独立会话不可发现。
	InboundRefuse = "refuse"
)

// CommonDirFunc 解析工作目录对应的 Git 共享仓库目录（git common-dir），供跨 worktree 同仓判定。
type CommonDirFunc func(ctx context.Context, cwd string) (string, error)

// SpawnInfo 描述顶层派生会话的血缘与回报配置快照。
type SpawnInfo struct {
	SessionID  string
	ToolCallID string
	CallIn     string
	Name       string
	ReportBack bool
}

// SessionSnapshot 描述参与同伴会话可见性、目标解析与脱敏计算的纯值会话快照。
type SessionSnapshot struct {
	ID              string
	Title           string
	ProjectID       string
	CWD             string
	ParentSessionID string
	Owner           string
	ForkedFrom      string
	SpawnedFrom     *SpawnInfo
	Archived        bool
	PeerInbound     string
	PeerGrants      []string
	CreatedAt       int64
	UpdatedAt       int64
}

// SelfContext 描述调用方会话自身及直属顶层来源会话的只读摘要。
type SelfContext struct {
	SessionID      string `json:"sessionId,omitempty"`
	Address        string `json:"address,omitempty"`
	Name           string `json:"name,omitempty"`
	Title          string `json:"title,omitempty"`
	WorktreeBranch string `json:"worktreeBranch,omitempty"`
	ReportBack     bool   `json:"reportBack,omitempty"`
	CallIn         string `json:"callIn,omitempty"`
	OriginID       string `json:"originId,omitempty"`
	OriginAddress  string `json:"originAddress,omitempty"`
	OriginTitle    string `json:"originTitle,omitempty"`
}

// IsChild 报告会话是否为带归属标识的真子会话（ParentSessionID 与 Owner 均非空）。
func (s SessionSnapshot) IsChild() bool {
	return strings.TrimSpace(s.ParentSessionID) != "" && strings.TrimSpace(s.Owner) != ""
}

// Kind 返回会话的正交结构分类：KindChild、KindStandalone 或 KindTop。
func (s SessionSnapshot) Kind() string {
	hasParent := strings.TrimSpace(s.ParentSessionID) != ""
	hasOwner := strings.TrimSpace(s.Owner) != ""
	switch {
	case hasParent && hasOwner:
		return KindChild
	case hasOwner:
		return KindStandalone
	default:
		return KindTop
	}
}

// SpawnOriginID 返回顶层派生会话的直属来源会话 ID。
func (s SessionSnapshot) SpawnOriginID() string {
	if s.SpawnedFrom == nil {
		return ""
	}
	return strings.TrimSpace(s.SpawnedFrom.SessionID)
}

// SpawnName 返回顶层派生会话的协作短名。
func (s SessionSnapshot) SpawnName() string {
	if s.SpawnedFrom == nil {
		return ""
	}
	return strings.TrimSpace(s.SpawnedFrom.Name)
}

// Label 返回会话用于同伴通信与派生汇报的展示标签（优先派生短名，其次标题，最后会话 ID）。
func (s SessionSnapshot) Label() string {
	if name := s.SpawnName(); name != "" {
		return name
	}
	if title := strings.TrimSpace(s.Title); title != "" {
		return title
	}
	return strings.TrimSpace(s.ID)
}

// Address 返回包含可读标签与精确会话 ID 的标准同伴地址（如 "worker [sess-1]"）。
func (s SessionSnapshot) Address() string {
	label := s.Label()
	id := strings.TrimSpace(s.ID)
	if id == "" {
		return label
	}
	if label == "" || label == id {
		return fmt.Sprintf("[%s]", id)
	}
	return fmt.Sprintf("%s [%s]", label, id)
}

// IsTopLevel 报告会话是否为未归档的顶层会话（不含独立归属会话与隐藏子会话）。
func IsTopLevel(s SessionSnapshot) bool {
	if strings.TrimSpace(s.ID) == "" {
		return false
	}
	if s.Archived || s.IsChild() {
		return false
	}
	return s.Kind() == KindTop
}

// IsDiscoverable 按通用会话属性判定是否允许参与同伴会话发现与通信（零插件 ID 硬编码白名单）：
// 1) 任意未归档顶层会话（KindTop）均可发现；
// 2) 任意未归档独立会话（KindStandalone）仅在显式声明 PeerInbound ∈ {mode_parity, hold} 时可发现；
// 3) 空入站策略、refuse、未知取值、已归档会话及隐藏子会话（KindChild）一律不可发现。
func IsDiscoverable(s SessionSnapshot) bool {
	if strings.TrimSpace(s.ID) == "" || s.Archived || s.IsChild() {
		return false
	}
	switch s.Kind() {
	case KindTop:
		return true
	case KindStandalone:
		switch strings.ToLower(strings.TrimSpace(s.PeerInbound)) {
		case InboundModeParity, InboundHold:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// BuildSelfContext 组装调用方自身的同伴上下文快照，并解析未归档顶层直属来源会话信息。
func BuildSelfContext(self SessionSnapshot, all []SessionSnapshot, worktreeBranch string) SelfContext {
	out := SelfContext{
		SessionID:      strings.TrimSpace(self.ID),
		Address:        self.Address(),
		Name:           self.SpawnName(),
		Title:          strings.TrimSpace(self.Title),
		WorktreeBranch: strings.TrimSpace(worktreeBranch),
	}
	if self.SpawnedFrom != nil {
		out.ReportBack = self.SpawnedFrom.ReportBack
		out.CallIn = strings.TrimSpace(self.SpawnedFrom.CallIn)
	}
	originID := self.SpawnOriginID()
	if originID == "" || originID == self.ID {
		return out
	}
	for _, cand := range all {
		if cand.ID == originID && IsTopLevel(cand) {
			out.OriginID = cand.ID
			out.OriginAddress = cand.Address()
			out.OriginTitle = strings.TrimSpace(cand.Title)
			break
		}
	}
	return out
}

// SameWorkspace 报告两个会话是否同属一个项目或共享同一 Git 仓库（common-dir）。
func SameWorkspace(ctx context.Context, a, b SessionSnapshot, commonDir CommonDirFunc) bool {
	if projA := strings.TrimSpace(a.ProjectID); projA != "" && projA == strings.TrimSpace(b.ProjectID) {
		return true
	}
	cwdA := strings.TrimSpace(a.CWD)
	cwdB := strings.TrimSpace(b.CWD)
	if cwdA == "" || cwdB == "" || commonDir == nil {
		return false
	}
	commonA, errA := commonDir(ctx, cwdA)
	if errA != nil || strings.TrimSpace(commonA) == "" {
		return false
	}
	commonB, errB := commonDir(ctx, cwdB)
	if errB != nil || strings.TrimSpace(commonB) == "" {
		return false
	}
	return SameCommonDir(filepath.Clean(strings.TrimSpace(commonA)), filepath.Clean(strings.TrimSpace(commonB)))
}

// SameCommonDir 按当前操作系统文件系统大小写语义比较两个已清洗的 Git common-dir 路径。
func SameCommonDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// SameCleanPath 清洗并按当前平台大小写语义比较两个非空文件系统路径。
func SameCleanPath(a, b string) bool {
	ca := filepath.Clean(strings.TrimSpace(a))
	cb := filepath.Clean(strings.TrimSpace(b))
	if ca == "." || cb == "." || ca == "" || cb == "" {
		return false
	}
	return SameCommonDir(ca, cb)
}
