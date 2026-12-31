// sections.go 实现 Plume v2.2 插件清单产物、前端资源、服务、工具、命令、自定义资源与 UI 槽位的纯函数语义校验。
package manifestcheck

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ValidateSectionCounts 校验清单各顶层声明数组的静态条数上限。
func ValidateSectionCounts(uiAssets, provides, events, callbacks, interceptors, commands, resources, engines, caps, uiSlots int) error {
	if uiAssets > MaxUIAssetsPerManifest || provides > MaxServicesPerManifest ||
		events > MaxEventsPerManifest || callbacks > MaxCallbacksPerManifest ||
		interceptors > MaxInterceptorsPerManifest ||
		commands > MaxCommandsPerManifest || resources > MaxResourcesPerManifest ||
		engines > MaxEnginesPerManifest || caps > MaxCapabilitiesPerManifest ||
		uiSlots > MaxUISlotsPerManifest {
		return fmt.Errorf("manifest section exceeds maximum items")
	}
	return nil
}

// ValidateActivationAndScopes 校验激活策略、理由文案与代管观察/管理范围枚举。
func ValidateActivationAndScopes(mode, reason, observe, manage string) error {
	if (mode != "" && mode != "onDemand" && mode != "onStartup") ||
		(reason != "" && !IsValidDisplayText(reason, 1, 256)) ||
		(observe != "" && observe != "all" && observe != "owned") ||
		(manage != "" && manage != "sessions") {
		return fmt.Errorf("invalid activation, observe, or manage field")
	}
	return nil
}

// ValidateNativeArtifact 校验 native-bin 轨道的单平台目标、规范路径、摘要与体积上限。
func ValidateNativeArtifact(target, path, sha256 string, size int64) error {
	if !IsSupportedTarget(target) {
		return fmt.Errorf("unsupported artifact target %q", target)
	}
	if expected := ExpectedArtifactPath(target); !IsSafeRelativePath(path) || path != expected {
		return fmt.Errorf("artifact %q path must be %q", target, expected)
	}
	if !IsLowerHex(sha256, 64) {
		return fmt.Errorf("artifact %q sha256 must be 64 lowercase hex chars", target)
	}
	if size < 0 || size > MaxBinaryBytes {
		return fmt.Errorf("artifact %q size out of 0..256 MiB range", target)
	}
	return nil
}

// CheckUIAsset 校验单条前端静态资源路径、去重、摘要及累计 32 MiB 总量上限。
func CheckUIAsset(idx int, path, sha256 string, size int64, seen map[string]struct{}, total *int64) error {
	if !IsSafeRelativePath(path) || !strings.HasPrefix(path, "ui/") {
		return fmt.Errorf("uiAssets[%d] path must be a safe relative path under ui/", idx)
	}
	if _, dup := seen[path]; dup {
		return fmt.Errorf("duplicate uiAsset path %q", path)
	}
	seen[path] = struct{}{}
	if !IsLowerHex(sha256, 64) {
		return fmt.Errorf("uiAsset %q sha256 must be 64 lowercase hex chars", path)
	}
	if size < 0 || size > MaxUIAssetsTotalBytes || *total+size > MaxUIAssetsTotalBytes {
		return fmt.Errorf("uiAssets total size exceeds 32 MiB limit")
	}
	*total += size
	return nil
}

// ValidateInjectServices 校验 inject 服务依赖数组格式、上限与去重，返回依赖集合供 provides 互检。
func ValidateInjectServices(inject []string) (map[string]struct{}, error) {
	if len(inject) > MaxInjectPerManifest {
		return nil, fmt.Errorf("inject exceeds %d items", MaxInjectPerManifest)
	}
	injSet := make(map[string]struct{}, len(inject))
	for _, name := range inject {
		if !IsValidServiceName(name) {
			return nil, fmt.Errorf("invalid inject service name %q", name)
		}
		if _, dup := injSet[name]; dup {
			return nil, fmt.Errorf("duplicate inject service %q", name)
		}
		injSet[name] = struct{}{}
	}
	return injSet, nil
}

