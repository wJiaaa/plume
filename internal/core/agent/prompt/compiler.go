// compiler.go 实现 S0–S3 分层确定性系统提示词编译、编码前 P0–P5 优先级预算裁剪、安全边界编码、双断点 []llm.SystemSegment 投影与 H1/H2 事件组装。
package prompt

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"plume/internal/core/llm"
)

// ContextVersion 记录单次上下文编译所依赖的四维权威世代版本，用于发包前 RequestGate 准入校验。
type ContextVersion struct {
	Epoch           uint64 `json:"epoch,omitempty"`
	HistoryRevision uint64 `json:"historyRevision,omitempty"`
	PolicyRevision  uint64 `json:"policyRevision,omitempty"`
	RevocationGen   uint64 `json:"revocationGen,omitempty"`
}

// LayerID 标识版本化分层上下文模型中的稳定系统前缀层（S0–S3）与事件层（H2）。
type LayerID string

// 分层上下文模型的层级常量。
const (
	LayerCharter          LayerID = "S0_charter"
	LayerPersonaRole      LayerID = "S1_persona_role"
	LayerWorkspaceProject LayerID = "S2_workspace_project"
	LayerKnowledgeIndex   LayerID = "S3_knowledge_index"
	LayerEvent            LayerID = "H2_event"
)

// SourceRef 标识单个编译段对应的权威来源对象及其修订号。
type SourceRef struct {
	ID       string `json:"id"`
	Revision uint64 `json:"revision,omitempty"`
}

// Provenance 记录单个编译段的来源与信任级别，供安全编码、审计与上下文面板消费。
type Provenance struct {
	Origin     string `json:"origin"` // "kernel" | "user" | "project_authorized" | "memory" | "plugin" | "tool" | "peer"
	PluginID   string `json:"pluginId,omitempty"`
	TrustLevel string `json:"trustLevel"` // "system" | "authorized_instruction" | "untrusted_data"
	FilePath   string `json:"filePath,omitempty"`
}

// Segment 描述编译产出的单个结构化语义段（同时保留未转义 RawText 与已编码 RenderedText）。
type Segment struct {
	ID           string        `json:"id"`
	Layer        LayerID       `json:"layer"`
	Category     string        `json:"category,omitempty"`
	Source       SourceRef     `json:"source"`
	Prov         Provenance    `json:"prov"`
	RawText      string        `json:"rawText"`
	RenderedText string        `json:"renderedText,omitempty"`
	Files        []SectionFile `json:"files,omitempty"`
	Dependencies []SourceRef   `json:"dependencies,omitempty"`
	Priority     int           `json:"priority,omitempty"` // 0(P0)..5(P5)
}

