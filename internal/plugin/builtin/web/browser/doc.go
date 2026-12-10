// Package browser 实现 Plume 内置浏览器（plume.browser）的纯领域核心：配置存储、URL 与本地 HTML 安全策略、
// 每会话 20 页与 3 会话 LRU 保活驱动管理、登录/验证墙检测、5 个 browser_* 原生工具以及 macOS Chrome Cookie 单向同步。
// 本包零 GUI 依赖，隶属 DOMAIN_OR_BASE。
// doc.go 定义插件常量、工具名称、通用哨兵错误与 //go:embed 内置 browser 技能说明及提示词钩子。
package browser

import (
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
)

// isCanonicalMirrorOrigin 放行安全的同站规范镜像跳转（禁止 HTTPS→HTTP 降级、禁止私网/回环与任意兄弟子域）：
// 1. 同一主机的 http→https 升级或裸域↔www. 切换；
// 2. 必应官方区域镜像（www.bing.com / bing.com / cn.bing.com / global.bing.com）；
// 3. 维基百科桌面端↔移动版（<lang>.wikipedia.org ↔ <lang>.m.wikipedia.org）。
func isCanonicalMirrorOrigin(fromOrigin, toOrigin string) bool {
	fromScheme, _, fromHost, ok1 := NormalizeOrigin(fromOrigin)
	toScheme, _, toHost, ok2 := NormalizeOrigin(toOrigin)
	if !ok1 || !ok2 || IsPrivateOrLoopbackHost(fromHost) || IsPrivateOrLoopbackHost(toHost) {
		return false
	}
	if fromScheme == "https" && toScheme != "https" {
		return false
	}
	fromURL, err1 := url.Parse(fromOrigin)
	toURL, err2 := url.Parse(toOrigin)
	if err1 != nil || err2 != nil || fromURL.Port() != toURL.Port() {
		return false
	}
	if strings.TrimPrefix(fromHost, "www.") == strings.TrimPrefix(toHost, "www.") {
		return true
	}
	if toScheme == "https" && isBingOfficialHost(fromHost) && isBingOfficialHost(toHost) {
		return true
	}
	return toScheme == "https" && sameWikipediaLangHost(fromHost, toHost)
}

func isBingOfficialHost(host string) bool {
	switch host {
	case "bing.com", "www.bing.com", "cn.bing.com", "global.bing.com":
		return true
	default:
		return false
	}
}

func sameWikipediaLangHost(a, b string) bool {
	normWiki := func(h string) (string, bool) {
		if !strings.HasSuffix(h, ".wikipedia.org") {
			return "", false
		}
		prefix := strings.TrimSuffix(strings.TrimSuffix(h, ".wikipedia.org"), ".m")
		if prefix == "" || strings.Contains(prefix, ".") {
			return "", false
		}
		return prefix, true
	}
	la, ok1 := normWiki(a)
	lb, ok2 := normWiki(b)
	return ok1 && ok2 && la == lb
}

func hasRealPageTitle(title, pageURL string) bool {
	t := strings.TrimSpace(title)
	if t == "" || t == strings.TrimSpace(pageURL) {
		return false
	}
	lower := strings.ToLower(t)
	return !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://")
}

const (
	// PluginID 是内置浏览器的保留插件标识（不可停用）。
	PluginID = "plume.browser"
	// PanelKind 是内置浏览器在右侧多标签面板中的面板类型标识。
	PanelKind = "browser"
	// LocalScheme 是受控服务本机单 .html 文件的自定义 WebView 协议名。
	LocalScheme = "plume-local"

	ToolOpen       = "browser_open"
	ToolAct        = "browser_act"
	ToolTabs       = "browser_tabs"
	ToolViewport   = "browser_viewport"
	ToolScreenshot = "browser_screenshot"

	// MaxTabsPerSession 限制单个会话内最多同时打开的标签页数量。
	MaxTabsPerSession = 20
	// MaxWarmSessions 限制后台保活的最近使用会话数量（不含当前轮正在使用浏览器的会话）。
	MaxWarmSessions = 3
	// DefaultReadChars 是单次读取正文默认返回字符上限。
	DefaultReadChars = 8000
	// MaxReadChars 是单次读取正文允许的最大字符上限。
	MaxReadChars = 40000
	// MaxInteractiveElements 是单次返回页面可操作元素的硬上限。
	MaxInteractiveElements = 120
	// DefaultStableWaitMs 是 browser_open 等待正文稳定的最大时长（5 秒）。
	DefaultStableWaitMs = 5000
)