// CheckProvidedService 校验单条跨插件服务声明，拒绝自循环提供/注入与非法版本描述。
func CheckProvidedService(name, version, description string, injSet, provSet map[string]struct{}) error {
	if !IsValidServiceName(name) {
		return fmt.Errorf("invalid provides service name %q", name)
	}
	if _, dup := provSet[name]; dup {
		return fmt.Errorf("duplicate provides service %q", name)
	}
	if _, self := injSet[name]; self {
		return fmt.Errorf("plugin must not both provide and inject %q", name)
	}
	provSet[name] = struct{}{}
	if version != "" && !IsValidSemverRelease(version) {
		return fmt.Errorf("service %q has invalid semver version", name)
	}
	if description != "" && !IsValidDisplayText(description, 1, 256) {
		return fmt.Errorf("service %q has invalid description", name)
	}
	return nil
}

// CheckTool 校验单个工具声明的名称、别名去重、展示文本、JSON Schema 与超时边界。
func CheckTool(idx int, name, title, description, kind, category string, aliases []string, inputSchema json.RawMessage, timeoutMs int, seen map[string]struct{}) error {
	if !IsValidLocalName(name) {
		return fmt.Errorf("tools[%d] has invalid local name", idx)
	}
	if _, dup := seen[name]; dup {
		return fmt.Errorf("duplicate tool name or alias %q", name)
	}
	seen[name] = struct{}{}
	if (title != "" && !IsValidDisplayText(title, 1, 80)) || !IsValidDisplayText(description, 1, 512) {
		return fmt.Errorf("tool %q title or description invalid", name)
	}
	if (kind != "" && !IsValidTagName(kind)) || (category != "" && !IsValidDisplayText(category, 1, 64)) {
		return fmt.Errorf("tool %q kind or category invalid", name)
	}
	if len(aliases) > 8 {
		return fmt.Errorf("tool %q aliases exceeds 8 items", name)
	}
	for _, alias := range aliases {
		if !IsValidLocalName(alias) {
			return fmt.Errorf("tool %q has invalid alias %q", name, alias)
		}
		if _, dup := seen[alias]; dup {
			return fmt.Errorf("duplicate tool name or alias %q", alias)
		}
		seen[alias] = struct{}{}
	}
	if err := ValidateJSONSchema(inputSchema); err != nil {
		return fmt.Errorf("tool %q inputSchema: %w", name, err)
	}
	if timeoutMs != 0 && (timeoutMs < MinToolTimeoutMs || timeoutMs > MaxTimeoutMs) {
		return fmt.Errorf("tool %q timeoutMs out of range", name)
	}
	return nil
}

// CheckCommand 校验单条斜杠/美元命令声明及前缀去重。
func CheckCommand(name, prefix, title, description, usage string, seen map[string]struct{}) error {
	if !IsValidTagName(name) || (prefix != "" && prefix != "/" && prefix != "$") {
		return fmt.Errorf("invalid command %q", name)
	}
	effPrefix := prefix
	if effPrefix == "" {
		effPrefix = "/"
	}
	key := effPrefix + name
	if _, dup := seen[key]; dup {
		return fmt.Errorf("duplicate command %q", key)
	}
	seen[key] = struct{}{}
	if !IsValidDisplayText(description, 1, 256) ||
		(title != "" && !IsValidDisplayText(title, 1, 80)) ||
		(usage != "" && !IsValidDisplayText(usage, 1, 128)) {
		return fmt.Errorf("command %q text field invalid", name)
	}
	return nil
}

// CheckResourceScheme 校验单条只读自定义资源 scheme 声明与去重。
func CheckResourceScheme(scheme, description string, seen map[string]struct{}) error {
	if !IsValidCustomScheme(scheme) {
		return fmt.Errorf("invalid or reserved resource scheme %q", scheme)
	}
	if _, dup := seen[scheme]; dup {
		return fmt.Errorf("duplicate resource scheme %q", scheme)
	}
	seen[scheme] = struct{}{}
	if description != "" && !IsValidDisplayText(description, 1, 256) {
		return fmt.Errorf("resource %q description invalid", scheme)
	}
	return nil
}

