// engines_wire_cancel_test.go 验证外部引擎传输层取消/超时错误经 Runtime 边界归一化后同时保留 context 哨兵与 *pluginapi.Error。
package pluginruntime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestNormalizeEngineTurnErr(t *testing.T) {
	// 1. CodeCancelled 必须同时匹配 context.Canceled 与 *pluginapi.Error{CodeCancelled}，且保留原始文案。
	cancelErr := pluginapi.NewError(pluginapi.CodeCancelled, "engine turn cancelled")
	got := normalizeEngineTurnErr(context.Background(), cancelErr)
	if !errors.Is(got, context.Canceled) {
		t.Fatalf("expected errors.Is(got, context.Canceled)=true, got %v", got)
	}
	var perr *pluginapi.Error
	if !errors.As(got, &perr) || perr.Code != pluginapi.CodeCancelled {
		t.Fatalf("expected pluginapi.CodeCancelled preserved, got %+v", perr)
	}
	if got.Error() != cancelErr.Error() {
		t.Fatalf("unexpected error string: got %q want %q", got.Error(), cancelErr.Error())
	}

	// 2. 调用方 ctx 已超时时，CodeDeadlineExceeded 必须匹配 context.DeadlineExceeded。
	dlCtx, dlCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer dlCancel()
	dlErr := pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "engine turn deadline exceeded")
	gotDL := normalizeEngineTurnErr(dlCtx, dlErr)
	if !errors.Is(gotDL, context.DeadlineExceeded) {
		t.Fatalf("expected errors.Is(gotDL, context.DeadlineExceeded)=true, got %v", gotDL)
	}
	if !errors.As(gotDL, &perr) || perr.Code != pluginapi.CodeDeadlineExceeded {
		t.Fatalf("expected pluginapi.CodeDeadlineExceeded preserved, got %+v", perr)
	}

	// 3. 调用方 ctx 未超时（如插件自身返回的上游超时错误）不得误判为调用方 DeadlineExceeded 或 Canceled。
	upstreamTimeoutErr := pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "upstream provider timed out")
	gotUpstream := normalizeEngineTurnErr(context.Background(), upstreamTimeoutErr)
	if errors.Is(gotUpstream, context.DeadlineExceeded) || errors.Is(gotUpstream, context.Canceled) {
		t.Fatalf("plugin upstream timeout must not wrap caller context sentinels, got %v", gotUpstream)
	}
}
