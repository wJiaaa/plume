// Plume 插件清单 v2 数据模型、JSON 序列化与严格解析入口 ParseManifest。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// RuntimeKind 表示 v2 插件后端运行轨道。
type RuntimeKind string

// RuntimeNativeBin 定义插件清单声明的原生二进制进程运行时形态。
const (
	RuntimeNativeBin RuntimeKind = "native-bin"
)

// ValidRuntimeKind 报告 r 是否为合法的 v2 运行轨道（仅支持 native-bin）。
func ValidRuntimeKind(r RuntimeKind) bool { return r == RuntimeNativeBin }

// Artifact 描述单个平台原生二进制执行产物及其小写 SHA-256 摘要。
type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size,omitempty"`
}

// AssetDigest 描述 ui/ 下经 SHA-256 校验的前端静态资源白名单条目。
type AssetDigest struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size,omitempty"`
}

// ActivationMode 表示插件激活策略。
type ActivationMode string

// ActivationOnDemand 与 ActivationOnStartup 定义插件激活时机策略。
const (
	ActivationOnDemand  ActivationMode = "onDemand"
	ActivationOnStartup ActivationMode = "onStartup"
)

// ValidActivationMode 报告 m 是否为合法激活策略。
func ValidActivationMode(m ActivationMode) bool {
	return m == ActivationOnDemand || m == ActivationOnStartup
}

// ActivationSpec 描述插件激活方式及常驻理由。
type ActivationSpec struct {
	Mode   ActivationMode `json:"mode,omitempty"`
	Reason string         `json:"reason,omitempty"`
}

// EffectiveMode 返回缺省补齐为 onDemand 的生效激活策略。
func (a ActivationSpec) EffectiveMode() ActivationMode {
	if a.Mode == "" {
		return ActivationOnDemand
	}
	return a.Mode
}

// ServiceDecl 描述插件对外提供的命名跨插件服务。
type ServiceDecl struct {
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Description string `json:"description,omitempty"`
}

// ToolSessionScopePluginOwned 限制工具仅在 session.Owner == pluginID 的插件专属会话内对模型可见。
const ToolSessionScopePluginOwned = "plugin_owned"

// AssistantPolicy 描述插件专属隐藏会话（session.Owner == pluginID）允许单向收紧的宿主助手策略。
type AssistantPolicy struct {
	DenyBuiltinTools []string `json:"denyBuiltinTools,omitempty"`
}

// RolePersonaPolicyInherit 等常量定义声明式角色契约的人格组合策略、权限上限与记忆访问级别枚举。
const (
	RolePersonaPolicyInherit = "inherit"
	RolePersonaPolicyReplace = "replace"
	RolePersonaPolicyNone    = "none"

	RolePermissionCeilingAsk    = "ask"
	RolePermissionCeilingAuto   = "auto"
	RolePermissionCeilingBypass = "bypass"

	RoleMemoryAccessNone      = "none"
	RoleMemoryAccessRead      = "read"
	RoleMemoryAccessReadWrite = "readwrite"
)

// ValidRolePersonaPolicy 报告 p 是否为合法的角色人格组合策略（空值按默认 inherit 处理）。
func ValidRolePersonaPolicy(p string) bool {
	return p == "" || p == RolePersonaPolicyInherit || p == RolePersonaPolicyReplace || p == RolePersonaPolicyNone
}

// ValidRolePermissionCeiling 报告 c 是否为合法的角色权限天花板（空值表示不附加额外收紧）。
func ValidRolePermissionCeiling(c string) bool {
	return c == "" || c == RolePermissionCeilingAsk || c == RolePermissionCeilingAuto || c == RolePermissionCeilingBypass
}

// ValidRoleMemoryAccess 报告 m 是否为合法的角色长期记忆访问级别（空值按默认 none 处理）。
func ValidRoleMemoryAccess(m string) bool {
	return m == "" || m == RoleMemoryAccessNone || m == RoleMemoryAccessRead || m == RoleMemoryAccessReadWrite
}

