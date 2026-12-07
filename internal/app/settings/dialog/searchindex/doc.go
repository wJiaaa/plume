// Package searchindex 实现 Plume Phase 6 的「设置 › 网页搜索」（P6-02）与「设置 › 索引库与语言服务」（P6-06）设置页。
// 网页搜索页覆盖精确 6 大搜索源卡片、选源与再点取消回到自动模式、多 Key 自动模式歧义 Banner、
// 4 个需 Key 源的脱敏掩码显示/Vault 加密保存/显式清除（全输入框 FocusBind 真失焦）。
// 索引库页覆盖工作区符号索引统计与 40,000 截断告警、一键重建索引、试搜（严格校验 ≥ 2 字符）与点击行号跳转，
// 以及 5 大语言（TS/JS、Python、Go、Rust、C/C++）LSP 探测状态与缺失安装指引卡片。
// 本包位于 internal/app/settings/dialog/searchindex，严格遵守 ADR-0005，零横向依赖 panel/desktop/sidebar/chat。
package searchindex

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	corelsp "plume/internal/core/agent/runtime/lsp"
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/core/commands/symbols"
	"plume/internal/ui/tokens/icons"
)

// ProjectChoice 描述可供索引库页切换的工作区项目。
type ProjectChoice struct {
	ID       string
	Name     string
	RootPath string
}

// LSPProbeStatus 描述单个语言大类的 LSP 服务器本地探测结果与安装指引。
type LSPProbeStatus struct {
	Language    corelsp.Language
	DisplayName string
	Found       bool
	ServerName  string
	BinaryPath  string
	RunningPID  int
	InstallHint string
}

// Icons 允许总装层覆写网页搜索与索引库页面使用的图标；未指定时自动回退至 internal/ui/tokens/icons。
type Icons struct {
	Globe        *ui.SVG
	Search       *ui.SVG
	Code         *ui.SVG
	Database     *ui.SVG
	Refresh      *ui.SVG
	Lock         *ui.SVG
	Check        *ui.SVG
	CheckBold    *ui.SVG
	Alert        *ui.SVG
	Info         *ui.SVG
	Trash        *ui.SVG
	ExternalLink *ui.SVG
	Folder       *ui.SVG
	Eye          *ui.SVG
	EyeOff       *ui.SVG
	ChevronDown  *ui.SVG
	ChevronUp    *ui.SVG
	Close        *ui.SVG
	Copy         *ui.SVG
}

// Resolve 补齐默认图标。
func (ic Icons) Resolve() Icons {
	pick := func(cur, fallback *ui.SVG) *ui.SVG {
		if cur != nil {
			return cur
		}
		return fallback
	}
	return Icons{
		Globe:        pick(ic.Globe, icons.Globe),
		Search:       pick(ic.Search, icons.Search),
		Code:         pick(ic.Code, icons.Code2),
		Database:     pick(ic.Database, icons.Database),
		Refresh:      pick(ic.Refresh, icons.RefreshCw),
		Lock:         pick(ic.Lock, icons.Lock),
		Check:        pick(ic.Check, icons.CheckCircle),
		CheckBold:    pick(ic.CheckBold, icons.CheckBold),
		Alert:        pick(ic.Alert, icons.CircleAlert),
		Info:         pick(ic.Info, icons.Info),
		Trash:        pick(ic.Trash, icons.Trash2),
		ExternalLink: pick(ic.ExternalLink, icons.ExternalLink),
		Folder:       pick(ic.Folder, icons.Folder),
		Eye:          pick(ic.Eye, icons.Eye),
		EyeOff:       pick(ic.EyeOff, icons.EyeOff),
		ChevronDown:  pick(ic.ChevronDown, icons.ChevronDown),
		ChevronUp:    pick(ic.ChevronUp, icons.ChevronUp),
		Close:        pick(ic.Close, icons.Close),
		Copy:         pick(ic.Copy, icons.Copy),
	}
}

