// fake_host.go 实现纯内存假宿主能力路由器、权限校验、密钥加解密、KV 存储与宿主动作/服务 stub 派发。
package plugintest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	fakeSealPrefix        = "plume-test-sealed-v2:"
	maxArtifactsPerSess   = 30
	initialVirtualMtimeNS = 1700000000000000000
)

type virtualFile struct {
	content string
	stamp   pluginsdk.FileStamp
}

type fakeBackend struct {
	mu           sync.Mutex
	pluginID     string
	allowAllCaps bool
	grantedCaps  map[pluginapi.Capability]bool

	settings        map[string]json.RawMessage
	store           map[string]json.RawMessage
	sessionStore    map[string]map[string]json.RawMessage
	workspace       map[string]virtualFile
	clockNano       int64
	scratch         map[string]string
	artifacts       map[string]string
	artifactCount   map[string]int
	media           map[string]pluginsdk.MediaObject
	mediaSeq        int
	mediaAssets     map[string]pluginapi.MediaAssetItem
	mediaLineage    []pluginapi.MediaLineageEdge
	mediaAssetClock int64
	revealedMedia   []RevealedMediaCall
	sessions        map[string]pluginsdk.SessionSummary
	subsessionSeq   int
	procSeq         int
	defaultCWD      string
	defaultModel    string
	appearance      pluginapi.AppearanceStateResponse
	telemetry       map[string][]pluginapi.TelemetryEvent

	approveFn           func(context.Context, pluginsdk.ApproveRequest) (pluginsdk.ApproveResult, error)
	askHumanFn          func(context.Context, pluginsdk.AskHumanRequest) (pluginsdk.AskHumanResult, error)
	fetchFn             func(context.Context, pluginsdk.FetchRequest) (pluginsdk.FetchResult, error)
	execFn              func(context.Context, pluginsdk.ExecRequest) (pluginsdk.ExecResult, error)
	gitFn               func(context.Context, pluginsdk.GitRequest) (pluginsdk.GitResult, error)
	modelCompleteFn     func(context.Context, pluginsdk.ModelCompleteRequest) (pluginsdk.ModelCompleteResult, error)
	documentsExtractFn  func(context.Context, pluginapi.DocumentExtractRequest) (pluginapi.DocumentExtractResponse, error)
	usageSummaryFn      func(context.Context, pluginapi.UsageSummaryRequest) (pluginapi.UsageSummaryResponse, error)
	usageHourlyFn       func(context.Context, pluginapi.UsageHourlyRequest) (pluginapi.UsageHourlyResponse, error)
	webSearchFn         func(context.Context, pluginapi.WebSearchRequest) (pluginapi.WebSearchResponse, error)
	filesExportRevealFn func(context.Context, string, string) error
	processStdioFn      func(context.Context, string, json.RawMessage) (json.RawMessage, error)
	hostActionFn        func(context.Context, uischema.HostAction) (json.RawMessage, error)
	serviceFns          map[string]func(context.Context, pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error)
	capFns              map[pluginapi.Capability]func(context.Context, pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error)
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		grantedCaps:     make(map[pluginapi.Capability]bool),
		settings:        make(map[string]json.RawMessage),
		store:           make(map[string]json.RawMessage),
		sessionStore:    make(map[string]map[string]json.RawMessage),
		workspace:       make(map[string]virtualFile),
		clockNano:       initialVirtualMtimeNS,
		scratch:         make(map[string]string),
		artifacts:       make(map[string]string),
		artifactCount:   make(map[string]int),
		media:           make(map[string]pluginsdk.MediaObject),
		mediaAssets:     make(map[string]pluginapi.MediaAssetItem),
		mediaAssetClock: 1700000000,
		sessions:        make(map[string]pluginsdk.SessionSummary),
		defaultCWD:      "",
		appearance: pluginapi.AppearanceStateResponse{
			ThemeSource: "system",
			Source:      "none",
		},
		telemetry:  make(map[string][]pluginapi.TelemetryEvent),
		serviceFns: make(map[string]func(context.Context, pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error)),
		capFns:     make(map[pluginapi.Capability]func(context.Context, pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error)),
	}
}

