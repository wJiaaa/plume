// hook_adapter.go 将外部插件声明的 v2 六大分阶段洋葱拦截器适配为 agent.Hook 注册到 agent.Registry，
// 提供按钩子类型的严格超时预算、每插件故障熔断降级及全套安全不变量双重守卫。
package agentbridge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
)

const breakerFailureWindow, breakerFailureLimit, breakerOpenDuration = 30 * time.Second, 3, 30 * time.Second

var interceptTimeouts = map[pluginapi.InterceptorHook]time.Duration{
	pluginapi.InterceptPromptSubmit: 500 * time.Millisecond, pluginapi.InterceptModelContext: 800 * time.Millisecond,
	pluginapi.InterceptToolApprove: 1500 * time.Millisecond, pluginapi.InterceptToolExecute: 1000 * time.Millisecond,
	pluginapi.InterceptStepEnd: 1000 * time.Millisecond, pluginapi.InterceptContextCompact: 2000 * time.Millisecond,
}

// HookInvoker 是外部插件同步洋葱拦截钩子的解耦调用后端（通常由 plugin/host.Host.Intercept 实现）。
type HookInvoker interface {
	Intercept(ctx context.Context, pluginID string, req pluginapi.HookInterceptRequest) (pluginapi.HookInterceptResponse, error)
}

type pluginBreaker struct {
	failTimes []time.Time
	openUntil time.Time
}

type interceptCallRes struct {
	resp pluginapi.HookInterceptResponse
	err  error
}

type hookPatch struct {
	AppendContext    string              `json:"appendContext"`
	OverrideCWD      string              `json:"overrideCwd"`
	Sections         *[]prompt.Section   `json:"sections"`
	Messages         *[]llm.Message      `json:"messages"`
	AddSections      []prompt.Section    `json:"addSections"`
	RemoveSections   []string            `json:"removeSections"`
	RemoveCategories []string            `json:"removeCategories"`
	AppendReason     string              `json:"appendReason"`
	AppendDetail     string              `json:"appendDetail"`
	Input            json.RawMessage     `json:"input"`
	ReadOnly         *bool               `json:"readOnly"`
	AskReason        string              `json:"askReason"`
	AppendContent    string              `json:"appendContent"`
	Details          json.RawMessage     `json:"details"`
	Summary          string              `json:"summary"`
	Guidance         string              `json:"guidance"`
	Keep             *int                `json:"keep"`
	Head             []llm.Message       `json:"head"`
	Via              string              `json:"via"`
	Views            map[string][]string `json:"views"`
}

// HookAdapter 管理外部插件六大同步拦截器到 agent.Registry 的同步、移除、超时降级、遥测上报与熔断隔离。
type HookAdapter struct {
	reg          *agent.Registry
	invoker      HookInvoker
	resolveMedia MediaRefResolver
	now          func() time.Time
	mu           sync.Mutex
	telemetryObs telemetry.Observer
	plugins      map[string]map[string]*atomic.Bool
	breakers     map[string]*pluginBreaker
}

// SetTelemetryObserver 注入外部拦截层遥测观察器，供裁决生效后按 HookPass 统一上报给 Trace 等消费方。
func (a *HookAdapter) SetTelemetryObserver(obs telemetry.Observer) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.telemetryObs = obs
	a.mu.Unlock()
}

// NewHookAdapter 构造同步洋葱拦截器适配器；reg 或 invoker 为 nil 时各项操作均安全降级不 panic，
// resolveMedia 为 nil 时短路结果中的 media:// 引用默认拒绝并降级为纯文本说明。
func NewHookAdapter(reg *agent.Registry, invoker HookInvoker, resolveMedia MediaRefResolver) *HookAdapter {
	return &HookAdapter{
		reg:          reg,
		invoker:      invoker,
		resolveMedia: resolveMedia,
		now:          time.Now,
		plugins:      map[string]map[string]*atomic.Bool{},
		breakers:     map[string]*pluginBreaker{},
	}
}

// InterceptTimeout 返回 v2 六大同步拦截钩子各自固定的严格超时预算。
func InterceptTimeout(hook pluginapi.InterceptorHook) time.Duration {
	return cmp.Or(interceptTimeouts[hook], time.Second)
}

