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

// Settings 持久化全局截屏插件的快捷键、保存目录与行为开关。
type Settings struct {
	Shortcut         string `json:"shortcut,omitempty"`
	SaveDir          string `json:"saveDir,omitempty"`
	AutoSave         bool   `json:"autoSave,omitempty"`
	ShowInComposer   bool   `json:"showInComposer,omitempty"`
	ConflictNotified bool   `json:"conflictNotified,omitempty"`
}

// Normalized 返回字段合法化后的设置副本（空快捷键回落默认 Alt+A）。
func (s Settings) Normalized() Settings {
	out := s
	out.Shortcut = NormalizeShortcut(s.Shortcut)
	out.SaveDir = strings.TrimSpace(s.SaveDir)
	return out
}

// NormalizeShortcut 规范化快捷键字符串（去除多余空格、统一各段首字母大写），空串回落 Alt+A。
func NormalizeShortcut(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultShortcut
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
		return DefaultShortcut
	}
	return strings.Join(out, "+")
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
	dir := strings.TrimSpace(saveDir)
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

// HotkeyStatus 记录当前热键的绑定结果与冲突状态。
type HotkeyStatus struct {
	BoundShortcut string
	Conflict      bool
	ConflictError string
}

// HotkeyController 线程安全地管理全局截屏热键注册、解绑、冲突态记录与首次冲突提示去重。
type HotkeyController struct {
	mu       sync.Mutex
	binder   HotkeyBinder
	bound    string
	conflict string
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
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.binder != nil && c.bound != "" {
		c.binder.Unregister(c.bound)
		c.bound = ""
	}
	if c.binder == nil {
		c.bound = acc
		c.conflict = ""
		return HotkeyStatus{BoundShortcut: acc}, false
	}
	if err := c.binder.Register(acc, onTrigger); err != nil {
		c.conflict = err.Error()
		first := !c.notified
		if first {
			c.notified = true
		}
		return HotkeyStatus{
			Conflict:      true,
			ConflictError: c.conflict,
		}, first
	}
	c.bound = acc
	c.conflict = ""
	return HotkeyStatus{BoundShortcut: acc}, false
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
		ConflictError: c.conflict,
	}
}
