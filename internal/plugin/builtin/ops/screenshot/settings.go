// Package screenshot 提供 plume.screenshot 全局截屏内置插件的纯领域配置、
// 默认热键（Alt+A）校验、冲突状态机与保存路径生成。
// 本包零 GUI 依赖，属于 DOMAIN_OR_BASE 领域层。
package screenshot

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// PluginID 是全局截屏内置插件的保留插件 ID。
	PluginID = "plume.screenshot"
	// DefaultShortcut 是出厂默认的全局截屏热键。
	DefaultShortcut = "Alt+A"
)

// Settings 持久化全局截屏插件的快捷键、保存/下载目录与行为开关。
// 指针布尔字段为 nil 时取旧版默认开启态，兼容旧配置反序列化。
type Settings struct {
	Enabled            *bool  `json:"enabled,omitempty"`
	Shortcut           string `json:"shortcut,omitempty"`
	ShortcutDisabled   bool   `json:"shortcutDisabled,omitempty"`
	SaveDir            string `json:"saveDir,omitempty"`
	DownloadDir        string `json:"downloadDir,omitempty"`
	AutoSave           bool   `json:"autoSave,omitempty"`
	OpenEditor         *bool  `json:"openEditor,omitempty"`
	InsertIntoComposer bool   `json:"insertIntoComposer,omitempty"`
	CopyToClipboard    *bool  `json:"copyToClipboard,omitempty"`
	ShowInComposer     bool   `json:"showInComposer,omitempty"`
	ConflictNotified   bool   `json:"conflictNotified,omitempty"`
}

// BoolPtr 返回布尔值指针，便于构造 Settings 开关字段。
func BoolPtr(v bool) *bool { return &v }

// EffectiveEnabled 返回截屏功能总开关（未设置时默认开启）。
func (s Settings) EffectiveEnabled() bool { return s.Enabled == nil || *s.Enabled }

// EffectiveOpenEditor 返回截屏后是否打开标注工具栏（未设置时默认开启）。
func (s Settings) EffectiveOpenEditor() bool { return s.OpenEditor == nil || *s.OpenEditor }

// EffectiveCopyToClipboard 返回完成/下载时是否写入剪贴板（未设置时默认开启）。
func (s Settings) EffectiveCopyToClipboard() bool {
	return s.CopyToClipboard == nil || *s.CopyToClipboard
}

// ActiveShortcut 返回应当向系统注册的全局快捷键（关闭或已清空时返回空串）。
func (s Settings) ActiveShortcut() string {
	if !s.EffectiveEnabled() || s.ShortcutDisabled {
		return ""
	}
	return NormalizeShortcut(s.Shortcut)
}

// ShouldAutoSaveOnFinish 报告完成截屏时是否应额外写入一份文件到 SaveDir。
func (s Settings) ShouldAutoSaveOnFinish() bool {
	return strings.TrimSpace(s.SaveDir) != "" || s.AutoSave
}

// Normalized 返回字段合法化后的设置副本（未主动清空快捷键时回落默认 Alt+A）。
func (s Settings) Normalized() Settings {
	out := s
	if out.ShortcutDisabled {
		out.Shortcut = ""
	} else {
		out.Shortcut = NormalizeShortcut(s.Shortcut)
	}
	out.SaveDir = strings.TrimSpace(s.SaveDir)
	out.DownloadDir = strings.TrimSpace(s.DownloadDir)
	return out
}

// NormalizeShortcut 规范化快捷键字符串（去除多余空格、统一各段首字母大写），空串回落 Alt+A。
func NormalizeShortcut(raw string) string {
	norm := NormalizeOptionalShortcut(raw)
	if norm == "" {
		return DefaultShortcut
	}
	return norm
}

// NormalizeOptionalShortcut 规范化可选快捷键字符串；允许空串表示不绑定全局热键。
func NormalizeOptionalShortcut(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "cmdorctrl", "commandorcontrol":
			out = append(out, "CmdOrCtrl")
		case "cmd", "command", "meta", "super":
			out = append(out, "Cmd")
		case "ctrl", "control":
			out = append(out, "Ctrl")
		case "alt", "option", "opt":
			out = append(out, "Alt")
		case "shift":
			out = append(out, "Shift")
		default:
			if len(tok) == 1 {
				out = append(out, strings.ToUpper(tok))
			} else {
				out = append(out, strings.ToUpper(tok[:1])+tok[1:])
			}
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "+")
}

// FormatShortcutLabel 将快捷键按平台格式化为用户可读标签（macOS 显示 ⌥ A，其余平台显示 Alt+A）。
func FormatShortcutLabel(acc, goos string) string {
	norm := NormalizeOptionalShortcut(acc)
	if norm == "" {
		return ""
	}
	parts := strings.Split(norm, "+")
	if goos == "darwin" {
		mapped := make([]string, 0, len(parts))
		for _, tok := range parts {
			switch tok {
			case "CmdOrCtrl", "Cmd":
				mapped = append(mapped, "⌘")
			case "Ctrl":
				mapped = append(mapped, "⌃")
			case "Alt":
				mapped = append(mapped, "⌥")
			case "Shift":
				mapped = append(mapped, "⇧")
			default:
				mapped = append(mapped, tok)
			}
		}
		return strings.Join(mapped, " ")
	}
	mapped := make([]string, 0, len(parts))
	for _, tok := range parts {
		if tok == "CmdOrCtrl" {
			mapped = append(mapped, "Ctrl")
		} else {
			mapped = append(mapped, tok)
		}
	}
	return strings.Join(mapped, "+")
}

