// manifest.go 定义 plume.preview 导出契约常量、v2.13 清单声明、preview 工具 JSON Schema、
// 双语界面文案以及开始页 StartPaneItem 构造逻辑。
package preview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

// 导出契约常量：保留插件标识、面板类型、工具名与全部原生槽位 ID。
const (
	// PluginID 为交互网页预览纯契约插件的保留标识。
	PluginID = "plume.preview"
	// PanelKind 为交互网页在右侧面板承载的面板类型标识。
	PanelKind = "web-preview"
	// ToolName 为注册给 Agent 的交互网页预览工具名。
	ToolName = "preview"
	// CardSlotID 为对话流内交互网页工具卡片槽位标识。
	CardSlotID = "preview-card"
	// PanelSlotID 为右侧交互网页预览面板槽位标识。
	PanelSlotID = "preview-panel"
	// StartPaneSlotID 为右侧开始页交互网页产物摘要槽位标识。
	StartPaneSlotID = "preview-artifacts"

	defaultPluginVersion    = "1.0.0"
	previewSlotOrder        = 35
	previewInterceptorOrder = 35
	previewIconName         = "grid"
	startPaneKindArtifact   = "artifact"
	actionOpenSnapshot      = "open_snapshot"

	defaultPreviewHeight = 320
	minPreviewHeight     = 120
	maxPreviewHeight     = 2400
	defaultListLimit     = 50
	maxOpaqueSurfaceLen  = 128
	startPaneSubMaxRunes = 120
)

var previewInputSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"id": {
			"type": "string",
			"description": "Existing snapshot ID (to update, re-check, or publish after a clean check)."
		},
		"title": {
			"type": "string",
			"description": "Short name of the content, in the user's language. It is not shown above the page."
		},
		"html": {
			"type": "string",
			"description": "Self-contained HTML source."
		},
		"designs": {
			"type": "array",
			"maxItems": 6,
			"description": "Front-end design proposals to compare, instead of html. The app adds the switcher and the computer/phone width toggle; the chosen design comes back in plume.state.",
			"items": {
				"type": "object",
				"properties": {
					"name": {"type": "string", "description": "Short name shown on the switcher, in the user's language."},
					"note": {"type": "string", "description": "One sentence: what this direction is good for."},
					"html": {"type": "string", "description": "Complete standalone page with its own styles."}
				},
				"required": ["name", "html"]
			}
		},
		"device": {
			"type": "string",
			"enum": ["computer", "phone"],
			"description": "Only with designs, when the design exists for one kind of screen; omit it to offer both widths."
		},
		"files": {
			"type": "object",
			"additionalProperties": {
				"type": "string"
			},
			"description": "Virtual file map (e.g. index.html, app.js, style.css) served under plume-preview://."
		},
		"path": {
			"type": "string",
			"description": "Validated path to a single local .html/.htm file (workspace directories are never exposed)."
		},
		"height": {
			"type": "integer",
			"minimum": 0,
			"description": "Height in pixels before the page reports its own; usually omit it, the page grows with its content."
		},
		"check": {
			"type": "boolean",
			"description": "Check only, without showing it to the user; returns a screenshot, layout problems, exceptions, console errors, and height."
		},
		"state": {
			"type": "object",
			"description": "Optional initial plume.state JSON (<= 16 KB)."
		}
	}
}`)

type previewTexts struct {
	displayName        string
	defaultTitle       string
	startPaneBadgePub  string
	startPaneBadgeDrft string
	checkPassedSummary string
	checkFailedFmt     string
	publishBlocked     string
	publishedPrefix    string
	msgDeactivated     string
	msgTweaksReset     string
	msgTweaksSent      string
	msgCaptured        string
	msgReloaded        string
	msgClosed          string
	tweakDraftHeader   string
	computerWidth      string
	phoneWidth         string
	english            bool
}

func textsForLocale(locale string) previewTexts {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en") {
		return previewTexts{
			displayName:        "Intelligent UI",
			defaultTitle:       "Intelligent UI",
			startPaneBadgePub:  "Intelligent UI",
			startPaneBadgeDrft: "Draft",
			checkPassedSummary: "Checked, no problems",
			checkFailedFmt:     "%d problem(s) to fix",
			publishBlocked:     "Not shown: the page still has problems to fix",
			publishedPrefix:    "Shown: ",
			msgDeactivated:     "Page closed, still picture shown",
			msgTweaksReset:     "Parameters reset to defaults",
			msgTweaksSent:      "Tweak changes sent to model",
			msgCaptured:        "Full-page screenshot captured",
			msgReloaded:        "Preview reloaded",
			msgClosed:          "Preview view closed",
			tweakDraftHeader:   "I adjusted parameters for \"%s\" (%s). Please update the implementation accordingly:\n%s",
			computerWidth:      "Computer",
			phoneWidth:         "Phone",
			english:            true,
		}
	}
	return previewTexts{
		displayName:        "智能界面",
		defaultTitle:       "智能界面",
		startPaneBadgePub:  "智能界面",
		startPaneBadgeDrft: "草稿",
		checkPassedSummary: "检查通过",
		checkFailedFmt:     "有 %d 处要改",
		publishBlocked:     "还有问题要改，暂不展示",
		publishedPrefix:    "已展示：",
		msgDeactivated:     "已收起为静态画面",
		msgTweaksReset:     "已重置参数默认值",
		msgTweaksSent:      "已将参数修改发送给模型",
		msgCaptured:        "已生成整页截图",
		msgReloaded:        "已重新加载",
		msgClosed:          "已关闭",
		tweakDraftHeader:   "我调整了「%s」(%s) 的参数，请按这些参数更新实现：\n%s",
		computerWidth:      "电脑",
		phoneWidth:         "手机",
		english:            false,
	}
}

func normalizeIdentity(id pluginapi.Identity) pluginapi.Identity {
	id.ID = strings.TrimSpace(id.ID)
	if id.ID == "" {
		id.ID = PluginID
	}
	id.Version = strings.TrimSpace(id.Version)
	if id.Version == "" {
		id.Version = defaultPluginVersion
	}
	if id.API == (pluginapi.VersionRange{}) {
		id.API = pluginapi.V2_13Range
	}
	return id
}

// Manifest 返回发行身份参数化的 plume.preview v2.13 插件清单。
func Manifest(id pluginapi.Identity) pluginapi.Manifest {
	return buildManifest(normalizeIdentity(id))
}

func buildManifest(id pluginapi.Identity) pluginapi.Manifest {
	return pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id.ID,
		Version:         id.Version,
		DisplayName:     "智能界面",
		Description:     "智能界面需要自由排版时，在回答里直接画出可以操作的页面；也可以在侧栏里打开。",
		Category:        pluginapi.CategoryWorkspace,
		Icon:            "layout-grid",
		API:             id.API,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation: pluginapi.ActivationSpec{
			Mode:   pluginapi.ActivationOnStartup,
			Reason: "Serve web_surface preview RPCs, start-pane artifact summaries, and session cleanup without network access",
		},
		Capabilities: []pluginapi.CapabilityGrant{
			{
				Name:   pluginapi.CapWebPreview,
				Reason: "Delegate sandboxed preview creation, offscreen check, live tweaks, full-page capture, and session cleanup to host engine",
			},
			{
				Name:   pluginapi.CapUIPublish,
				Reason: "Publish start-pane preview artifact items and live update events to mounted web_surface views",
			},
			{
				Name:   pluginapi.CapUIHostAction,
				Reason: "Open the preview side panel when moving cards to panel or selecting start-pane artifacts",
			},
		},
		Tools: []pluginapi.ToolDef{
			{
				Name:        ToolName,
				Title:       "Intelligent UI page",
				Description: "Draw a self-contained HTML page as part of the reply, at the width of the text. Only for a page design, game or layout toy, or when the user asks for HTML; charts, figures, physics animations, diagrams, quizzes, exams, cards and calculators are ```ui blocks. The page is checked first: if it is blank, overflows, overlaps or throws, nothing is shown and you get the problems with a screenshot. For a complex page call with check=true, look at the screenshot, then publish with only id.",
				ReadOnly:    false,
				InputSchema: append(json.RawMessage(nil), previewInputSchema...),
			},
		},
		Events: []pluginapi.EventHook{
			pluginapi.EventSessionDeleted,
			pluginapi.EventSessionOpened,
		},
		Interceptors: []pluginapi.InterceptorDecl{
			{
				Hook:  pluginapi.InterceptModelContext,
				Phase: pluginapi.PhaseBefore,
				Order: previewInterceptorOrder,
			},
		},
		UISlots: []pluginapi.UISlotDecl{
			{
				Kind:  pluginapi.UISlotToolCard,
				ID:    CardSlotID,
				Title: "智能界面",
				Icon:  previewIconName,
				Tools: []string{ToolName},
				Order: previewSlotOrder,
			},
			{
				Kind:        pluginapi.UISlotPanel,
				ID:          PanelSlotID,
				Title:       "智能界面",
				Description: "在侧栏里继续操作回答中的图表、演示和页面",
				Icon:        previewIconName,
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {Title: "Intelligent UI", Description: "Keep working with charts, demos and pages from the reply in the side panel"},
				},
				Order: previewSlotOrder,
			},
			{
				Kind:  pluginapi.UISlotStartPaneItem,
				ID:    StartPaneSlotID,
				Title: "智能界面",
				Icon:  previewIconName,
				Order: previewSlotOrder,
			},
		},
	}
}