// Labels 定义网页搜索页、符号索引库页与 LSP 探测卡片的全部界面文案。
type Labels struct {
	// 网页搜索页文案
	WebTitle               string
	WebSubtitle            string
	ActiveProviderLabel    string
	ModeAutoTag            string
	ModeAutoFallbackTag    string
	ModePinnedTag          string
	ResetAutoAction        string
	MissingKeyTitle        func(providerName string) string
	MissingKeyDetail       string
	FillKeyAction          string
	AmbiguousTitle         string
	AmbiguousDetail        func(names []string) string
	QuickUseProvider       func(providerName string) string
	KeyedGroupTitle        string
	KeylessGroupTitle      string
	KeyConfiguredStatus    string
	KeySavedStatus         string
	KeyMissingStatus       string
	KeylessAutoHint        string
	ConfigureKeyAction     string
	ManageKeyAction        string
	CollapseKeyAction      string
	ConfigureKeyNamed      func(providerName string) string
	ManageKeyNamed         func(providerName string) string
	VaultHint              string
	VaultSavedHint         string
	MaskedKeyPlaceholder   string
	EmptyKeyPlaceholder    string
	ShowKeyLabel           func(providerName string) string
	HideKeyLabel           func(providerName string) string
	SaveKeyAction          string
	ClearKeyAction         string
	GetKeyAction           string
	SaveKeyNamed           func(providerName string) string
	ClearKeyNamed          func(providerName string) string
	KeyRequiredError       string
	SearchStoreUnavailable string
	ClearConfirmTitle      func(providerName string) string
	ClearConfirmDetail     string
	TrustNote              string
	Cancel                 string

	// 索引库与语言服务页文案
	IndexTitle             string
	IndexSubtitle          string
	IndexSectionTitle      string
	WorkspaceLabel         string
	NoWorkspaceHint        string
	RebuildAction          string
	RebuildingAction       string
	StatFilesLabel         string
	StatSymbolsLabel       string
	StatCacheLabel         string
	CacheHitText           string
	CacheHitSub            string
	CacheReadyText         string
	CacheReadySub          string
	CacheColdText          string
	CacheColdSub           string
	SkippedSummary         func(large, binary int) string
	CapacitySummary        func(pct int) string
	TruncatedTitle         string
	TruncatedDetail        string
	LanguagesTitle         string
	NoLanguagesHint        string
	TrySearchTitle         string
	TrySearchPlaceholder   string
	TrySearchAction        string
	SearchLiveHint         string
	QueryTooShort          string
	SearchNoResults        string
	SearchMatchSummary     func(shown, total int) string
	IndexerUnavailable     string
	LSPTitle               string
	LSPSubtitle            string
	LSPRefresh             string
	LSPProbingText         string
	LSPReadySummary        func(ready, total int) string
	LSPFoundBadge          string
	LSPMissingBadge        string
	LSPRunningBadge        func(pid int) string
	LSPNeedsPrefix         string
	LSPInstallGuideAction  string
	LSPCollapseGuideAction string
	LSPInstallGuideHint    string
	CopyAction             string
	CopyPathAction         string
	CopiedStatus           string
	CopyCmdToast           string
	CopyPathToast          string
}

