// settings_messages.go 提供子智能体设置页、角色映射、结构化字段/严重度样式表与任务元数据解析辅助。
package subagents

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/collab/subagents/nativeview"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	subnative "plume/internal/plugin/builtin/collab/subagents/native"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
)

type settingsMsg struct {
	en                                                                        bool
	agentsTitle, searchPlaceholder, groupInstalled, groupBuiltin              string
	empty, emptyDetail, noDescription, allTools, builtinCustomised, project   string
	duplicateFor, deleteFor, restoreFor, removeOverrideFor, editNamed         string
	enableNamed, refresh, create, retry, savedForNext                         string
	followMain, followMainShort, followDef, byDefault, defaultThinking        string
	thinkingOff, levelUnavailable, configUnavailable, configUnavailableDetail string
	user, workspace, projectScope, removeConfirm, removeDetail, moveToTrash   string
	cancel, deleteBtn, save, addTitle, editTitle, saveAsCustom, editorIntro   string
	nameLabel, purposeLabel, scopeLabel, scopeFixed, instructionsLabel        string
	allowedTools, allToolsOption, customTools, toolsNote                      string
	purposePlaceholder, instructionsPlaceholder, draftNote                    string
	advancedTitle, advancedNote, unsaved, keepEditing, discard                string
	allProjects, currentProject, pickAvatar, shuffleAvatar                    string
	avatarShapes, avatarColors, avatarTaken                                   string
}

func readSettingsMsgForUI(c *ui.Context, m locales.Messages) func() settingsMsg {
	readM := readLocalesForUI(c, m)
	return func() settingsMsg { return settingsMsgFor(readM()) }
}

