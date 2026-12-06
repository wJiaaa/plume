// Plume v2 插件清单结构与语义校验（双轨产物、路径防穿越、JSON Schema、能力、槽位与资源上限）。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// Validate 校验外部插件清单的全部结构与语义规则（禁止占用 plume.* 命名空间，强制产物校验）。
func (m Manifest) Validate() error {
	if err := m.validateInner(); err != nil {
		return NewError(CodeInvalidManifest, err.Error())
	}
	return nil
}

func (m Manifest) validateInner() error {
	if m.ManifestVersion != ManifestVersion {
		return fmt.Errorf("manifestVersion must be 2")
	}
	if !isValidPluginID(m.ID) {
		return fmt.Errorf("invalid plugin id")
	}
	if IsBuiltinNamespace(m.ID) {
		return fmt.Errorf("external plugin must not claim reserved plume.* namespace")
	}
	if !isValidSemverRelease(m.Version) {
		return fmt.Errorf("version must be three non-negative integers without leading zeros (<= 2^31-1)")
	}
	if !isValidDisplayText(m.DisplayName, 1, 80) {
		return fmt.Errorf("displayName must be 1..80 valid UTF-8 runes without control characters")
	}
	if m.Description != "" && !isValidDisplayText(m.Description, 1, 512) {
		return fmt.Errorf("description must be 1..512 valid UTF-8 runes without control characters")
	}
	if m.API.Major != ProtocolVersion || m.API.MinMinor > m.API.MaxMinor {
		return fmt.Errorf("api must target major 2 with minMinor <= maxMinor")
	}
	if err := validateManifestArtifacts(m); err != nil {
		return err
	}
	uiAssetSet, err := validateManifestUIAssets(m.UIAssets)
	if err != nil {
		return err
	}
	if m.Activation.Mode != "" && !ValidActivationMode(m.Activation.Mode) {
		return fmt.Errorf("unsupported activation mode %q", m.Activation.Mode)
	}
	if m.Activation.Reason != "" && !isValidDisplayText(m.Activation.Reason, 1, 256) {
		return fmt.Errorf("activation reason invalid")
	}
	if !ValidStewardObserveScope(m.Observe) || !ValidStewardManageScope(m.Manage) {
		return fmt.Errorf("unsupported observe or manage scope")
	}
	checks := []error{
		validateManifestServices(m.Inject, m.Provides),
		validateManifestTools(m.Tools),
		validateManifestHooks(m.Events, m.Interceptors),
		validateManifestCommandsAndResources(m.Commands, m.Resources),
		validateManifestCapabilities(m.Capabilities),
		validateManifestUISlots(m.UISlots, uiAssetSet),
		validateManifestLimits(m.Limits),
	}
	for _, err := range checks {
		if err != nil {
			return err
		}
	}
	return nil
}

func validateManifestArtifacts(m Manifest) error {
	if !ValidRuntimeKind(m.Runtime) {
		return fmt.Errorf("unsupported runtime %q", m.Runtime)
	}
	if m.Runtime == RuntimeNode {
		art, ok := m.Artifacts["any"]
		if !ok || len(m.Artifacts) != 1 {
			return fmt.Errorf("node runtime must declare exactly one \"any\" artifact")
		}
		if !IsSafeRelativePath(art.Path) || !strings.HasPrefix(art.Path, "dist/") || !strings.HasSuffix(art.Path, ".mjs") {
			return fmt.Errorf("node artifact path must be a safe relative .mjs file under dist/")
		}
		if !isLowerHex(art.SHA256, 64) {
			return fmt.Errorf("node artifact sha256 must be 64 lowercase hex chars")
		}
		if art.Size < 0 || art.Size > MaxNodeBundleBytes {
			return fmt.Errorf("node artifact size out of 0..32 MiB range")
		}
		return nil
	}
	if len(m.Artifacts) < 1 || len(m.Artifacts) > 6 {
		return fmt.Errorf("native-bin artifacts must declare 1..6 platform entries")
	}
	for target, art := range m.Artifacts {
		if !isSupportedTarget(target) {
			return fmt.Errorf("unsupported artifact target %q", target)
		}
		if expected := expectedArtifactPath(target); !IsSafeRelativePath(art.Path) || art.Path != expected {
			return fmt.Errorf("artifact %q path must be %q", target, expected)
		}
		if !isLowerHex(art.SHA256, 64) {
			return fmt.Errorf("artifact %q sha256 must be 64 lowercase hex chars", target)
		}
		if art.Size < 0 || art.Size > MaxBinaryBytes {
			return fmt.Errorf("artifact %q size out of 0..256 MiB range", target)
		}
	}
	return nil
}

