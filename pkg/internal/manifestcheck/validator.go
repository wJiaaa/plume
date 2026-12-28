// validator.go 提供单次清单校验会话的锁存式去重包装，消除调用方重复错误分支样板。
package manifestcheck

import (
	"encoding/json"
	"strings"
)

// Validator 在单次 Manifest 校验期间持有多段去重集合并锁存首个错误（非并发安全，单次校验即用即弃）。
type Validator struct {
	err           error
	uiAssets      map[string]struct{}
	uiAssetsBytes int64
	injSet        map[string]struct{}
	provSet       map[string]struct{}
	events        map[string]struct{}
	callbacks     map[string]struct{}
	interceptors  map[string]struct{}
	commands      map[string]struct{}
	resources     map[string]struct{}
	engines       map[string]struct{}
	capabilities  map[string]struct{}
	capScopes     map[string]string
	roles         map[string]struct{}
	slots         map[string]struct{}
	pages         map[string]struct{}
	modals        map[string]struct{}
	boundSidebars map[string]struct{}
	boundHeaders  map[string]struct{}
	shortcuts     map[string]struct{}
}

// NewValidator 创建单次清单校验上下文。
func NewValidator() *Validator {
	return &Validator{
		uiAssets:      make(map[string]struct{}),
		provSet:       make(map[string]struct{}),
		events:        make(map[string]struct{}),
		callbacks:     make(map[string]struct{}),
		interceptors:  make(map[string]struct{}),
		commands:      make(map[string]struct{}),
		resources:     make(map[string]struct{}),
		engines:       make(map[string]struct{}),
		capabilities:  make(map[string]struct{}),
		capScopes:     make(map[string]string),
		roles:         make(map[string]struct{}),
		slots:         make(map[string]struct{}),
		pages:         make(map[string]struct{}),
		modals:        make(map[string]struct{}),
		boundSidebars: make(map[string]struct{}),
		boundHeaders:  make(map[string]struct{}),
		shortcuts:     make(map[string]struct{}),
	}
}

// Err 返回校验过程中捕获的首个错误。
func (v *Validator) Err() error { return v.err }

func (v *Validator) check(err error) {
	if v.err == nil && err != nil {
		v.err = err
	}
}

// Check 锁存外部校验函数返回的错误。
func (v *Validator) Check(err error) { v.check(err) }

// Header 校验清单头部字段与协议版本范围格式。
func (v *Validator) Header(manifestVersion int, id, version, displayName, description string, apiMajor, apiMinMinor, apiMaxMinor uint16) {
	if v.err == nil {
		v.check(ValidateHeader(manifestVersion, id, version, displayName, description, apiMajor, apiMinMinor, apiMaxMinor))
	}
}

// SectionCounts 校验各顶层数组条数上限。
func (v *Validator) SectionCounts(uiAssets, provides, events, callbacks, interceptors, commands, resources, engines, caps, uiSlots int) {
	if v.err == nil {
		v.check(ValidateSectionCounts(uiAssets, provides, events, callbacks, interceptors, commands, resources, engines, caps, uiSlots))
	}
}

// ActivationAndScopes 校验激活策略与代管范围。
func (v *Validator) ActivationAndScopes(mode, reason, observe, manage string) {
	if v.err == nil {
		v.check(ValidateActivationAndScopes(mode, reason, observe, manage))
	}
}

// UIAsset 校验单条前端静态资源并累计总字节数。
func (v *Validator) UIAsset(idx int, path, sha256 string, size int64) {
	if v.err == nil {
		v.check(CheckUIAsset(idx, path, sha256, size, v.uiAssets, &v.uiAssetsBytes))
	}
}

// Inject 校验 inject 服务列表并缓存依赖集合供 ProvidedService 互检。
func (v *Validator) Inject(inject []string) {
	if v.err != nil {
		return
	}
	set, err := ValidateInjectServices(inject)
	v.check(err)
	v.injSet = set
}

// ProvidedService 校验单条跨插件服务声明。
func (v *Validator) ProvidedService(name, version, desc string) {
	if v.err == nil {
		v.check(CheckProvidedService(name, version, desc, v.injSet, v.provSet))
	}
}

// EventHook 校验单条异步事件钩子名合法性与去重。
func (v *Validator) EventHook(name string, valid bool) {
	if v.err == nil {
		v.check(CheckEventHook(name, valid, v.events))
	}
}

// HostCallback 校验单条宿主定向回调名称合法性与去重。
func (v *Validator) HostCallback(name string, valid bool) {
	if v.err == nil {
		v.check(CheckHostCallback(name, valid, v.callbacks))
	}
}

// CheckEventCapabilities 校验事件订阅与能力声明的配套约束。
func (v *Validator) CheckEventCapabilities() {
	if v.err == nil {
		v.check(ValidateEventCapabilities(v.events, v.capabilities))
	}
}

// CheckCallbackCapabilities 校验宿主定向回调与能力声明的配套约束。
func (v *Validator) CheckCallbackCapabilities() {
	if v.err == nil {
		v.check(ValidateCallbackCapabilities(v.callbacks, v.capabilities))
	}
}

