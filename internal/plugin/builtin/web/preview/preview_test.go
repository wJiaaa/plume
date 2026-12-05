// preview_test.go 覆盖 P9-02 回复内交互网页纯领域核心全部硬限额与回归校验：
// 16KB plume.state、12×12×12 plume.tweak、2000字+真点击+只读禁发 plume.send、
// 本地单 .html 校验、check:true 预检发布门禁、下轮人发消息自动注入 state 钩子、删会话级联清理及 32767px PNG 拼接。
package preview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
)

type fakeChecker struct {
	res CheckResult
	err error
}

func (f *fakeChecker) Check(_ context.Context, _ Snapshot) (CheckResult, error) {
	return f.res, f.err
}

func encodeSolidPNG(t *testing.T, w, h int, col color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestStateLimit16KBAndSessionCascadeDelete(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)

	snap, err := st.Upsert(Snapshot{
		SessionID:  "sess-1",
		Title:      "Calculator",
		SourceKind: SourceHTML,
		HTML:       "<h1>calc</h1>",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 合法 ≤16KB 状态应持久化并可跨重启恢复。
	okPayload := json.RawMessage(`{"count":42,"mode":"sci"}`)
	updated, err := st.UpdateState(snap.ID, okPayload, true)
	if err != nil || updated.StateVersion != 1 || !updated.DirtyForModel {
		t.Fatalf("expected state saved and dirty, updated=%+v err=%v", updated, err)
	}

	// 超过 16KB 必须拒绝。
	tooBig := json.RawMessage(fmt.Sprintf(`{"pad":%q}`, strings.Repeat("x", MaxStateBytes+10)))
	if _, err := st.UpdateState(snap.ID, tooBig, true); !errors.Is(err, ErrStateTooLarge) {
		t.Fatalf("expected ErrStateTooLarge, got %v", err)
	}

	// 非法 JSON 必须拒绝。
	if _, err := st.UpdateState(snap.ID, json.RawMessage(`{bad`), true); !errors.Is(err, ErrInvalidStateJSON) {
		t.Fatalf("expected ErrInvalidStateJSON, got %v", err)
	}

	// 重新打开 Store 验证磁盘持久恢复。
	reopened := NewStore(dir)
	got, ok := reopened.Get(snap.ID)
	if !ok || string(got.State) != `{"count":42,"mode":"sci"}` {
		t.Fatalf("expected persisted state restored, got=%+v ok=%v", got, ok)
	}

	// 删会话级联清理内存与磁盘文件。
	if err := reopened.DeleteSession("sess-1"); err != nil {
		t.Fatal(err)
	}
	if _, exists := reopened.Get(snap.ID); exists {
		t.Fatal("snapshot must be removed on DeleteSession")
	}
	if _, statErr := os.Stat(reopened.sessionFilePath("sess-1")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected persisted session file deleted, statErr=%v", statErr)
	}
}

func TestTweak12x12x12AndSend2000Rules(t *testing.T) {
	// 1. 刚好 12 组 × 12 控件 × 12 选项合法。
	var groups []TweakGroup
	for g := 0; g < MaxTweakGroups; g++ {
		var ctrls []TweakControl
		for c := 0; c < MaxTweakControls; c++ {
			var opts []TweakOption
			for o := 0; o < MaxTweakOptions; o++ {
				opts = append(opts, TweakOption{Label: fmt.Sprintf("O%d", o), Value: fmt.Sprintf("v%d", o)})
			}
			ctrls = append(ctrls, TweakControl{
				Key:     fmt.Sprintf("g%d_c%d", g, c),
				Label:   "Param",
				Type:    TweakSelect,
				Options: opts,
			})
		}
		groups = append(groups, TweakGroup{ID: fmt.Sprintf("g%d", g), Title: "G", Controls: ctrls})
	}
	if _, err := ValidateTweakSchema(TweakSchema{Groups: groups}); err != nil {
		t.Fatalf("exact 12x12x12 tweak schema should pass, got %v", err)
	}

	// 2. 超过 12 组 / 12 控件 / 12 选项全部拒绝。
	overGroups := append(append([]TweakGroup(nil), groups...), TweakGroup{ID: "g13"})
	if _, err := ValidateTweakSchema(TweakSchema{Groups: overGroups}); !errors.Is(err, ErrTweakLimitExceeded) {
		t.Fatalf("expected >12 groups rejected, got %v", err)
	}
	overCtrlGroup := TweakGroup{ID: "gx", Controls: append(append([]TweakControl(nil), groups[0].Controls...), TweakControl{Key: "extra", Type: TweakToggle})}
	if _, err := ValidateTweakSchema(TweakSchema{Groups: []TweakGroup{overCtrlGroup}}); !errors.Is(err, ErrTweakLimitExceeded) {
		t.Fatalf("expected >12 controls rejected, got %v", err)
	}
	overOptCtrl := TweakControl{Key: "sel", Type: TweakSelect, Options: make([]TweakOption, MaxTweakOptions+1)}
	if _, err := ValidateTweakSchema(TweakSchema{Groups: []TweakGroup{{ID: "go", Controls: []TweakControl{overOptCtrl}}}}); !errors.Is(err, ErrTweakLimitExceeded) {
		t.Fatalf("expected >12 options rejected, got %v", err)
	}

	// 3. plume.send：≤2000 字、真实手势、只读禁发。
	if _, err := ValidateSend(strings.Repeat("字", MaxSendChars), true, false); err != nil {
		t.Fatalf("2000 unicode chars should pass, got %v", err)
	}
	if _, err := ValidateSend(strings.Repeat("字", MaxSendChars+1), true, false); !errors.Is(err, ErrSendTooLong) {
		t.Fatalf("expected ErrSendTooLong, got %v", err)
	}
	if _, err := ValidateSend("hi", false, false); !errors.Is(err, ErrSendUntrusted) {
		t.Fatalf("expected ErrSendUntrusted without real gesture, got %v", err)
	}
	if _, err := ValidateSend("hi", true, true); !errors.Is(err, ErrSendReadOnly) {
		t.Fatalf("expected ErrSendReadOnly in read-only session, got %v", err)
	}
}

func TestPreviewToolCheckGateAndStateInjectHook(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)
	samplePNG := encodeSolidPNG(t, 40, 30, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	chk := &fakeChecker{
		res: CheckResult{
			ScreenshotPNG: samplePNG,
			Exceptions:    []string{"ReferenceError: foo is not defined"},
			Height:        420,
		},
	}
	tl := NewTool(st, ToolOptions{DataDir: dir, Checker: chk})
	tc := &agent.ToolContext{SessionID: "s-preview", Scope: workspace.Scope{CWD: dir}}

	// 1. 首次 check: true 存在异常 -> 返回错误和截图，且禁止仅传 id 发布。
	out1 := tl.Execute(context.Background(), tc, json.RawMessage(`{"title":"Chart","html":"<script>foo()</script>","check":true}`))
	if !out1.IsError || len(out1.Images) != 1 {
		t.Fatalf("expected check failure with screenshot, out=%+v", out1)
	}
	var res1 map[string]any
	_ = json.Unmarshal([]byte(out1.Content), &res1)
	snapID := res1["id"].(string)

	badPub := tl.Execute(context.Background(), tc, json.RawMessage(fmt.Sprintf(`{"id":%q}`, snapID)))
	if !badPub.IsError || !strings.Contains(badPub.Content, "check:true") {
		t.Fatalf("publishing failed-check id must be rejected, got %+v", badPub)
	}

	// 2. 修复后重新 check: true 无异常 -> 允许仅传 id 发布。
	chk.res = CheckResult{ScreenshotPNG: samplePNG, Height: 480}
	out2 := tl.Execute(context.Background(), tc, json.RawMessage(fmt.Sprintf(`{"id":%q,"html":"<div>ok</div>","check":true}`, snapID)))
	if out2.IsError {
		t.Fatalf("expected clean check pass, got %+v", out2)
	}
	pub := tl.Execute(context.Background(), tc, json.RawMessage(fmt.Sprintf(`{"id":%q}`, snapID)))
	if pub.IsError {
		t.Fatalf("expected publish by checked id to succeed, got %+v", pub)
	}

	// 3. 人工修改 plume.state 后，在下一轮用户消息触发 BeforeModel 钩子自动注入一次并消费清空。
	if _, err := st.UpdateState(snapID, json.RawMessage(`{"filter":"active"}`), true); err != nil {
		t.Fatal(err)
	}
	hook := NewStateInjectHook(st, nil)
	ctx := WithSessionID(context.Background(), "s-preview")
	// 工具结果消息不应误消费。
	toolOnlyHist := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Result: "ok"}}}}
	if got := hook.BeforeModel(ctx, toolOnlyHist); len(got[0].Content) != 1 {
		t.Fatal("tool_result message must not consume preview state changes")
	}
	// 下一轮人发消息应注入 <preview-state-changes>。
	userHist := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "下一步怎么做？"}}}}
	injected := hook.BeforeModel(ctx, userHist)
	if len(injected[0].Content) != 2 || !strings.Contains(injected[0].Content[1].Text, `"filter":"active"`) {
		t.Fatalf("expected preview state injected into user turn, got %+v", injected[0].Content)
	}
	// 第二次模型步不应重复注入。
	again := hook.BeforeModel(ctx, userHist)
	if len(again[0].Content) != 1 {
		t.Fatal("dirty state should be drained after first user-turn injection")
	}

	// 4. 本地单 .html 校验：不允许目录或非 .html。
	localHTML := filepath.Join(dir, "standalone.html")
	_ = os.WriteFile(localHTML, []byte("<p>hi</p>"), 0o600)
	if _, err := ValidateLocalHTMLPath(localHTML, dir, ""); err != nil {
		t.Fatalf("single local html should pass, got %v", err)
	}
	if _, err := ValidateLocalHTMLPath(dir, dir, ""); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Fatalf("workspace directory must be rejected, got %v", err)
	}
}