func validateManifestUIAssets(assets []AssetDigest) (map[string]struct{}, error) {
	if len(assets) > MaxUIAssetsPerManifest {
		return nil, fmt.Errorf("uiAssets exceeds %d items", MaxUIAssetsPerManifest)
	}
	seen := make(map[string]struct{}, len(assets))
	var total int64
	for i, a := range assets {
		if !IsSafeRelativePath(a.Path) || !strings.HasPrefix(a.Path, "ui/") {
			return nil, fmt.Errorf("uiAssets[%d] path must be a safe relative path under ui/", i)
		}
		if _, dup := seen[a.Path]; dup {
			return nil, fmt.Errorf("duplicate uiAsset path %q", a.Path)
		}
		seen[a.Path] = struct{}{}
		if !isLowerHex(a.SHA256, 64) {
			return nil, fmt.Errorf("uiAsset %q sha256 must be 64 lowercase hex chars", a.Path)
		}
		if a.Size < 0 || a.Size > MaxUIAssetsTotalBytes || total+a.Size > MaxUIAssetsTotalBytes {
			return nil, fmt.Errorf("uiAssets total size exceeds 32 MiB limit")
		}
		total += a.Size
	}
	return seen, nil
}

func validateManifestServices(inject []string, provides []ServiceDecl) error {
	if len(inject) > MaxInjectPerManifest || len(provides) > MaxServicesPerManifest {
		return fmt.Errorf("inject or provides exceeds maximum items")
	}
	injSet := make(map[string]struct{}, len(inject))
	for _, name := range inject {
		if !isValidServiceName(name) {
			return fmt.Errorf("invalid inject service name %q", name)
		}
		if _, dup := injSet[name]; dup {
			return fmt.Errorf("duplicate inject service %q", name)
		}
		injSet[name] = struct{}{}
	}
	provSet := make(map[string]struct{}, len(provides))
	for _, svc := range provides {
		if !isValidServiceName(svc.Name) {
			return fmt.Errorf("invalid provides service name %q", svc.Name)
		}
		if _, dup := provSet[svc.Name]; dup {
			return fmt.Errorf("duplicate provides service %q", svc.Name)
		}
		if _, self := injSet[svc.Name]; self {
			return fmt.Errorf("plugin must not both provide and inject %q", svc.Name)
		}
		provSet[svc.Name] = struct{}{}
		if svc.Version != "" && !isValidSemverRelease(svc.Version) {
			return fmt.Errorf("service %q has invalid semver version", svc.Name)
		}
		if svc.Description != "" && !isValidDisplayText(svc.Description, 1, 256) {
			return fmt.Errorf("service %q has invalid description", svc.Name)
		}
	}
	return nil
}

func validateManifestTools(tools []ToolDef) error {
	if len(tools) > MaxToolsPerManifest {
		return fmt.Errorf("tools exceeds %d items", MaxToolsPerManifest)
	}
	seen := make(map[string]struct{}, len(tools))
	for i, td := range tools {
		if !IsValidLocalName(td.Name) {
			return fmt.Errorf("tools[%d] has invalid local name", i)
		}
		if _, dup := seen[td.Name]; dup {
			return fmt.Errorf("duplicate tool name or alias %q", td.Name)
		}
		seen[td.Name] = struct{}{}
		if (td.Title != "" && !isValidDisplayText(td.Title, 1, 80)) || !isValidDisplayText(td.Description, 1, 512) {
			return fmt.Errorf("tool %q title or description invalid", td.Name)
		}
		if (td.Kind != "" && !isValidTagName(td.Kind)) || (td.Category != "" && !isValidDisplayText(td.Category, 1, 64)) {
			return fmt.Errorf("tool %q kind or category invalid", td.Name)
		}
		if len(td.Aliases) > 8 {
			return fmt.Errorf("tool %q aliases exceeds 8 items", td.Name)
		}
		for _, alias := range td.Aliases {
			if !IsValidLocalName(alias) {
				return fmt.Errorf("tool %q has invalid alias %q", td.Name, alias)
			}
			if _, dup := seen[alias]; dup {
				return fmt.Errorf("duplicate tool name or alias %q", alias)
			}
			seen[alias] = struct{}{}
		}
		if err := ValidateJSONSchema(td.InputSchema); err != nil {
			return fmt.Errorf("tool %q inputSchema: %w", td.Name, err)
		}
		if td.TimeoutMs != 0 && (td.TimeoutMs < MinToolTimeoutMs || td.TimeoutMs > MaxTimeoutMs) {
			return fmt.Errorf("tool %q timeoutMs out of range", td.Name)
		}
	}
	return nil
}