// CheckUISlot 校验单个 UI 槽位的基础元数据、HTML 入口白名单、匹配器、扩展 JSON 对象与导航归属。
func CheckUISlot(
	kind string,
	validKind bool,
	id, title, icon, entry string,
	extensions, languages, tools []string,
	order int,
	navPlacement, defaultNavSlot, settingsNavGroup string,
	toolLine, skin, replyTransform json.RawMessage,
	uiAssets, seen map[string]struct{},
) error {
	if !validKind || !IsValidTagName(id) {
		return fmt.Errorf("invalid uiSlot kind %q or id %q", kind, id)
	}
	if _, dup := seen[id]; dup {
		return fmt.Errorf("duplicate uiSlot id %q", id)
	}
	seen[id] = struct{}{}
	if (title != "" && !IsValidDisplayText(title, 1, 80)) || (icon != "" && !IsValidDisplayText(icon, 1, 64)) {
		return fmt.Errorf("uiSlot %q title or icon invalid", id)
	}
	if entry != "" {
		validExt := strings.HasSuffix(entry, ".html") || strings.HasSuffix(entry, ".tsx") || strings.HasSuffix(entry, ".ts")
		if !IsSafeRelativePath(entry) || !strings.HasPrefix(entry, "ui/") || !validExt {
			return fmt.Errorf("uiSlot %q entry must be a safe .html/.tsx/.ts path under ui/", id)
		}
		if _, ok := uiAssets[entry]; !ok {
			return fmt.Errorf("uiSlot %q entry %q must be declared in uiAssets", id, entry)
		}
	}
	if len(extensions) > 32 || len(languages) > 32 || len(tools) > 32 || order < -10000 || order > 10000 {
		return fmt.Errorf("uiSlot %q matcher list or order out of range", id)
	}
	for _, ext := range extensions {
		if !IsValidDisplayText(ext, 1, 16) || strings.ContainsAny(ext, `/\ `) {
			return fmt.Errorf("uiSlot %q has invalid extension %q", id, ext)
		}
	}
	for _, lang := range languages {
		if !IsValidDisplayText(lang, 1, 32) || strings.ContainsAny(lang, `/\ `) {
			return fmt.Errorf("uiSlot %q has invalid language %q", id, lang)
		}
	}
	for _, tool := range tools {
		if !IsValidServiceName(tool) {
			return fmt.Errorf("uiSlot %q has invalid tool ref %q", id, tool)
		}
	}
	for _, it := range []struct {
		want  string
		field string
		raw   json.RawMessage
	}{{"", "toolLine", toolLine}, {"skin", "skin", skin}, {"reply_transform", "replyTransform", replyTransform}} {
		if it.want != "" && kind == it.want && len(it.raw) == 0 {
			return fmt.Errorf("uiSlot %q (%s) requires %s object", id, it.want, it.field)
		}
		if len(it.raw) == 0 {
			continue
		}
		if it.want != "" && kind != it.want {
			return fmt.Errorf("uiSlot %q (%s) must not declare %s", id, kind, it.field)
		}
		if err := ValidateStrictJSONObject(it.raw); err != nil {
			return fmt.Errorf("uiSlot %q %s %w", id, it.field, err)
		}
	}
	return checkUISlotNav(kind, id, navPlacement, defaultNavSlot, settingsNavGroup)
}

func checkUISlotNav(kind, id, navPlacement, defaultNavSlot, settingsNavGroup string) error {
	if settingsNavGroup != "" {
		if kind != "native_settings" && kind != "settings" {
			return fmt.Errorf("uiSlot %q (%s) must not declare settingsNavGroup", id, kind)
		}
		switch settingsNavGroup {
		case "basic", "agent", "vcs", "data", "about":
		default:
			return fmt.Errorf("uiSlot %q has invalid settingsNavGroup %q", id, settingsNavGroup)
		}
	}
	if navPlacement == "" && defaultNavSlot == "" {
		return nil
	}
	if kind != "page" {
		return fmt.Errorf("uiSlot %q (%s) must not declare navPlacement or defaultNavSlot", id, kind)
	}
	if navPlacement != "" && navPlacement != "any" && navPlacement != "top_bar" && navPlacement != "shortcut_list" {
		return fmt.Errorf("uiSlot %q has invalid navPlacement %q", id, navPlacement)
	}
	if defaultNavSlot != "" && defaultNavSlot != "top_bar" && defaultNavSlot != "shortcut_list" {
		return fmt.Errorf("uiSlot %q has invalid defaultNavSlot %q", id, defaultNavSlot)
	}
	if (navPlacement == "top_bar" && defaultNavSlot == "shortcut_list") ||
		(navPlacement == "shortcut_list" && defaultNavSlot == "top_bar") {
		return fmt.Errorf("uiSlot %q navPlacement %q conflicts with defaultNavSlot %q", id, navPlacement, defaultNavSlot)
	}
	return nil
}