// ToolRef 记录单步工具资格上限中的工具摘要，供运行时与延迟代理二次核验。
type ToolRef struct {
	Name     string `json:"name"`
	Plugin   string `json:"plugin,omitempty"`
	Category string `json:"category,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
	Deferred bool   `json:"deferred,omitempty"`
}

// WatermarkAck 表示须在模型/外部引擎确认受理本次 ContextPlan 后才执行的水位推进回调。
type WatermarkAck struct {
	Source string
	Commit func()
}

// ContextPlan 是 ContextCompiler 产出的只读编译结果，统一供内置 Wire Adapter 与外部 CLI 投影消费。
type ContextPlan struct {
	SessionID      string
	TurnID         string
	StepIndex      int
	Version        ContextVersion
	PrefixSegments []Segment            // S0..S3 结构化段（直通 SpendPrefixTracker 与 breakdown）
	EventSegments  []Segment            // H2 事件段快照
	RenderedSystem []llm.SystemSegment  // 已完成编码前预算裁剪与安全编码的系统段（含 S0 与 S1..S3 缓存断点）
	History        []llm.Message        // H1 有效历史 + <env> 日期 + H2 事件消息
	DirectTools    []llm.ToolDefinition // 确定性排序后的本次暴露工具定义
	ToolMetas      []ToolMeta           // 同步暴露的工具元数据
	EligibleTools  map[string]ToolRef   // 本步工具资格上限集合
	PendingSettle  []WatermarkAck       // 受理后提交的水位回调
	TrimmedIDs     []string             // 触发预算裁剪时记录被裁减/省略的段 ID
}

// RoleSectionInput 描述绑定到当前会话的唯一协作角色职责输入（0..1）。
type RoleSectionInput struct {
	ID            string
	Duty          string
	ExtraRules    string
	PluginID      string
	Origin        string
	PersonaPolicy string // "inherit" | "replace" | "none"
}

// ExtraSegmentInput 描述编译阶段注入的附加语义段（记忆索引、技能目录、延迟工具目录、插件贡献、计划/交互指引等）。
type ExtraSegmentInput struct {
	ID             string
	Layer          LayerID
	Category       string
	Origin         string
	PluginID       string
	TrustLevel     string
	RawText        string
	Files          []SectionFile
	MemoryEntryIDs []string
	Priority       int
	PreEncoded     bool // 为 true 时表示 RawText 已为宿主内核安全文本（如内置规则模板），不重复转义
}

// EventInput 描述归属 H2_event 层的瞬时或两阶段事件（如 PolicyChanged、插件回合/步骤贡献、侧聊增量、工作区撤回通知等）。
type EventInput struct {
	ID        string
	Kind      string
	PluginID  string // 非空时自动包入 <plume:plugin-context plugin="..." origin="..."> 信任封套
	Origin    string // "builtin" | "market" | "community" | "local"
	RawText   string
	Timestamp int64
	Persist   bool
	Priority  int
}

// CompileInput 汇总 ContextCompiler 执行确定性编译所需的全部宿主权威输入（不含权限档位与模型名称）。
type CompileInput struct {
	SessionID           string
	TurnID              string
	StepIndex           int
	Version             ContextVersion
	CWD                 string
	ChatWorkspace       bool
	ProjectRoots        []string
	Platform            string
	Shell               *ShellInfo
	IsGitRepo           bool
	IsolatedWorktree    bool
	IsolatedContext     bool
	ScratchDir          string
	Persona             Persona
	PersonaPresetID     string
	Tone                Tone
	CustomInstructions  string
	Role                *RoleSectionInput
	ProjectInstructions []ProjectInstruction
	ResourceSchemes     []ResourceSchemeInfo
	ExtraSegments       []ExtraSegmentInput
	Events              []EventInput
	History             []llm.Message
	Now                 time.Time
	DirectTools         []llm.ToolDefinition
	ToolMetas           []ToolMeta
	EligibleTools       map[string]ToolRef
	PrefixBudgetBytes   int
}

// ContextCompiler 执行版本化分层上下文的确定性纯函数编译，无内部可变状态。
type ContextCompiler struct{}

// NewContextCompiler 构造无状态上下文编译器实例。
func NewContextCompiler() *ContextCompiler {
	return &ContextCompiler{}
}

// PolicyChangedEvent 构造权限或只读策略切换后的轻量 H2 事件，在不改写 S0–S3 前缀字节的前提下通知模型新边界。
func PolicyChangedEvent(oldPerm, newPerm string, readOnly bool, ts int64) EventInput {
	roText := "off"
	if readOnly {
		roText = "on"
	}
	return EventInput{
		ID:        "event:policy_changed",
		Kind:      "policy_changed",
		RawText:   fmt.Sprintf("Runtime policy updated: permission=%s -> %s, readOnly=%s. Follow the host-enforced boundaries.", strings.TrimSpace(oldPerm), strings.TrimSpace(newPerm), roText),
		Timestamp: ts,
		Persist:   true,
		Priority:  1,
	}
}

// RenderEventMessage 将单个结构化 H2 事件安全编码为 <plume:event> MidTurn 合成消息。
func RenderEventMessage(ev EventInput, fallbackNow time.Time) llm.Message {
	ts := ev.Timestamp
	if ts <= 0 {
		if !fallbackNow.IsZero() {
			ts = fallbackNow.UnixMilli()
		} else {
			ts = time.Now().UnixMilli()
		}
	}
	kind := escapeXMLAttr(strings.TrimSpace(ev.Kind))
	if kind == "" {
		kind = "runtime"
	}
	var body string
	if pid := strings.TrimSpace(ev.PluginID); pid != "" {
		body = RenderPluginContextBlock(pid, ev.Origin, ev.RawText)
	} else {
		body = EscapeBoundaryText(strings.TrimSpace(ev.RawText))
	}
	text := fmt.Sprintf("<plume:event kind=%q>\n%s\n</plume:event>", kind, body)
	return llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: text}},
		Timestamp: ts,
		Synthetic: true,
		MidTurn:   true,
	}
}

// CharterSegment 构造不可被插件删改的 S0 极薄安全宪章段（跨会话全局恒定；不含排版风格、工程指引、权限档位、模型名与日期）。
func CharterSegment() Segment {
	return Segment{
		ID:       "charter",
		Layer:    LayerCharter,
		Category: "system",
		Source:   SourceRef{ID: "kernel:charter", Revision: 1},
		Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
		RawText:  buildKernelCharterText(),
		Priority: 0,
	}
}

// BuildEditableSegments 构造全部位于 S0 之下、可由获授 prompt.rewrite 能力的插件读取与改写的默认系统段（S1–S3）。
func (c *ContextCompiler) BuildEditableSegments(in CompileInput) []Segment {
	return buildEditablePrefixSegments(in)
}

// Compile 按 S0–S3 与 H1–H2 分层顺序执行确定性编译、编码前 P0–P5 预算裁剪、安全边界编码与双断点投影。
func (c *ContextCompiler) Compile(in CompileInput) ContextPlan {
	return c.Finalize(in, c.BuildEditableSegments(in))
}

// Finalize 将不可变 S0 宪章段与最终非 S0 系统段列表统一执行编码前预算裁剪、安全编码、双断点投影与 H1/H2 事件组装。
// 无论 editableSegs 如何改写，S0 宪章始终锁定在首位，且任何尝试伪造 LayerCharter 或 charter ID 的输入段均被降级为 S1 普通段。
func (c *ContextCompiler) Finalize(in CompileInput, editableSegs []Segment) ContextPlan {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	rawSegs := make([]Segment, 0, len(editableSegs)+1)
	rawSegs = append(rawSegs, CharterSegment())
	for _, seg := range editableSegs {
		if strings.TrimSpace(seg.RawText) == "" {
			continue
		}
		if seg.Layer == "" || seg.Layer == LayerCharter {
			seg.Layer = LayerPersonaRole
		}
		if strings.EqualFold(strings.TrimSpace(seg.ID), "charter") {
			seg.ID = "plugin:charter"
		}
		if seg.Priority <= 0 {
			seg.Priority = 2
		}
		rawSegs = append(rawSegs, seg)
	}
	rawSegs = sortPrefixSegmentsByLayer(rawSegs)
	trimmedSegs, trimmedIDs := applyPreEncodeBudget(rawSegs, in.PrefixBudgetBytes)
	renderedSegs := make([]Segment, 0, len(trimmedSegs))
	for _, seg := range trimmedSegs {
		seg.RenderedText = renderSegmentText(seg)
		if strings.TrimSpace(seg.RenderedText) == "" {
			continue
		}
		renderedSegs = append(renderedSegs, seg)
	}

	renderedSystem := buildLayeredSystemSegments(renderedSegs)
	history := WithEnvironmentDate(slices.Clone(in.History), now)
	eventSegs := make([]Segment, 0, len(in.Events))
	for i, ev := range in.Events {
		text := strings.TrimSpace(ev.RawText)
		if text == "" {
			continue
		}
		evID := strings.TrimSpace(ev.ID)
		if evID == "" {
			evID = fmt.Sprintf("event:%d", i)
		}
		msg := RenderEventMessage(ev, now)
		history = append(history, msg)
		evProv := Provenance{Origin: "kernel", TrustLevel: "system"}
		if pid := strings.TrimSpace(ev.PluginID); pid != "" {
			normOrigin := NormalizePluginOrigin(ev.Origin, pid)
			evProv = Provenance{
				Origin:     normOrigin,
				PluginID:   pid,
				TrustLevel: EnforcePluginTrustLevel(normOrigin, "untrusted_data"),
			}
		}
		eventSegs = append(eventSegs, Segment{
			ID:           evID,
			Layer:        LayerEvent,
			Category:     "event",
			Source:       SourceRef{ID: evID, Revision: in.Version.PolicyRevision},
			Prov:         evProv,
			RawText:      text,
			RenderedText: msg.Text(),
			Priority:     ev.Priority,
		})
	}

	metaMap := make(map[string]ToolMeta, len(in.ToolMetas))
	for _, m := range in.ToolMetas {
		if m.Name != "" {
			metaMap[m.Name] = m
		}
	}
	sortedTools := SortTools(in.DirectTools, metaMap)
	eligible := make(map[string]ToolRef, len(in.EligibleTools))
	for k, v := range in.EligibleTools {
		eligible[k] = v
	}

	return ContextPlan{
		SessionID:      in.SessionID,
		TurnID:         in.TurnID,
		StepIndex:      in.StepIndex,
		Version:        in.Version,
		PrefixSegments: renderedSegs,
		EventSegments:  eventSegs,
		RenderedSystem: renderedSystem,
		History:        history,
		DirectTools:    sortedTools,
		ToolMetas:      slices.Clone(in.ToolMetas),
		EligibleTools:  eligible,
		TrimmedIDs:     trimmedIDs,
	}
}

func buildEditablePrefixSegments(in CompileInput) []Segment {
	segs := buildPersonaRoleSegments(in)
	segs = append(segs, buildWorkspaceProjectSegments(in)...)
	segs = append(segs, buildKnowledgeExtraSegments(in)...)
	return sortPrefixSegmentsByLayer(segs)
}

func buildPersonaRoleSegments(in CompileInput) []Segment {
	var segs []Segment

	// S1: Persona & Role（人格身份/准则/操作纪律/语气/排版风格/个人全局指令 + 0..1 唯一协作角色）。
	personaPolicy := "inherit"
	if in.Role != nil {
		switch strings.ToLower(strings.TrimSpace(in.Role.PersonaPolicy)) {
		case "replace", "none":
			personaPolicy = strings.ToLower(strings.TrimSpace(in.Role.PersonaPolicy))
		}
	}
	if personaPolicy == "inherit" {
		persona := in.Persona
		if strings.TrimSpace(persona.Identity) == "" {
			persona, _ = BuiltinPersona("general")
		}
		presetID := strings.TrimSpace(in.PersonaPresetID)
		if presetID == "" {
			presetID = "general"
		}
		if idText := strings.TrimSpace(persona.Identity); idText != "" {
			segs = append(segs, Segment{
				ID:       "identity",
				Layer:    LayerPersonaRole,
				Category: "identity",
				Source:   SourceRef{ID: "persona:" + presetID, Revision: in.Version.Epoch},
				Prov:     Provenance{Origin: "user", TrustLevel: "authorized_instruction"},
				RawText:  idText,
				Priority: 1,
			})
		}
		if gText := strings.TrimSpace(persona.Guidelines); gText != "" {
			segs = append(segs, Segment{
				ID:       "guidelines",
				Layer:    LayerPersonaRole,
				Category: "guidelines",
				Source:   SourceRef{ID: "persona:" + presetID, Revision: in.Version.Epoch},
				Prov:     Provenance{Origin: "user", TrustLevel: "authorized_instruction"},
				RawText:  "Guidelines:\n" + gText,
				Priority: 2,
			})
		}
	}
	if ops := bulletLines(fixedGuidelineLines()); strings.TrimSpace(ops) != "" {
		segs = append(segs, Segment{
			ID:       "operationalRules",
			Layer:    LayerPersonaRole,
			Category: "guidelines",
			Source:   SourceRef{ID: "default:operational_rules", Revision: 1},
			Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
			RawText:  "Core Operational Rules:\n" + ops,
			Priority: 2,
		})
	}
	if personaPolicy != "none" {
		tone := in.Tone
		if tone == "" {
			tone = ToneFriendly
		}
		if rule, ok := toneRules[tone]; ok {
			segs = append(segs, Segment{
				ID:       "tone",
				Layer:    LayerPersonaRole,
				Category: "style",
				Source:   SourceRef{ID: "tone:" + string(tone), Revision: 1},
				Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
				RawText:  rule,
				Priority: 2,
			})
		}
	}
	if md := strings.TrimSpace(rawMarkdown); md != "" {
		segs = append(segs, Segment{
			ID:       "markdown",
			Layer:    LayerPersonaRole,
			Category: "style",
			Source:   SourceRef{ID: "default:markdown", Revision: 1},
			Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
			RawText:  md,
			Priority: 3,
		})
	}
	if personaPolicy == "inherit" && !in.IsolatedContext {
		if globalInst := strings.TrimSpace(in.CustomInstructions); globalInst != "" {
			segs = append(segs, Segment{
				ID:       "userInstructions",
				Layer:    LayerPersonaRole,
				Category: "instructions",
				Source:   SourceRef{ID: "user:instructions", Revision: in.Version.RevocationGen},
				Prov:     Provenance{Origin: "user", TrustLevel: "authorized_instruction"},
				RawText:  globalInst,
				Priority: 2,
			})
		}
	}
	if in.Role != nil && strings.TrimSpace(in.Role.Duty) != "" {
		roleID := strings.TrimSpace(in.Role.ID)
		if roleID == "" {
			roleID = "assigned"
		}
		origin := strings.TrimSpace(in.Role.Origin)
		if origin == "" {
			origin = "plugin"
		}
		roleBody := strings.TrimSpace(in.Role.Duty)
		if extra := strings.TrimSpace(in.Role.ExtraRules); extra != "" {
			roleBody += "\n\n" + extra
		}
		segs = append(segs, Segment{
			ID:       "role:" + roleID,
			Layer:    LayerPersonaRole,
			Category: "role",
			Source:   SourceRef{ID: "role:" + roleID, Revision: in.Version.PolicyRevision},
			Prov:     Provenance{Origin: origin, PluginID: in.Role.PluginID, TrustLevel: "authorized_instruction"},
			RawText:  roleBody,
			Priority: 1,
		})
	}

	return segs
}

func buildWorkspaceProjectSegments(in CompileInput) []Segment {
	var segs []Segment

	// S2: Workspace & Project（平台/Shell 基本环境、隔离实验指引、Git 未提交改动保护、工作区拓扑、授权项目指令与资源协议）。
	sysIn := SystemPromptInput{
		CWD:                 in.CWD,
		ChatWorkspace:       in.ChatWorkspace,
		ProjectRoots:        in.ProjectRoots,
		Platform:            in.Platform,
		Shell:               in.Shell,
		Tools:               in.ToolMetas,
		IsGitRepo:           in.IsGitRepo,
		IsolatedWorktree:    in.IsolatedWorktree,
		ProjectInstructions: in.ProjectInstructions,
		ScratchDir:          in.ScratchDir,
		ResourceSchemes:     in.ResourceSchemes,
	}
	segs = append(segs, Segment{
		ID:       "environment",
		Layer:    LayerWorkspaceProject,
		Category: "environment",
		Source:   SourceRef{ID: "workspace:environment", Revision: 1},
		Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
		RawText:  buildEnvironmentSectionText(sysIn),
		Priority: 1,
	})
	if iso := strings.TrimSpace(isolationGuideline(sysIn)); iso != "" {
		segs = append(segs, Segment{
			ID:       "isolation",
			Layer:    LayerWorkspaceProject,
			Category: "engineering",
			Source:   SourceRef{ID: "workspace:isolation", Revision: 1},
			Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
			RawText:  iso,
			Priority: 3,
		})
	}
	if in.IsGitRepo {
		if gs := gitSafetyText(); gs != "" {
			segs = append(segs, Segment{
				ID:       "gitSafety",
				Layer:    LayerWorkspaceProject,
				Category: "engineering",
				Source:   SourceRef{ID: "workspace:git_safety", Revision: 1},
				Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
				RawText:  gs,
				Priority: 2,
			})
		}
	}
	cwd := filepath.ToSlash(strings.TrimSpace(in.CWD))
	segs = append(segs, Segment{
		ID:       "workspace",
		Layer:    LayerWorkspaceProject,
		Category: "workspace",
		Source:   SourceRef{ID: "workspace:topology", Revision: 1},
		Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
		RawText:  buildWorkspaceSectionText(sysIn, cwd),
		Priority: 1,
	})
	if resText := buildResourcesSectionText(in.ResourceSchemes); resText != "" {
		segs = append(segs, Segment{
			ID:       "resources",
			Layer:    LayerWorkspaceProject,
			Category: "system",
			Source:   SourceRef{ID: "workspace:resources", Revision: in.Version.PolicyRevision},
			Prov:     Provenance{Origin: "kernel", TrustLevel: "system"},
			RawText:  resText,
			Priority: 2,
		})
	}
	if !in.IsolatedContext && len(in.ProjectInstructions) > 0 {
		for idx, pi := range in.ProjectInstructions {
			raw := strings.TrimSpace(pi.Content)
			if raw == "" {
				continue
			}
			segs = append(segs, Segment{
				ID:       fmt.Sprintf("projectInstructions:%d", idx),
				Layer:    LayerWorkspaceProject,
				Category: "conventions",
				Source:   SourceRef{ID: "project:" + pi.Path, Revision: in.Version.Epoch},
				Prov:     Provenance{Origin: "project_authorized", TrustLevel: "authorized_instruction", FilePath: pi.Path},
				RawText:  raw,
				Files:    []SectionFile{{Path: pi.Path, Chars: len([]rune(raw))}},
				Priority: 2,
			})
		}
	}

	return segs
}

func buildKnowledgeExtraSegments(in CompileInput) []Segment {
	var segs []Segment

	// S3: Knowledge & Capability Index（记忆索引、技能目录、延迟工具目录与插件贡献等）。
	for i, ex := range in.ExtraSegments {
		raw := strings.TrimSpace(ex.RawText)
		if raw == "" {
			continue
		}
		layer := ex.Layer
		if layer == "" {
			layer = LayerKnowledgeIndex
		}
		id := strings.TrimSpace(ex.ID)
		if id == "" {
			id = fmt.Sprintf("extra:%d", i)
		}
		origin := strings.TrimSpace(ex.Origin)
		if ex.PluginID != "" {
			origin = NormalizePluginOrigin(origin, ex.PluginID)
		} else if origin == "" {
			origin = "plugin"
		}
		trust := strings.TrimSpace(ex.TrustLevel)
		if trust == "" {
			if origin == "kernel" {
				trust = "system"
			} else {
				trust = "untrusted_data"
			}
		}
		if ex.PluginID != "" {
			trust = EnforcePluginTrustLevel(origin, trust)
		}
		prio := ex.Priority
		if prio <= 0 {
			switch layer {
			case LayerCharter:
				prio = 0
			case LayerPersonaRole:
				prio = 2
			case LayerWorkspaceProject:
				prio = 2
			default:
				prio = 3
			}
		}
		if ex.PreEncoded && ex.PluginID == "" {
			origin = "kernel"
			trust = "system"
		}
		segs = append(segs, Segment{
			ID:       id,
			Layer:    layer,
			Category: ex.Category,
			Source:   SourceRef{ID: id, Revision: in.Version.Epoch},
			Prov:     Provenance{Origin: origin, PluginID: ex.PluginID, TrustLevel: trust},
			RawText:  raw,
			Files:    slices.Clone(ex.Files),
			Priority: prio,
		})
	}

	return segs
}

func sortPrefixSegmentsByLayer(segs []Segment) []Segment {
	out := slices.Clone(segs)
	slices.SortStableFunc(out, func(a, b Segment) int {
		return layerOrderRank(a.Layer) - layerOrderRank(b.Layer)
	})
	return out
}

func layerOrderRank(layer LayerID) int {
	switch layer {
	case LayerCharter:
		return 0
	case LayerPersonaRole:
		return 1
	case LayerWorkspaceProject:
		return 2
	case LayerKnowledgeIndex:
		return 3
	default:
		return 4
	}
}