func validateManifestHooks(events []EventHook, interceptors []InterceptorDecl) error {
	if len(events) > MaxEventsPerManifest || len(interceptors) > MaxInterceptorsPerManifest {
		return fmt.Errorf("events or interceptors exceeds maximum items")
	}
	seenEv := make(map[EventHook]struct{}, len(events))
	for _, ev := range events {
		if !ValidEventHook(ev) {
			return fmt.Errorf("unsupported event hook %q", ev)
		}
		if _, dup := seenEv[ev]; dup {
			return fmt.Errorf("duplicate event hook %q", ev)
		}
		seenEv[ev] = struct{}{}
	}
	seenIc := make(map[InterceptorHook]struct{}, len(interceptors))
	for _, ic := range interceptors {
		if !ValidInterceptorHook(ic.Hook) || !ValidInterceptorPhase(ic.Phase) {
			return fmt.Errorf("invalid interceptor hook %q or phase %q", ic.Hook, ic.Phase)
		}
		if ic.Order < -10000 || ic.Order > 10000 {
			return fmt.Errorf("interceptor %q order out of range", ic.Hook)
		}
		if _, dup := seenIc[ic.Hook]; dup {
			return fmt.Errorf("duplicate interceptor hook %q", ic.Hook)
		}
		seenIc[ic.Hook] = struct{}{}
	}
	return nil
}

func validateManifestCommandsAndResources(commands []CommandDecl, resources []ResourceSchemeDecl) error {
	if len(commands) > MaxCommandsPerManifest || len(resources) > MaxResourcesPerManifest {
		return fmt.Errorf("commands or resources exceeds maximum items")
	}
	seenCmd := make(map[string]struct{}, len(commands))
	for _, c := range commands {
		if !isValidTagName(c.Name) || (c.Prefix != "" && c.Prefix != "/" && c.Prefix != "$") {
			return fmt.Errorf("invalid command %q", c.Name)
		}
		key := c.EffectivePrefix() + c.Name
		if _, dup := seenCmd[key]; dup {
			return fmt.Errorf("duplicate command %q", key)
		}
		seenCmd[key] = struct{}{}
		if !isValidDisplayText(c.Description, 1, 256) ||
			(c.Title != "" && !isValidDisplayText(c.Title, 1, 80)) ||
			(c.Usage != "" && !isValidDisplayText(c.Usage, 1, 128)) {
			return fmt.Errorf("command %q text field invalid", c.Name)
		}
	}
	seenRes := make(map[string]struct{}, len(resources))
	for _, r := range resources {
		if !isValidCustomScheme(r.Scheme) {
			return fmt.Errorf("invalid or reserved resource scheme %q", r.Scheme)
		}
		if _, dup := seenRes[r.Scheme]; dup {
			return fmt.Errorf("duplicate resource scheme %q", r.Scheme)
		}
		seenRes[r.Scheme] = struct{}{}
		if r.Description != "" && !isValidDisplayText(r.Description, 1, 256) {
			return fmt.Errorf("resource %q description invalid", r.Scheme)
		}
	}
	return nil
}

