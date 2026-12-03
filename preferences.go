package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/egoist/mygo"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/prefs"
)

// preferences 是界面上人选过的东西，存在数据目录的 preferences.json。
type preferences struct {
	// Theme 是 mygo.ThemeSource 的取值：system、light、dark。
	Theme string `json:"theme"`
	// Accent 是 accentPresets 的下标。
	Accent int `json:"accent"`
	// Contrast 调整界面层级对比度（0.0–1.0），nil 表示默认 0.6。
	Contrast *float64 `json:"contrast,omitempty"`
	// FontSize 基准正文字号（13–16），0 表示默认 14。
	FontSize int `json:"fontSize,omitempty"`
	// WideChat 为真时对话列放宽到 1120px（标准 864px）。
	WideChat bool `json:"wideChat,omitempty"`
	// CodeTheme 是代码高亮主题预设 id（default、github、one、tokyo、catppuccin）。
	CodeTheme string `json:"codeTheme,omitempty"`
	// CodeFontSize 是代码块字号（12–15），0 表示默认 13。
	CodeFontSize int `json:"codeFontSize,omitempty"`
	// RunningIndicator 控制侧栏运行状态记号："breathe"（默认）或 "spinner"。
	RunningIndicator string `json:"runningIndicator,omitempty"`
	// ReduceMotion 三态偏好："system"（默认）、"on"、"off"。
	ReduceMotion string `json:"reduceMotion,omitempty"`

	// Model 是输入框选着的模型（`magpie/<模型 id>`），空的时候用 Magpie 给 Plume 选的那个。
	Model string `json:"model,omitempty"`
	// ImageModel 是独立的默认生图模型；空值表示自动回退到第一个可用生图模型。
	ImageModel    string   `json:"imageModel,omitempty"`
	StarredModels []string `json:"starredModels,omitempty"`
	// MagpieDefault 是最近一次照着换过的 Magpie 默认模型：Magpie 在 Agent 页换了模型才跟着换，
	// 重启时不会把人后来在 Plume 里选的盖回去（和旧插件 plume.magpie 的 default-model.json 一样）。
	MagpieDefault string `json:"magpieDefault,omitempty"`
	// ThinkingEffort 是默认思考档位（off / low / medium / high）。
	ThinkingEffort string `json:"thinkingEffort,omitempty"`
	// ShowThinking 控制对话里画不画模型的推理，默认不画（对齐旧 Plume conversation/prefs.ts）。
	ShowThinking bool `json:"showThinking,omitempty"`

	// AutoTitle 控制首条长消息是否后台生成智能标题，默认开。
	AutoTitle *bool `json:"autoTitle,omitempty"`
	// RetryEnabled / RetryMaxAttempts 控制请求失败自动重试策略。
	RetryEnabled     *bool `json:"retryEnabled,omitempty"`
	RetryMaxAttempts int   `json:"retryMaxAttempts,omitempty"`
	// SystemNotifications 控制后台会话跑完或出错时是否发系统通知，默认开。
	SystemNotifications *bool `json:"systemNotifications,omitempty"`
	// KeepAwake 控制有会话在跑时是否阻止系统休眠，默认开。
	KeepAwake *bool `json:"keepAwake,omitempty"`

	// SidebarWidth 是人拖过的侧栏偏好宽度，落盘后下次打开沿用。
	SidebarWidth float32 `json:"sidebarWidth,omitempty"`
	// PanelWidth 是人拖过的右侧面板偏好宽度，落盘后下次打开沿用。
	PanelWidth float32 `json:"panelWidth,omitempty"`
	// CollapsedSections 记录侧栏里被折起来的分区键（§pinned、§recent、§projects、proj:<id>），重启后保持。
	CollapsedSections []string `json:"collapsedSections,omitempty"`
	// CollapsedThreads 记录侧栏里被折起来的父会话 ID（只记收起的，展开是缺省），重启后保持。
	CollapsedThreads []string `json:"collapsedThreads,omitempty"`
	// Vibrancy 控制 macOS 主窗口毛玻璃；缺省（nil）为开启，与旧版 appearance.vibrancy !== false 一致。
	Vibrancy *bool `json:"vibrancy,omitempty"`
	// FontSmoothing 控制 macOS 是否启用更细锐的灰度抗锯齿（写应用域 AppleFontSmoothing=0 关闭笔画加粗，重启后生效）；缺省（nil）为开启。
	FontSmoothing *bool `json:"fontSmoothing,omitempty"`

	// PermissionMode 控制工具执行权限档位："ask"（请求批准）、"auto"（帮我批准，默认）、"full"（完全访问）。
	PermissionMode string `json:"permissionMode,omitempty"`
	// SelectedProjectID 记住新对话欢迎页当前选中的项目，便于连续在项目内开新对话。
	SelectedProjectID string `json:"selectedProjectId,omitempty"`
	// DiffSplit 控制 Git Diff 面板采用分栏（true）或统一（false，默认）视图。
	DiffSplit bool `json:"diffSplit,omitempty"`
	// DiffWrap 控制 Git Diff 面板是否自动换行（缺省 nil/false 表示不折行，与既有默认一致）。
	DiffWrap *bool `json:"diffWrap,omitempty"`
	// DiffTreeView 控制 Git 改动列表采用紧凑目录树（true）或扁平列表（false，默认）。
	DiffTreeView bool `json:"diffTreeView,omitempty"`
	// ProjectSortMode 控制项目分组内会话默认排序："created"（默认，最近创建）、"updated"（最近更新）、"manual"（手动顺序）。
	ProjectSortMode string `json:"projectSortMode,omitempty"`
	// PanelSessions 按会话持久化可恢复的侧边面板状态（开合、宽度、标签页与激活下标）。
	PanelSessions map[string]savedPanelState `json:"panelSessions,omitempty"`
	// UpdateCheckHours 控制自动检查更新频率（小时，0 表示仅手动，nil 表示默认 6 小时）。
	UpdateCheckHours *int `json:"updateCheckHours,omitempty"`
	// PreferredEditor 记住外部打开文件时的首选本机编辑器 ID（空表示自动优先 Zed）。
	PreferredEditor string `json:"preferredEditor,omitempty"`
	// CollapseProjectOnArchive 控制归档项目全部聊天后是否自动收起该项目分组。
	CollapseProjectOnArchive bool `json:"collapseProjectOnArchive,omitempty"`
}

