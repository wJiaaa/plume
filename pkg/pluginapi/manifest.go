// Plume 插件清单 v2 数据模型、JSON 序列化与严格解析入口 ParseManifest。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// RuntimeKind 表示 v2 插件后端运行轨道。
type RuntimeKind string

const (
	RuntimeNativeBin RuntimeKind = "native-bin"
	RuntimeNode      RuntimeKind = "node"
)

// ValidRuntimeKind 报告 r 是否为合法的 v2 运行轨道。
func ValidRuntimeKind(r RuntimeKind) bool { return r == RuntimeNativeBin || r == RuntimeNode }

// Artifact 描述单个执行产物（Node 单文件 ESM 或平台原生二进制）及其小写 SHA-256 摘要。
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
	InputSchema  json.RawMessage `json:"inputSchema"`
	TimeoutMs    int             `json:"timeoutMs,omitempty"`
}

// InterceptorDecl 描述清单声明的同步分阶段洋葱拦截器。
type InterceptorDecl struct {
	Hook  InterceptorHook  `json:"hook"`
	Phase InterceptorPhase `json:"phase"`
	Order int              `json:"order,omitempty"`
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

// ResourceSchemeDecl 描述插件声明的只读自定义 scheme:// 资源域。
type ResourceSchemeDecl struct {
	Scheme      string `json:"scheme"`
	Description string `json:"description,omitempty"`
	ReadOnly    bool   `json:"readOnly,omitempty"`
}

// CapabilityGrant 描述插件申请的单个受控宿主能力及作用域约束。
type CapabilityGrant struct {
	Name     Capability `json:"name"`
	Scope    string     `json:"scope,omitempty"`
	Domains  []string   `json:"domains,omitempty"`
	Binaries []string   `json:"binaries,omitempty"`
	Reason   string     `json:"reason,omitempty"`
}

// UISlotKind 表示 v2 插件可声明的隔离 HTML 槽位与原生轻槽位类型。
type UISlotKind string

const (
	// 第一层：隔离 HTML 视图槽位
	UISlotPage             UISlotKind = "page"
	UISlotPanel            UISlotKind = "panel"
	UISlotSettings         UISlotKind = "settings"
	UISlotToolCard         UISlotKind = "tool_card"
	UISlotRequestCard      UISlotKind = "request_card"
	UISlotCodeBlock        UISlotKind = "code_block"
	UISlotDocumentViewer   UISlotKind = "document_viewer"
	UISlotAgentDelivery    UISlotKind = "agent_delivery"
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
	UISlotDeleteNote         UISlotKind = "delete_note"
	UISlotSessionMenuItem    UISlotKind = "session_menu_item"
	UISlotQueueAction        UISlotKind = "queue_action"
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
)

// ValidUISlotKind 报告 k 是否为合法的 v2 界面槽位类型。
func ValidUISlotKind(k UISlotKind) bool {
	switch k {
	case UISlotPage, UISlotPanel, UISlotSettings, UISlotToolCard, UISlotRequestCard,
		UISlotCodeBlock, UISlotDocumentViewer, UISlotAgentDelivery, UISlotConversationCard,
		UISlotComposerItem, UISlotComposerChip, UISlotComposerAbove, UISlotSessionToolbar,
		UISlotTurnFooter, UISlotReplyAction, UISlotEnvironmentSection, UISlotSessionMark,
		UISlotWelcomeLine, UISlotComposerHint, UISlotDeleteNote, UISlotSessionMenuItem,
		UISlotQueueAction, UISlotQuoteAction, UISlotMentions, UISlotToolLine, UISlotSkin,
		UISlotReplyTransform, UISlotLinkOpener, UISlotTerminalOpener, UISlotTerminalRunner,
		UISlotNativeSettings, UISlotRailMeter, UISlotPageSidebar:
		return true
	default:
		return false
	}
}

// UISlotDecl 描述清单中声明的单个 UI 槽位扩展点。
type UISlotDecl struct {
	Kind             UISlotKind       `json:"kind"`
	ID               string           `json:"id"`
	Title            string           `json:"title,omitempty"`
	Entry            string           `json:"entry,omitempty"`
	Icon             string           `json:"icon,omitempty"`
	PageID           string           `json:"pageId,omitempty"`
	Extensions       []string         `json:"extensions,omitempty"`
	Languages        []string         `json:"languages,omitempty"`
	Tools            []string         `json:"tools,omitempty"`
	Order            int              `json:"order,omitempty"`
	MultiInstance    bool             `json:"multiInstance,omitempty"`
	Toolbar          bool             `json:"toolbar,omitempty"`
	NavPlacement     NavPlacement     `json:"navPlacement,omitempty"`
	DefaultNavSlot   NavSlot          `json:"defaultNavSlot,omitempty"`
	SettingsNavGroup SettingsNavGroup `json:"settingsNavGroup,omitempty"`
	ToolLine         json.RawMessage  `json:"toolLine,omitempty"`
	Skin             json.RawMessage  `json:"skin,omitempty"`
	ReplyTransform   json.RawMessage  `json:"replyTransform,omitempty"`
}

// ResourceLimits 描述插件申请的并发度（1–8）与内存上限（≤ 512 MiB）。
type ResourceLimits struct {
	MaxToolConcurrency int `json:"maxToolConcurrency,omitempty"`
	MaxMemoryMB        int `json:"maxMemoryMB,omitempty"`
}

func validateManifestLimits(lim *ResourceLimits) error {
	if lim == nil {
		return nil
	}
	if lim.MaxToolConcurrency != 0 && (lim.MaxToolConcurrency < MinToolConcurrency || lim.MaxToolConcurrency > MaxToolConcurrency) {
		return fmt.Errorf("limits.maxToolConcurrency must be in %d..%d", MinToolConcurrency, MaxToolConcurrency)
	}
	if lim.MaxMemoryMB != 0 && (lim.MaxMemoryMB < 1 || lim.MaxMemoryMB > MaxMemoryMB) {
		return fmt.Errorf("limits.maxMemoryMB must be in 1..%d", MaxMemoryMB)
	}
	return nil
}

// Manifest 描述符合 manifest-v2.schema.json 的 Plume v2 插件清单。
type Manifest struct {
	ManifestVersion int                  `json:"manifestVersion"`
	ID              string               `json:"id"`
	Version         string               `json:"version"`
	DisplayName     string               `json:"displayName"`
	Description     string               `json:"description,omitempty"`
	API             VersionRange         `json:"api"`
	Runtime         RuntimeKind          `json:"runtime"`
	Artifacts       map[string]Artifact  `json:"artifacts"`
	UIAssets        []AssetDigest        `json:"uiAssets,omitempty"`
	Activation      ActivationSpec       `json:"activation,omitempty"`
	Observe         StewardObserveScope  `json:"observe,omitempty"`
	Manage          StewardManageScope   `json:"manage,omitempty"`
	Inject          []string             `json:"inject,omitempty"`
	Provides        []ServiceDecl        `json:"provides,omitempty"`
	Tools           []ToolDef            `json:"tools,omitempty"`
	Events          []EventHook          `json:"events,omitempty"`
	Interceptors    []InterceptorDecl    `json:"interceptors,omitempty"`
	Commands        []CommandDecl        `json:"commands,omitempty"`
	Resources       []ResourceSchemeDecl `json:"resources,omitempty"`
	Engines         []EngineDecl         `json:"engines,omitempty"`
	Providers       bool                 `json:"providers,omitempty"`
	Capabilities    []CapabilityGrant    `json:"capabilities,omitempty"`
	UISlots         []UISlotDecl         `json:"uiSlots,omitempty"`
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
		"description", "uiAssets", "activation", "observe", "manage",
		"inject", "provides", "tools", "events", "interceptors",
		"commands", "resources", "engines", "providers", "capabilities", "uiSlots", "limits",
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
		Runtime:         RuntimeKind(r.ReqStr("runtime")),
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
	return m, nil
}

func isValidTagName(s string) bool {
	if len(s) == 0 || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isValidServiceName(s string) bool {
	if len(s) == 0 || len(s) > 64 || s[0] < 'a' || s[0] > 'z' || s[len(s)-1] == '.' || s[len(s)-1] == '-' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.') || (c == '.' && s[i-1] == '.') {
			return false
		}
	}
	return true
}

func isValidCustomScheme(s string) bool {
	if len(s) < 2 || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	switch s {
	case "http", "https", "file", "data", "blob", "javascript", "ws", "wss",
		"plume", "plume-plugin-ui", "media", "artifact", "scratch":
		return false
	default:
		return true
	}
}

func isValidDomainPattern(d string) bool {
	if len(d) == 0 || len(d) > 253 {
		return false
	}
	host := strings.TrimPrefix(d, "*.")
	if host == "" || strings.Contains(host, "*") || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			if c := label[i]; !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}
