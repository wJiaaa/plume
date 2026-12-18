package nativeslots

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/ui/tokens/theme"
)

func TestParseWebPopupNormalizesAndRejects(t *testing.T) {
	menu, err := ParseWebPopup("popup.menu", json.RawMessage(`{
		"label":" 更多 ","anchor":{"x":-1e9,"y":12,"width":-4,"height":20},
		"items":[{"id":" copy ","label":" 复制 ","icon":"copy","hint":"⌘C"},{"type":"separator"},{"id":"del","label":"删除","danger":true}]
	}`))
	if err != nil {
		t.Fatalf("合法菜单应通过校验: %v", err)
	}
	if menu.Label != "更多" || len(menu.Items) != 3 || menu.Items[0].ID != "copy" || menu.Items[0].Label != "复制" {
		t.Fatalf("菜单文案应去首尾空白并保留分隔线: %+v", menu)
	}
	if menu.Items[1].Type != "separator" || !menu.Items[2].Danger {
		t.Fatalf("分隔线与危险项应原样保留: %+v", menu.Items)
	}
	if menu.Anchor != (WebPopupAnchor{X: -maxWebPopupCoord, Y: 12, Width: 0, Height: 20}) {
		t.Fatalf("锚点坐标应钳到合理范围: %+v", menu.Anchor)
	}

	confirm, err := ParseWebPopup("popup.confirm", json.RawMessage(`{"message":"删除后无法恢复","tone":"danger"}`))
	if err != nil || confirm.Title != "删除后无法恢复" || confirm.Message != "" || confirm.Tone != "danger" {
		t.Fatalf("只给正文时应提为标题: %+v, %v", confirm, err)
	}
	if pick, err := ParseWebPopup("popup.pickModel", json.RawMessage(`{"current":" openai/gpt-5 "}`)); err != nil || pick.Current != "openai/gpt-5" {
		t.Fatalf("pickModel 应去空白后通过: %+v, %v", pick, err)
	}

	tooMany := `{"items":[` + strings.TrimSuffix(strings.Repeat(`{"id":"a","label":"A"},`, maxWebPopupItems+1), ",") + `]}`
	invalid := map[string]struct{ kind, raw string }{
		"非 JSON":    {"popup.menu", `{`},
		"空菜单":       {"popup.menu", `{"items":[]}`},
		"只有分隔线":     {"popup.menu", `{"items":[{"type":"separator"}]}`},
		"菜单项缺 id":   {"popup.menu", `{"items":[{"label":"A"}]}`},
		"菜单项过多":     {"popup.menu", tooMany},
		"菜单文案过长":    {"popup.menu", `{"items":[{"id":"a","label":"` + strings.Repeat("长", maxWebPopupLabel+1) + `"}]}`},
		"确认框缺文案":    {"popup.confirm", `{}`},
		"确认框未知语气":   {"popup.confirm", `{"title":"t","tone":"warning"}`},
		"默认项文案过长":   {"popup.pickModel", `{"defaultLabel":"` + strings.Repeat("长", maxWebPopupLabel+1) + `"}`},
		"弹窗无障碍名称过长": {"popup.menu", `{"label":"` + strings.Repeat("长", maxWebPopupLabel+1) + `","items":[{"id":"a","label":"A"}]}`},
	}
	for name, c := range invalid {
		if _, err := ParseWebPopup(c.kind, json.RawMessage(c.raw)); !isPluginErr(err, pluginapi.CodeInvalidArgument) {
			t.Errorf("%s: 应返回 invalid_argument，实际 %v", name, err)
		}
	}
	if _, err := ParseWebPopup("popup.prompt", nil); !isPluginErr(err, pluginapi.CodeUnsupported) {
		t.Fatalf("未知弹窗类型应返回 unsupported，实际 %v", err)
	}
}