func buildStartPaneItem(locale, sessionID string, art pluginapi.PreviewArtifactView) uischema.StartPaneItem {
	txt := textsForLocale(locale)
	title := sanitizeSingleLine(art.Title, uischema.MaxLabelRunes)
	if title == "" {
		title = sanitizeSingleLine(art.SnapshotID, uischema.MaxLabelRunes)
	}
	if title == "" {
		title = txt.defaultTitle
	}

	badge := txt.startPaneBadgePub
	tone := uischema.ToneInfo
	if !art.Published {
		badge = txt.startPaneBadgeDrft
		tone = uischema.ToneNeutral
	}

	subtitle := formatStartPaneSubtitle(txt, art)
	updatedAt := art.UpdatedAtUnix
	if updatedAt < 0 {
		updatedAt = 0
	}
	if uint64(updatedAt) > uischema.MaxRevision {
		updatedAt = int64(uischema.MaxRevision)
	}

	// 留空 TargetPath 与 TargetSlotID，避免命中 startpane 文件预览或直接切槽短路，
	// 统一经 ActionID="open_snapshot" 触发 ui.action 精确切换 panelActive 并打开右侧预览面板。
	item := uischema.StartPaneItem{
		ID:        startPaneItemID(art.SnapshotID),
		Kind:      startPaneKindArtifact,
		Title:     title,
		Subtitle:  subtitle,
		Badge:     badge,
		Icon:      previewIconName,
		Tone:      tone,
		SessionID: safeStartPaneSessionID(sessionID),
		ActionID:  actionOpenSnapshot,
		Order:     previewSlotOrder,
		UpdatedAt: updatedAt,
	}
	return item
}

func formatStartPaneSubtitle(txt previewTexts, art pluginapi.PreviewArtifactView) string {
	var parts []string
	switch strings.TrimSpace(art.SourceKind) {
	case "html":
		parts = append(parts, "HTML")
	case "files":
		if txt.english {
			parts = append(parts, "Files")
		} else {
			parts = append(parts, "多文件")
		}
	case "path":
		if txt.english {
			parts = append(parts, "Local HTML")
		} else {
			parts = append(parts, "本地 HTML")
		}
	}
	if art.Tweak != nil && len(art.Tweak.Groups) > 0 {
		if txt.english {
			parts = append(parts, "Tweaks")
		} else {
			parts = append(parts, "可调参")
		}
	}
	if len(parts) == 0 {
		return sanitizeSingleLine(art.SnapshotID, startPaneSubMaxRunes)
	}
	return sanitizeSingleLine(strings.Join(parts, " · "), startPaneSubMaxRunes)
}

// startPaneItemID 将快照 ID 规范化为满足 uischema ID 约束（小写字母开头，[a-z0-9_-]，长度 <= 64）的标识。
// 当快照 ID 本身已满足 uischema ID 规则时直接原样保留，确保 StartPaneItem.ID 与 snap.ID 一一对应。
func startPaneItemID(snapshotID string) string {
	raw := strings.TrimSpace(snapshotID)
	if isValidUIID(raw) {
		return raw
	}
	if raw == "" {
		return StartPaneSlotID
	}
	const prefix = "prv-"
	var b strings.Builder
	b.WriteString(prefix)
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '-':
			b.WriteByte(c)
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + ('a' - 'A'))
		default:
			b.WriteByte('-')
		}
	}
	sanitized := b.String()
	if len(sanitized) <= uischema.MaxIDLen && isValidUIID(sanitized) {
		return sanitized
	}
	sum := sha256.Sum256([]byte(raw))
	suffix := "-" + hex.EncodeToString(sum[:4])
	maxBase := uischema.MaxIDLen - len(suffix)
	if len(sanitized) > maxBase {
		sanitized = sanitized[:maxBase]
	}
	return sanitized + suffix
}

func isValidUIID(s string) bool {
	if len(s) == 0 || len(s) > uischema.MaxIDLen || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func safeStartPaneSessionID(sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || len(sid) > uischema.MaxGestureTokenLen {
		return ""
	}
	for i := 0; i < len(sid); i++ {
		c := sid[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '_' || c == ':' || c == '-'
		if !ok {
			return ""
		}
	}
	return sid
}

func sanitizeSingleLine(s string, maxRunes int) string {
	var b strings.Builder
	prevSpace := true
	for _, r := range s {
		if r == 0x7f || (r >= 0x80 && r <= 0x9f) || r < 0x20 || r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" || maxRunes <= 0 {
		return clean
	}
	return truncateRunes(clean, maxRunes)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for idx := range s {
		if n == maxRunes {
			return s[:idx]
		}
		n++
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