func (b *fakeBackend) handleCapability(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	b.mu.Lock()
	granted := b.allowAllCaps || b.grantedCaps[req.Capability]
	customFn := b.capFns[req.Capability]
	b.mu.Unlock()

	if !granted {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("capability %q is not granted", req.Capability))
	}
	if customFn != nil {
		return customFn(ctx, req)
	}

	switch req.Capability {
	case pluginapi.CapSecretsSeal:
		return b.handleSecretsSeal(req.Payload)
	case pluginapi.CapSecretsUnseal:
		return b.handleSecretsUnseal(req.Payload)
	case pluginapi.CapSettingsRead, pluginapi.CapSettingsWrite,
		pluginapi.CapStoreRead, pluginapi.CapStoreWrite:
		return b.handleKV(req.Capability, req.Action, "", req.Payload)
	case pluginapi.CapSessionStoreRead, pluginapi.CapSessionStoreWrite:
		return b.handleKV(req.Capability, req.Action, req.SessionID, req.Payload)
	case pluginapi.CapWorkspaceRead, pluginapi.CapWorkspaceFileLock, pluginapi.CapWorkspaceFileWrite,
		pluginapi.CapScratchWrite, pluginapi.CapArtifactSpill, pluginapi.CapWorkspaceGit:
		return b.handleWorkspace(ctx, req)
	case pluginapi.CapProcessExec:
		return b.handleExec(ctx, req.Payload)
	case pluginapi.CapProcessStdio:
		return b.handleProcessStdio(ctx, req)
	case pluginapi.CapApprovalRequest, pluginapi.CapApprovalAskLayer:
		return b.handleApprove(ctx, req.Payload)
	case pluginapi.CapHumanRequest:
		if _, err := pluginapi.DecodeAskHumanRequest(req.Payload); err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		return b.handleAskHuman(ctx, req.Payload)
	case pluginapi.CapNetFetch:
		return b.handleFetch(ctx, req.Payload)
	case pluginapi.CapSessionsRead, pluginapi.CapSessionsWrite, pluginapi.CapSessionsSubsession:
		return b.handleSessions(req)
	case pluginapi.CapModelComplete, pluginapi.CapModelImage:
		return b.handleModel(ctx, req)
	case pluginapi.CapDocumentsExtract:
		return b.handleDocumentsExtract(ctx, req)
	case pluginapi.CapUsageRead:
		return b.handleUsageRead(ctx, req)
	case pluginapi.CapWebSearch:
		return b.handleWebSearch(ctx, req)
	case pluginapi.CapMediaRW:
		return b.handleMedia(req)
	case pluginapi.CapFilesExport:
		return b.handleFilesExport(ctx, req)
	case pluginapi.CapAppearanceRead, pluginapi.CapAppearanceWrite:
		return b.handleAppearance(req)
	case pluginapi.CapProviderDefaultModel:
		return b.handleProviderDefaultModel(req)
	case pluginapi.CapTelemetryObserve:
		return b.handleTelemetry(req)
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeUnsupported, fmt.Sprintf("capability %q has no fake backend", req.Capability))
	}
}

func (b *fakeBackend) handleTelemetry(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", pluginapi.TelemetryObserveActionList:
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported telemetry.observe action")
	}
	var in pluginapi.TelemetryListRequest
	if len(req.Payload) > 0 {
		if err := json.Unmarshal(req.Payload, &in); err != nil {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid telemetry.observe payload")
		}
	}
	if err := in.Validate(); err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		sid = strings.TrimSpace(req.SessionID)
	}
	if sid == "" {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessionId is required")
	}
	limit := in.Limit
	if limit <= 0 {
		limit = pluginapi.DefaultTelemetryListLimit
	}
	if limit > pluginapi.MaxTelemetryListLimit {
		limit = pluginapi.MaxTelemetryListLimit
	}
	b.mu.Lock()
	all := append([]pluginapi.TelemetryEvent(nil), b.telemetry[sid]...)
	b.mu.Unlock()
	total := len(all)
	offset := in.Offset
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := all[offset:end]
	if page == nil {
		page = []pluginapi.TelemetryEvent{}
	}
	engineID := ""
	for _, ev := range all {
		if ev.EngineID != "" {
			engineID = ev.EngineID
			break
		}
	}
	return marshalCapData(pluginapi.TelemetryListResponse{
		SessionID:  sid,
		EngineID:   engineID,
		Total:      total,
		Offset:     offset,
		NextOffset: end,
		HasMore:    end < total,
		Entries:    page,
	})
}

func (b *fakeBackend) handleProviderDefaultModel(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	switch req.Action {
	case pluginapi.ProviderDefaultModelActionGet:
		b.mu.Lock()
		cur := b.defaultModel
		b.mu.Unlock()
		return marshalCapData(pluginapi.ProviderDefaultModelPayload{ModelID: cur})
	case pluginapi.ProviderDefaultModelActionSet:
		var body pluginapi.ProviderDefaultModelPayload
		if err := json.Unmarshal(req.Payload, &body); err != nil {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid provider.default_model payload")
		}
		if strings.TrimSpace(body.ModelID) == "" {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "modelId is required")
		}
		b.mu.Lock()
		b.defaultModel = strings.TrimSpace(body.ModelID)
		cur := b.defaultModel
		b.mu.Unlock()
		return marshalCapData(pluginapi.ProviderDefaultModelPayload{ModelID: cur})
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported provider.default_model action")
	}
}