// DefaultLabels 返回网页搜索页与索引库页默认中文文案。
func DefaultLabels() Labels {
	return Labels{
		WebTitle:            "网页搜索",
		WebSubtitle:         "让 Agent 免费联网检索最新资料：默认通过内置浏览器搜必应，也可按需配置高速 API 搜索源。",
		ActiveProviderLabel: "当前生效",
		ModeAutoTag:         "自动选源",
		ModeAutoFallbackTag: "默认免费",
		ModePinnedTag:       "已固定",
		ResetAutoAction:     "恢复自动",
		MissingKeyTitle: func(name string) string {
			return fmt.Sprintf("已固定使用 %s，但尚未配置 API Key", name)
		},
		MissingKeyDetail: "填写并保存该搜索源密钥后即可正常搜索，也可先恢复自动选源。",
		FillKeyAction:    "填写密钥",
		AmbiguousTitle:   "已配置多把 API Key，请指定默认搜索源",
		AmbiguousDetail: func(names []string) string {
			return fmt.Sprintf("当前已保存 %s 的密钥，处于自动模式时无法判断优先使用哪一家。请任选其一设为默认。", strings.Join(names, "、"))
		},
		QuickUseProvider:       func(name string) string { return "使用 " + name },
		KeyedGroupTitle:        "推荐搜索源（需 API Key）",
		KeylessGroupTitle:      "免配置搜索源",
		KeyConfiguredStatus:    "已配置",
		KeySavedStatus:         "已保存",
		KeyMissingStatus:       "缺少密钥",
		KeylessAutoHint:        "未配密钥时自动使用",
		ConfigureKeyAction:     "配置密钥",
		ManageKeyAction:        "管理密钥",
		CollapseKeyAction:      "收起",
		ConfigureKeyNamed:      func(name string) string { return "配置 " + name + " 密钥" },
		ManageKeyNamed:         func(name string) string { return "管理 " + name + " 密钥" },
		VaultHint:              "经本地 Vault 加密存储，页面不回显明文。",
		VaultSavedHint:         "已加密保存于本地 Vault，页面不回显明文。",
		MaskedKeyPlaceholder:   "粘贴新 API Key 以替换",
		EmptyKeyPlaceholder:    "粘贴 API Key",
		ShowKeyLabel:           func(name string) string { return "显示 " + name + " 输入内容" },
		HideKeyLabel:           func(name string) string { return "隐藏 " + name + " 输入内容" },
		SaveKeyAction:          "保存",
		ClearKeyAction:         "清除",
		GetKeyAction:           "获取密钥",
		SaveKeyNamed:           func(name string) string { return "保存 " + name + " 密钥" },
		ClearKeyNamed:          func(name string) string { return "清除 " + name + " 密钥" },
		KeyRequiredError:       "请先输入非空 API Key。",
		SearchStoreUnavailable: "网页搜索配置存储尚未初始化。",
		ClearConfirmTitle:      func(name string) string { return fmt.Sprintf("清除 %s 的 API Key？", name) },
		ClearConfirmDetail:     "将从本地加密保险箱中移除该密钥，之后可随时重新填写。",
		TrustNote:              "搜索会将查询发往所选服务商；返回结果一律视为外部不可信数据，不会作为 Agent 指令执行。",
		Cancel:                 "取消",

		IndexTitle:        "索引库与语言服务",
		IndexSubtitle:     "管理工作区符号索引与本机 LSP 服务器。缺失语言服务时自动降级为符号索引与文本搜索。",
		IndexSectionTitle: "工作区符号索引",
		WorkspaceLabel:    "当前工作区",
		NoWorkspaceHint:   "请先选择或打开一个项目工作区以查看符号索引与语言服务状态。",
		RebuildAction:     "重建索引",
		RebuildingAction:  "正在重建…",
		StatFilesLabel:    "已索引文件",
		StatSymbolsLabel:  "符号定义",
		StatCacheLabel:    "缓存状态",
		CacheHitText:      "已就绪",
		CacheHitSub:       "命中内存快照",
		CacheReadyText:    "已构建",
		CacheReadySub:     "10 分钟后自动失效",
		CacheColdText:     "尚未构建",
		CacheColdSub:      "点击重建索引扫描",
		SkippedSummary: func(large, binary int) string {
			return fmt.Sprintf("跳过 %d 大文件 · %d 二进制", large, binary)
		},
		CapacitySummary: func(pct int) string {
			return fmt.Sprintf("%d%% 容量占用", pct)
		},
		TruncatedTitle:       "已达 40,000 符号索引上限（已截断）",
		TruncatedDetail:      "工作区定义数量超出单库上限 40,000，部分文件或符号未纳入索引；查找遗漏符号时请结合 grep 或缩小路径范围。",
		LanguagesTitle:       "语言分布",
		NoLanguagesHint:      "构建索引后将在此显示各语言符号占比。",
		TrySearchTitle:       "符号试搜",
		TrySearchPlaceholder: "试搜符号名（至少 2 个字符，支持前缀、驼峰缩写与模糊匹配）",
		TrySearchAction:      "试搜",
		SearchLiveHint:       "实时检索",
		QueryTooShort:        "请输入至少 2 个字符",
		SearchNoResults:      "未找到匹配的符号定义。",
		SearchMatchSummary: func(shown, total int) string {
			if total > shown {
				return fmt.Sprintf("显示前 %d 条，共匹配 %d 个符号", shown, total)
			}
			return fmt.Sprintf("共匹配 %d 个符号", total)
		},
		IndexerUnavailable:     "符号索引器尚未初始化。",
		LSPTitle:               "语言服务（LSP）",
		LSPSubtitle:            "按需懒启动各语言官方服务器，安装后重新探测即可生效。",
		LSPRefresh:             "重新探测",
		LSPProbingText:         "探测中…",
		LSPReadySummary:        func(ready, total int) string { return fmt.Sprintf("%d / %d 已就绪", ready, total) },
		LSPFoundBadge:          "已就绪",
		LSPMissingBadge:        "未安装",
		LSPRunningBadge:        func(pid int) string { return fmt.Sprintf("PID %d", pid) },
		LSPNeedsPrefix:         "需要 ",
		LSPInstallGuideAction:  "安装指引",
		LSPCollapseGuideAction: "收起",
		LSPInstallGuideHint:    "在终端安装以下任一服务器后，点击「重新探测」即可生效：",
		CopyAction:             "复制",
		CopyPathAction:         "复制路径",
		CopiedStatus:           "已复制",
		CopyCmdToast:           "已复制安装命令",
		CopyPathToast:          "已复制服务器路径",
	}
}