// CheckObserveCapabilities 校验 observe 与 observeDrafts 所需的配套能力及作用域约束。
func (v *Validator) CheckObserveCapabilities(observe string, observeDrafts bool) {
	if v.err == nil {
		v.check(ValidateObserveCapabilities(observe, observeDrafts, v.capScopes))
	}
}

// Interceptor 校验单条同步拦截器声明、展开阶段去重及可选超时预算。
func (v *Validator) Interceptor(hook, phase string, validPair bool, order, timeoutMs int) {
	if v.err == nil {
		v.check(CheckInterceptor(hook, phase, validPair, order, timeoutMs, v.interceptors))
	}
}

// Command 校验单条命令声明。
func (v *Validator) Command(name, prefix, title, desc, usage string) {
	if v.err == nil {
		v.check(CheckCommand(name, prefix, title, desc, usage, v.commands))
	}
}

// ResourceScheme 校验单条自定义资源 scheme 声明。
func (v *Validator) ResourceScheme(scheme, desc string) {
	if v.err == nil {
		v.check(CheckResourceScheme(scheme, desc, v.resources))
	}
}

// Engine 校验单条外部引擎声明。
func (v *Validator) Engine(id, displayName, desc, icon, modelMode, approvalGranularity string, nativeTools []string) {
	if v.err == nil {
		v.check(CheckEngine(id, displayName, desc, icon, modelMode, approvalGranularity, nativeTools, v.engines))
	}
}

// CapabilityGrant 校验单条能力声明并记录规范化 scope 供后续观察能力互检。
func (v *Validator) CapabilityGrant(name string, validCap bool, scope, reason string, domains, binaries []string, hasSearchHints bool, hintCount int) {
	if v.err != nil {
		return
	}
	v.check(CheckCapabilityGrant(name, validCap, scope, reason, domains, binaries, hasSearchHints, hintCount, v.capabilities))
	if v.err == nil {
		v.capScopes[name] = strings.ToLower(strings.TrimSpace(scope))
	}
}

// SearchHint 校验单条 process.stdio 搜索提示。
func (v *Validator) SearchHint(root, subpath, glob, targetOS string) {
	if v.err == nil {
		v.check(ValidateSearchHint(root, subpath, glob, targetOS))
	}
}

// UISlot 校验单个 UI 槽位并登记 page 槽位 ID 供 page_sidebar 绑定检查。
func (v *Validator) UISlot(
	kind string,
	validKind bool,
	id, title, icon, entry string,
	extensions, languages, tools []string,
	order int,
	navPlacement, defaultNavSlot, settingsNavGroup string,
	toolLine, skin, replyTransform json.RawMessage,
) {
	if v.err != nil {
		return
	}
	v.check(CheckUISlot(
		kind, validKind,
		id, title, icon, entry,
		extensions, languages, tools,
		order,
		navPlacement, defaultNavSlot, settingsNavGroup,
		toolLine, skin, replyTransform,
		v.uiAssets, v.slots,
	))
	if v.err == nil && kind == "page" {
		v.pages[id] = struct{}{}
	}
	if v.err == nil && kind == "modal" {
		v.modals[id] = struct{}{}
	}
}

// UISlotPageSidebar 校验单个 page_sidebar 槽位对 pageId 的绑定关系与呈现形态约束。
func (v *Validator) UISlotPageSidebar(kind, id, pageID, entry, presentation string) {
	if v.err == nil {
		v.check(CheckUISlotPageSidebar(kind, id, pageID, entry, presentation, v.pages, v.boundSidebars))
	}
}

// UISlotPageHeader 校验单个 page_header 槽位仅允许 presentation="tsx" 并唯一绑定至已声明 page 槽位。
func (v *Validator) UISlotPageHeader(kind, id, pageID, entry, presentation string) {
	if v.err == nil {
		v.check(CheckUISlotPageHeader(kind, id, pageID, entry, presentation, v.pages, v.boundHeaders))
	}
}

// UISlotSidebarFooter 校验 sidebar_footer_item 槽位对可选 modalSlotId 的引用约束及非底栏槽位禁写规则。
func (v *Validator) UISlotSidebarFooter(kind, id, modalSlotID, entry string) {
	if v.err == nil {
		v.check(CheckUISlotSidebarFooter(kind, id, modalSlotID, entry, v.modals))
	}
}

// UISlotShortcut 校验单个 UI 槽位的可选应用内快捷键声明（仅允许 panel 槽位且清单内不可冲突）。
func (v *Validator) UISlotShortcut(kind, id, shortcut string) {
	if v.err == nil {
		v.check(CheckUISlotShortcut(kind, id, shortcut, v.shortcuts))
	}
}

// Role 校验单条声明式角色契约与 ID 去重。
func (v *Validator) Role(
	id, duty, personaPolicy string,
	allowTools *[]string,
	denyTools []string,
	permissionCeiling, memoryAccess string,
	interactions []string,
) {
	if v.err == nil {
		v.check(CheckRole(id, duty, personaPolicy, allowTools, denyTools, permissionCeiling, memoryAccess, interactions, v.roles))
	}
}

// Limits 校验资源上限声明。
func (v *Validator) Limits(maxToolConcurrency, maxMemoryMB int) {
	if v.err == nil {
		v.check(ValidateLimits(maxToolConcurrency, maxMemoryMB))
	}
}