func (b *fakeBackend) handleSecretsSeal(payload json.RawMessage) (pluginapi.CapabilityResult, error) {
	var in struct {
		Plaintext string `json:"plaintext"`
	}
	if err := json.Unmarshal(payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid secrets.seal payload")
	}
	sealed := fakeSealPrefix + base64.StdEncoding.EncodeToString([]byte(in.Plaintext))
	return marshalCapData(map[string]string{"sealed": sealed})
}

func (b *fakeBackend) handleSecretsUnseal(payload json.RawMessage) (pluginapi.CapabilityResult, error) {
	var in struct {
		Sealed string `json:"sealed"`
	}
	if err := json.Unmarshal(payload, &in); err != nil || !strings.HasPrefix(in.Sealed, fakeSealPrefix) {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sealed secret")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(in.Sealed, fakeSealPrefix))
	if err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "corrupted sealed secret")
	}
	return marshalCapData(map[string]string{"plaintext": string(raw)})
}

func (b *fakeBackend) handleKV(cap pluginapi.Capability, action, sessionID string, payload json.RawMessage) (pluginapi.CapabilityResult, error) {
	var in struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(payload, &in); err != nil || in.Key == "" {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "kv operation requires key")
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	var bucket map[string]json.RawMessage
	switch cap {
	case pluginapi.CapSettingsRead, pluginapi.CapSettingsWrite:
		bucket = b.settings
	case pluginapi.CapStoreRead, pluginapi.CapStoreWrite:
		bucket = b.store
	default:
		if sessionID == "" {
			sessionID = "default"
		}
		bucket = b.sessionStore[sessionID]
		if bucket == nil {
			bucket = make(map[string]json.RawMessage)
			b.sessionStore[sessionID] = bucket
		}
	}

	switch action {
	case "get":
		v, ok := bucket[in.Key]
		if !ok {
			return marshalCapData(map[string]any{"found": false})
		}
		cp := make(json.RawMessage, len(v))
		copy(cp, v)
		return marshalCapData(map[string]any{"found": true, "value": cp})
	case "set":
		cp := make(json.RawMessage, len(in.Value))
		copy(cp, in.Value)
		bucket[in.Key] = cp
		return marshalCapData(map[string]any{"ok": true})
	case "delete":
		_, existed := bucket[in.Key]
		delete(bucket, in.Key)
		return marshalCapData(map[string]any{"deleted": existed})
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unknown kv action")
	}
}

func (b *fakeBackend) handleUIHostAction(raw json.RawMessage) (uischema.HostAction, error) {
	var req pluginapi.UIHostActionRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.Action == "" {
		return uischema.HostAction{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid ui.host_action request")
	}
	if len(req.Payload) > 0 {
		if act, err := uischema.DecodeHostAction(req.Payload); err == nil {
			return act, nil
		}
	}
	act := uischema.HostAction{
		Kind:         uischema.HostActionKind(req.Action),
		GestureToken: req.GestureToken,
	}
	if len(req.Payload) > 0 {
		var m map[string]any
		if err := json.Unmarshal(req.Payload, &m); err == nil {
			act.Payload = m
		}
	}
	if err := act.Validate(); err != nil {
		return uischema.HostAction{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}
	return act, nil
}

func (b *fakeBackend) handleServiceCall(ctx context.Context, req pluginapi.ServiceCallRequest) (pluginapi.ServiceCallResponse, error) {
	b.mu.Lock()
	fn := b.serviceFns[req.Service]
	b.mu.Unlock()
	if fn == nil {
		return pluginapi.ServiceCallResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("service %q not registered in fake host", req.Service))
	}
	return fn(ctx, req)
}

func marshalCapData(v any) (pluginapi.CapabilityResult, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode capability data")
	}
	return pluginapi.CapabilityResult{Data: b}, nil
}