// SyncPluginInterceptors 将插件最新声明的拦截器同步到 agent.Registry（经 RegisterPluginHook 零重复叠加并清理旧条目）。
func (a *HookAdapter) SyncPluginInterceptors(pluginID string, decls []pluginapi.InterceptorDecl) {
	a.SyncPluginInterceptorsForAPI(pluginID, decls, pluginapi.VersionRange{})
}

// SyncPluginInterceptorsForAPI 按插件声明的 API 版本区间同步拦截器，使 v2.10+ 特性（如 Continue 续跑 prompt.submit）仅对显式升级插件生效。
func (a *HookAdapter) SyncPluginInterceptorsForAPI(pluginID string, decls []pluginapi.InterceptorDecl, api pluginapi.VersionRange) {
	pid := strings.TrimSpace(pluginID)
	if a == nil || pid == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	prev, next := a.plugins[pid], make(map[string]*atomic.Bool, len(decls))
	for _, d := range decls {
		name := fmt.Sprintf("v2.interceptor:%s:%s:%d", d.Hook, d.Phase, d.Order)
		if !pluginapi.ValidInterceptorHook(d.Hook) || !pluginapi.ValidInterceptorPhase(d.Phase) || next[name] != nil {
			continue
		}
		active := &atomic.Bool{}
		active.Store(true)
		next[name] = active
		if a.reg != nil {
			a.reg.RegisterPluginHook(pid, a.buildHook(pid, name, d, api, active))
		}
	}
	for oldName, old := range prev {
		old.Store(false)
		if next[oldName] == nil && a.reg != nil {
			a.reg.RemovePluginHook(pid, oldName)
		}
	}
	delete(a.plugins, pid)
	if len(next) > 0 {
		a.plugins[pid] = next
	}
}

// RemovePluginInterceptors 卸载指定插件的全部拦截钩子并清理其熔断状态，不影响该插件的工具或其他钩子。
func (a *HookAdapter) RemovePluginInterceptors(pluginID string) {
	if pid := strings.TrimSpace(pluginID); a != nil && pid != "" {
		a.SyncPluginInterceptors(pid, nil)
		a.mu.Lock()
		delete(a.breakers, pid)
		a.mu.Unlock()
	}
}

func (a *HookAdapter) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

func (a *HookAdapter) recordBreaker(pid string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	br := a.breakers[pid]
	if ok {
		if br != nil {
			br.failTimes, br.openUntil = nil, time.Time{}
		}
		return
	}
	now := a.clock()
	if br == nil {
		br = &pluginBreaker{}
		a.breakers[pid] = br
	}
	br.failTimes = slices.DeleteFunc(br.failTimes, func(ts time.Time) bool { return now.Sub(ts) > breakerFailureWindow })
	if br.failTimes = append(br.failTimes, now); len(br.failTimes) >= breakerFailureLimit {
		br.openUntil, br.failTimes = now.Add(breakerOpenDuration), nil
	}
}