// ExpandHomeDir 展开以 ~ 开头的手填路径。
func ExpandHomeDir(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || !strings.HasPrefix(trimmed, "~") {
		return trimmed
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return trimmed
	}
	rest := strings.TrimPrefix(trimmed, "~")
	rest = strings.TrimLeft(rest, `/\`)
	if rest == "" {
		return home
	}
	return filepath.Join(home, rest)
}

// DefaultDesktopDir 返回系统桌面路径（不存在时回退用户主目录或临时目录）。
func DefaultDesktopDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		desktop := filepath.Join(home, "Desktop")
		if info, statErr := os.Stat(desktop); statErr == nil && info.IsDir() {
			return desktop
		}
		return home
	}
	return os.TempDir()
}

// BuildSaveFilePath 生成带时间戳的截屏 PNG 落盘路径（saveDir 为空时落入系统桌面）。
func BuildSaveFilePath(saveDir string, now time.Time) string {
	dir := ExpandHomeDir(saveDir)
	if dir == "" {
		dir = DefaultDesktopDir()
	}
	if now.IsZero() {
		now = time.Now()
	}
	name := fmt.Sprintf("Plume-Screenshot-%s.png", now.Format("20060102-150405"))
	return filepath.Join(dir, name)
}

// HotkeyBinder 抽象底层全局热键注册器（生产环境由 mygo.GlobalShortcut 实现，测试可注入替身）。
type HotkeyBinder interface {
	Register(accelerator string, fn func()) error
	Unregister(accelerator string)
}

// HotkeyStatus 记录当前热键的绑定结果与冲突/非法状态。
type HotkeyStatus struct {
	BoundShortcut string
	Conflict      bool
	Invalid       bool
	ConflictError string
}

// HotkeyController 线程安全地管理全局截屏热键注册、解绑、冲突态记录与首次冲突提示去重。
type HotkeyController struct {
	mu       sync.Mutex
	binder   HotkeyBinder
	bound    string
	conflict string
	invalid  bool
	notified bool
}

// NewHotkeyController 构造热键控制器。
func NewHotkeyController(binder HotkeyBinder, alreadyNotified bool) *HotkeyController {
	return &HotkeyController{
		binder:   binder,
		notified: alreadyNotified,
	}
}

// Bind 绑定目标热键：先解绑旧键再注册新键；若冲突则保留错误态并在首次冲突时返回 shouldNotify=true。
func (c *HotkeyController) Bind(shortcut string, onTrigger func()) (status HotkeyStatus, shouldNotify bool) {
	if c == nil {
		return HotkeyStatus{}, false
	}
	acc := NormalizeShortcut(shortcut)
	return c.bindNormalized(acc, onTrigger)
}

// BindOptional 绑定可选热键：空串时仅解绑旧热键且清空错误态。
func (c *HotkeyController) BindOptional(shortcut string, onTrigger func()) (status HotkeyStatus, shouldNotify bool) {
	if c == nil {
		return HotkeyStatus{}, false
	}
	acc := NormalizeOptionalShortcut(shortcut)
	if acc == "" {
		c.Unbind()
		return HotkeyStatus{}, false
	}
	return c.bindNormalized(acc, onTrigger)
}

func (c *HotkeyController) bindNormalized(acc string, onTrigger func()) (status HotkeyStatus, shouldNotify bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.binder != nil && c.bound != "" {
		c.binder.Unregister(c.bound)
		c.bound = ""
	}
	if c.binder == nil {
		c.bound = acc
		c.conflict = ""
		c.invalid = false
		return HotkeyStatus{BoundShortcut: acc}, false
	}
	if err := c.binder.Register(acc, onTrigger); err != nil {
		c.conflict = err.Error()
		c.invalid = isInvalidShortcutErr(c.conflict)
		first := !c.notified
		if first {
			c.notified = true
		}
		return HotkeyStatus{
			Conflict:      true,
			Invalid:       c.invalid,
			ConflictError: c.conflict,
		}, first
	}
	c.bound = acc
	c.conflict = ""
	c.invalid = false
	return HotkeyStatus{BoundShortcut: acc}, false
}

func isInvalidShortcutErr(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "invalid") || strings.Contains(low, "unknown key") || strings.Contains(low, "parse")
}

// Unbind 解绑当前已注册的热键并清空运行态。
func (c *HotkeyController) Unbind() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.binder != nil && c.bound != "" {
		c.binder.Unregister(c.bound)
	}
	c.bound = ""
	c.conflict = ""
	c.invalid = false
}

// Status 返回当前热键绑定与冲突状态快照。
func (c *HotkeyController) Status() HotkeyStatus {
	if c == nil {
		return HotkeyStatus{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return HotkeyStatus{
		BoundShortcut: c.bound,
		Conflict:      c.conflict != "",
		Invalid:       c.invalid,
		ConflictError: c.conflict,
	}
}