// CheckUISlotPageSidebar 校验单个 page_sidebar 槽位对 pageId 的绑定唯一性与非 page_sidebar/page_header 禁写约束。
// 仅显式 presentation="tsx" 的 page_sidebar 允许携带 .tsx/.ts entry，其余形态严禁声明 entry。
func CheckUISlotPageSidebar(kind, id, pageID, entry, presentation string, pages, bound map[string]struct{}) error {
	if kind != "page_sidebar" {
		if pageID != "" && kind != "page_header" {
			return fmt.Errorf("uiSlot %q (%s) must not declare pageId", id, kind)
		}
		return nil
	}
	if !IsValidTagName(pageID) {
		return fmt.Errorf("uiSlot %q (page_sidebar) requires valid pageId", id)
	}
	if entry != "" && presentation != "tsx" {
		return fmt.Errorf("uiSlot %q (page_sidebar) must not declare entry without presentation=tsx", id)
	}
	if _, ok := pages[pageID]; !ok {
		return fmt.Errorf("uiSlot %q (page_sidebar) references unknown pageId %q", id, pageID)
	}
	if _, dup := bound[pageID]; dup {
		return fmt.Errorf("duplicate page_sidebar bound to pageId %q", pageID)
	}
	bound[pageID] = struct{}{}
	return nil
}

// CheckUISlotPageHeader 校验单个 page_header 槽位仅允许 presentation="tsx" 及对已声明 page 槽位的唯一绑定约束。
func CheckUISlotPageHeader(kind, id, pageID, entry, presentation string, pages, bound map[string]struct{}) error {
	if kind != "page_header" {
		return nil
	}
	if presentation != "tsx" {
		return fmt.Errorf("uiSlot %q (page_header) requires presentation=tsx", id)
	}
	if entry == "" || (!strings.HasSuffix(entry, ".tsx") && !strings.HasSuffix(entry, ".ts")) {
		return fmt.Errorf("uiSlot %q (page_header) requires .tsx or .ts entry under ui/", id)
	}
	if !IsValidTagName(pageID) {
		return fmt.Errorf("uiSlot %q (page_header) requires valid pageId", id)
	}
	if _, ok := pages[pageID]; !ok {
		return fmt.Errorf("uiSlot %q (page_header) references unknown pageId %q", id, pageID)
	}
	if _, dup := bound[pageID]; dup {
		return fmt.Errorf("duplicate page_header bound to pageId %q", pageID)
	}
	bound[pageID] = struct{}{}
	return nil
}

// CheckUISlotSidebarFooter 校验 sidebar_footer_item 槽位对可选 modalSlotId 的合法引用与非底栏槽位禁写约束。
func CheckUISlotSidebarFooter(kind, id, modalSlotID, entry string, modals map[string]struct{}) error {
	if kind != "sidebar_footer_item" {
		if modalSlotID != "" {
			return fmt.Errorf("uiSlot %q (%s) must not declare modalSlotId", id, kind)
		}
		return nil
	}
	if entry != "" {
		return fmt.Errorf("uiSlot %q (sidebar_footer_item) must not declare entry", id)
	}
	if modalSlotID == "" {
		return nil
	}
	if !IsValidTagName(modalSlotID) {
		return fmt.Errorf("uiSlot %q (sidebar_footer_item) has invalid modalSlotId %q", id, modalSlotID)
	}
	if _, ok := modals[modalSlotID]; !ok {
		return fmt.Errorf("uiSlot %q (sidebar_footer_item) references unknown modalSlotId %q", id, modalSlotID)
	}
	return nil
}

// MinInterceptorTimeoutMs 与 MaxInterceptorTimeoutMs 定义清单中同步拦截器可声明的超时期限范围（毫秒）。
// 上限设为 65000ms 以为 60s 业务脚本预留 5s 编解码、调度与回包余量，避免业务超时误触发宿主线协议熔断。
const (
	MinInterceptorTimeoutMs = 100
	MaxInterceptorTimeoutMs = 65000
)

// CheckEventHook 校验单条异步事件钩子名合法性与去重。
func CheckEventHook(name string, valid bool, seen map[string]struct{}) error {
	if !valid {
		return fmt.Errorf("unsupported event hook %q", name)
	}
	if _, dup := seen[name]; dup {
		return fmt.Errorf("duplicate event hook %q", name)
	}
	seen[name] = struct{}{}
	return nil
}