// savedPanelTab 是落盘到 preferences.json 的单个可恢复面板标签。
type savedPanelTab struct {
	Kind        string  `json:"kind"`
	FilePath    string  `json:"filePath,omitempty"`
	Dir         string  `json:"dir,omitempty"`
	CustomTitle string  `json:"customTitle,omitempty"`
	ScrollY     float32 `json:"scrollY,omitempty"`
	ShowSource  bool    `json:"showSource,omitempty"`
	Wrap        *bool   `json:"wrap,omitempty"`
}

// savedPanelState 是单个会话持久化的面板状态。
type savedPanelState struct {
	Open      bool            `json:"open"`
	Width     float32         `json:"width,omitempty"`
	ActiveIdx int             `json:"activeIdx,omitempty"`
	Tabs      []savedPanelTab `json:"tabs,omitempty"`
}

func intPtr(v int) *int { return &v }

func boolPtr(v bool) *bool { return &v }

func (p preferences) vibrancyEnabled() bool {
	return p.Vibrancy == nil || *p.Vibrancy
}

func (p preferences) fontSmoothingEnabled() bool {
	return p.FontSmoothing == nil || *p.FontSmoothing
}

func (p preferences) contrastValue() float64 {
	if p.Contrast == nil {
		return 0.6
	}
	return min(max(*p.Contrast, 0.0), 1.0)
}

func (p preferences) fontSizeValue() float32 {
	if p.FontSize < 12 || p.FontSize > 18 {
		return 14
	}
	return float32(p.FontSize)
}

func (p preferences) codeFontSizeValue() float32 {
	if p.CodeFontSize < 11 || p.CodeFontSize > 16 {
		return 13
	}
	return float32(p.CodeFontSize)
}

