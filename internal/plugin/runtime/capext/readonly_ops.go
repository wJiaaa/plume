// readonly_ops.go 实现文档文字层抽取（documents.extract）、无锁只读用量聚合（usage.read）
// 与受控网页搜索（web.search）三类零持久化双向同步的只读能力处理器。
package capext

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/infra/doctext"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/media"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	extDocExtractTimeout     = 30 * time.Second
	extUsageDefaultHourlyWin = 30 * 24 * time.Hour
)

func registerReadonlyExtHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	gw := &extGateway{r: r, deps: deps}
	registerAudited(r, deps, pluginapi.CapDocumentsExtract, gw.handleDocumentsExtract)
	registerAudited(r, deps, pluginapi.CapUsageRead, gw.handleUsageRead)
	registerAudited(r, deps, pluginapi.CapWebSearch, gw.handleWebSearch)
}

func (g *extGateway) handleDocumentsExtract(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != pluginapi.DocumentsExtractActionExtract {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown documents.extract action %q", req.Action))
	}
	var in pluginapi.DocumentExtractRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	extractCtx, cancel := withBoundedTimeout(ctx, extDocExtractTimeout)
	defer cancel()

	var (
		ext string
		res *doctext.Result
		err error
	)
	if ref := strings.TrimSpace(in.MediaRef); ref != "" {
		ext, res, err = g.extractDocumentFromMedia(extractCtx, req, ref)
	} else {
		ext, res, err = g.extractDocumentFromWorkspace(extractCtx, req, strings.TrimSpace(in.Path))
	}
	if err != nil {
		return nil, err
	}
	if res == nil || res.Unreadable != "" {
		return capimpl.MarshalJSON(pluginapi.DocumentExtractResponse{
			Supported: false,
			Ext:       ext,
		})
	}
	out := pluginapi.DocumentExtractResponse{
		Supported:  true,
		Ext:        ext,
		Text:       res.Text,
		Truncated:  res.Truncated,
		FullLength: res.FullLength,
		ImageOnly:  res.ImageOnly,
		PageCount:  res.PageCount,
	}
	if in.MaxChars > 0 && in.MaxChars < doctext.MaxChars {
		clipped, wasCut, _ := doctext.TruncateMaxChars(out.Text, in.MaxChars)
		out.Text = clipped
		if wasCut {
			out.Truncated = true
		}
	}
	return capimpl.MarshalJSON(out)
}

func (g *extGateway) extractDocumentFromMedia(ctx context.Context, req capgate.Request, mediaRef string) (string, *doctext.Result, error) {
	if g.deps.MediaOps == nil {
		return "", nil, pluginapi.NewError(pluginapi.CodeUnsupported, "media store is not configured")
	}
	sid := g.boundSessionID(req, "")
	if sid != "" && !capimpl.IsSafeID(sid) {
		return "", nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sessionId for documents.extract")
	}
	_, fileName, err := media.ValidateAuthorizedMediaRef(sid, mediaRef)
	if err != nil {
		return "", nil, err
	}
	ext := strings.ToLower(filepath.Ext(fileName))
	if !doctext.IsExtractableExt(ext) {
		return ext, nil, nil
	}
	_, data, err := g.deps.MediaOps.Read(ctx, sid, mediaRef)
	if err != nil {
		return "", nil, capimpl.MapErr(ctx, err)
	}
	res, err := runDocumentExtractWithContext(ctx, func() (*doctext.Result, error) {
		return doctext.ExtractBytes(fileName, data)
	})
	if err != nil {
		return "", nil, capimpl.MapErr(ctx, err)
	}
	return ext, res, nil
}

func (g *extGateway) extractDocumentFromWorkspace(ctx context.Context, req capgate.Request, rawPath string) (string, *doctext.Result, error) {
	scope, _ := g.resolveWorkspaceScope(ctx, req)
	abs, err := extValidateWorkspaceReadPath(scope, g.deps.DataDir, rawPath)
	if err != nil {
		return "", nil, err
	}
	ext := strings.ToLower(filepath.Ext(abs))
	if !doctext.IsExtractableExt(ext) {
		return ext, nil, nil
	}
	res, err := runDocumentExtractWithContext(ctx, func() (*doctext.Result, error) {
		return doctext.Extract(abs)
	})
	if err != nil {
		return "", nil, capimpl.MapErr(ctx, err)
	}
	return ext, res, nil
}