// RoleDecl 描述插件清单声明的结构化智能体角色契约（职责说明、人格策略、工具边界、权限上限与记忆访问级别）。
type RoleDecl struct {
	ID                string    `json:"id"`
	Duty              string    `json:"duty"`
	PersonaPolicy     string    `json:"personaPolicy,omitempty"`
	AllowTools        *[]string `json:"allowTools,omitempty"`
	DenyTools         []string  `json:"denyTools,omitempty"`
	ReadOnly          bool      `json:"readOnly,omitempty"`
	PermissionCeiling string    `json:"permissionCeiling,omitempty"`
	MemoryAccess      string    `json:"memoryAccess,omitempty"`
	Interactions      []string  `json:"interactions,omitempty"`
}

// Validate 校验单条角色声明的标识、职责正文（<= 8 KiB）、枚举值与工具黑白名单格式。
func (r RoleDecl) Validate() error {
	if err := manifestcheck.CheckRole(
		r.ID, r.Duty, r.PersonaPolicy, r.AllowTools, r.DenyTools,
		r.PermissionCeiling, r.MemoryAccess, r.Interactions, nil,
	); err != nil {
		return NewError(CodeInvalidManifest, err.Error())
	}
	return nil
}

// ToolDef 描述 v2 插件声明的单个工具契约（入参采用标准 JSON Schema）。
type ToolDef struct {
	Name         string          `json:"name"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description"`
	Kind         string          `json:"kind,omitempty"`
	Category     string          `json:"category,omitempty"`
	Aliases      []string        `json:"aliases,omitempty"`
	ReadOnly     bool            `json:"readOnly,omitempty"`
	TopLevelOnly bool            `json:"topLevelOnly,omitempty"`
	Dangerous    bool            `json:"dangerous,omitempty"`
	Defer        bool            `json:"defer,omitempty"`
	SessionScope string          `json:"sessionScope,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	TimeoutMs    int             `json:"timeoutMs,omitempty"`
}

// InterceptorDecl 描述清单声明的同步分阶段洋葱拦截器。
type InterceptorDecl struct {
	Hook      InterceptorHook  `json:"hook"`
	Phase     InterceptorPhase `json:"phase"`
	Order     int              `json:"order,omitempty"`
	TimeoutMs int              `json:"timeoutMs,omitempty"`
}

// CommandDecl 描述插件声明的 / 或 $ 斜杠命令。
type CommandDecl struct {
	Name        string `json:"name"`
	Prefix      string `json:"prefix,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description"`
	Usage       string `json:"usage,omitempty"`
}

// EffectivePrefix 返回缺省补齐为 "/" 的命令前缀。
func (c CommandDecl) EffectivePrefix() string {
	if c.Prefix == "" {
		return "/"
	}
	return c.Prefix
}

// CommandListResponse 是 command.list 请求的响应载荷。
type CommandListResponse struct {
	Commands []CommandDecl `json:"commands"`
}

// CommandExecRequest 是 command.exec 请求载荷。
type CommandExecRequest struct {
	Command   string `json:"command"`
	Prefix    string `json:"prefix,omitempty"`
	Args      string `json:"args,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	CWD       string `json:"cwd,omitempty"`
}