func TestWebPopupsAwaitReplaceToggleCancelAndDismiss(t *testing.T) {
	h := NewWebPopups(nil)
	menuAt := func(x float32) WebPopupRequest {
		return WebPopupRequest{Kind: WebPopupMenu, Anchor: WebPopupAnchor{X: x, Y: 8, Width: 40, Height: 20}}
	}

	// 1. 同表面换锚点的新请求以 null 收尾旧弹窗，并成为新的挂起弹窗。
	first := startWebPopup(t, h, "surf", menuAt(10))
	second := startWebPopup(t, h, "surf", menuAt(90))
	expectWebPopupResult(t, first, "null")
	if _, req := h.active("surf"); req.Anchor.X != 90 {
		t.Fatalf("新请求应成为挂起弹窗，实际锚点 %+v", req.Anchor)
	}

	// 2. 同类同锚点的请求视为再次点击触发按钮：两边都以 null 收尾，不再重开。
	if res := h.Await(context.Background(), "surf", menuAt(90)); string(res) != "null" {
		t.Fatalf("再次点击触发按钮应直接返回 null，实际 %s", res)
	}
	expectWebPopupResult(t, second, "null")
	if id, _ := h.active("surf"); id != 0 {
		t.Fatal("再次点击后不应残留挂起弹窗")
	}

	// 3. 请求 ctx 结束（页面卸载）时返回空结果并清理挂起状态。
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan json.RawMessage, 1)
	go func() { out <- h.Await(ctx, "surf", WebPopupRequest{Kind: WebPopupConfirm}) }()
	waitWebPopupActive(t, h, "surf", 0)
	cancel()
	expectWebPopupResult(t, out, "false")
	if id, _ := h.active("surf"); id != 0 {
		t.Fatal("ctx 结束后不应残留挂起弹窗")
	}

	// 4. Dismiss 只影响目标表面；重复收尾被忽略。
	other := startWebPopup(t, h, "other", menuAt(1))
	h.Dismiss("surf")
	h.Dismiss("other")
	h.Dismiss("other")
	expectWebPopupResult(t, other, "null")

	var nilHost *WebPopups
	if res := nilHost.Await(context.Background(), "surf", WebPopupRequest{Kind: WebPopupConfirm}); string(res) != "false" {
		t.Fatalf("nil 宿主应直接返回空结果，实际 %s", res)
	}
}

