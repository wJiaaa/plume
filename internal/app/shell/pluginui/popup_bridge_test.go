package pluginui

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestPopupBridgeGestureValidationAndHostResult(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	const pid, sid = "com.demo.popup", "popup-a"
	inst, err := mgr.EnsureMounted(nil, SurfaceDescriptor{PluginID: pid, SurfaceID: sid, Slot: uischema.SlotPanel, Entry: "ui/index.html"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(kind, raw, tok string) (json.RawMessage, error) {
		return mgr.HandleBridgeCall(context.Background(), pid, sid, inst.Page(), BridgeRequest{
			Kind: kind, Value: json.RawMessage(raw), GestureToken: tok,
		})
	}
	issue := func() string {
		tok, err := mgr.IssueGestureToken(pid, sid, inst.Page(), "click")
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	type callResult struct {
		res json.RawMessage
		err error
	}
	callAsync := func(kind, raw, tok string) <-chan callResult {
		v0, out := mgr.UIVersion(), make(chan callResult, 1)
		go func() {
			res, err := call(kind, raw, tok)
			out <- callResult{res, err}
		}()
		deadline := time.Now().Add(2 * time.Second)
		for mgr.UIVersion() == v0 {
			if time.Now().After(deadline) {
				t.Fatal("弹窗请求未在 2s 内挂起")
			}
			time.Sleep(time.Millisecond)
		}
		return out
	}
	await := func(out <-chan callResult) callResult {
		select {
		case r := <-out:
			return r
		case <-time.After(2 * time.Second):
			t.Fatal("弹窗请求未在 2s 内返回")
			return callResult{}
		}
	}
	menu := `{"items":[{"id":"copy","label":"复制"}],"anchor":{"x":4,"y":8,"width":40,"height":20}}`

	// 1. 缺少宿主手势令牌直接拒绝。
	if _, err := call("popup.menu", menu, ""); popupErrCode(err) != pluginapi.CodePermissionDenied {
		t.Fatalf("无手势令牌应拒绝，实际 %v", err)
	}

	// 2. 参数非法、宿主未提供模型列表都先于令牌校验返回，令牌留给后续合法请求。
	tok := issue()
	if _, err := call("popup.menu", `{"items":[]}`, tok); popupErrCode(err) != pluginapi.CodeInvalidArgument {
		t.Fatalf("空菜单应返回 invalid_argument，实际 %v", err)
	}
	if _, err := call("popup.pickModel", `{}`, tok); popupErrCode(err) != pluginapi.CodeUnsupported {
		t.Fatalf("未配置 ModelOptionsFn 时 pickModel 应不可用，实际 %v", err)
	}

	// 3. 合法请求挂起到宿主收尾；令牌一次性，重放被拒。
	pending := callAsync("popup.menu", menu, tok)
	mgr.popups.Dismiss(sid)
	if r := await(pending); r.err != nil || string(r.res) != "null" {
		t.Fatalf("关闭菜单应回传 null，实际 %s, %v", r.res, r.err)
	}
	if _, err := call("popup.confirm", `{"title":"删除？"}`, tok); popupErrCode(err) != pluginapi.CodePermissionDenied {
		t.Fatalf("已消费的令牌重放应被拒绝，实际 %v", err)
	}

	// 4. 管理器关闭时挂起的确认框以 false 返回，桥接协程不会永久等待。
	pending = callAsync("popup.confirm", `{"title":"删除？","tone":"danger"}`, issue())
	mgr.Close()
	if r := await(pending); r.err != nil || string(r.res) != "false" {
		t.Fatalf("管理器关闭后确认框应回传 false，实际 %s, %v", r.res, r.err)
	}
}

func popupErrCode(err error) pluginapi.Code {
	var apiErr *pluginapi.Error
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return ""
}