// Resolve 补齐空文案与闭包字段。
func (l Labels) Resolve() Labels {
	return l.ResolveForLocale("")
}

// ResolveForLocale 按界面语言补齐默认文案与闭包字段；调用方未覆盖 WebTitle 时自动随 locale 切换中英文。
func (l Labels) ResolveForLocale(locale string) Labels {
	d := DefaultLabels()
	if isEnglishLocale(locale) {
		d = englishWebSearchLabels(d)
	}
	if l.WebTitle == "" {
		return d
	}
	if l.MissingKeyTitle == nil {
		l.MissingKeyTitle = d.MissingKeyTitle
	}
	if l.AmbiguousDetail == nil {
		l.AmbiguousDetail = d.AmbiguousDetail
	}
	if l.QuickUseProvider == nil {
		l.QuickUseProvider = d.QuickUseProvider
	}
	if l.ConfigureKeyNamed == nil {
		l.ConfigureKeyNamed = d.ConfigureKeyNamed
	}
	if l.ManageKeyNamed == nil {
		l.ManageKeyNamed = d.ManageKeyNamed
	}
	if l.ShowKeyLabel == nil {
		l.ShowKeyLabel = d.ShowKeyLabel
	}
	if l.HideKeyLabel == nil {
		l.HideKeyLabel = d.HideKeyLabel
	}
	if l.SaveKeyNamed == nil {
		l.SaveKeyNamed = d.SaveKeyNamed
	}
	if l.ClearKeyNamed == nil {
		l.ClearKeyNamed = d.ClearKeyNamed
	}
	if l.ClearConfirmTitle == nil {
		l.ClearConfirmTitle = d.ClearConfirmTitle
	}
	if l.SkippedSummary == nil {
		l.SkippedSummary = d.SkippedSummary
	}
	if l.CapacitySummary == nil {
		l.CapacitySummary = d.CapacitySummary
	}
	if l.SearchMatchSummary == nil {
		l.SearchMatchSummary = d.SearchMatchSummary
	}
	if l.LSPReadySummary == nil {
		l.LSPReadySummary = d.LSPReadySummary
	}
	if l.LSPRunningBadge == nil {
		l.LSPRunningBadge = d.LSPRunningBadge
	}
	return l
}

// WebSearchHost 注入网页搜索设置页的加密存储、外部链接回调与变更通知。
type WebSearchHost struct {
	Store     *websearch.SettingsStore
	Reduced   bool
	Labels    Labels
	Icons     Icons
	OnOpenURL func(url string)
	OnChanged func(view websearch.SettingsView)
}

// IndexHost 注入符号索引器、工作区列表、试搜/重建覆盖回调、LSP 探测配置与可选异步主线程回调。
type IndexHost struct {
	Indexer          *symbols.Indexer
	WorkspaceRoot    string
	Projects         []ProjectChoice
	Reduced          bool
	Labels           Labels
	Icons            Icons
	LifeCtx          context.Context
	Update           func(fn func())
	RunAsync         func(fn func())
	QuerySymbols     func(ctx context.Context, workspaceRoot string, opts symbols.QueryOptions) (symbols.SearchResult, error)
	OnRebuildIndex   func(ctx context.Context, workspaceRoot string) (symbols.IndexStats, error)
	OnOpenFileAtLine func(filePath string, line int)
	OnCopyText       func(text, toastMsg string)
	ProbeLSP         func(workspaceRoot string) []LSPProbeStatus
	LSPOverrides     map[corelsp.Language]corelsp.ServerSpec
	LSPEnvFunc       func() []string
	LSPLookPath      corelsp.LookPathFunc
	ActiveLSPServers func() []corelsp.ServerStatus
}