// CheckHostCallback 校验单条宿主定向回调名称合法性与去重。
func CheckHostCallback(name string, valid bool, seen map[string]struct{}) error {
	if !valid {
		return fmt.Errorf("unsupported host callback %q", name)
	}
	if _, dup := seen[name]; dup {
		return fmt.Errorf("duplicate host callback %q", name)
	}
	seen[name] = struct{}{}
	return nil
}

// ValidateEnvNames 校验清单声明的环境变量名：1..128 个字母、数字或下划线且不以数字开头，不收通配符，不能重复。
func ValidateEnvNames(names []string) error {
	if len(names) > MaxEnvPerManifest {
		return fmt.Errorf("env exceeds %d items", MaxEnvPerManifest)
	}
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if !isValidEnvName(name) {
			return fmt.Errorf("invalid env name %q", name)
		}
		if _, dup := seen[name]; dup {
			return fmt.Errorf("duplicate env name %q", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

func isValidEnvName(name string) bool {
	if name == "" || len(name) > 128 || (name[0] >= '0' && name[0] <= '9') {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c != '_' && (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

// ValidateEventCapabilities 校验需要配套能力授权的事件订阅：
// telemetry.event 须声明 telemetry.observe，session.workspace_changed 须声明 sessions.read。
func ValidateEventCapabilities(events, capabilities map[string]struct{}) error {
	if _, sub := events["telemetry.event"]; sub {
		if _, ok := capabilities["telemetry.observe"]; !ok {
			return fmt.Errorf("event %q requires capability %q", "telemetry.event", "telemetry.observe")
		}
	}
	if _, sub := events["session.workspace_changed"]; sub {
		if _, ok := capabilities["sessions.read"]; !ok {
			return fmt.Errorf("event %q requires capability %q", "session.workspace_changed", "sessions.read")
		}
	}
	return nil
}

// ValidateCallbackCapabilities 校验需要配套能力授权的宿主定向回调订阅：
// alarm.fired -> alarms.manage，notification.clicked -> ui.notifications，
// shortcut.triggered -> global.shortcut，turn.recovered -> sessions.read。
func ValidateCallbackCapabilities(callbacks, capabilities map[string]struct{}) error {
	required := []struct {
		cb  string
		cap string
	}{
		{"alarm.fired", "alarms.manage"},
		{"notification.clicked", "ui.notifications"},
		{"shortcut.triggered", "global.shortcut"},
		{"turn.recovered", "sessions.read"},
	}
	for _, req := range required {
		if _, sub := callbacks[req.cb]; sub {
			if _, ok := capabilities[req.cap]; !ok {
				return fmt.Errorf("callback %q requires capability %q", req.cb, req.cap)
			}
		}
	}
	return nil
}

// ValidateObserveCapabilities 校验 observe 与 observeDrafts 声明所需的配套能力及作用域：
// observe="all" 必须显式声明 session.observe.all；observeDrafts=true 必须声明非空 observe，
// 且具备与观察范围匹配的 sessions.read 或 session.manage 能力授权。
func ValidateObserveCapabilities(observe string, observeDrafts bool, capScopes map[string]string) error {
	if observe == "all" {
		if _, ok := capScopes["session.observe.all"]; !ok {
			return fmt.Errorf("observe %q requires capability %q", observe, "session.observe.all")
		}
	}
	if !observeDrafts {
		return nil
	}
	if observe == "" {
		return fmt.Errorf("observeDrafts requires non-empty observe scope")
	}
	readScope, hasRead := capScopes["sessions.read"]
	manageScope, hasManage := capScopes["session.manage"]
	switch observe {
	case "all":
		if !(hasRead && readScope == "") && !(hasManage && manageScope == "") {
			return fmt.Errorf("observeDrafts with observe %q requires global sessions.read or session.manage capability", observe)
		}
	case "owned":
		okRead := hasRead && (readScope == "" || readScope == "owned")
		okManage := hasManage && (manageScope == "" || manageScope == "owned")
		if !okRead && !okManage {
			return fmt.Errorf("observeDrafts with observe %q requires matching sessions.read or session.manage capability", observe)
		}
	default:
		return fmt.Errorf("invalid observe scope %q for observeDrafts", observe)
	}
	return nil
}

func expandInterceptorPhases(phase string) []string {
	if phase == "both" {
		return []string{"before", "after"}
	}
	return []string{phase}
}

// CheckInterceptor 校验单条同步拦截器声明（由调用方按单一白名单矩阵提供 validPair）、排序范围、
// 可选超时预算与展开后的具体 (hook, phase) 覆盖集合判重：允许同一插件分别声明 tool.approve(before) 与 tool.approve(prompt)，
// 禁止任何实际阶段重叠（如重复同阶段或 tool.execute(both) 与 before/after 冲突）。
func CheckInterceptor(hook, phase string, validPair bool, order, timeoutMs int, seen map[string]struct{}) error {
	if !validPair {
		return fmt.Errorf("invalid interceptor hook %q or phase %q", hook, phase)
	}
	if timeoutMs != 0 && (timeoutMs < MinInterceptorTimeoutMs || timeoutMs > MaxInterceptorTimeoutMs) {
		return fmt.Errorf("interceptor %q timeoutMs must be in %d..%d", hook, MinInterceptorTimeoutMs, MaxInterceptorTimeoutMs)
	}
	if order < -10000 || order > 10000 {
		return fmt.Errorf("interceptor %q order out of range", hook)
	}
	expanded := expandInterceptorPhases(phase)
	for _, concrete := range expanded {
		key := hook + ":" + concrete
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate interceptor coverage %q (%s)", hook, concrete)
		}
	}
	for _, concrete := range expanded {
		seen[hook+":"+concrete] = struct{}{}
	}
	return nil
}

// CheckRole 校验单个声明式角色契约的 ID 去重、职责正文、人格策略、工具黑白名单、权限上限、记忆访问与交互白名单。
func CheckRole(
	id, duty, personaPolicy string,
	allowTools *[]string,
	denyTools []string,
	permissionCeiling, memoryAccess string,
	interactions []string,
	seen map[string]struct{},
) error {
	if !IsValidServiceName(id) {
		return fmt.Errorf("invalid role id %q", id)
	}
	if seen != nil {
		if _, dup := seen[id]; dup {
			return fmt.Errorf("duplicate role id %q", id)
		}
		seen[id] = struct{}{}
	}
	if !IsValidMultilineText(duty, MaxRoleDutyBytes) {
		return fmt.Errorf("role %q duty must be non-empty UTF-8 within 8 KiB", id)
	}
	switch personaPolicy {
	case "", "inherit", "replace", "none":
	default:
		return fmt.Errorf("role %q has invalid personaPolicy %q", id, personaPolicy)
	}
	switch permissionCeiling {
	case "", "ask", "auto", "bypass":
	default:
		return fmt.Errorf("role %q has invalid permissionCeiling %q", id, permissionCeiling)
	}
	switch memoryAccess {
	case "", "none", "read", "readwrite":
	default:
		return fmt.Errorf("role %q has invalid memoryAccess %q", id, memoryAccess)
	}
	if allowTools != nil {
		if err := checkUniqueToolRefs(fmt.Sprintf("role %q allowTools", id), *allowTools); err != nil {
			return err
		}
	}
	if err := checkUniqueToolRefs(fmt.Sprintf("role %q denyTools", id), denyTools); err != nil {
		return err
	}
	if len(interactions) > MaxRoleInteractions {
		return fmt.Errorf("role %q interactions exceeds %d items", id, MaxRoleInteractions)
	}
	seenInt := make(map[string]struct{}, len(interactions))
	for _, it := range interactions {
		if !IsValidTagName(it) {
			return fmt.Errorf("role %q has invalid interaction %q", id, it)
		}
		if _, dup := seenInt[it]; dup {
			return fmt.Errorf("role %q has duplicate interaction %q", id, it)
		}
		seenInt[it] = struct{}{}
	}
	return nil
}

func checkUniqueToolRefs(label string, tools []string) error {
	if len(tools) > MaxRoleTools {
		return fmt.Errorf("%s exceeds %d items", label, MaxRoleTools)
	}
	seen := make(map[string]struct{}, len(tools))
	for _, name := range tools {
		if !IsValidToolRef(name) {
			return fmt.Errorf("%s contains invalid tool name %q", label, name)
		}
		if _, dup := seen[name]; dup {
			return fmt.Errorf("%s contains duplicate tool %q", label, name)
		}
		seen[name] = struct{}{}
	}
	return nil
}
