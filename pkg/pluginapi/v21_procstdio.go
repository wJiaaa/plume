// Plume 插件协议 v2.2 受控子进程 stdio 事件解码、引擎模型/回合辅助解码与 human.request 校验。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// ProcessStdioEvent 是宿主发往插件的 process.stdio_event 受控子进程流式通知载荷。
type ProcessStdioEvent struct {
	ProcID     string `json:"procId"`
	Kind       string `json:"kind"`
	DataBase64 string `json:"dataBase64,omitempty"`
	Text       string `json:"text,omitempty"`
	ExitCode   int    `json:"exitCode,omitempty"`
	Signal     string `json:"signal,omitempty"`
	Message    string `json:"message,omitempty"`
}

// ValidProcessStdioEventKind 报告 kind 是否为支持的子进程流事件类型。
func ValidProcessStdioEventKind(kind string) bool {
	switch kind {
	case "stdout", "stderr", "exit", "error":
		return true
	default:
		return false
	}
}

// EngineTurnSteerRequest 是宿主向运行中回合追加指令的 engine.turn_steer 请求载荷。
type EngineTurnSteerRequest struct {
	TurnID    string `json:"turnId"`
	SessionID string `json:"sessionId"`
	EngineID  string `json:"engineId"`
	Text      string `json:"text"`
}

// EngineTurnSteerResponse 是插件对 engine.turn_steer 请求的受理响应载荷。
type EngineTurnSteerResponse struct {
	Accepted bool   `json:"accepted"`
	Message  string `json:"message,omitempty"`
}

// EngineTurnPermissionRequest 是宿主向运行中外部引擎回合热切权限档位的 engine.turn_permission 请求载荷。
type EngineTurnPermissionRequest struct {
	TurnID         string `json:"turnId"`
	SessionID      string `json:"sessionId"`
	EngineID       string `json:"engineId"`
	PermissionMode string `json:"permissionMode"`
	ReadOnly       bool   `json:"readOnly,omitempty"`
	Generation     uint64 `json:"generation"`
}

// EngineTurnPermissionResponse 是外部引擎对 engine.turn_permission 热切请求的确认应答载荷。
type EngineTurnPermissionResponse struct {
	Accepted   bool   `json:"accepted"`
	Generation uint64 `json:"generation,omitempty"`
	Message    string `json:"message,omitempty"`
}

// EngineTurnCancelBody 是宿主请求中止运行中引擎回合的 engine.turn_cancel 通知载荷。
type EngineTurnCancelBody struct {
	TurnID    string `json:"turnId"`
	SessionID string `json:"sessionId"`
	Reason    string `json:"reason,omitempty"`
}

// IsValidAllowedBinaryName 校验 process.stdio 清单允许的可执行文件名是否合法且非通用 Shell/脚本解释器。
func IsValidAllowedBinaryName(name string) bool {
	return manifestcheck.IsValidAllowedBinaryName(name)
}

// DecodeProcessStdioEvent 严格解码 process.stdio_event 通知载荷。
func DecodeProcessStdioEvent(raw json.RawMessage) (ProcessStdioEvent, error) {
	req := []string{"procId", "kind"}
	opt := []string{"dataBase64", "text", "exitCode", "signal", "message"}
	root, err := parseWireObject(raw, CodeInvalidArgument, "process.stdio_event", req, opt)
	if err != nil {
		return ProcessStdioEvent{}, err
	}
	r := strictjson.FieldReader{Node: root}
	ev := ProcessStdioEvent{
		ProcID:     r.ReqStr("procId"),
		Kind:       r.ReqStr("kind"),
		DataBase64: r.OptStr("dataBase64"),
		Text:       r.OptStr("text"),
		Signal:     r.OptStr("signal"),
		Message:    r.OptStr("message"),
	}
	if r.Err != nil {
		return ProcessStdioEvent{}, NewError(CodeInvalidArgument, "process.stdio_event: "+r.Err.Error())
	}
	if !manifestcheck.IsValidOpaqueRef(ev.ProcID) || !ValidProcessStdioEventKind(ev.Kind) {
		return ProcessStdioEvent{}, NewError(CodeInvalidArgument, "invalid process.stdio_event procId or kind")
	}
	if len(ev.DataBase64) > MaxPayloadBytes || len(ev.Text) > MaxPayloadBytes || len(ev.Message) > MaxPayloadBytes {
		return ProcessStdioEvent{}, NewError(CodeInvalidArgument, "process.stdio_event payload exceeds 256 KiB limit")
	}
	if ev.Signal != "" && !manifestcheck.IsValidDisplayText(ev.Signal, 1, 64) {
		return ProcessStdioEvent{}, NewError(CodeInvalidArgument, "invalid process.stdio_event signal")
	}
	if v, ok, err := root.OptInt64("exitCode"); err != nil {
		return ProcessStdioEvent{}, NewError(CodeInvalidArgument, "process.stdio_event: "+err.Error())
	} else if ok {
		if v < math.MinInt32 || v > math.MaxInt32 {
			return ProcessStdioEvent{}, NewError(CodeInvalidArgument, "process.stdio_event exitCode out of int32 range")
		}
		ev.ExitCode = int(v)
	}
	return ev, nil
}

