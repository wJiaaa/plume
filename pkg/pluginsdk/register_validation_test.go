// register_validation_test.go 回归验证 Server.OnService 与 Server.OnResource 经统一校验规则拦截非法服务名与保留协议名。
package pluginsdk_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func TestServerOnServiceAndOnResourceValidationBoundaries(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.reg", Version: "1.0.0"})
	noopSvc := func(context.Context, pluginapi.ServiceCallRequest, *pluginsdk.Host) (pluginapi.ServiceCallResponse, error) {
		return pluginapi.ServiceCallResponse{}, nil
	}
	noopRes := pluginsdk.ResourceHandlers{
		List: func(context.Context, pluginapi.ResourceListRequest, *pluginsdk.Host) ([]pluginapi.ResourceEntry, error) {
			return nil, nil
		},
	}

	// 1. 合法服务名边界（长度 1、64、多段与连字符/下划线）。
	for _, name := range []string{"a", "idx.search", "svc_1-beta", "a" + strings.Repeat("x", 63)} {
		if err := srv.OnService(name, noopSvc); err != nil {
			t.Fatalf("OnService(%q) unexpected error: %v", name, err)
		}
	}

	// 2. 非法服务名（长度 0、65、首尾点/连字符、双点、大写）均返回 CodeInvalidArgument。
	for _, bad := range []string{"", "a" + strings.Repeat("x", 64), ".svc", "-svc", "svc.", "svc-", "svc..bad", "BadSvc"} {
		err := srv.OnService(bad, noopSvc)
		var apiErr *pluginapi.Error
		if !errors.As(err, &apiErr) || apiErr.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("OnService(%q) err = %v, want CodeInvalidArgument", bad, err)
		}
	}

	// 3. 合法自定义协议名（长度 2、32、含 +.- 字符）。
	for _, scheme := range []string{"kb", "my+doc-1.v2", "a" + strings.Repeat("z", 31)} {
		if err := srv.OnResource(scheme, noopRes); err != nil {
			t.Fatalf("OnResource(%q) unexpected error: %v", scheme, err)
		}
	}

	// 4. 非法与全部 13 个保留协议名均被拒绝并返回 CodeInvalidArgument。
	badSchemes := []string{
		"", "a", "a" + strings.Repeat("z", 32), "1bad", "MyScheme", "bad_scheme",
		"http", "https", "file", "data", "blob", "javascript", "ws", "wss",
		"plume", "plume-plugin-ui", "media", "artifact", "scratch",
	}
	for _, bad := range badSchemes {
		err := srv.OnResource(bad, noopRes)
		var apiErr *pluginapi.Error
		if !errors.As(err, &apiErr) || apiErr.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("OnResource(%q) err = %v, want CodeInvalidArgument", bad, err)
		}
	}
}

func TestServerOnInterceptPhaseMatrixAndOverlap(t *testing.T) {
	noop := func(context.Context, pluginapi.HookInterceptRequest, *pluginsdk.Host) (pluginapi.HookInterceptResponse, error) {
		return pluginapi.HookInterceptResponse{}, nil
	}

	// 1. 合法非重叠注册全覆盖（含同一插件同时注册 tool.approve before + prompt）。
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.icmatrix", Version: "1.0.0"})
	validPairs := []struct {
		hook  pluginapi.InterceptorHook
		phase pluginapi.InterceptorPhase
	}{
		{pluginapi.InterceptPromptSubmit, pluginapi.PhaseBefore},
		{pluginapi.InterceptModelContext, pluginapi.PhaseBefore},
		{pluginapi.InterceptContextCompact, pluginapi.PhaseBefore},
		{pluginapi.InterceptToolApprove, pluginapi.PhaseBefore},
		{pluginapi.InterceptToolApprove, pluginapi.PhasePrompt},
		{pluginapi.InterceptToolExecute, pluginapi.PhaseAfter},
		{pluginapi.InterceptStepEnd, pluginapi.PhaseAfter},
	}
	for _, tc := range validPairs {
		if err := srv.OnIntercept(tc.hook, tc.phase, noop); err != nil {
			t.Fatalf("OnIntercept(%s, %s) unexpected error: %v", tc.hook, tc.phase, err)
		}
	}

	// 2. 原子性：已有 tool.execute(after) 时，注册 PhaseBoth 必须失败且不得污染 PhaseBefore。
	if err := srv.OnIntercept(pluginapi.InterceptToolExecute, pluginapi.PhaseBoth, noop); err == nil {
		t.Fatal("OnIntercept(tool.execute, both) overlapping after must fail")
	}
	if err := srv.OnIntercept(pluginapi.InterceptToolExecute, pluginapi.PhaseBefore, noop); err != nil {
		t.Fatalf("failed PhaseBoth must not pollute PhaseBefore: %v", err)
	}

	// 3. 重复具体阶段及全部非法 (hook, phase) 组合均返回 CodeInvalidArgument。
	badPairs := []struct {
		hook  pluginapi.InterceptorHook
		phase pluginapi.InterceptorPhase
	}{
		{pluginapi.InterceptToolApprove, pluginapi.PhaseBefore},
		{pluginapi.InterceptToolApprove, pluginapi.PhasePrompt},
		{pluginapi.InterceptToolApprove, pluginapi.PhaseAfter},
		{pluginapi.InterceptToolApprove, pluginapi.PhaseBoth},
		{pluginapi.InterceptContextCompact, pluginapi.PhaseAfter},
		{pluginapi.InterceptContextCompact, pluginapi.PhaseBoth},
		{pluginapi.InterceptPromptSubmit, pluginapi.PhaseAfter},
		{pluginapi.InterceptPromptSubmit, pluginapi.PhaseBoth},
		{pluginapi.InterceptModelContext, pluginapi.PhaseAfter},
		{pluginapi.InterceptModelContext, pluginapi.PhaseBoth},
		{pluginapi.InterceptStepEnd, pluginapi.PhaseBefore},
		{pluginapi.InterceptStepEnd, pluginapi.PhaseBoth},
		{pluginapi.InterceptToolExecute, pluginapi.PhasePrompt},
	}
	for _, tc := range badPairs {
		err := srv.OnIntercept(tc.hook, tc.phase, noop)
		var apiErr *pluginapi.Error
		if !errors.As(err, &apiErr) || apiErr.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("OnIntercept(%s, %s) err = %v, want CodeInvalidArgument", tc.hook, tc.phase, err)
		}
	}

	// 4. PhaseBoth 注册后再注册 PhaseBefore / PhaseAfter 必须被拒绝。
	srvBoth := pluginsdk.New(pluginapi.Identity{ID: "com.example.icboth", Version: "1.0.0"})
	if err := srvBoth.OnIntercept(pluginapi.InterceptToolExecute, pluginapi.PhaseBoth, noop); err != nil {
		t.Fatalf("OnIntercept(tool.execute, both) failed: %v", err)
	}
	for _, p := range []pluginapi.InterceptorPhase{pluginapi.PhaseBefore, pluginapi.PhaseAfter} {
		if err := srvBoth.OnIntercept(pluginapi.InterceptToolExecute, p, noop); err == nil {
			t.Fatalf("OnIntercept(tool.execute, %s) overlapping both must fail", p)
		}
	}
}