func settingsMsgFor(m locales.Messages) settingsMsg {
	binZH, binEN := "回收站", "the Trash"
	if runtime.GOOS == "darwin" {
		binZH = "废纸篓"
	} else if runtime.GOOS == "windows" {
		binEN = "the Recycle Bin"
	}
	if strings.HasPrefix(m.MenuAboutApp(), "About") {
		return settingsMsg{
			en: true, agentsTitle: "Subagents", searchPlaceholder: "Search subagents...",
			groupInstalled: "Installed", groupBuiltin: "Built-in subagents",
			empty: "No subagents found", emptyDetail: "Fill in the name, purpose and instructions, then save to return to the list.",
			noDescription: "No description", allTools: "All tools", builtinCustomised: "Built-in · customised", project: "Project",
			duplicateFor: "Duplicate %s as a new subagent", deleteFor: "Delete %s",
			restoreFor: "Restore built-in instructions for %s", removeOverrideFor: "Remove the project override for %s",
			editNamed: "Edit %s", enableNamed: "Enable %s", refresh: "Refresh", create: "New", retry: "Retry",
			savedForNext: "Saved — it takes effect on the next run",
			followMain:   "Follow main", followMainShort: "As the session", followDef: "As defined", byDefault: "Default",
			defaultThinking: "Default · %s", thinkingOff: "Off", levelUnavailable: "Level unavailable",
			configUnavailable: "This configuration is unavailable", configUnavailableDetail: "Pick another model or thinking level, or delegating will fail.",
			user: "User", workspace: "Workspace", projectScope: "Project shown",
			removeConfirm: "Delete the subagent “%s”?", removeDetail: "The definition file goes to " + binEN + ", where it can be recovered.",
			moveToTrash: "Move to " + binEN, cancel: "Cancel", deleteBtn: "Delete", save: "Save",
			addTitle: "New subagent", editTitle: "Edit @%s",
			saveAsCustom: "Saves as your own version; the built-in original can still be restored.",
			editorIntro:  "The instructions and tools decide how it works. Saved changes apply to the next run.",
			nameLabel:    "Name", purposeLabel: "Purpose", scopeLabel: "Scope", scopeFixed: "Duplicate it to change scope",
			instructionsLabel: "Instructions", allowedTools: "Tools it may use",
			allToolsOption: "All main session tools", customTools: "Custom tools", toolsNote: "Controls which tools this subagent can call.",
			purposePlaceholder: "A short description shown to the model", instructionsPlaceholder: "Describe this subagent's role, boundaries and rules...",
			draftNote:     "Leaving settings keeps the draft until this app closes. Running commands and writing files depend on the tools chosen; the session's approval rules still apply.",
			advancedTitle: "Advanced definition · existing configuration kept",
			advancedNote:  "The default model and output shape written in the definition travel with the instructions. A model pinned on this machine wins.",
			unsaved:       "There are unsaved changes", keepEditing: "Keep editing", discard: "Discard changes",
			allProjects: "All projects", currentProject: "Current project",
			pickAvatar: "Change the look", shuffleAvatar: "Pick one at random",
			avatarShapes: "Shape", avatarColors: "Colour", avatarTaken: "@%s already looks like this",
		}
	}
	return settingsMsg{
		agentsTitle: "智能体", searchPlaceholder: "搜索智能体...",
		groupInstalled: "已安装", groupBuiltin: "内置智能体",
		empty: "没有找到智能体", emptyDetail: "填写调用名、用途和指令，保存后返回列表。",
		noDescription: "暂无描述", allTools: "全部工具", builtinCustomised: "内置 · 已自定义", project: "项目",
		duplicateFor: "将 %s 复制为新智能体", deleteFor: "删除 %s",
		restoreFor: "恢复 %s 的内置指令", removeOverrideFor: "移除 %s 的项目覆盖",
		editNamed: "编辑 %s", enableNamed: "启用 %s", refresh: "刷新", create: "新建", retry: "重试",
		savedForNext: "已保存，下次派发时生效",
		followMain:   "跟随主会话", followMainShort: "随主会话", followDef: "按定义默认", byDefault: "默认",
		defaultThinking: "默认 · %s", thinkingOff: "关", levelUnavailable: "等级不可用",
		configUnavailable: "配置不可用", configUnavailableDetail: "请重新选择模型或思考等级，避免派发失败。",
		user: "用户", workspace: "工作区", projectScope: "查看的项目",
		removeConfirm: "删除子智能体「%s」？", removeDetail: "定义文件会移入系统" + binZH + "，可从那里恢复。",
		moveToTrash: "移到" + binZH, cancel: "取消", deleteBtn: "删除", save: "保存",
		addTitle: "新建子智能体", editTitle: "编辑 @%s",
		saveAsCustom: "保存为你的自定义版本，内置原版仍可恢复。",
		editorIntro:  "指令和工具决定智能体如何完成任务，保存后用于下一次执行。",
		nameLabel:    "调用名", purposeLabel: "用途", scopeLabel: "生效范围", scopeFixed: "复制后可更换作用域",
		instructionsLabel: "指令", allowedTools: "允许的工具",
		allToolsOption: "全部工具", customTools: "自定义工具", toolsNote: "控制该智能体可以调用的工具范围。",
		purposePlaceholder: "展示给模型的简短说明", instructionsPlaceholder: "描述这个智能体的角色、边界和规则...",
		draftNote:     "离开设置时草稿会保留到本次应用关闭。命令执行和文件写入取决于所选工具；会话的审批规则仍然生效。",
		advancedTitle: "高级定义 · 保留现有配置",
		advancedNote:  "定义里写的默认模型和输出结构随指令保留。本机单独指定的模型优先。",
		unsaved:       "还有未保存的改动", keepEditing: "继续编辑", discard: "放弃改动",
		allProjects: "全部项目", currentProject: "当前项目",
		pickAvatar: "换个形象", shuffleAvatar: "随机换一个",
		avatarShapes: "形状", avatarColors: "颜色", avatarTaken: "@%s 正在使用",
	}
}