func validateManifestCapabilities(caps []CapabilityGrant) error {
	if len(caps) > MaxCapabilitiesPerManifest {
		return fmt.Errorf("capabilities exceeds %d items", MaxCapabilitiesPerManifest)
	}
	seen := make(map[Capability]struct{}, len(caps))
	for _, cg := range caps {
		if !ValidCapability(cg.Name) {
			return fmt.Errorf("unsupported capability %q", cg.Name)
		}
		if _, dup := seen[cg.Name]; dup {
			return fmt.Errorf("duplicate capability %q", cg.Name)
		}
		seen[cg.Name] = struct{}{}
		if (cg.Scope != "" && !isValidDisplayText(cg.Scope, 1, 128)) ||
			(cg.Reason != "" && !isValidDisplayText(cg.Reason, 1, 256)) {
			return fmt.Errorf("capability %q scope or reason invalid", cg.Name)
		}
		if cg.Name == CapNetFetch {
			if len(cg.Domains) == 0 || len(cg.Domains) > 64 {
				return fmt.Errorf("net.fetch capability requires 1..64 domains")
			}
			for _, d := range cg.Domains {
				if !isValidDomainPattern(d) {
					return fmt.Errorf("invalid net.fetch domain %q", d)
				}
			}
		} else if len(cg.Domains) > 0 {
			return fmt.Errorf("capability %q must not declare domains", cg.Name)
		}
	}
	return nil
}

func validateManifestUISlots(slots []UISlotDecl, uiAssets map[string]struct{}) error {
	if len(slots) > MaxUISlotsPerManifest {
		return fmt.Errorf("uiSlots exceeds %d items", MaxUISlotsPerManifest)
	}
	seen := make(map[string]struct{}, len(slots))
	for _, s := range slots {
		if !ValidUISlotKind(s.Kind) || !isValidTagName(s.ID) {
			return fmt.Errorf("invalid uiSlot kind %q or id %q", s.Kind, s.ID)
		}
		if _, dup := seen[s.ID]; dup {
			return fmt.Errorf("duplicate uiSlot id %q", s.ID)
		}
		seen[s.ID] = struct{}{}
		if (s.Title != "" && !isValidDisplayText(s.Title, 1, 80)) || (s.Icon != "" && !isValidDisplayText(s.Icon, 1, 64)) {
			return fmt.Errorf("uiSlot %q title or icon invalid", s.ID)
		}
		if s.Entry != "" {
			if !IsSafeRelativePath(s.Entry) || !strings.HasPrefix(s.Entry, "ui/") || !strings.HasSuffix(s.Entry, ".html") {
				return fmt.Errorf("uiSlot %q entry must be a safe .html path under ui/", s.ID)
			}
			if _, ok := uiAssets[s.Entry]; !ok {
				return fmt.Errorf("uiSlot %q entry %q must be declared in uiAssets", s.ID, s.Entry)
			}
		}
		if len(s.Extensions) > 32 || len(s.Languages) > 32 || len(s.Tools) > 32 || s.Order < -10000 || s.Order > 10000 {
			return fmt.Errorf("uiSlot %q matcher list or order out of range", s.ID)
		}
		for _, ext := range s.Extensions {
			if !isValidDisplayText(ext, 1, 16) || strings.ContainsAny(ext, `/\ `) {
				return fmt.Errorf("uiSlot %q has invalid extension %q", s.ID, ext)
			}
		}
		for _, lang := range s.Languages {
			if !isValidDisplayText(lang, 1, 32) || strings.ContainsAny(lang, `/\ `) {
				return fmt.Errorf("uiSlot %q has invalid language %q", s.ID, lang)
			}
		}
		for _, tool := range s.Tools {
			if !isValidServiceName(tool) {
				return fmt.Errorf("uiSlot %q has invalid tool ref %q", s.ID, tool)
			}
		}
		for _, it := range [3]struct {
			want  UISlotKind
			field string
			raw   json.RawMessage
		}{{"", "toolLine", s.ToolLine}, {UISlotSkin, "skin", s.Skin}, {UISlotReplyTransform, "replyTransform", s.ReplyTransform}} {
			if len(it.raw) == 0 {
				if it.want != "" && s.Kind == it.want {
					return fmt.Errorf("uiSlot %q (%s) requires %s object", s.ID, it.want, it.field)
				}
				continue
			}
			if it.want != "" && s.Kind != it.want {
				return fmt.Errorf("uiSlot %q (%s) must not declare %s", s.ID, s.Kind, it.field)
			}
			if len(it.raw) > MaxPayloadBytes {
				return fmt.Errorf("uiSlot %q %s exceeds %d byte limit", s.ID, it.field, MaxPayloadBytes)
			}
			if node, err := strictjson.Parse(it.raw, MaxJSONDepth); err != nil || node.Kind != strictjson.KindObject {
				return fmt.Errorf("uiSlot %q %s must be a valid JSON object", s.ID, it.field)
			}
		}
	}
	return nil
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