// CommandExecResponse 是 command.exec 响应载荷。
type CommandExecResponse struct {
	Handled bool            `json:"handled"`
	Output  string          `json:"output,omitempty"`
	Prompt  string          `json:"prompt,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// ResourceSchemeDecl 描述插件声明的只读自定义 scheme:// 资源域。
type ResourceSchemeDecl struct {
	Scheme      string `json:"scheme"`
	Description string `json:"description,omitempty"`
	ReadOnly    bool   `json:"readOnly,omitempty"`
}

// SearchHintRoot 表示 process.stdio 候选搜索目录允许的 7 大受控根锚点白名单。
type SearchHintRoot string

// SearchHintRootHome 等常量定义跨平台二进制探测路径的锚点根目录枚举。
const (
	SearchHintRootHome         SearchHintRoot = "HOME"
	SearchHintRootPath         SearchHintRoot = "PATH"
	SearchHintRootApplications SearchHintRoot = "APPLICATIONS"
	SearchHintRootLocalAppData SearchHintRoot = "LOCALAPPDATA"
	SearchHintRootProgramFiles SearchHintRoot = "PROGRAMFILES"
	SearchHintRootOpt          SearchHintRoot = "OPT"
	SearchHintRootUsrLocal     SearchHintRoot = "USR_LOCAL"
)

// ValidSearchHintRoot 报告 r 是否属于 process.stdio 搜索提示允许的 7 大根锚点之一。
func ValidSearchHintRoot(r SearchHintRoot) bool {
	return manifestcheck.IsValidSearchHintRoot(string(r))
}

// BinarySearchHint 描述 process.stdio 可执行文件的声明式搜索目录提示（仅限白名单根锚点下相对路径与受控通配）。
type BinarySearchHint struct {
	Root    SearchHintRoot `json:"root"`
	Subpath string         `json:"subpath,omitempty"`
	Glob    string         `json:"glob,omitempty"`
	OS      string         `json:"os,omitempty"`
}

// CapabilityGrant 描述插件申请的单个受控宿主能力及作用域约束。
type CapabilityGrant struct {
	Name        Capability         `json:"name"`
	Scope       string             `json:"scope,omitempty"`
	Domains     []string           `json:"domains,omitempty"`
	Binaries    []string           `json:"binaries,omitempty"`
	SearchHints []BinarySearchHint `json:"searchHints,omitempty"`
	Reason      string             `json:"reason,omitempty"`
}

// UISlotKind 表示 v2 插件可声明的隔离 HTML 槽位与原生轻槽位类型。
type UISlotKind string

// UISlotPage 等常量定义插件可声明的全部宿主 UI 扩展槽位类型。
const (
	// 第一层：隔离 HTML 视图槽位
	UISlotPage             UISlotKind = "page"
	UISlotPanel            UISlotKind = "panel"
	UISlotSettings         UISlotKind = "settings"
	UISlotToolCard         UISlotKind = "tool_card"
	UISlotRequestCard      UISlotKind = "request_card"
	UISlotCodeBlock        UISlotKind = "code_block"
	UISlotDocumentViewer   UISlotKind = "document_viewer"
	UISlotConversationCard UISlotKind = "conversation_card"

	// 第二层：原生轻槽位、菜单与接管者
	UISlotComposerItem       UISlotKind = "composer_item"
	UISlotComposerChip       UISlotKind = "composer_chip"
	UISlotComposerAbove      UISlotKind = "composer_above"
	UISlotSessionToolbar     UISlotKind = "session_toolbar"
	UISlotTurnFooter         UISlotKind = "turn_footer"
	UISlotReplyAction        UISlotKind = "reply_action"
	UISlotEnvironmentSection UISlotKind = "environment_section"
	UISlotSessionMark        UISlotKind = "session_mark"
	UISlotWelcomeLine        UISlotKind = "welcome_line"
	UISlotComposerHint       UISlotKind = "composer_hint"
	UISlotSessionMenuItem    UISlotKind = "session_menu_item"
	UISlotQuoteAction        UISlotKind = "quote_action"
	UISlotMentions           UISlotKind = "mentions"
	UISlotToolLine           UISlotKind = "tool_line"
	UISlotSkin               UISlotKind = "skin"
	UISlotReplyTransform     UISlotKind = "reply_transform"
	UISlotLinkOpener         UISlotKind = "link_opener"
	UISlotTerminalOpener     UISlotKind = "terminal_opener"
	UISlotTerminalRunner     UISlotKind = "terminal_runner"
	UISlotNativeSettings     UISlotKind = "native_settings"
	UISlotRailMeter          UISlotKind = "rail_meter"
	UISlotPageSidebar        UISlotKind = "page_sidebar"
	UISlotPageHeader         UISlotKind = "page_header"
	UISlotStartPaneItem      UISlotKind = "start_pane_item"
	UISlotSidebarFooter      UISlotKind = "sidebar_footer_item"
	UISlotHomeBackdrop       UISlotKind = "home_backdrop"
	UISlotModal              UISlotKind = "modal"
)

// ValidUISlotKind 报告 k 是否为合法的 v2 界面槽位类型。
func ValidUISlotKind(k UISlotKind) bool {
	switch k {
	case UISlotPage, UISlotPanel, UISlotSettings, UISlotToolCard, UISlotRequestCard,
		UISlotCodeBlock, UISlotDocumentViewer, UISlotConversationCard,
		UISlotComposerItem, UISlotComposerChip, UISlotComposerAbove, UISlotSessionToolbar,
		UISlotTurnFooter, UISlotReplyAction, UISlotEnvironmentSection, UISlotSessionMark,
		UISlotWelcomeLine, UISlotComposerHint, UISlotSessionMenuItem,
		UISlotQuoteAction, UISlotMentions, UISlotToolLine, UISlotSkin,
		UISlotReplyTransform, UISlotLinkOpener, UISlotTerminalOpener, UISlotTerminalRunner,
		UISlotNativeSettings, UISlotRailMeter, UISlotPageSidebar, UISlotPageHeader, UISlotStartPaneItem,
		UISlotSidebarFooter, UISlotHomeBackdrop, UISlotModal:
		return true
	default:
		return false
	}
}

// UISlotDecl 描述清单中声明的单个 UI 槽位扩展点。
type UISlotDecl struct {
	Kind                     UISlotKind         `json:"kind"`
	ID                       string             `json:"id"`
	Title                    string             `json:"title,omitempty"`
	Description              string             `json:"description,omitempty"`
	Entry                    string             `json:"entry,omitempty"`
	Presentation             UISlotPresentation `json:"presentation,omitempty"`
	Icon                     string             `json:"icon,omitempty"`
	Placement                string             `json:"placement,omitempty"`
	Shortcut                 string             `json:"shortcut,omitempty"`
	PageID                   string             `json:"pageId,omitempty"`
	ModalSlotID              string             `json:"modalSlotId,omitempty"`
	Extensions               []string           `json:"extensions,omitempty"`
	Languages                []string           `json:"languages,omitempty"`
	Tools                    []string           `json:"tools,omitempty"`
	Order                    int                `json:"order,omitempty"`
	MultiInstance            bool               `json:"multiInstance,omitempty"`
	Toolbar                  bool               `json:"toolbar,omitempty"`
	HandlesOwnedSessionLinks bool               `json:"handlesOwnedSessionLinks,omitempty"`
	NavPlacement             NavPlacement       `json:"navPlacement,omitempty"`
	DefaultNavSlot           NavSlot            `json:"defaultNavSlot,omitempty"`
	SettingsNavGroup         SettingsNavGroup   `json:"settingsNavGroup,omitempty"`
	ToolLine                 json.RawMessage    `json:"toolLine,omitempty"`
	Skin                     json.RawMessage    `json:"skin,omitempty"`
	ReplyTransform           json.RawMessage    `json:"replyTransform,omitempty"`
	// Locales 按界面语言覆盖 Title 与 Description，键只收 zh-Hans 与 en；缺的语言或字段沿用默认值。
	Locales map[string]UISlotText `json:"locales,omitempty"`
}

// UISlotText 是入口在某个界面语言下的标题与一句话说明。
type UISlotText struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// Text 返回入口在 locale 下的文案：清单给了该语言的译文就用译文，缺的字段回落到 Title 与 Description。
func (d UISlotDecl) Text(locale string) UISlotText {
	out := UISlotText{Title: d.Title, Description: d.Description}
	if t, ok := d.Locales[locale]; ok {
		if t.Title != "" {
			out.Title = t.Title
		}
		if t.Description != "" {
			out.Description = t.Description
		}
	}
	return out
}

// PanelShortcutSpec 描述 panel 槽位应用内快捷键的结构化解析结果，供宿主直接映射按键与修饰符。
// Mod 在 macOS 映射为 Cmd，在 Windows/Linux 映射为 Ctrl。
type PanelShortcutSpec struct {
	Mod   bool
	Ctrl  bool
	Alt   bool
	Shift bool
	Key   string
}

// String 返回规范化格式的快捷键文本（如 "Mod+L"、"Mod+Shift+Alt+K"、"Ctrl+Backquote"）。
func (s PanelShortcutSpec) String() string {
	return manifestcheck.ParsedPanelShortcut{
		Mod:   s.Mod,
		Ctrl:  s.Ctrl,
		Alt:   s.Alt,
		Shift: s.Shift,
		Key:   s.Key,
	}.Canonical()
}

// ParsePanelShortcut 严格解析并校验 panel 槽位应用内快捷键声明（格式 <Mod>+[Shift+][Alt+]<Key>）。
// 仅接受至少包含一个主修饰键（Mod / Ctrl / Alt）、可选修饰键不重复且按键为 A-Z、0-9 或 Backquote 的规范声明（总长 <= 32 字节）。
func ParsePanelShortcut(raw string) (PanelShortcutSpec, error) {
	parsed, err := manifestcheck.ParsePanelShortcut(raw)
	if err != nil {
		return PanelShortcutSpec{}, NewError(CodeInvalidArgument, err.Error())
	}
	return PanelShortcutSpec{
		Mod:   parsed.Mod,
		Ctrl:  parsed.Ctrl,
		Alt:   parsed.Alt,
		Shift: parsed.Shift,
		Key:   parsed.Key,
	}, nil
}

// PluginCategory 是插件在插件目录里的分类。
type PluginCategory string

// 插件目录的分类取值；清单留空时归入 CategoryExtension。
const (
	CategoryWorkspace     PluginCategory = "workspace"
	CategoryCollaboration PluginCategory = "collaboration"
	CategoryWorkflow      PluginCategory = "workflow"
	CategoryAppearance    PluginCategory = "appearance"
	CategoryExtension     PluginCategory = "extension"
)

// ValidPluginCategory 报告 c 是否为受支持的插件目录分类。
func ValidPluginCategory(c PluginCategory) bool {
	switch c {
	case CategoryWorkspace, CategoryCollaboration, CategoryWorkflow, CategoryAppearance, CategoryExtension:
		return true
	default:
		return false
	}
}

// ResourceLimits 描述插件申请的并发度（1–8）与内存上限（≤ 512 MiB）。
type ResourceLimits struct {
	MaxToolConcurrency int `json:"maxToolConcurrency,omitempty"`
	MaxMemoryMB        int `json:"maxMemoryMB,omitempty"`
}

// Manifest 描述符合 manifest-v2.schema.json 的 Plume v2 插件清单。
type Manifest struct {
	ManifestVersion int                  `json:"manifestVersion"`
	ID              string               `json:"id"`
	Version         string               `json:"version"`
	DisplayName     string               `json:"displayName"`
	Description     string               `json:"description,omitempty"`
	Category        PluginCategory       `json:"category,omitempty"` // 插件目录里的分类，留空归入 extension
	Icon            string               `json:"icon,omitempty"`     // 插件目录里的图标名，与 uiSlots[].icon 同一套
	API             VersionRange         `json:"api"`
	Runtime         RuntimeKind          `json:"runtime"`
	Artifacts       map[string]Artifact  `json:"artifacts"`
	UIAssets        []AssetDigest        `json:"uiAssets,omitempty"`
	Activation      ActivationSpec       `json:"activation,omitempty"`
	Observe         StewardObserveScope  `json:"observe,omitempty"`
	ObserveDrafts   bool                 `json:"observeDrafts,omitempty"`
	Manage          StewardManageScope   `json:"manage,omitempty"`
	Inject          []string             `json:"inject,omitempty"`
	Provides        []ServiceDecl        `json:"provides,omitempty"`
	Tools           []ToolDef            `json:"tools,omitempty"`
	Events          []EventHook          `json:"events,omitempty"`
	Callbacks       []HostCallback       `json:"callbacks,omitempty"`
	Interceptors    []InterceptorDecl    `json:"interceptors,omitempty"`
	Commands        []CommandDecl        `json:"commands,omitempty"`
	Resources       []ResourceSchemeDecl `json:"resources,omitempty"`
	Engines         []EngineDecl         `json:"engines,omitempty"`
	Providers       bool                 `json:"providers,omitempty"`
	Capabilities    []CapabilityGrant    `json:"capabilities,omitempty"`
	Env             []string             `json:"env,omitempty"` // 启动时要用到的密钥类环境变量名，安装时展示给用户，同意后才传入
	Roles           []RoleDecl           `json:"roles,omitempty"`
	UISlots         []UISlotDecl         `json:"uiSlots,omitempty"`
	AssistantPolicy *AssistantPolicy     `json:"assistantPolicy,omitempty"`
	Limits          *ResourceLimits      `json:"limits,omitempty"`
}

// MarshalJSON 确保空映射输出为 {} 且零值 Activation 省略，支持与 ParseManifest 无损往返。
func (m Manifest) MarshalJSON() ([]byte, error) {
	type manifestAlias Manifest
	out := struct {
		manifestAlias
		Activation *ActivationSpec `json:"activation,omitempty"`
	}{manifestAlias: manifestAlias(m)}
	if out.Artifacts == nil {
		out.Artifacts = map[string]Artifact{}
	}
	if m.Activation.Mode != "" || m.Activation.Reason != "" {
		cp := m.Activation
		out.Activation = &cp
	}
	return json.Marshal(out)
}

var (
	manifestRequiredFields = []string{
		"manifestVersion", "id", "version", "displayName", "api", "runtime", "artifacts",
	}
	manifestOptionalFields = []string{
		"description", "category", "icon", "uiAssets", "activation", "observe", "observeDrafts", "manage",
		"inject", "provides", "tools", "events", "callbacks", "interceptors",
		"commands", "resources", "engines", "providers", "capabilities", "env", "roles", "uiSlots", "assistantPolicy", "limits",
	}
)

// ParseManifest 严格解析外部插件的 v2 manifest.json 原始字节，并执行全部结构与语义校验。
func ParseManifest(raw []byte) (Manifest, error) {
	if len(raw) == 0 {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest is empty")
	}
	if len(raw) > MaxManifestBytes {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest exceeds 128 KiB limit")
	}
	root, err := strictjson.Parse(raw, MaxJSONDepth)
	if err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, err.Error())
	}
	if err := root.CheckObjectFields(manifestRequiredFields, manifestOptionalFields); err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, err.Error())
	}
	mv, err := root.Get("manifestVersion").AsInt64()
	if err != nil || mv != ManifestVersion {
		return Manifest{}, NewError(CodeInvalidManifest, "manifestVersion must be integer 2")
	}
	r := strictjson.FieldReader{Node: root}
	m := Manifest{
		ManifestVersion: int(mv),
		ID:              r.ReqStr("id"),
		Version:         r.ReqStr("version"),
		DisplayName:     r.ReqStr("displayName"),
		Description:     r.OptStr("description"),
		Category:        PluginCategory(r.OptStr("category")),
		Icon:            r.OptStr("icon"),
		Runtime:         RuntimeKind(r.ReqStr("runtime")),
		Env:             r.OptStrs("env"),
	}
	if r.Err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, r.Err.Error())
	}
	if m.API, err = decodeVersionRangeNode(root.Get("api")); err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, "manifest api: "+err.Error())
	}
	if err := decodeManifestBody(root, &m); err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, err.Error())
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	// 外置清单的第一层可挂载视图槽位必须声明隔离 HTML Entry（内置可信清单复用 Manifest.Validate 可省略 Entry）。
	if err := validateExternalUISlots(m.UISlots); err != nil {
		return Manifest{}, NewError(CodeInvalidManifest, err.Error())
	}
	return m, nil
}

// PromptSection 改写上限常量，约束获授 prompt.rewrite 能力的插件在 model.context 中读写非 S0 系统段的体积边界。
const (
	MaxPromptRewriteSections     = 64
	MaxPromptRewriteSectionBytes = 32 * 1024
	MaxPromptRewriteTotalBytes   = 64 * 1024
)

// PromptSection 表示 model.context 中可由获授 prompt.rewrite 能力的插件读取与替换的单段系统提示词（不含不可变 S0 底线）。
type PromptSection struct {
	ID       string `json:"id"`
	Category string `json:"category,omitempty"`
	Text     string `json:"text"`
}

func validatePromptSections(sections []PromptSection, code Code) error {
	if len(sections) > MaxPromptRewriteSections {
		return NewError(code, fmt.Sprintf("model.context sections exceeds %d items", MaxPromptRewriteSections))
	}
	seenIDs := make(map[string]struct{}, len(sections))
	totalBytes := 0
	for _, sec := range sections {
		id := strings.TrimSpace(sec.ID)
		if id == "" || len(id) > 128 || strings.ContainsAny(id, "\r\n\x00") {
			return NewError(code, fmt.Sprintf("invalid model.context section id %q", sec.ID))
		}
		if isProtectedPromptSectionID(id) {
			return NewError(code, fmt.Sprintf("model.context section id %q is reserved for host protected sections", id))
		}
		normID := strings.ToLower(id)
		if _, dup := seenIDs[normID]; dup {
			return NewError(code, fmt.Sprintf("duplicate model.context section id %q", id))
		}
		seenIDs[normID] = struct{}{}
		if len(sec.Category) > 64 || strings.ContainsAny(sec.Category, "\r\n\x00") {
			return NewError(code, fmt.Sprintf("invalid model.context section category %q", sec.Category))
		}
		if !utf8.ValidString(sec.Text) || len(sec.Text) > MaxPromptRewriteSectionBytes {
			return NewError(code, fmt.Sprintf("model.context section %q text must be valid UTF-8 within 32 KiB", id))
		}
		totalBytes += len(sec.Text)
		if totalBytes > MaxPromptRewriteTotalBytes {
			return NewError(code, "model.context sections total text exceeds 64 KiB")
		}
	}
	return nil
}

func isProtectedPromptSectionID(rawID string) bool {
	id := strings.ToLower(strings.TrimSpace(rawID))
	switch id {
	case "charter", "userinstructions", "personalprojectinstructions", "planmode", "choices", "resources",
		"deferred_tools", "memory", "skills", "nativeui:rules", "native-browser-skill":
		return true
	}
	for _, prefix := range []string{
		"role:", "projectinstructions:", "memory:", "hook:", "plugin/", "external:", "native-preview-", "extra:",
	} {
		if strings.HasPrefix(id, prefix) {
			return true
		}
	}
	return false
}

func decodePromptSectionNode(n *strictjson.Node) (PromptSection, error) {
	if err := n.CheckObjectFields([]string{"id", "text"}, []string{"category"}); err != nil {
		return PromptSection{}, err
	}
	r := strictjson.FieldReader{Node: n}
	sec := PromptSection{
		ID:       r.ReqStr("id"),
		Category: r.OptStr("category"),
		Text:     r.ReqStr("text"),
	}
	return sec, r.Err
}

func decodeContextSectionViewNode(n *strictjson.Node) (ContextSectionView, error) {
	if err := n.CheckObjectFields([]string{"key", "bytes"}, []string{"lifetime"}); err != nil {
		return ContextSectionView{}, err
	}
	r := strictjson.FieldReader{Node: n}
	sec := ContextSectionView{Key: r.ReqStr("key"), Lifetime: r.OptStr("lifetime")}
	if r.Err != nil {
		return ContextSectionView{}, r.Err
	}
	sz, err := n.Get("bytes").AsInt64()
	if err != nil || sz < 0 {
		return ContextSectionView{}, fmt.Errorf("bytes must be non-negative integer")
	}
	sec.Bytes = int(sz)
	return sec, nil
}

func decodeModelContextMessageNode(n *strictjson.Node) (ModelContextMessageView, error) {
	if err := n.CheckObjectFields([]string{"role", "text"}, nil); err != nil {
		return ModelContextMessageView{}, err
	}
	r := strictjson.FieldReader{Node: n}
	msg := ModelContextMessageView{Role: r.ReqStr("role"), Text: r.ReqStr("text")}
	return msg, r.Err
}

func decodeContextContributionNode(n *strictjson.Node) (ContextContribution, error) {
	if err := n.CheckObjectFields([]string{"key", "lifetime", "text"}, nil); err != nil {
		return ContextContribution{}, err
	}
	r := strictjson.FieldReader{Node: n}
	c := ContextContribution{Key: r.ReqStr("key"), Lifetime: r.ReqStr("lifetime"), Text: r.ReqStr("text")}
	return c, r.Err
}