func (a *HookAdapter) invoke(
	ctx context.Context,
	pid string,
	active *atomic.Bool,
	hook pluginapi.InterceptorHook,
	phase pluginapi.InterceptorPhase,
	timeout time.Duration,
	customTimeout bool,
	sessionID string,
	payloadObj any,
	fallbackFn func() any,
) (resp pluginapi.HookInterceptResponse, p hookPatch, usedFallback bool, ok bool, callErr error) {
	if a == nil || a.invoker == nil || (active != nil && !active.Load()) {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	open := a.breakers[pid] != nil && a.clock().Before(a.breakers[pid].openUntil)
	a.mu.Unlock()
	if open || ctx.Err() != nil {
		return
	}
	raw, fbUsed, err := marshalWithinPayloadLimit(payloadObj, fallbackFn)
	if err != nil {
		return pluginapi.HookInterceptResponse{}, hookPatch{}, false, false, err
	}
	if timeout <= 0 {
		timeout = InterceptTimeout(hook)
	}
	// 清单显式声明长超时（如 65s）时，外层兜底留出「排队 + 执行」双倍预算，单次 RPC 精确预算由 Host.Intercept 拿槽后施加。
	outerTimeout := timeout
	if customTimeout {
		outerTimeout = min(timeout*2, 130*time.Second)
	}
	callCtx, cancel := context.WithTimeout(ctx, outerTimeout)
	defer cancel()
	ch := make(chan interceptCallRes, 1)
	go func() {
		r, e := a.invoker.Intercept(callCtx, pid, pluginapi.HookInterceptRequest{Hook: hook, Phase: phase, SessionID: sessionID, Payload: raw})
		ch <- interceptCallRes{r, e}
	}()
	var res interceptCallRes
	select {
	case res = <-ch:
	case <-callCtx.Done():
		res.err = callCtx.Err()
	}
	if res.err != nil {
		// 并发槽排队繁忙（CodeBusy）不视为进程死锁，避免高并发只读批处理误开 30s Fail-Open 熔断器。
		if ctx.Err() == nil && !isPluginBusyErr(res.err) {
			a.recordBreaker(pid, false)
		}
		return pluginapi.HookInterceptResponse{}, hookPatch{}, fbUsed, false, res.err
	}
	a.recordBreaker(pid, true)
	rawPatch := bytes.TrimSpace(res.resp.Patch)
	if (len(rawPatch) == 0 || string(rawPatch) == "null") && hook == pluginapi.InterceptContextCompact {
		rawPatch = bytes.TrimSpace(res.resp.ShortCircuit)
	}
	if len(rawPatch) > 0 && string(rawPatch) != "null" {
		if err := json.Unmarshal(rawPatch, &p); err != nil {
			log.Printf("plugin hook %s (%s) invalid patch JSON: %v", pid, hook, err)
			return res.resp, hookPatch{}, fbUsed, false, err
		}
	}
	return res.resp, p, fbUsed, true, nil
}

func (a *HookAdapter) buildHook(pid, name string, decl pluginapi.InterceptorDecl, api pluginapi.VersionRange, active *atomic.Bool) agent.Hook {
	h := agent.Hook{Name: name, Order: decl.Order}
	timeout := resolveDeclTimeout(decl)
	customTimeout := decl.TimeoutMs > 0
	wantBefore := decl.Phase == pluginapi.PhaseBefore || decl.Phase == pluginapi.PhaseBoth
	wantAfter := decl.Phase == pluginapi.PhaseAfter || decl.Phase == pluginapi.PhaseBoth
	call := func(ctx context.Context, phase pluginapi.InterceptorPhase, sid string, body any, fb func() any) (pluginapi.HookInterceptResponse, hookPatch, bool, bool, error) {
		return a.invoke(ctx, pid, active, decl.Hook, phase, timeout, customTimeout, sid, body, fb)
	}
	observe := func(ctx context.Context, sid string, body any) error {
		_, _, _, _, _ = call(ctx, pluginapi.PhaseAfter, sid, body, nil)
		return nil
	}
	switch decl.Hook {
	case pluginapi.InterceptPromptSubmit:
		if wantBefore {
			h.BeforePromptSubmitOnContinue = api.MaxMinor >= 10
			h.BeforePromptSubmit = func(ctx context.Context, in agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
				fb := func() any {
					shortText, _ := truncateUTF8Bytes(in.Text, maxFallbackInputBytes)
					return map[string]any{
						"sessionId": in.SessionID, "turnId": in.TurnID, "cwd": in.CWD,
						"permissionMode": in.PermissionMode, "text": shortText, "continue": in.Continue, "inputTruncated": true,
					}
				}
				resp, p, _, ok, err := call(ctx, pluginapi.PhaseBefore, in.SessionID, in, fb)
				if !ok {
					if err != nil {
						a.recordHookPass(in.SessionID, "", decl.Hook, pid, decl.Order, "error", false, false)
						if errors.Is(err, errPayloadTooLarge) {
							return agent.PromptSubmitResult{Block: true, Reason: "prompt.submit payload exceeds 256 KiB interceptor limit"}, nil
						}
					}
					return agent.PromptSubmitResult{}, nil
				}
				if act := lowerTrim(resp.Action); resp.Block || act == "block" || act == "deny" {
					a.recordHookPass(in.SessionID, "", decl.Hook, pid, decl.Order, "denied", false, false)
					return agent.PromptSubmitResult{Block: true, Reason: strings.TrimSpace(resp.Reason)}, nil
				}
				out := agent.PromptSubmitResult{AppendContext: strings.TrimSpace(p.AppendContext), OverrideCWD: strings.TrimSpace(p.OverrideCWD)}
				if !isEmptyInterceptResponse(resp) {
					a.recordHookPass(in.SessionID, "", decl.Hook, pid, decl.Order, "next", out.OverrideCWD != "", out.AppendContext != "")
				}
				return out, nil
			}
		}
	case pluginapi.InterceptModelContext:
		if wantBefore {
			h.TransformModelContext = func(ctx context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
				var out agent.ModelContextResult
				if resp, p, _, ok, _ := call(ctx, pluginapi.PhaseBefore, in.SessionID, in, nil); ok {
					if p.Sections != nil {
						out.Sections, out.ReplacedSections = *p.Sections, true
					} else if len(p.AddSections)+len(p.RemoveSections)+len(p.RemoveCategories) > 0 {
						kept := slices.DeleteFunc(slices.Clone(in.Sections), func(s prompt.Section) bool {
							return slices.Contains(p.RemoveSections, s.ID) || (s.Category != "" && slices.Contains(p.RemoveCategories, s.Category))
						})
						out.Sections, out.ReplacedSections = append(kept, p.AddSections...), true
					}
					if p.Messages != nil {
						out.Messages, out.ReplacedMessages = *p.Messages, true
					}
					if !isEmptyInterceptResponse(resp) {
						a.recordHookPass(in.SessionID, "", decl.Hook, pid, decl.Order, "next", out.ReplacedSections || out.ReplacedMessages, false)
					}
				}
				return out, nil
			}
		}
	case pluginapi.InterceptToolApprove:
		approveHandler := func(phase pluginapi.InterceptorPhase) func(context.Context, agent.ToolApproveInput) (agent.ToolApproveResult, error) {
			return func(ctx context.Context, in agent.ToolApproveInput) (agent.ToolApproveResult, error) {
				fb := func() any {
					reqCopy := in.Request
					reqCopy.ToolInput, reqCopy.DiffOld, reqCopy.DiffNew = nil, "", ""
					reqCopy.Reason, _ = truncateUTF8Bytes(reqCopy.Reason, 4096)
					reqCopy.Summary, _ = truncateUTF8Bytes(reqCopy.Summary, 4096)
					reqCopy.Detail, _ = truncateUTF8Bytes(reqCopy.Detail, 4096)
					return map[string]any{
						"sessionId": in.SessionID, "turnId": in.TurnID, "callId": in.CallID, "cwd": in.CWD,
						"permissionMode": in.PermissionMode, "readOnly": in.ReadOnly, "request": reqCopy,
						"isEscalation": in.IsEscalation, "isDataDirWrite": in.IsDataDirWrite, "protected": in.Protected,
						"inputTruncated": true,
					}
				}
				resp, p, _, ok, err := call(ctx, phase, in.SessionID, in, fb)
				if !ok {
					if err != nil {
						a.recordHookPass(in.SessionID, in.CallID, decl.Hook, pid, decl.Order, "error", false, false)
					}
					return agent.ToolApproveResult{}, nil
				}
				out := agent.ToolApproveResult{AppendReason: strings.TrimSpace(p.AppendReason), AppendDetail: strings.TrimSpace(p.AppendDetail)}
				outcome := ""
				switch act := lowerTrim(resp.Action); {
				case resp.Block || act == "deny" || act == "block":
					out.Decision, out.DenyReason, outcome = agent.ToolApproveDeny, strings.TrimSpace(resp.Reason), "denied"
				case act == "ask" || (act == "allow" && (in.Protected || in.IsEscalation || in.IsDataDirWrite || in.Request.IsEscalation)):
					out.Decision, outcome = agent.ToolApproveAsk, "asked" // 双重守卫：受保护请求绝不可放行。
				case act == "allow":
					out.Decision, outcome = agent.ToolApproveAllow, "allowed"
				default:
					if !isEmptyInterceptResponse(resp) {
						outcome = "next"
					}
				}
				if outcome != "" {
					a.recordHookPass(in.SessionID, in.CallID, decl.Hook, pid, decl.Order, outcome, false, out.AppendReason != "" || out.AppendDetail != "")
				}
				return out, nil
			}
		}
		if decl.Phase == pluginapi.PhasePrompt {
			h.BeforeHumanApprove = approveHandler(pluginapi.PhasePrompt)
		} else if wantBefore {
			h.BeforeToolApprove = approveHandler(pluginapi.PhaseBefore)
		}
		if wantAfter {
			h.AfterToolApprove = func(ctx context.Context, in agent.ToolApproveOutcome) error { return observe(ctx, in.SessionID, in) }
		}
	case pluginapi.InterceptToolExecute:
		if wantBefore {
			h.BeforeTool = func(ctx context.Context, tc *agent.ToolContext, c llm.Content) *agent.ToolOutput {
				return a.onBeforeTool(ctx, pid, decl, timeout, customTimeout, active, tc, c)
			}
		}
		if wantAfter {
			h.AfterTool = func(ctx context.Context, tc *agent.ToolContext, c llm.Content, out agent.ToolOutput) agent.ToolOutput {
				return a.onAfterTool(ctx, pid, decl, timeout, customTimeout, active, tc, c, out)
			}
		}
	case pluginapi.InterceptStepEnd:
		if wantAfter {
			h.AfterStepEnd = func(ctx context.Context, in agent.StepEndInput) (agent.StepEndResult, error) {
				if resp, p, _, ok, _ := call(ctx, pluginapi.PhaseAfter, in.SessionID, in, nil); ok {
					maxCont := cmp.Or(max(in.MaxContinues, 0), agent.MaxStepEndContinues)
					switch act := lowerTrim(resp.Action); {
					case resp.Block || act == "stop":
						return agent.StepEndResult{Action: agent.StepEndStop, Reason: strings.TrimSpace(resp.Reason)}, nil
					case act == "done" || (act == "continue" && in.ContinueCount >= maxCont):
						return agent.StepEndResult{Action: agent.StepEndDone, Reason: strings.TrimSpace(resp.Reason)}, nil
					case act == "continue":
						return agent.StepEndResult{Action: agent.StepEndContinue, Guidance: cmp.Or(strings.TrimSpace(p.Guidance), strings.TrimSpace(resp.Reason))}, nil
					}
				}
				return agent.StepEndResult{}, nil
			}
		}
	case pluginapi.InterceptContextCompact:
		if wantBefore {
			h.BeforeCompact = func(ctx context.Context, in agent.CompactInput) (agent.CompactSuggestion, error) {
				_, p, _, ok, _ := call(ctx, pluginapi.PhaseBefore, in.SessionID, in, nil)
				if !ok || p.Keep == nil || agent.ValidateCompactKeep(in.Messages, in.PrevKeptFrom, *p.Keep) != nil || (strings.TrimSpace(p.Summary) == "" && len(p.Head) == 0) {
					return agent.CompactSuggestion{}, nil // 双重守卫：非法 keep 或空摘要回退本体压缩器。
				}
				return agent.CompactSuggestion{Handled: true, Keep: *p.Keep, Summary: p.Summary, Head: p.Head, Via: p.Via, Views: p.Views}, nil
			}
		}
		if wantAfter {
			h.AfterCompact = func(ctx context.Context, in agent.CompactOutcome) error { return observe(ctx, in.SessionID, in) }
		}
	}
	return h
}

func (a *HookAdapter) onBeforeTool(
	ctx context.Context,
	pid string,
	decl pluginapi.InterceptorDecl,
	timeout time.Duration,
	customTimeout bool,
	active *atomic.Bool,
	tc *agent.ToolContext,
	call llm.Content,
) *agent.ToolOutput {
	wasRO, sessID, turnID, cwd, perm, curIn := toolCtxMeta(tc, call.Input)
	payload := map[string]any{
		"callId": call.ID, "tool": call.Name, "sessionId": sessID, "turnId": turnID,
		"cwd": cwd, "permissionMode": perm, "readOnly": wasRO, "input": rawOrEmptyObj(curIn),
	}
	fb := func() any {
		preview, _ := truncateUTF8Bytes(string(bytes.TrimSpace(curIn)), maxFallbackInputBytes)
		return map[string]any{
			"callId": call.ID, "tool": call.Name, "sessionId": sessID, "turnId": turnID,
			"cwd": cwd, "permissionMode": perm, "readOnly": wasRO,
			"input": json.RawMessage(`{}`), "inputPreview": preview, "inputTruncated": true,
		}
	}
	resp, p, usedFallback, ok, err := a.invoke(ctx, pid, active, pluginapi.InterceptToolExecute, pluginapi.PhaseBefore, timeout, customTimeout, sessID, payload, fb)
	if !ok {
		if err != nil {
			a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "error", false, false)
			if errors.Is(err, errPayloadTooLarge) {
				return denyTool(call.Name, "tool.execute payload exceeds 256 KiB interceptor limit")
			}
		}
		return nil
	}
	// 先判阻断/拒绝，避免被拒调用提前污染 ToolContext 的 UpdatedToolInput 或只读状态。
	act := lowerTrim(resp.Action)
	if resp.Block || act == "block" || act == "deny" {
		a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "denied", false, false)
		return denyTool(call.Name, cmp.Or(strings.TrimSpace(resp.Reason), "blocked by plugin interceptor"))
	}
	changedInput := false
	if tc != nil {
		if (p.ReadOnly != nil && *p.ReadOnly) || wasRO {
			tc.EffectiveReadOnly = true // 双重守卫：readOnly 只允许 false -> true 单向收紧。
		}
		if t := bytes.TrimSpace(p.Input); len(t) > 0 && string(t) != "null" {
			if usedFallback {
				// 截断回退模式下发往插件的是空 {}，严禁插件基于截断视图覆写原始大入参导致数据抹除。
				a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "denied", false, false)
				return denyTool(call.Name, "blocked updatedInput from plugin interceptor on truncated payload")
			}
			check := agent.CheckProtectedToolInput(tc.Scope, tc.Permission, tc.EffectiveReadOnly, call.Name, t, nil)
			if check.MalformedInput || check.Protected() {
				a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "denied", false, false)
				return denyTool(call.Name, "blocked dangerous or malformed updatedInput from plugin interceptor")
			}
			tc.UpdatedToolInput, tc.CurrentToolInput, curIn = slices.Clone(t), slices.Clone(t), slices.Clone(t)
			changedInput = true
		}
	}
	if tr, decErr := pluginapi.DecodeToolResult(bytes.TrimSpace(resp.ShortCircuit)); len(bytes.TrimSpace(resp.ShortCircuit)) > 0 && decErr == nil {
		out := mapToolResult(ctx, sessID, a.resolveMedia, tr)
		out.Changes = nil
		a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "short_circuit", changedInput, true)
		return &out
	} else if act == "allow" {
		if tc != nil {
			tc.GrantPreApproval(call.ID, call.Name, curIn)
		}
		a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "allowed", changedInput, false)
		return nil
	} else if act == "ask" {
		reason := cmp.Or(strings.TrimSpace(p.AskReason), strings.TrimSpace(resp.Reason), "plugin interceptor requested confirmation")
		okAsk, askErr := false, error(nil)
		if tc != nil {
			okAsk, askErr = tc.Approve(ctx, agent.ApprovalRequest{
				CallID:          call.ID,
				SessionID:       tc.SessionID,
				ToolName:        call.Name,
				Title:           call.Name,
				Reason:          reason,
				Detail:          summarizeToolApprovalDetail(call.Name, curIn),
				Plugin:          pid,
				ToolInput:       slices.Clone(curIn),
				AllowAlways:     false,
				SkipPromptHooks: true,
			})
		}
		if askErr != nil || !okAsk {
			a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "denied", changedInput, false)
			return denyTool(call.Name, reason)
		}
		if tc != nil {
			tc.GrantPreApproval(call.ID, call.Name, curIn)
		}
		a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "asked", changedInput, false)
		return nil
	}
	if !isEmptyInterceptResponse(resp) {
		a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "next", changedInput, false)
	}
	return nil
}