func defErrorText(err error, en bool) string {
	if err == nil {
		return ""
	}
	type pair struct{ zh, en string }
	lookup := []struct {
		target error
		msg    pair
	}{
		{domain.ErrDefInvalidScope, pair{"智能体范围无效", "Invalid subagent scope"}},
		{domain.ErrDefNeedProject, pair{"请先选择项目", "Choose a project first"}},
		{domain.ErrDefOutsideDir, pair{"智能体路径越界", "The subagent path is outside its folder"}},
		{domain.ErrDefSymlink, pair{"智能体目录不允许符号链接", "Symbolic links are not allowed in the subagents folder"}},
		{domain.ErrDefChanged, pair{"智能体已改变，请重新加载", "This subagent has changed. Reload and try again."}},
		{domain.ErrDefModified, pair{"定义已被修改，请重新加载；当前草稿仍保留", "The definition was changed elsewhere. Reload; your draft is kept."}},
		{domain.ErrDefTemplateChanged, pair{"原智能体已改变，请重新加载", "The original subagent has changed. Reload and try again."}},
		{domain.ErrDefNameTaken, pair{"调用名已存在，请编辑原智能体或使用新名称", "That name is taken. Edit the existing subagent or pick another name."}},
		{domain.ErrDefCopyToMove, pair{"请通过复制改变生效范围", "Duplicate it to change where it applies"}},
		{domain.ErrDefBadFrontmatter, pair{"定义缺少完整的 YAML 元数据，请先修正原文件", "The definition has no complete YAML header. Fix the file first."}},
		{domain.ErrDefIncomplete, pair{"智能体字段不完整", "Some subagent fields are missing"}},
		{domain.ErrDefBadName, pair{"调用名不可用：使用小写字母、数字、连字符或下划线", "Use lowercase letters, digits, hyphens or underscores for the name"}},
		{domain.ErrDefNeedFields, pair{"请填写用途和指令", "Fill in the purpose and the instructions"}},
		{domain.ErrDefTooLong, pair{"智能体指令或用途过长", "The instructions or the purpose are too long"}},
		{domain.ErrDefBadTools, pair{"工具权限格式无效", "Invalid tool list"}},
		{domain.ErrDefBadAvatar, pair{"形象格式无效", "Invalid look"}},
		{domain.ErrDefUnknownTool, pair{"存在不可用的工具，请重新选择", "Some tools are not available. Choose again."}},
		{domain.ErrDefCannotRemove, pair{"定义已改变或不可删除，请重新加载", "The definition changed or cannot be deleted. Reload and try again."}},
	}
	for _, it := range lookup {
		if errors.Is(err, it.target) {
			if en {
				return it.msg.en
			}
			return it.msg.zh
		}
	}
	return err.Error()
}

var avatarShapeNamesZH = map[display.AvatarShape]string{
	"circle": "圆形", "drop": "水滴", "squircle": "圆角方块", "blob": "团子",
	"cloud": "云朵", "pill": "胶囊", "triangle": "三角", "flower": "花朵",
	"hexagon": "六边形", "ghost": "小幽灵", "star": "星星", "bean": "豆子",
	"arch": "拱门", "diamond": "菱形", "heart": "爱心", "burst": "饼干",
}

var avatarShapeNamesEN = map[display.AvatarShape]string{
	"circle": "Circle", "drop": "Drop", "squircle": "Rounded square", "blob": "Blob",
	"cloud": "Cloud", "pill": "Pill", "triangle": "Triangle", "flower": "Flower",
	"hexagon": "Hexagon", "ghost": "Ghost", "star": "Star", "bean": "Bean",
	"arch": "Arch", "diamond": "Diamond", "heart": "Heart", "burst": "Cookie",
}

var avatarColorNamesZH = map[display.AvatarColor]string{
	"blue": "蓝", "green": "绿", "pink": "粉", "teal": "青",
	"violet": "紫", "brown": "棕", "orange": "橙", "red": "红",
	"yellow": "黄", "indigo": "靛蓝", "lime": "青柠", "sky": "天蓝",
	"rose": "玫红", "mint": "薄荷", "coral": "珊瑚", "plum": "梅紫",
}