func (p preferences) codeThemeID() string {
	switch p.CodeTheme {
	case "github", "one", "tokyo", "catppuccin":
		return p.CodeTheme
	default:
		return "default"
	}
}

func (p preferences) runningIndicatorStyle() string {
	if p.RunningIndicator == "spinner" {
		return "spinner"
	}
	return "breathe"
}

func (p preferences) reduceMotionMode() string {
	switch p.ReduceMotion {
	case "on", "off":
		return p.ReduceMotion
	default:
		return "system"
	}
}

func (p preferences) thinkingEffort() llm.ThinkingEffort {
	return llm.NormalizeThinkingEffort(llm.ThinkingEffort(p.ThinkingEffort))
}

func (p preferences) autoTitleEnabled() bool {
	return p.AutoTitle == nil || *p.AutoTitle
}

func (p preferences) retryPolicy() llm.RetryPolicy {
	pol := llm.DefaultRetryPolicy()
	if p.RetryEnabled != nil {
		pol.Enabled = *p.RetryEnabled
	}
	if p.RetryMaxAttempts >= 1 && p.RetryMaxAttempts <= 8 {
		pol.MaxRetries = p.RetryMaxAttempts
	}
	return pol
}

func (p preferences) notificationsEnabled() bool {
	return p.SystemNotifications == nil || *p.SystemNotifications
}

func (p preferences) keepAwakeEnabled() bool {
	return p.KeepAwake == nil || *p.KeepAwake
}

func (p preferences) permissionMode() agent.PermissionMode {
	return agent.NormalizePermissionMode(agent.PermissionMode(p.PermissionMode))
}

func (p preferences) diffWrapEnabled() bool {
	return p.DiffWrap != nil && *p.DiffWrap
}

func (p preferences) projectSortMode() string {
	switch p.ProjectSortMode {
	case "updated", "manual":
		return p.ProjectSortMode
	default:
		return "created"
	}
}

func (p preferences) updateCheckHours() int {
	if p.UpdateCheckHours == nil {
		return 6
	}
	v := *p.UpdateCheckHours
	if v < 0 {
		return 0
	}
	return v
}

func defaultPreferences() preferences {
	return preferences{
		Theme:        string(mygo.ThemeSystem),
		SidebarWidth: sidebarDefaultWidth,
		PanelWidth:   panelDefaultWidth,
	}
}

func normalizeSidebarWidth(width float32) float32 {
	if width <= 0 {
		return sidebarDefaultWidth
	}
	return min(max(width, sidebarMinWidth), sidebarMaxWidth)
}

func normalizePanelWidth(width float32) float32 {
	if width <= 0 {
		return panelDefaultWidth
	}
	return max(width, panelMinWidth)
}

func preferencesPath(dataDir string) string {
	return prefs.Path(dataDir)
}

// loadPreferences 读偏好；还没有这个文件时用默认值。读不懂时报错，不当成默认值：存下来就把人选过的全盖掉了。
func loadPreferences(dataDir string) (preferences, error) {
	prefs := defaultPreferences()
	raw, err := os.ReadFile(preferencesPath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return prefs, nil
	}
	if err != nil {
		return prefs, err
	}
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return defaultPreferences(), fmt.Errorf("%s", locales.ErrorPrefsInvalidJSON(preferencesPath(dataDir), err.Error()))
	}
	if prefs.Accent < 0 || prefs.Accent >= len(accentPresets) {
		prefs.Accent = 0
	}
	prefs.SidebarWidth = normalizeSidebarWidth(prefs.SidebarWidth)
	prefs.PanelWidth = normalizePanelWidth(prefs.PanelWidth)
	return prefs, nil
}

// writePreferences 先写临时文件再换过去，写到一半退出也不会留下半份。
func writePreferences(dataDir string, body []byte) error {
	return prefs.WriteRaw(dataDir, body)
}

// savePreferences 在主线程上拍下当前的偏好，交给后台顺序写入器落盘。
func (a *app) savePreferences() {
	body, err := json.MarshalIndent(a.prefs, "", "  ")
	if err != nil {
		a.errorText = err.Error()
		return
	}
	a.prefsWriter.Write(body)
}