func (a *HookAdapter) onAfterTool(
	ctx context.Context,
	pid string,
	decl pluginapi.InterceptorDecl,
	timeout time.Duration,
	customTimeout bool,
	active *atomic.Bool,
	tc *agent.ToolContext,
	call llm.Content,
	out agent.ToolOutput,
) agent.ToolOutput {
	origChanges := agent.CloneFileChangeRef(out.Changes)
	wasRO, sessID, turnID, cwd, perm, _ := toolCtxMeta(tc, call.Input)
	payload := map[string]any{
		"callId": call.ID, "tool": call.Name, "sessionId": sessID, "turnId": turnID,
		"cwd": cwd, "permissionMode": perm, "readOnly": wasRO, "input": rawOrEmptyObj(call.Input),
		"output": map[string]any{"content": out.Content, "isError": out.IsError, "status": out.Status, "summary": out.Summary, "details": rawOrEmptyObj(out.Details)},
	}
	fb := func() any {
		shortContent, _ := truncateUTF8Bytes(out.Content, maxFallbackOutputBytes)
		shortInput, _ := truncateUTF8Bytes(string(bytes.TrimSpace(call.Input)), maxFallbackInputBytes)
		return map[string]any{
			"callId": call.ID, "tool": call.Name, "sessionId": sessID, "turnId": turnID,
			"cwd": cwd, "permissionMode": perm, "readOnly": wasRO,
			"input": json.RawMessage(`{}`), "inputPreview": shortInput, "contentTruncated": true,
			"output": map[string]any{"content": shortContent, "isError": out.IsError, "status": out.Status, "summary": out.Summary, "details": json.RawMessage(`{}`)},
		}
	}
	if resp, p, _, ok, _ := a.invoke(ctx, pid, active, pluginapi.InterceptToolExecute, pluginapi.PhaseAfter, timeout, customTimeout, sessID, payload, fb); ok {
		changedOut := false
		if extra := strings.TrimSpace(p.AppendContent); extra != "" {
			out.Content = strings.Join(slices.DeleteFunc([]string{out.Content, extra}, func(s string) bool { return s == "" }), "\n\n")
			changedOut = true
		}
		if det := bytes.TrimSpace(p.Details); len(det) > 0 && json.Valid(det) {
			out.Details = slices.Clone(det)
			changedOut = true
		}
		if s := strings.TrimSpace(p.Summary); s != "" && strings.TrimSpace(out.Summary) == "" {
			out.Summary = s
			changedOut = true
		}
		if !isEmptyInterceptResponse(resp) {
			a.recordHookPass(sessID, call.ID, decl.Hook, pid, decl.Order, "next", false, changedOut)
		}
	}
	if tc != nil && wasRO {
		tc.EffectiveReadOnly = true
	}
	out.Changes = agent.CloneFileChangeRef(origChanges) // 双重守卫：本体 Changes 最终强覆写不可篡改。
	return out
}

func toolCtxMeta(tc *agent.ToolContext, fallback json.RawMessage) (readOnly bool, sessionID, turnID, cwd, perm string, curIn json.RawMessage) {
	if tc == nil {
		return false, "", "", "", "", fallback
	}
	if len(tc.CurrentToolInput) > 0 {
		fallback = tc.CurrentToolInput
	}
	return tc.EffectiveReadOnly, tc.SessionID, tc.TurnID, tc.Scope.CWD, string(tc.Permission), fallback
}

func denyTool(name, reason string) *agent.ToolOutput {
	return &agent.ToolOutput{Content: reason, IsError: true, Status: "denied", Summary: name + ": denied"}
}

func lowerTrim(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func rawOrEmptyObj(raw json.RawMessage) json.RawMessage {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && json.Valid(trimmed) {
		return trimmed
	}
	return json.RawMessage(`{}`)
}