func TestStitchFullPagePNGAnd32767Limit(t *testing.T) {
	top := encodeSolidPNG(t, 100, 60, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	mid := encodeSolidPNG(t, 100, 60, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
	bot := encodeSolidPNG(t, 100, 60, color.NRGBA{R: 0, G: 0, B: 255, A: 255})

	// 总高 150px，3 段各 60px，末段从 Y=90 写入（模拟触底重叠裁剪）。
	stitched, err := StitchFullPagePNG(100, 150, []ScrollSlice{
		{OffsetY: 0, PNG: top},
		{OffsetY: 60, PNG: mid},
		{OffsetY: 90, PNG: bot},
	})
	if err != nil {
		t.Fatalf("StitchFullPagePNG failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(stitched))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 100 || img.Bounds().Dy() != 150 {
		t.Fatalf("expected 100x150 stitched png, got %v", img.Bounds())
	}
	if r, _, _, _ := img.At(10, 10).RGBA(); r == 0 {
		t.Fatal("expected top slice red")
	}
	if _, g, _, _ := img.At(10, 70).RGBA(); g == 0 {
		t.Fatal("expected mid slice green")
	}
	if _, _, b, _ := img.At(10, 140).RGBA(); b == 0 {
		t.Fatal("expected bottom slice blue")
	}

	// 超过 32767 px 必须直接报错。
	if _, err := StitchFullPagePNG(100, MaxSnapshotHeightPx+1, []ScrollSlice{{OffsetY: 0, PNG: top}}); !errors.Is(err, ErrSnapshotTooTall) {
		t.Fatalf("expected ErrSnapshotTooTall above 32767px, got %v", err)
	}

	// 无脚本草稿剥离脚本与样式。
	draft := StripScriptsForDraft(`<style>body{color:red}</style><script>alert(1)</script><h1>Hello</h1><p>World</p>`, 100)
	if strings.Contains(draft, "alert") || !strings.Contains(draft, "Hello") {
		t.Fatalf("unexpected stripped draft: %q", draft)
	}
}