func (b *fakeBackend) handleProcessStdio(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	b.mu.Lock()
	fn := b.processStdioFn
	defaultCWD := b.defaultCWD
	b.mu.Unlock()
	if fn != nil {
		raw, err := fn(ctx, req.Action, req.Payload)
		if err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		if len(raw) == 0 {
			raw = json.RawMessage(`{}`)
		}
		return pluginapi.CapabilityResult{Data: raw}, nil
	}
	switch req.Action {
	case "resolve":
		var in pluginsdk.ProcessResolveRequest
		if err := json.Unmarshal(req.Payload, &in); err != nil || !pluginapi.IsValidAllowedBinaryName(in.Binary) {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid or disallowed process.stdio binary")
		}
		path := in.OverridePath
		if path == "" {
			path = "/usr/bin/" + in.Binary
		}
		return marshalCapData(pluginsdk.ProcessResolveResult{Found: true, Path: path, Platform: "test"})
	case "spawn":
		var in pluginsdk.ProcessSpawnRequest
		if err := json.Unmarshal(req.Payload, &in); err != nil || !pluginapi.IsValidAllowedBinaryName(in.Binary) {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid or disallowed process.stdio binary")
		}
		b.mu.Lock()
		b.procSeq++
		seq := b.procSeq
		b.mu.Unlock()
		procID := fmt.Sprintf("proc:%d", seq)
		cwd := in.CWD
		if cwd == "" {
			cwd = defaultCWD
		}
		res := pluginsdk.ProcessSpawnResult{ProcID: procID, PID: 10000 + seq, ResolvedCWD: cwd}
		if in.TempDir {
			res.TempDir = "/tmp/plume-test-" + procID
		}
		return marshalCapData(res)
	case "write":
		var in struct {
			ProcID     string `json:"procId"`
			DataBase64 string `json:"dataBase64"`
		}
		if err := json.Unmarshal(req.Payload, &in); err != nil || in.ProcID == "" {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio write requires procId")
		}
		raw, err := base64.StdEncoding.DecodeString(in.DataBase64)
		if err != nil || len(raw) > pluginapi.MaxStdioChunkBytes {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid process.stdio write payload")
		}
		return marshalCapData(pluginsdk.ProcessWriteResult{BytesWritten: len(raw)})
	case "close_stdin":
		var in struct {
			ProcID string `json:"procId"`
		}
		if err := json.Unmarshal(req.Payload, &in); err != nil || in.ProcID == "" {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio close_stdin requires procId")
		}
		return marshalCapData(map[string]bool{"ok": true})
	case "kill":
		var in struct {
			ProcID string `json:"procId"`
			Force  bool   `json:"force"`
		}
		if err := json.Unmarshal(req.Payload, &in); err != nil || in.ProcID == "" {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "process.stdio kill requires procId")
		}
		return marshalCapData(pluginsdk.ProcessKillResult{OK: true, Exited: true, ExitCode: 0})
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unknown process.stdio action")
	}
}

func (b *fakeBackend) handleAppearance(req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch req.Action {
	case pluginapi.AppearanceActionGetState:
		return marshalCapData(b.appearance)
	case pluginapi.AppearanceActionListStaticSkins:
		return marshalCapData(pluginapi.AppearanceListStaticSkinsResponse{StaticSkins: b.appearance.StaticSkins})
	case pluginapi.AppearanceActionApplyOverride:
		var in pluginapi.AppearanceOverrideRequest
		if err := json.Unmarshal(req.Payload, &in); err != nil || in.Skin.ID == "" {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid apply_override payload")
		}
		cp := in.Skin
		b.appearance.Source = "runtime"
		b.appearance.Revision++
		b.appearance.ActiveSkin = &cp
		b.appearance.ResolvedDark = cp.Base == "dark"
		return marshalCapData(b.appearance)
	case pluginapi.AppearanceActionClearOverride:
		b.appearance.Source = "none"
		b.appearance.OwnerPluginID = ""
		b.appearance.ActiveSkin = nil
		b.appearance.Revision++
		return marshalCapData(b.appearance)
	case pluginapi.AppearanceActionSelectStaticSkin:
		var in pluginapi.AppearanceSelectStaticSkinRequest
		if err := json.Unmarshal(req.Payload, &in); err != nil || in.SkinID == "" {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid select_static_skin payload")
		}
		for _, sk := range b.appearance.StaticSkins {
			if sk.ID == in.SkinID {
				b.appearance.Source = "static"
				b.appearance.OwnerPluginID = sk.PluginID
				b.appearance.Revision++
				b.appearance.ActiveSkin = &pluginapi.AppearanceResolvedSkin{
					ID: sk.ID, Name: sk.Name, Base: sk.Base, Colors: sk.Colors,
					BackdropFrom: sk.BackdropFrom, BackdropTo: sk.BackdropTo,
					Motion: sk.Motion, Markdown: sk.Markdown,
				}
				b.appearance.ResolvedDark = sk.Base == "dark"
				return marshalCapData(b.appearance)
			}
		}
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "static skin not found")
	case pluginapi.AppearanceActionSetBackdrop:
		var in pluginapi.AppearanceBackdropRequest
		if err := json.Unmarshal(req.Payload, &in); err != nil {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid set_backdrop payload")
		}
		if in.Clear || in.Backdrop == nil {
			b.appearance.GlobalBackdrop = nil
		} else {
			cp := *in.Backdrop
			b.appearance.GlobalBackdrop = &cp
		}
		b.appearance.Revision++
		return marshalCapData(b.appearance)
	case pluginapi.AppearanceActionSetGrain:
		var in pluginapi.AppearanceGrainRequest
		if err := json.Unmarshal(req.Payload, &in); err != nil {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid set_grain payload")
		}
		b.appearance.Grain = in.Grain
		b.appearance.Revision++
		return marshalCapData(b.appearance)
	case pluginapi.AppearanceActionSetSystemTheme:
		var in pluginapi.AppearanceSystemThemeRequest
		if err := json.Unmarshal(req.Payload, &in); err != nil || in.GestureToken == "" {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "set_system_theme requires gestureToken")
		}
		b.appearance.ThemeSource = in.ThemeSource
		b.appearance.ResolvedDark = in.ThemeSource == "dark"
		b.appearance.Source = "none"
		b.appearance.ActiveSkin = nil
		b.appearance.Revision++
		return marshalCapData(b.appearance)
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unknown appearance action")
	}
}