func extValidateWorkspaceReadPath(scope workspace.Scope, depsDataDir, rawPath string) (string, error) {
	if strings.TrimSpace(scope.CWD) == "" {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "active workspace boundary is required")
	}
	if _, escaped := workspace.CheckSymlinkWriteEscape(scope, rawPath); escaped {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "symlink escapes workspace boundary")
	}
	abs := workspace.ExpandAndAbs(scope.CWD, rawPath)
	if abs == "" {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid document path")
	}
	if err := RejectSymlinks(scope.CWD, rawPath, abs, scope.ExtraRoots...); err != nil {
		return "", err
	}
	if extTouchesDataDir(scope.DataDir, depsDataDir, abs) || workspace.IsSecretPath(abs) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "reading protected path is forbidden")
	}
	roots := append([]string{scope.CWD}, scope.ExtraRoots...)
	for _, root := range roots {
		if strings.TrimSpace(root) != "" && workspace.WithinOrIs(root, abs) {
			return abs, nil
		}
	}
	return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "path is outside workspace boundary")
}

func runDocumentExtractWithContext(ctx context.Context, fn func() (*doctext.Result, error)) (*doctext.Result, error) {
	type outcome struct {
		res *doctext.Result
		err error
	}
	// 使用容量为 1 的缓冲通道，避免 ctx 提前超时取消后工作协程写通道永久泄漏。
	ch := make(chan outcome, 1)
	go func() {
		r, err := fn()
		ch <- outcome{res: r, err: err}
	}()
	select {
	case out := <-ch:
		return out.res, out.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func withBoundedTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= limit {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, limit)
}

func (g *extGateway) handleUsageRead(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if g.deps.Store == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "usage store is not configured")
	}
	scope := capgate.CapabilityScope(req.Caller, pluginapi.CapUsageRead)
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", pluginapi.UsageReadActionSummary:
		return g.handleUsageSummary(ctx, req, scope)
	case pluginapi.UsageReadActionHourly:
		if scope == "owned" {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "usage.read hourly denied under owned scope")
		}
		return g.handleUsageHourly(ctx, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown usage.read action %q", req.Action))
	}
}

func (g *extGateway) handleUsageSummary(ctx context.Context, req capgate.Request, scope string) (json.RawMessage, error) {
	var in pluginapi.UsageSummaryRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	sid := strings.TrimSpace(in.SessionID)
	if scope == "owned" {
		if sid == "" {
			sid = strings.TrimSpace(req.SessionID)
		}
		if !capimpl.IsSafeID(sid) {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "usage.read under owned scope requires owned sessionId")
		}
		if err := requireOwnedSessionByStore(ctx, g.deps.Store, req.Caller, sid); err != nil {
			return nil, err
		}
	}
	var (
		recs []session.SpendRecord
		err  error
	)
	if sid != "" {
		recs, err = g.deps.Store.ListSpend(ctx, sid)
	} else {
		recs, err = g.deps.Store.QuerySpend(ctx, in.FromMs, in.ToMs)
	}
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	return capimpl.MarshalJSON(aggregateUsageRecords(sid, in.FromMs, in.ToMs, recs))
}