//go:embed skill_browser.md
var builtinSkillMarkdown string

// BuiltinSkillMarkdown 返回内置 browser 技能的 Markdown 正文，供模型与技能目录读取。
func BuiltinSkillMarkdown() string {
	return strings.TrimSpace(builtinSkillMarkdown)
}

// NewSkillPromptHook 返回把内置 browser 技能摘要注入系统提示词的钩子（仅含静态段落，前缀缓存安全）。
func NewSkillPromptHook() agent.Hook {
	return agent.Hook{
		Name: "plume.browser.skill",
		SystemPrompt: func(_ string, _ []string) string {
			return BuiltinSkillMarkdown()
		},
	}
}

var (
	// ErrChromeSyncUnsupported 表示当前平台不支持 Chrome Cookie 同步（仅 macOS 支持）。
	ErrChromeSyncUnsupported = errors.New("browser: Chrome cookie sync is only supported on macOS")
	// ErrFDARequired 表示 macOS 尚未授予 Plume 完全磁盘访问权限（Full Disk Access）。
	ErrFDARequired = errors.New("browser: macOS Full Disk Access permission required to read Chrome cookies")
	// ErrKeychainUnavailable 表示 macOS Keychain 不可用或用户拒绝授权，无法解密加密 Cookie。
	ErrKeychainUnavailable = errors.New("browser: macOS Keychain unavailable to decrypt Chrome cookies")
)

// SyncCookie 是领域层与底层 WebView Session 交换的纯值 Cookie 结构。
// 安全不变量：Value 严禁打印到日志、报错文本或工具输出。
type SyncCookie struct {
	Name        string
	Value       string
	Domain      string
	Path        string
	Expires     time.Time
	Secure      bool
	HTTPOnly    bool
	SameSite    string // "none" | "lax" | "strict" | ""
	Partitioned bool   // 来自 Chrome 分区 Cookie（top_frame_site_key 非空），同步引擎必须跳过
}

// Key 返回按 Domain + Path + Name 构成的唯一标识（绝不包含 Value）。
func (c SyncCookie) Key() string {
	path := strings.TrimSpace(c.Path)
	if path == "" {
		path = "/"
	}
	return strings.ToLower(strings.TrimSpace(c.Domain)) + "\x00" + path + "\x00" + c.Name
}

// String 实现 fmt.Stringer，严格遮蔽 Value 防止意外泄漏到日志。
func (c SyncCookie) String() string {
	return fmt.Sprintf("SyncCookie{domain=%q, path=%q, name=%q, value=<redacted>}", c.Domain, c.Path, c.Name)
}

// MarkTurnUsingBrowser 标记指定会话在当前轮次中正在使用浏览器，确保不被 LRU 卸载。
func (m *Manager) MarkTurnUsingBrowser(sessionID string) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	m.turnActive[sid] = true
	if pool := m.sessions[sid]; pool != nil {
		pool.lastTouched = m.touchSeq.Add(1)
	}
	m.mu.Unlock()
}

// OnTurnFinished 在轮次结束后解除该会话的轮次保活锁并执行一次 LRU 检查。
func (m *Manager) OnTurnFinished(sessionID string) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	delete(m.turnActive, sid)
	toClose := m.evictExcessSessionsLocked()
	cb := m.onChange
	m.mu.Unlock()
	closeHandles(toClose)
	if len(toClose) > 0 && cb != nil {
		cb()
	}
}

// OnSessionDeleted 在会话删除时关闭并清理该会话的全部标签页与资源。
func (m *Manager) OnSessionDeleted(sessionID string) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	delete(m.turnActive, sid)
	delete(m.approvedOrigins, sid)
	delete(m.approvedFiles, sid)
	pool := m.sessions[sid]
	delete(m.sessions, sid)
	var toClose []PageHandle
	if pool != nil {
		for _, t := range pool.tabs {
			t.gen++
			if t.handle != nil {
				toClose = append(toClose, t.handle)
				t.handle = nil
				t.loaded = false
			}
		}
	}
	cb := m.onChange
	revokeSess := m.onSessionRevoke
	m.mu.Unlock()
	if revokeSess != nil {
		revokeSess(sid)
	}
	closeHandles(toClose)
	if cb != nil {
		cb()
	}
}