func isValidSlashCommandName(s string) bool {
	if !manifestcheck.IsValidDisplayText(s, 1, 64) {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func decodeEngineThinkingOptionNode(n *strictjson.Node) (EngineThinkingOption, error) {
	if err := n.CheckObjectFields([]string{"id", "label"}, []string{"isDefault"}); err != nil {
		return EngineThinkingOption{}, err
	}
	r := strictjson.FieldReader{Node: n}
	opt := EngineThinkingOption{ID: r.ReqStr("id"), Label: r.ReqStr("label"), IsDefault: r.OptBool("isDefault")}
	if r.Err != nil || !manifestcheck.IsValidDisplayText(opt.ID, 1, 64) || !manifestcheck.IsValidDisplayText(opt.Label, 1, 80) {
		return EngineThinkingOption{}, fmt.Errorf("invalid thinking option")
	}
	return opt, nil
}

func decodeEngineModelNode(n *strictjson.Node) (EngineModel, error) {
	opt := []string{"contextWindow", "maxOutputTokens", "supportsThinking", "supportsImages", "supportsTools", "thinkingOptions"}
	if err := n.CheckObjectFields([]string{"engineId", "modelId", "name"}, opt); err != nil {
		return EngineModel{}, err
	}
	r := strictjson.FieldReader{Node: n}
	m := EngineModel{
		EngineID: r.ReqStr("engineId"), ModelID: r.ReqStr("modelId"), Name: r.ReqStr("name"),
		SupportsThinking: r.OptBool("supportsThinking"), SupportsImages: r.OptBool("supportsImages"),
		SupportsTools: r.OptBool("supportsTools"),
	}
	if r.Err != nil || !manifestcheck.IsValidTagName(m.EngineID) || !manifestcheck.IsValidOpaqueRef(m.ModelID) || !manifestcheck.IsValidDisplayText(m.Name, 1, 128) {
		return EngineModel{}, fmt.Errorf("invalid engine model identity fields")
	}
	if err := readOptNonNegInts(n, []string{"contextWindow", "maxOutputTokens"}, &m.ContextWindow, &m.MaxOutputTokens); err != nil {
		return EngineModel{}, err
	}
	opts, err := strictjson.DecodeArrayField(n, "thinkingOptions", decodeEngineThinkingOptionNode)
	if err != nil || len(opts) > 16 {
		return EngineModel{}, fmt.Errorf("invalid thinkingOptions")
	}
	m.ThinkingOptions = opts
	return m, nil
}

func decodeEngineSlashCommandNode(n *strictjson.Node) (EngineSlashCommand, error) {
	if err := n.CheckObjectFields([]string{"name"}, []string{"engineId", "description", "argumentHint"}); err != nil {
		return EngineSlashCommand{}, err
	}
	r := strictjson.FieldReader{Node: n}
	cmd := EngineSlashCommand{
		EngineID:     r.OptStr("engineId"),
		Name:         r.ReqStr("name"),
		Description:  r.OptStr("description"),
		ArgumentHint: r.OptStr("argumentHint"),
	}
	if r.Err != nil || !isValidSlashCommandName(cmd.Name) ||
		(cmd.EngineID != "" && !manifestcheck.IsValidTagName(cmd.EngineID)) ||
		(cmd.Description != "" && !manifestcheck.IsValidDisplayText(cmd.Description, 1, 256)) ||
		(cmd.ArgumentHint != "" && !manifestcheck.IsValidDisplayText(cmd.ArgumentHint, 1, 128)) {
		return EngineSlashCommand{}, fmt.Errorf("invalid engine slash command")
	}
	return cmd, nil
}

func decodeEngineMCPServerNode(n *strictjson.Node) (EngineMCPServer, error) {
	if err := n.CheckObjectFields([]string{"name", "url"}, []string{"headers"}); err != nil {
		return EngineMCPServer{}, err
	}
	r := strictjson.FieldReader{Node: n}
	srv := EngineMCPServer{Name: r.ReqStr("name"), URL: r.ReqStr("url")}
	u, uerr := url.Parse(srv.URL)
	if r.Err != nil ||
		!manifestcheck.IsValidTagName(srv.Name) ||
		!manifestcheck.IsValidDisplayText(srv.URL, 8, 2048) ||
		uerr != nil ||
		(u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" {
		return EngineMCPServer{}, fmt.Errorf("invalid mcp server name or url")
	}
	if hn := n.Get("headers"); hn != nil {
		if hn.Kind != strictjson.KindObject || len(hn.Fields) > MaxEngineMCPHeaders {
			return EngineMCPServer{}, fmt.Errorf("invalid mcp server headers")
		}
		srv.Headers = make(map[string]string, len(hn.Fields))
		for _, f := range hn.Fields {
			val, verr := f.Value.AsString()
			if verr != nil || !manifestcheck.IsValidDisplayText(f.Key, 1, 128) || len(val) > 4096 || strings.ContainsAny(f.Key, " \t:\r\n\x00") || strings.ContainsAny(val, "\r\n\x00") {
				return EngineMCPServer{}, fmt.Errorf("invalid mcp server header %q", f.Key)
			}
			srv.Headers[f.Key] = val
		}
	}
	return srv, nil
}

// DecodeEngineTurnSteerRequest 严格解码 engine.turn_steer 请求载荷。
func DecodeEngineTurnSteerRequest(raw json.RawMessage) (EngineTurnSteerRequest, error) {
	root, err := parseWireObject(raw, CodeInvalidArgument, "engine.turn_steer", []string{"turnId", "sessionId", "engineId", "text"}, nil)
	if err != nil {
		return EngineTurnSteerRequest{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := EngineTurnSteerRequest{
		TurnID: r.ReqStr("turnId"), SessionID: r.ReqStr("sessionId"),
		EngineID: r.ReqStr("engineId"), Text: r.ReqStr("text"),
	}
	if r.Err != nil || !manifestcheck.IsValidOpaqueRef(out.TurnID) || !manifestcheck.IsValidOpaqueRef(out.SessionID) || !manifestcheck.IsValidTagName(out.EngineID) ||
		len(out.Text) == 0 || len(out.Text) > MaxPayloadBytes {
		return EngineTurnSteerRequest{}, NewError(CodeInvalidArgument, "invalid engine.turn_steer request")
	}
	return out, nil
}

// DecodeEngineTurnSteerResponse 严格解码 engine.turn_steer 响应载荷。
func DecodeEngineTurnSteerResponse(raw json.RawMessage) (EngineTurnSteerResponse, error) {
	root, err := parseWireObject(raw, CodeInvalidResult, "engine.turn_steer response", []string{"accepted"}, []string{"message"})
	if err != nil {
		return EngineTurnSteerResponse{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := EngineTurnSteerResponse{Accepted: r.OptBool("accepted"), Message: r.OptStr("message")}
	if r.Err != nil || len(out.Message) > MaxPayloadBytes {
		return EngineTurnSteerResponse{}, NewError(CodeInvalidResult, "invalid engine.turn_steer response")
	}
	return out, nil
}

// DecodeEngineTurnPermissionRequest 严格解码 engine.turn_permission 热切权限请求载荷。
func DecodeEngineTurnPermissionRequest(raw json.RawMessage) (EngineTurnPermissionRequest, error) {
	reqFields := []string{"turnId", "sessionId", "engineId", "permissionMode", "generation"}
	root, err := parseWireObject(raw, CodeInvalidArgument, "engine.turn_permission", reqFields, []string{"readOnly"})
	if err != nil {
		return EngineTurnPermissionRequest{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := EngineTurnPermissionRequest{
		TurnID: r.ReqStr("turnId"), SessionID: r.ReqStr("sessionId"),
		EngineID: r.ReqStr("engineId"), PermissionMode: r.ReqStr("permissionMode"),
		ReadOnly: r.OptBool("readOnly"),
	}
	gen, gerr := root.Get("generation").AsUint64()
	if r.Err != nil || gerr != nil || gen == 0 || gen > uint64(MaxSafeInt) ||
		!manifestcheck.IsValidOpaqueRef(out.TurnID) || !manifestcheck.IsValidOpaqueRef(out.SessionID) ||
		!manifestcheck.IsValidTagName(out.EngineID) ||
		(out.PermissionMode != RolePermissionCeilingAsk && out.PermissionMode != RolePermissionCeilingAuto && out.PermissionMode != RolePermissionCeilingBypass) {
		return EngineTurnPermissionRequest{}, NewError(CodeInvalidArgument, "invalid engine.turn_permission request")
	}
	out.Generation = gen
	return out, nil
}

// DecodeEngineTurnPermissionResponse 严格解码 engine.turn_permission 确认应答载荷。
func DecodeEngineTurnPermissionResponse(raw json.RawMessage) (EngineTurnPermissionResponse, error) {
	root, err := parseWireObject(raw, CodeInvalidResult, "engine.turn_permission response", []string{"accepted"}, []string{"generation", "message"})
	if err != nil {
		return EngineTurnPermissionResponse{}, err
	}
	accepted, err := root.Get("accepted").AsBool()
	if err != nil {
		return EngineTurnPermissionResponse{}, NewError(CodeInvalidResult, "invalid engine.turn_permission response")
	}
	r := strictjson.FieldReader{Node: root}
	out := EngineTurnPermissionResponse{Accepted: accepted, Message: r.OptStr("message")}
	if gn := root.Get("generation"); gn != nil {
		gen, gerr := gn.AsUint64()
		if gerr != nil || gen > uint64(MaxSafeInt) {
			return EngineTurnPermissionResponse{}, NewError(CodeInvalidResult, "invalid engine.turn_permission response generation")
		}
		out.Generation = gen
	}
	if r.Err != nil || len(out.Message) > MaxPayloadBytes {
		return EngineTurnPermissionResponse{}, NewError(CodeInvalidResult, "invalid engine.turn_permission response")
	}
	return out, nil
}

// DecodeEngineTurnCancelBody 严格解码 engine.turn_cancel 通知载荷。
func DecodeEngineTurnCancelBody(raw json.RawMessage) (EngineTurnCancelBody, error) {
	root, err := parseWireObject(raw, CodeInvalidArgument, "engine.turn_cancel", []string{"turnId", "sessionId"}, []string{"reason"})
	if err != nil {
		return EngineTurnCancelBody{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := EngineTurnCancelBody{TurnID: r.ReqStr("turnId"), SessionID: r.ReqStr("sessionId"), Reason: r.OptStr("reason")}
	if r.Err != nil || !manifestcheck.IsValidOpaqueRef(out.TurnID) || !manifestcheck.IsValidOpaqueRef(out.SessionID) ||
		(out.Reason != "" && !manifestcheck.IsValidDisplayText(out.Reason, 1, 256)) {
		return EngineTurnCancelBody{}, NewError(CodeInvalidArgument, "invalid engine.turn_cancel body")
	}
	return out, nil
}

// DecodeEngineTurnResult 严格解码 engine.turn_start 终态响应载荷。
func DecodeEngineTurnResult(raw json.RawMessage) (EngineTurnResult, error) {
	opt := []string{"errorMessage", "text", "thinking", "inputTokens", "outputTokens", "cacheReadTokens", "cacheWriteTokens"}
	root, err := parseWireObject(raw, CodeInvalidResult, "engine.turn_start response", []string{"stopReason"}, opt)
	if err != nil {
		return EngineTurnResult{}, err
	}
	r := strictjson.FieldReader{Node: root}
	res := EngineTurnResult{
		StopReason: r.ReqStr("stopReason"), ErrorMessage: r.OptStr("errorMessage"),
		Text: r.OptStr("text"), Thinking: r.OptStr("thinking"),
	}
	if r.Err != nil || !ValidEngineStopReason(res.StopReason) ||
		len(res.ErrorMessage) > MaxPayloadBytes || len(res.Text) > MaxPayloadBytes || len(res.Thinking) > MaxPayloadBytes {
		return EngineTurnResult{}, NewError(CodeInvalidResult, "invalid engine.turn_start response")
	}
	intKeys := []string{"inputTokens", "outputTokens", "cacheReadTokens", "cacheWriteTokens"}
	if err := readOptNonNegInts(root, intKeys, &res.InputTokens, &res.OutputTokens, &res.CacheReadTokens, &res.CacheWriteTokens); err != nil {
		return EngineTurnResult{}, NewError(CodeInvalidResult, "engine.turn_start response: "+err.Error())
	}
	return res, nil
}

// ValidateAskHumanAction 严格校验 human.request 的可选外部操作链接（仅允许无凭证 https://）与按钮文案。
func ValidateAskHumanAction(actionURL, actionLabel string) error {
	if actionURL != "" {
		if len(actionURL) > MaxAskHumanActionURLLen || !strings.HasPrefix(actionURL, "https://") || !utf8.ValidString(actionURL) {
			return NewError(CodeInvalidArgument, "invalid human.request actionUrl")
		}
		for _, r := range actionURL {
			if r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) {
				return NewError(CodeInvalidArgument, "invalid human.request actionUrl")
			}
		}
		u, err := url.Parse(actionURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil {
			return NewError(CodeInvalidArgument, "invalid human.request actionUrl")
		}
	}
	if actionLabel != "" {
		if !manifestcheck.IsValidDisplayText(actionLabel, 1, 80) || strings.TrimSpace(actionLabel) == "" {
			return NewError(CodeInvalidArgument, "invalid human.request actionLabel")
		}
	}
	return nil
}

// ValidateAskHumanRequest 校验 AskHumanRequest 的单轨问题数组边界、题型规则、自定义卡片标题与外部链接约束。
func ValidateAskHumanRequest(req AskHumanRequest) error {
	if len(req.Questions) > 0 {
		if len(req.Questions) > MaxAskHumanQuestions {
			return NewError(CodeInvalidArgument, fmt.Sprintf("human.request questions exceeds %d limit", MaxAskHumanQuestions))
		}
		seenIDs := make(map[string]struct{}, len(req.Questions))
		for i, q := range req.Questions {
			if err := validateAskHumanQuestion(i, q, seenIDs); err != nil {
				return NewError(CodeInvalidArgument, err.Error())
			}
		}
	} else if strings.TrimSpace(req.Title) == "" {
		return NewError(CodeInvalidArgument, "human.request requires questions or title")
	}
	return ValidateAskHumanAction(req.ActionURL, req.ActionLabel)
}

func validateAskHumanQuestion(i int, q AskHumanQuestion, seenIDs map[string]struct{}) error {
	if id := strings.TrimSpace(q.ID); id != "" {
		if !manifestcheck.IsValidOpaqueRef(id) {
			return fmt.Errorf("human.request questions[%d] has invalid id", i)
		}
		if _, dup := seenIDs[id]; dup {
			return fmt.Errorf("human.request questions[%d] duplicate id %q", i, id)
		}
		seenIDs[id] = struct{}{}
	}
	if hdr := strings.TrimSpace(q.Header); hdr != "" {
		if !manifestcheck.IsValidDisplayText(hdr, 1, MaxAskHumanHeaderRunes) {
			return fmt.Errorf("human.request questions[%d] header exceeds %d runes or contains control characters", i, MaxAskHumanHeaderRunes)
		}
	}
	if strings.TrimSpace(q.Question) == "" {
		return fmt.Errorf("human.request questions[%d] requires question", i)
	}
	kind := strings.ToLower(strings.TrimSpace(q.Kind))
	if kind == "" {
		kind = AskHumanKindChoice
	}
	hasNumField := q.Min != nil || q.Max != nil || q.Step != nil || strings.TrimSpace(q.Unit) != ""
	switch kind {
	case AskHumanKindChoice:
		if hasNumField {
			return fmt.Errorf("human.request questions[%d] choice question forbids min/max/step/unit", i)
		}
		if len(q.Options) < 2 || len(q.Options) > 8 {
			return fmt.Errorf("human.request questions[%d] choice requires 2..8 options", i)
		}
		if err := validateAskSelectionMode(q.SelectionMode); err != nil {
			return fmt.Errorf("human.request questions[%d]: %v", i, err)
		}
		seenLbl := make(map[string]struct{}, len(q.Options))
		for j, opt := range q.Options {
			lbl := strings.TrimSpace(opt.Label)
			if lbl == "" {
				return fmt.Errorf("human.request questions[%d].options[%d] requires label", i, j)
			}
			if _, dup := seenLbl[lbl]; dup {
				return fmt.Errorf("human.request questions[%d].options[%d] duplicate label %q", i, j, lbl)
			}
			seenLbl[lbl] = struct{}{}
			if !utf8.ValidString(opt.Preview) || len(opt.Preview) > MaxAskHumanPreviewBytes {
				return fmt.Errorf("human.request questions[%d].options[%d] preview invalid or exceeds 8 KiB", i, j)
			}
		}
		if q.DefaultOptionIndex != nil && (*q.DefaultOptionIndex < 0 || *q.DefaultOptionIndex >= len(q.Options)) {
			return fmt.Errorf("human.request questions[%d] defaultOptionIndex out of range", i)
		}
	case AskHumanKindText:
		if len(q.Options) > 0 || q.DefaultOptionIndex != nil || strings.TrimSpace(q.SelectionMode) != "" || hasNumField {
			return fmt.Errorf("human.request questions[%d] text question forbids options/selectionMode/number bounds", i)
		}
	case AskHumanKindNumber:
		if len(q.Options) > 0 || q.DefaultOptionIndex != nil || strings.TrimSpace(q.SelectionMode) != "" {
			return fmt.Errorf("human.request questions[%d] number question forbids options/selectionMode", i)
		}
		if err := validateAskNumberBounds(i, q.Min, q.Max, q.Step, q.Unit); err != nil {
			return err
		}
	default:
		return fmt.Errorf("human.request questions[%d] unsupported kind %q", i, q.Kind)
	}
	return nil
}

func validateAskNumberBounds(i int, minV, maxV, step *float64, unit string) error {
	if minV != nil && (math.IsNaN(*minV) || math.IsInf(*minV, 0)) {
		return fmt.Errorf("human.request questions[%d] invalid min", i)
	}
	if maxV != nil && (math.IsNaN(*maxV) || math.IsInf(*maxV, 0)) {
		return fmt.Errorf("human.request questions[%d] invalid max", i)
	}
	if minV != nil && maxV != nil && *minV > *maxV {
		return fmt.Errorf("human.request questions[%d] min exceeds max", i)
	}
	if step != nil && (math.IsNaN(*step) || math.IsInf(*step, 0) || *step <= 0) {
		return fmt.Errorf("human.request questions[%d] step must be positive", i)
	}
	if u := strings.TrimSpace(unit); u != "" && !manifestcheck.IsValidDisplayText(u, 1, 32) {
		return fmt.Errorf("human.request questions[%d] invalid unit", i)
	}
	return nil
}

func validateAskSelectionMode(mode string) error {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" || m == "single" || m == "multi" {
		return nil
	}
	return fmt.Errorf("selectionMode must be 'single' or 'multi'")
}

// DecodeAskHumanRequest 严格解码并校验单轨 human.request 载荷（遇旧顶层 question/options 直接返回 CodeInvalidArgument）。
func DecodeAskHumanRequest(raw json.RawMessage) (AskHumanRequest, error) {
	opt := []string{"kind", "title", "questions", "payload", "meta", "actionUrl", "actionLabel"}
	root, err := parseWireObject(raw, CodeInvalidArgument, "human.request", nil, opt)
	if err != nil {
		return AskHumanRequest{}, err
	}
	r := strictjson.FieldReader{Node: root}
	out := AskHumanRequest{
		Kind:        r.OptStr("kind"),
		Title:       r.OptStr("title"),
		Payload:     r.RawMax("payload", false, false, MaxPayloadBytes),
		Meta:        r.RawMax("meta", false, true, MaxPayloadBytes),
		ActionURL:   r.OptStr("actionUrl"),
		ActionLabel: r.OptStr("actionLabel"),
	}
	questionsRaw := r.RawMax("questions", false, false, MaxPayloadBytes)
	if r.Err != nil {
		return AskHumanRequest{}, NewError(CodeInvalidArgument, "human.request: "+r.Err.Error())
	}
	if len(questionsRaw) > 0 {
		qs, qerr := decodeAskHumanQuestions(root)
		if qerr != nil {
			return AskHumanRequest{}, qerr
		}
		out.Questions = qs
	}
	if err := ValidateAskHumanRequest(out); err != nil {
		return AskHumanRequest{}, err
	}
	return out, nil
}

func decodeAskHumanQuestions(root *strictjson.Node) ([]AskHumanQuestion, error) {
	qOpt := []string{
		"id", "header", "kind", "options", "selectionMode",
		"allowCustomInput", "allowSkip", "defaultOptionIndex", "placeholder",
		"min", "max", "step", "unit",
	}
	optFields := []string{"description", "recommended", "preview"}
	qs, err := strictjson.DecodeArrayField(root, "questions", func(node *strictjson.Node) (AskHumanQuestion, error) {
		if node.Kind != strictjson.KindObject {
			return AskHumanQuestion{}, fmt.Errorf("must be an object")
		}
		if err := node.CheckObjectFields([]string{"question"}, qOpt); err != nil {
			return AskHumanQuestion{}, err
		}
		fr := strictjson.FieldReader{Node: node}
		q := AskHumanQuestion{
			ID:               fr.OptStr("id"),
			Header:           fr.OptStr("header"),
			Question:         fr.ReqStr("question"),
			Kind:             fr.OptStr("kind"),
			SelectionMode:    fr.OptStr("selectionMode"),
			AllowCustomInput: fr.OptBool("allowCustomInput"),
			AllowSkip:        fr.OptBool("allowSkip"),
			Placeholder:      fr.OptStr("placeholder"),
			Unit:             fr.OptStr("unit"),
		}
		if fr.Err != nil {
			return AskHumanQuestion{}, fr.Err
		}
		opts, oerr := strictjson.DecodeArrayField(node, "options", func(onode *strictjson.Node) (AskHumanOption, error) {
			if onode.Kind != strictjson.KindObject {
				return AskHumanOption{}, fmt.Errorf("must be an object")
			}
			if err := onode.CheckObjectFields([]string{"label"}, optFields); err != nil {
				return AskHumanOption{}, err
			}
			ofr := strictjson.FieldReader{Node: onode}
			return AskHumanOption{
				Label:       ofr.ReqStr("label"),
				Description: ofr.OptStr("description"),
				Recommended: ofr.OptBool("recommended"),
				Preview:     ofr.OptStr("preview"),
			}, ofr.Err
		})
		if oerr != nil {
			return AskHumanQuestion{}, oerr
		}
		q.Options = opts
		if defIdx, hasDef, derr := node.OptInt64("defaultOptionIndex"); derr != nil {
			return AskHumanQuestion{}, derr
		} else if hasDef {
			if defIdx < 0 || defIdx > math.MaxInt32 {
				return AskHumanQuestion{}, fmt.Errorf("defaultOptionIndex out of range")
			}
			v := int(defIdx)
			q.DefaultOptionIndex = &v
		}
		for _, pair := range []struct {
			key string
			dst **float64
		}{{"min", &q.Min}, {"max", &q.Max}, {"step", &q.Step}} {
			if fn := node.Get(pair.key); fn != nil {
				val, ferr := fn.AsFloat64()
				if ferr != nil {
					return AskHumanQuestion{}, fmt.Errorf("%s must be a number", pair.key)
				}
				*pair.dst = &val
			}
		}
		return q, nil
	})
	if err != nil {
		return nil, NewError(CodeInvalidArgument, "human.request "+err.Error())
	}
	if len(qs) == 0 {
		return nil, NewError(CodeInvalidArgument, "human.request questions cannot be empty")
	}
	if len(qs) > MaxAskHumanQuestions {
		return nil, NewError(CodeInvalidArgument, fmt.Sprintf("human.request questions exceeds %d limit", MaxAskHumanQuestions))
	}
	return qs, nil
}