func TestWebPopupsRenderMenuConfirmModelPickerAndCleanup(t *testing.T) {
	h := NewWebPopups(nil)
	models := func() []modelpicker.Option {
		return []modelpicker.Option{
			{ID: "openai/gpt-5", ModelID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
			{ID: "anthropic/claude-opus", ModelID: "claude-opus", Name: "Claude Opus", Provider: "Anthropic"},
		}
	}
	tester, rev, mounted := newWebPopupTester(h, "surf", models)
	show := func(req WebPopupRequest) <-chan json.RawMessage {
		out := startWebPopup(t, h, "surf", req)
		rev.Set(rev.Peek() + 1)
		tester.Frame()
		tester.Frame()
		return out
	}
	settle := func() {
		rev.Set(rev.Peek() + 1)
		tester.Frame()
		tester.Frame()
	}
	anchor := WebPopupAnchor{X: 40, Y: 30, Width: 60, Height: 24}

	// 1. 菜单：点选条目回传其 id。
	out := show(WebPopupRequest{Kind: WebPopupMenu, Anchor: anchor, Items: []WebPopupItem{
		{ID: "copy", Label: "复制链接"}, {Type: "separator"}, {ID: "remove", Label: "移除成员", Danger: true},
	}})
	if _, ok := tester.Find("复制链接"); !ok {
		t.Fatal("菜单应绘制条目文案")
	}
	if err := tester.Click("移除成员"); err != nil {
		t.Fatal(err)
	}
	expectWebPopupResult(t, out, `"remove"`)
	settle()
	if _, ok := tester.Find("复制链接"); ok {
		t.Fatal("选中后菜单应关闭")
	}

	// 2. 菜单：Esc 关闭回传 null（关闭结果推迟一轮事件后落定）。
	out = show(WebPopupRequest{Kind: WebPopupMenu, Anchor: anchor, Items: []WebPopupItem{{ID: "a", Label: "重命名"}}})
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	expectWebPopupResult(t, out, "null")
	settle()

	// 3. 确认框：默认按钮文案走多语，点确定回传 true。
	out = show(WebPopupRequest{Kind: WebPopupConfirm, Title: "删除这个 Agent？", Message: "删除后无法恢复。", Tone: "danger"})
	if _, ok := tester.Find("删除这个 Agent？"); !ok {
		t.Fatal("确认框应绘制标题")
	}
	if err := tester.Click("确定"); err != nil {
		t.Fatal(err)
	}
	expectWebPopupResult(t, out, "true")
	settle()

	// 4. 选模型：点选模型回传规范 ID 与展示信息，先关后选的回调顺序不会吞掉选中结果。
	out = show(WebPopupRequest{Kind: WebPopupPickModel, Anchor: anchor, Current: "openai/gpt-5"})
	if err := tester.Click("Claude Opus"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	var picked map[string]string
	if err := json.Unmarshal(waitWebPopupResult(t, out), &picked); err != nil {
		t.Fatal(err)
	}
	if picked["id"] != "anthropic/claude-opus" || picked["name"] != "Claude Opus" || picked["provider"] != "Anthropic" {
		t.Fatalf("选中模型结果不符: %+v", picked)
	}
	settle()

	// 5. 舞台卸载时挂起的弹窗以空结果收尾，网页一侧不会永久等待。
	out = show(WebPopupRequest{Kind: WebPopupConfirm, Title: "保存修改？"})
	mounted.Set(false)
	tester.Frame()
	expectWebPopupResult(t, out, "false")
}

func TestPickedModelResultFollowDefault(t *testing.T) {
	if got := string(pickedModelResult(" ", nil)); got != `{"id":""}` {
		t.Fatalf("跟随默认应回传空 id，实际 %s", got)
	}
}

func newWebPopupTester(h *WebPopups, surfaceID string, models func() []modelpicker.Option) (*ui.Tester, *ui.Signal[uint64], *ui.Signal[bool]) {
	pal := theme.Compute(false, s.Color{}, 50)
	pal.Reduced = true
	palSig := ui.NewSignal(pal)
	rev, mounted := ui.NewSignal(uint64(0)), ui.NewSignal(true)
	tester := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Show(mounted.Get, func() {
			ui.Box().Key("web-popup-stage").Style(s.Width(600), s.Height(400), s.Position(s.Relative)).Children(func() {
				h.Render(surfaceID, rev.Get, models)
			})
		})
	}, 900, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}, ReduceMotion: true})
	tester.SetLocale("zh-Hans")
	tester.Frame()
	return tester, rev, mounted
}

func startWebPopup(t *testing.T, h *WebPopups, surfaceID string, req WebPopupRequest) <-chan json.RawMessage {
	t.Helper()
	before, _ := h.active(surfaceID)
	out := make(chan json.RawMessage, 1)
	go func() { out <- h.Await(context.Background(), surfaceID, req) }()
	waitWebPopupActive(t, h, surfaceID, before)
	return out
}

func waitWebPopupActive(t *testing.T, h *WebPopups, surfaceID string, prev uint64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if id, _ := h.active(surfaceID); id != 0 && id != prev {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("弹窗未在 2s 内登记")
		}
		time.Sleep(time.Millisecond)
	}
}

func waitWebPopupResult(t *testing.T, out <-chan json.RawMessage) json.RawMessage {
	t.Helper()
	select {
	case res := <-out:
		return res
	case <-time.After(2 * time.Second):
		t.Fatal("弹窗结果未在 2s 内返回")
		return nil
	}
}

func expectWebPopupResult(t *testing.T, out <-chan json.RawMessage, want string) {
	t.Helper()
	if got := string(waitWebPopupResult(t, out)); got != want {
		t.Fatalf("弹窗结果应为 %s，实际 %s", want, got)
	}
}

func isPluginErr(err error, code pluginapi.Code) bool {
	var apiErr *pluginapi.Error
	return errors.As(err, &apiErr) && apiErr.Code == code
}