func shapeDisplayName(sh display.AvatarShape, en bool) string {
	if en {
		if v, ok := avatarShapeNamesEN[sh]; ok {
			return v
		}
		return string(sh)
	}
	if v, ok := avatarShapeNamesZH[sh]; ok {
		return v
	}
	return string(sh)
}

func colorDisplayName(col display.AvatarColor, en bool) string {
	if en {
		return string(col)
	}
	if v, ok := avatarColorNamesZH[col]; ok {
		return v
	}
	return string(col)
}

func toolCountText(def domain.RoleSpec, sm settingsMsg) string {
	if def.AllTools {
		return sm.allTools
	}
	n := len(def.Tools)
	if sm.en {
		if n == 1 {
			return "1 tool"
		}
		return fmt.Sprintf("%d tools", n)
	}
	return fmt.Sprintf("%d 个工具", n)
}

func thinkingOptionLabel(opt llm.ThinkingOption, m locales.Messages, sm settingsMsg) string {
	if opt.Label != "" {
		return opt.Label
	}
	switch opt.ID {
	case llm.ThinkingOff:
		return sm.thinkingOff
	case llm.ThinkingMinimal:
		return m.SettingsThinkingMinimal()
	case llm.ThinkingLow:
		return m.SettingsThinkingLow()
	case llm.ThinkingMedium:
		return m.SettingsThinkingMedium()
	case llm.ThinkingHigh:
		return m.SettingsThinkingHigh()
	case llm.ThinkingXHigh:
		return m.SettingsThinkingXHigh()
	case llm.ThinkingMax:
		return m.SettingsThinkingMax()
	case llm.ThinkingUltra:
		return m.SettingsThinkingUltra()
	default:
		return string(opt.ID)
	}
}

func rowModelTriggerLabel(ch domain.AgentChoice, mt modelThinkingState, sm settingsMsg) string {
	if ch.Model != "" {
		if mt.selectedModel != nil {
			return mt.selectedModel.Name
		}
		return ch.Model
	}
	label := sm.followMain
	if mt.definedModel != nil {
		label = sm.followDef
	}
	if mt.inheritedModel != nil {
		return label + " · " + mt.inheritedModel.Name
	}
	return label
}

func rowThinkingTriggerLabel(ch domain.AgentChoice, mt modelThinkingState, m locales.Messages, sm settingsMsg) string {
	if ch.Thinking == "" {
		return fmt.Sprintf(sm.defaultThinking, mt.fallbackThinkingLabel)
	}
	if mt.invalidThinking {
		return sm.levelUnavailable
	}
	for _, lv := range mt.thinkingLevels {
		if string(lv.ID) == ch.Thinking {
			return thinkingOptionLabel(lv, m, sm)
		}
	}
	return ch.Thinking
}

func synthesizeDefaultThinkingOptions() []llm.ThinkingOption {
	return []llm.ThinkingOption{
		{ID: llm.ThinkingOff}, {ID: llm.ThinkingLow},
		{ID: llm.ThinkingMedium, IsDefault: true}, {ID: llm.ThinkingHigh},
	}
}

func isRiskyToolKind(kind prompt.ToolKind) bool {
	return kind == prompt.ToolKindCommand || kind == prompt.ToolKindCreate || kind == prompt.ToolKindModify
}

func starterToolNames(tools []domain.ToolOption) []string {
	var out []string
	for _, kind := range []prompt.ToolKind{prompt.ToolKindView, prompt.ToolKindFind, prompt.ToolKindSearch, prompt.ToolKindList} {
		for _, t := range tools {
			if t.Kind == kind && t.Name != "" {
				out = append(out, t.Name)
			}
		}
	}
	return out
}

func matchesAgentQuery(def domain.RoleSpec, needle string) bool {
	if needle == "" {
		return true
	}
	if strings.Contains(strings.ToLower(def.Name), needle) ||
		strings.Contains(strings.ToLower(def.Description), needle) ||
		strings.Contains(strings.ToLower(def.DescriptionZH), needle) ||
		strings.Contains(strings.ToLower(string(def.Source)), needle) {
		return true
	}
	return !def.AllTools && slices.ContainsFunc(def.Tools, func(t string) bool {
		return strings.Contains(strings.ToLower(t), needle)
	})
}