// CloseAll 关闭全部会话的 WebView 句柄（应用退出或测试收尾调用）。
func (m *Manager) CloseAll() {
	m.mu.Lock()
	m.epoch++
	var toClose []PageHandle
	for _, pool := range m.sessions {
		for _, t := range pool.tabs {
			t.gen++
			if t.handle != nil {
				toClose = append(toClose, t.handle)
				t.handle = nil
				t.loaded = false
			}
		}
	}
	clear(m.sessions)
	clear(m.turnActive)
	clear(m.approvedOrigins)
	clear(m.approvedFiles)
	revokeAll := m.onAllRevoke
	m.mu.Unlock()
	if revokeAll != nil {
		revokeAll()
	}
	closeHandles(toClose)
}

// ApproveOrigin 将已通过用户审批的 http/https 站点 origin 记入指定会话的获批白名单。
func (m *Manager) ApproveOrigin(sessionID, rawURL string) {
	_, origin, _, ok := NormalizeOrigin(rawURL)
	if !ok {
		return
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	set := m.approvedOrigins[sid]
	if set == nil {
		set = map[string]struct{}{}
		m.approvedOrigins[sid] = set
	}
	set[origin] = struct{}{}
	m.mu.Unlock()
}

// IsOriginApproved 判断给定 URL 或 origin 是否已位于指定会话的已获批站点集合中（兼容官方规范镜像站点）。
func (m *Manager) IsOriginApproved(sessionID, rawURL string) bool {
	_, origin, _, ok := NormalizeOrigin(rawURL)
	if !ok {
		return false
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.approvedOrigins[sid]
	if set == nil {
		return false
	}
	if _, allowed := set[origin]; allowed {
		return true
	}
	for approvedOrigin := range set {
		if isCanonicalMirrorOrigin(approvedOrigin, origin) {
			return true
		}
	}
	return false
}

// ApproveFile 将已通过用户审批的本地单 .html 规范绝对路径记入指定会话的获批文件白名单。
func (m *Manager) ApproveFile(sessionID, localPath string) {
	canon := workspace.CanonicalizePath(localPath)
	if canon == "" {
		return
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	set := m.approvedFiles[sid]
	if set == nil {
		set = map[string]struct{}{}
		m.approvedFiles[sid] = set
	}
	set[canon] = struct{}{}
	m.mu.Unlock()
}

// IsFileApproved 判断给定本地文件路径是否已位于指定会话的已获批文件集合中。
func (m *Manager) IsFileApproved(sessionID, localPath string) bool {
	canon := workspace.CanonicalizePath(localPath)
	if canon == "" {
		return false
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.approvedFiles[sid]
	if set == nil {
		return false
	}
	_, allowed := set[canon]
	return allowed
}

// checkPageApproved 统一复核当前页面（http/https origin 或本地 .html 规范路径）是否处于会话已获批集合，
// 并返回用于审批与 TOCTOU 严格比对的规范页面标识（origin 或规范本地路径）。
func (m *Manager) checkPageApproved(sessionID, curURL, infoLocalPath string) (string, bool) {
	trimmed := strings.TrimSpace(curURL)
	if _, origin, _, isHTTP := NormalizeOrigin(trimmed); isHTTP {
		return origin, m.IsOriginApproved(sessionID, origin)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") {
		if extracted, ok := extractFileURLPath(trimmed); ok {
			canon := workspace.CanonicalizePath(extracted)
			return canon, canon != "" && m.IsFileApproved(sessionID, canon)
		}
		return trimmed, false
	}
	if strings.TrimSpace(infoLocalPath) != "" && (trimmed == "" || strings.HasPrefix(lower, LocalScheme+"://")) {
		canon := workspace.CanonicalizePath(infoLocalPath)
		return canon, canon != "" && m.IsFileApproved(sessionID, canon)
	}
	return trimmed, false
}