func aggregateUsageRecords(sid string, fromMs, toMs int64, recs []session.SpendRecord) pluginapi.UsageSummaryResponse {
	resp := pluginapi.UsageSummaryResponse{
		SessionID:  sid,
		FromMs:     fromMs,
		ToMs:       toMs,
		ByModel:    []pluginapi.UsageModelBucket{},
		ByProvider: []pluginapi.UsageProviderBucket{},
	}
	models := make(map[string]*pluginapi.UsageModelBucket)
	providers := make(map[string]*pluginapi.UsageProviderBucket)
	for _, r := range recs {
		if fromMs > 0 && r.Timestamp < fromMs {
			continue
		}
		if toMs > 0 && r.Timestamp > toMs {
			continue
		}
		resp.Entries++
		resp.TotalCost += r.Cost
		if !r.Priced {
			resp.UnpricedCount++
		}
		addTokens(&resp.Usage, r)

		prov := strings.TrimSpace(r.Provider)
		mod := strings.TrimSpace(r.Model)
		mKey := prov + "\x00" + mod
		mb := models[mKey]
		if mb == nil {
			mb = &pluginapi.UsageModelBucket{Provider: prov, Model: mod}
			models[mKey] = mb
		}
		mb.Entries++
		mb.TotalCost += r.Cost
		if !r.Priced {
			mb.UnpricedCount++
		}
		addTokens(&mb.Usage, r)

		if prov != "" {
			pb := providers[prov]
			if pb == nil {
				pb = &pluginapi.UsageProviderBucket{Provider: prov}
				providers[prov] = pb
			}
			pb.Entries++
			pb.TotalCost += r.Cost
			if !r.Priced {
				pb.UnpricedCount++
			}
			addTokens(&pb.Usage, r)
		}
	}
	for _, mb := range models {
		resp.ByModel = append(resp.ByModel, *mb)
	}
	slices.SortFunc(resp.ByModel, func(a, b pluginapi.UsageModelBucket) int {
		if c := cmp.Compare(b.TotalCost, a.TotalCost); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Provider, b.Provider); c != 0 {
			return c
		}
		return cmp.Compare(a.Model, b.Model)
	})
	for _, pb := range providers {
		resp.ByProvider = append(resp.ByProvider, *pb)
	}
	slices.SortFunc(resp.ByProvider, func(a, b pluginapi.UsageProviderBucket) int {
		if c := cmp.Compare(b.TotalCost, a.TotalCost); c != 0 {
			return c
		}
		return cmp.Compare(a.Provider, b.Provider)
	})
	return resp
}

func addTokens(dst *pluginapi.UsageTokens, r session.SpendRecord) {
	dst.Input += r.Input
	dst.Output += r.Output
	dst.CacheRead += r.CacheRead
	dst.CacheWrite += r.CacheWrite
}

func (g *extGateway) handleUsageHourly(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	var in pluginapi.UsageHourlyRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	fromMs, toMs := in.FromMs, in.ToMs
	nowMs := time.Now().UnixMilli()
	switch {
	case fromMs == 0 && toMs == 0:
		// 未指定时间区间时默认取最近 30 天，避免历史账本长期累积后无界扫表。
		fromMs = nowMs - extUsageDefaultHourlyWin.Milliseconds()
	case fromMs > 0 && toMs == 0:
		// 半开放上界查询须受 366 天最大跨度约束，封堵 (1, 0) 全表扫描同时放行合法近窗查询。
		if nowMs-fromMs > pluginapi.MaxUsageHourlySpanMs {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "usage.read hourly span exceeds 366 days limit")
		}
	case fromMs == 0 && toMs > 0:
		// 仅指定上界等价于 [0, toMs]，同样受最大跨度约束以封堵 (0, 9e15) 全表扫描。
		if toMs > pluginapi.MaxUsageHourlySpanMs {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "usage.read hourly span exceeds 366 days limit")
		}
	}
	rows, err := g.deps.Store.UsageHourly(ctx, fromMs, toMs)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	buckets := make([]pluginapi.UsageHourlyBucket, 0, len(rows))
	for _, r := range rows {
		buckets = append(buckets, pluginapi.UsageHourlyBucket{
			HourStartMs: r.HourStartMs,
			Entries:     r.Entries,
			TotalCost:   r.TotalCost,
			Usage: pluginapi.UsageTokens{
				Input:      r.Usage.Input,
				Output:     r.Usage.Output,
				CacheRead:  r.Usage.CacheRead,
				CacheWrite: r.Usage.CacheWrite,
			},
		})
	}
	return capimpl.MarshalJSON(pluginapi.UsageHourlyResponse{
		FromMs:  fromMs,
		ToMs:    toMs,
		Buckets: buckets,
	})
}

func (g *extGateway) handleWebSearch(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" && a != pluginapi.WebSearchActionSearch {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown web.search action %q", req.Action))
	}
	var in pluginapi.WebSearchRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if g.deps.WebSearchOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "web.search capability is not configured")
	}
	res, err := g.deps.WebSearchOps.Search(ctx, in)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	if res.Sources == nil {
		res.Sources = []pluginapi.WebSearchSource{}
	}
	return capimpl.MarshalJSON(res)
}