var roleIconMap = map[string]*ui.SVG{
	"explore": icons.Compass, "review": icons.Eye, "verify": icons.ShieldCheck, "plan": icons.ListTodo,
	"plan-review": icons.ListChecks, "simple": icons.Zap, "reason": icons.Brain,
}

func roleIcon(roleName string) *ui.SVG {
	if ic, ok := roleIconMap[strings.ToLower(strings.TrimSpace(roleName))]; ok {
		return ic
	}
	return icons.Bot
}

type cardTaskMeta struct {
	TaskID      string `json:"taskId"`
	SessionID   string `json:"sessionId"`
	NativeID    string `json:"nativeId"`
	Agent       string `json:"agent"`
	Description string `json:"description"`
	State       string `json:"state"`
}

func parseCardMeta(req stateplugins.ToolCardReq) cardTaskMeta {
	var meta cardTaskMeta
	if len(req.Details) > 0 {
		_ = json.Unmarshal(req.Details, &meta)
	}
	if nativeview.IsNativeSubagentTool(req.ToolName) {
		p := subnative.ParseToolInput(req.Input)
		meta.NativeID, meta.Agent, meta.Description = p.NativeID, chooseStr(meta.Agent != "", meta.Agent, p.Agent), chooseStr(meta.Description != "", meta.Description, p.Description)
		if meta.TaskID == "" && (req.CallID != "" || p.NativeID != "") {
			meta.TaskID = subnative.TaskID(req.SessionID, req.CallID, p.NativeID)
		}
		return meta
	}
	if len(req.Input) > 0 {
		var in struct {
			ID           string `json:"id"`
			Description  string `json:"description"`
			SubagentType string `json:"subagent_type"`
			Resume       string `json:"resume"`
		}
		if json.Unmarshal(req.Input, &in) == nil {
			meta.TaskID = chooseStr(meta.TaskID != "", meta.TaskID, chooseStr(in.ID != "", in.ID, in.Resume))
			meta.Description, meta.Agent = chooseStr(meta.Description != "", meta.Description, in.Description), chooseStr(meta.Agent != "", meta.Agent, in.SubagentType)
		}
	}
	if meta.TaskID == "" {
		meta.TaskID = chooseStr(subnative.ExtractTaskIDFromText(req.Result) != "", subnative.ExtractTaskIDFromText(req.Result), subnative.ExtractTaskIDFromText(req.Summary))
	}
	return meta
}

func chooseStr(cond bool, yes, no string) string {
	if cond {
		return yes
	}
	return no
}
func buildIslandHeaderSummary(m locales.Messages, total, running, queued, done, failed int) string {
	parts := []string{m.AgentStatusSummaryTotal(total)}
	if running > 0 {
		parts = append(parts, m.AgentStatusSummaryRunning(running))
	}
	if queued > 0 {
		parts = append(parts, m.AgentStatusSummaryQueued(queued))
	}
	if done > 0 {
		parts = append(parts, m.AgentStatusSummaryDone(done))
	}
	if failed > 0 {
		parts = append(parts, m.AgentStatusSummaryFailed(failed))
	}
	return strings.Join(parts, " · ")
}
func avatarMapFromRecords(records []domain.AgentRecord) map[string]display.Avatar {
	seeds := make([]display.AvatarSeed, len(records))
	for i, rec := range records {
		seeds[i] = display.AvatarSeed{Name: rec.Definition.Name, Avatar: rec.Definition.Avatar}
	}
	return display.AssignAvatars(seeds, nil)
}
func avatarFor(avatars map[string]display.Avatar, name string) display.Avatar {
	if av, ok := avatars[name]; ok {
		return av
	}
	return display.HashedAvatar(name, nil)
}