func (b *fakeBackend) handleDocumentsExtract(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", pluginapi.DocumentsExtractActionExtract:
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported documents.extract action")
	}
	var in pluginapi.DocumentExtractRequest
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid documents.extract payload")
	}
	if err := in.Validate(); err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	b.mu.Lock()
	fn := b.documentsExtractFn
	b.mu.Unlock()
	if fn != nil {
		res, err := fn(ctx, in)
		if err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		return marshalCapData(res)
	}
	return marshalCapData(pluginapi.DocumentExtractResponse{Supported: true, Text: ""})
}

func (b *fakeBackend) handleUsageRead(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	b.mu.Lock()
	summaryFn := b.usageSummaryFn
	hourlyFn := b.usageHourlyFn
	b.mu.Unlock()
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", pluginapi.UsageReadActionSummary:
		var in pluginapi.UsageSummaryRequest
		if len(req.Payload) > 0 {
			if err := json.Unmarshal(req.Payload, &in); err != nil {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid usage.read summary payload")
			}
		}
		if err := in.Validate(); err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		if summaryFn != nil {
			res, err := summaryFn(ctx, in)
			if err != nil {
				return pluginapi.CapabilityResult{}, err
			}
			return marshalCapData(res)
		}
		return marshalCapData(pluginapi.UsageSummaryResponse{
			SessionID:  in.SessionID,
			FromMs:     in.FromMs,
			ToMs:       in.ToMs,
			ByModel:    []pluginapi.UsageModelBucket{},
			ByProvider: []pluginapi.UsageProviderBucket{},
		})
	case pluginapi.UsageReadActionHourly:
		var in pluginapi.UsageHourlyRequest
		if len(req.Payload) > 0 {
			if err := json.Unmarshal(req.Payload, &in); err != nil {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid usage.read hourly payload")
			}
		}
		if err := in.Validate(); err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		if hourlyFn != nil {
			res, err := hourlyFn(ctx, in)
			if err != nil {
				return pluginapi.CapabilityResult{}, err
			}
			return marshalCapData(res)
		}
		return marshalCapData(pluginapi.UsageHourlyResponse{
			FromMs:  in.FromMs,
			ToMs:    in.ToMs,
			Buckets: []pluginapi.UsageHourlyBucket{},
		})
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported usage.read action")
	}
}

func (b *fakeBackend) handleWebSearch(ctx context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", pluginapi.WebSearchActionSearch:
	default:
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unsupported web.search action")
	}
	var in pluginapi.WebSearchRequest
	if err := json.Unmarshal(req.Payload, &in); err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid web.search payload")
	}
	if err := in.Validate(); err != nil {
		return pluginapi.CapabilityResult{}, err
	}
	b.mu.Lock()
	fn := b.webSearchFn
	b.mu.Unlock()
	if fn != nil {
		res, err := fn(ctx, in)
		if err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		return marshalCapData(res)
	}
	return marshalCapData(pluginapi.WebSearchResponse{
		Query:   strings.TrimSpace(in.Query),
		Sources: []pluginapi.WebSearchSource{},
	})
}
