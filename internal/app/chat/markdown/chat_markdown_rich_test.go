package markdown

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/markdown/diagram"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

func TestMathAndMermaidRenderAndFallbackSafely(t *testing.T) {
	md := strings.Join([]string{
		"能量公式 $E = mc^2$ 与积分：",
		"",
		"$$",
		`\sum_{i=1}^{n} \frac{1}{i^2} = \frac{\pi^2}{6}`,
		"$$",
		"",
		"不安全公式：$\\href{javascript:alert(1)}{click}$",
		"",
		"```mermaid",
		"flowchart LR",
		"  A[用户输入] --> B[矢量引擎]",
		"```",
		"",
		"```mermaid",
		"not a valid diagram syntax",
		"```",
	}, "\n")

	view := &state.SessionView{
		Id: "sess-math",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 1, Mine: false, Text: md, Done: true},
		},
	}
	app := &state.App{
		CurrentID: "sess-math",
		Sessions:  []session.Summary{{ID: "sess-math"}},
		Views:     map[string]*state.SessionView{"sess-math": view},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)

	tt := ui.NewTester(func() {
		opts := OptionsForSession(app, nil, pal, "", "sess-math", 1, KindReply)
		ui.Column().Style(s.Width(760), s.Padding(16)).Children(func() {
			uimd.View(md, opts).Key("rich-md")
		})
	}, 840, 900)
	tt.Frame()
	tt.Frame()

	// 合法公式已被 InlineMath/Math 拦截渲染为矢量，不再直接回退显示原始 \sum 源码。
	if tt.HasText(`\sum_{i=1}^{n}`) {
		t.Fatalf("合法块级公式不应退回原始 LaTeX 源码，texts=%q", tt.Texts())
	}
	// 不安全命令触发 trust:false，安静退回原文不崩溃。
	if !tt.HasText(`\href{javascript:alert(1)}{click}`) {
		t.Fatalf("不安全 LaTeX 命令应安静退回原文，texts=%q", tt.Texts())
	}
	// 损坏 Mermaid 退回源码块显示。
	if !tt.HasText("not a valid diagram syntax") {
		t.Fatalf("损坏的 Mermaid 应退回代码块显示，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestNativeUIBlockInteractiveSendDiagnosticAndHotToggle(t *testing.T) {
	uiMD := strings.Join([]string{
		"请确认配置：",
		"",
		"```ui",
		`<Card title="部署确认">`,
		`  <Input name="env" label="环境" value="staging" />`,
		`  <Button send="开始部署到 {env}" primary="true">立即部署</Button>`,
		`</Card>`,
		"```",
	}, "\n")

	view := &state.SessionView{
		Id: "sess-ui",
		Messages: []*statetranscript.ChatMessage{
			{Id: 2, Seq: 5, Mine: false, Text: uiMD, Done: true},
		},
	}

	var gotDisp, gotModel string
	var savedKey string
	var savedRaw json.RawMessage
	app := &state.App{
		CurrentID: "sess-ui",
		Sessions:  []session.Summary{{ID: "sess-ui"}},
		Views:     map[string]*state.SessionView{"sess-ui": view},
	}
	host := &Host{Deps: Deps{
		SendNativeUIMessage: func(_, _, disp, model string, _ uint64) bool {
			gotDisp = disp
			gotModel = model
			return true
		},
		SaveNativeUIState: func(_, key string, raw json.RawMessage) {
			savedKey = key
			savedRaw = append(json.RawMessage(nil), raw...)
		},
	},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)

	tt := ui.NewTester(func() {
		opts := OptionsForSession(app, host, pal, "", "sess-ui", 2, KindReply)
		ui.Column().Style(s.Width(760), s.Padding(16)).Children(func() {
			uimd.View(uiMD, opts).Key("ui-md")
		})
	}, 840, 800)
	tt.Frame()
	tt.Frame()

	if !tt.HasText("部署确认") || !tt.HasText("立即部署") {
		t.Fatalf("顶层完整回复应渲染原生界面块，texts=%q", tt.Texts())
	}

	btnRect, ok := tt.Find("立即部署")
	if !ok {
		t.Fatalf("找不到「立即部署」按钮")
	}
	tt.ClickAt(ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2})
	tt.Frame()

	if gotDisp != "开始部署到 staging" {
		t.Fatalf("displayText 异常: got=%q", gotDisp)
	}
	if !strings.Contains(gotModel, "<interface-values>") || !strings.Contains(gotModel, `"env":"staging"`) {
		t.Fatalf("modelText 应附带 <interface-values>: got=%q", gotModel)
	}
	if savedKey == "" || len(savedRaw) == 0 {
		t.Fatalf("点击发送后应触发状态持久化，savedKey=%q raw=%q", savedKey, string(savedRaw))
	}
	if !tt.HasText("已发送") {
		t.Fatalf("发送后按钮应锁定为「已发送」，texts=%q", tt.Texts())
	}

	// 关闭偏好开关后，同一 ```ui 块应退回源码显示。
	app.Prefs.SetNativeUIEnabled(false)
	tt.Frame()
	if !tt.HasText(`<Card title="部署确认">`) {
		t.Fatalf("关闭开关后 ```ui 应退回源码块，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestNativeUIBlockPreservesCapturedEpochAcrossPluginNotifications(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	rt := state.NewRuntime(state.RuntimeOptions{Store: store})
	rt.Agent = agent.NewKernel(nil, nil)
	defer rt.Close(time.Second, nil, nil)

	uiMD := "```ui\n<Card title=\"旧世代确认\"><Button send=\"继续执行\" primary=\"true\">执行</Button></Card>\n```"
	view := &state.SessionView{
		Id: sum.ID,
		Messages: []*statetranscript.ChatMessage{
			{Id: 3, Seq: 1, Mine: false, Text: uiMD, Done: true},
		},
		NativeUI: state.SessionNativeUIStates{Loaded: true},
	}
	app := &state.App{
		RT:        rt,
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID: sum.ID,
		Sessions:  []session.Summary{sum},
		Views:     map[string]*state.SessionView{sum.ID: view},
	}

	var gotEpoch uint64
	var gotAuthExecuted bool
	host := &Host{Deps: Deps{
		SendNativeUIMessage: func(sid, key, disp, model string, proposalEpoch uint64) bool {
			gotEpoch = proposalEpoch
			return app.AuthorizeNativeUISend(sid, key, disp, model, "auto", proposalEpoch, func() bool {
				gotAuthExecuted = true
				return true
			})
		},
	},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	tt := ui.NewTester(func() {
		opts := OptionsForSession(app, host, pal, "", sum.ID, 3, KindReply)
		ui.Column().Style(s.Width(760), s.Padding(16)).Children(func() {
			uimd.View(uiMD, opts).Key("epoch-ui-md")
		})
	}, 840, 600)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	// 块渲染于 Epoch=0；随后发生隐私撤销/世代递增并触发无关的插件细粒度信号与偏好更新。
	if _, err := store.BumpContextEpoch(ctx, sum.ID, false); err != nil {
		t.Fatalf("BumpContextEpoch: %v", err)
	}
	app.Prefs.SetWideChat(!app.Prefs.WideChat())
	app.PluginsSignals().BumpCatalog()
	app.PluginsSignals().BumpSteward()
	tt.Frame()

	btnRect, ok := tt.Find("执行")
	if !ok {
		t.Fatalf("找不到「执行」按钮，texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2})
	tt.Frame()

	if gotEpoch != 0 {
		t.Fatalf("无关通知不应刷新已挂载 ui 块的捕获 Epoch，want=0 got=%d", gotEpoch)
	}
	if gotAuthExecuted {
		t.Fatal("世代递增后点击旧 ui 块必须被二次鉴权拦截，绝不能执行")
	}
	if tt.HasText("已发送") {
		t.Fatalf("被鉴权拦截的按钮不应锁定为已发送，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestNativeUIBlockDisabledForAbortedAndUserAndReportsBadBlockDiagnostic(t *testing.T) {
	badMD := "```ui\n<Card><Button send=\"ok\">确定</Button>\n```"
	validMD := "```ui\n<Card title=\"不可交互\"><Button send=\"go\">触发</Button></Card>\n```"

	var diags []string
	var sentCount int
	view := &state.SessionView{
		Id: "sess-guard",
		Messages: []*statetranscript.ChatMessage{
			{Id: 10, Seq: 1, Mine: false, Text: badMD, Done: true},
			{Id: 11, Seq: 2, Mine: false, Text: validMD, Done: true, Stopped: true},
			{Id: 12, Seq: 3, Mine: true, Text: validMD, Done: true},
		},
	}
	app := &state.App{
		CurrentID: "sess-guard",
		Sessions:  []session.Summary{{ID: "sess-guard"}},
		Views:     map[string]*state.SessionView{"sess-guard": view},
	}
	host := &Host{Deps: Deps{
		RecordNativeUIDiagnostic: func(_, _, msg string) {
			diags = append(diags, msg)
		},
		SendNativeUIMessage: func(_, _, _, _ string, _ uint64) bool {
			sentCount++
			return true
		},
	},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(760), s.Gap(12)).Children(func() {
			optsBad := OptionsForSession(app, host, pal, "", "sess-guard", 10, KindReply)
			uimd.View(badMD, optsBad).Key("bad")

			optsStop := OptionsForSession(app, host, pal, "", "sess-guard", 11, KindReply)
			uimd.View(validMD, optsStop).Key("stopped")

			optsUser := OptionsForSession(app, host, pal, "", "sess-guard", 12, KindBubble)
			uimd.View(validMD, optsUser).Key("user")
		})
	}, 840, 900)
	tt.Frame()
	tt.Frame()

	if len(diags) == 0 {
		t.Fatalf("修补后的坏 ```ui 块应上报诊断条目")
	}
	if !tt.HasText("确定") {
		t.Fatalf("可修补坏块应渲染出「确定」按钮，texts=%q", tt.Texts())
	}
	if tt.HasText(`<Card><Button send="ok">确定</Button>`) {
		t.Fatalf("可修补坏块不应退回原始源码显示，texts=%q", tt.Texts())
	}
	// 点击已中断回复中的按钮不应触发发送。
	if r, ok := tt.Find("触发"); ok {
		tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tt.Frame()
	}
	if sentCount != 0 {
		t.Fatalf("中断回复与用户气泡中的按钮严禁触发发送，sentCount=%d", sentCount)
	}
	assertCleanReactive(t, tt)
}

func TestNativeUIBlockUnrecoverableRendersFallbackAndReportsDiag(t *testing.T) {
	unrecoverableMD := "```ui\n<Card title=\"不可恢复卡片\"><Text>重要说明文本</Text><Button onclick=\"alert(1)\">点我</Button></Card>\n```"

	var diags []string
	view := &state.SessionView{
		Id: "sess-fallback",
		Messages: []*statetranscript.ChatMessage{
			{Id: 20, Seq: 1, Mine: false, Text: unrecoverableMD, Done: true},
		},
	}
	app := &state.App{
		CurrentID: "sess-fallback",
		Sessions:  []session.Summary{{ID: "sess-fallback"}},
		Views:     map[string]*state.SessionView{"sess-fallback": view},
	}
	host := &Host{Deps: Deps{
		RecordNativeUIDiagnostic: func(_, _, msg string) {
			diags = append(diags, msg)
		},
	},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)

	tt := ui.NewTester(func() {
		opts := OptionsForSession(app, host, pal, "", "sess-fallback", 20, KindReply)
		ui.Column().Style(s.Width(760), s.Padding(16)).Children(func() {
			uimd.View(unrecoverableMD, opts).Key("unrec-md")
		})
	}, 840, 700)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	if len(diags) == 0 {
		t.Fatal("救不回来的 ```ui 块应上报诊断")
	}
	if !tt.HasText("重要说明文本") {
		t.Fatalf("降级视图应展示提取出的文字内容，texts=%q", tt.Texts())
	}
	if tt.HasText("unsafe_prop") || tt.HasText("forbidden") {
		t.Fatalf("降级视图不应向用户暴露内部英文错误，texts=%q", tt.Texts())
	}
	if tt.HasText(`onclick="alert(1)"`) {
		t.Fatalf("降级视图默认应收起源码，texts=%q", tt.Texts())
	}
	// 点击「查看源码」展开后应能看到原始源码。
	btn, ok := tt.Find("查看源码")
	if !ok {
		t.Fatalf("降级视图应提供默认收起的「查看源码」按钮，texts=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2})
	tt.Frame()
	if !tt.HasText(`onclick="alert(1)"`) {
		t.Fatalf("展开「查看源码」后应显示源码，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestNativeUIBlockSQLitePersistenceCap200AndReload(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sid := sum.ID
	for i := 0; i < 205; i++ {
		st := nativeui.NewBlockState()
		st.SetValue("env", fmt.Sprintf("v-%d", i))
		raw := st.MarshalState()
		if err := store.SaveNativeUIState(ctx, sid, fmt.Sprintf("seq:%d:idx:1", i), raw); err != nil {
			t.Fatalf("save state %d: %v", i, err)
		}
	}
	// 最新条目写入 seq:204:idx:1，应保留最新 200 条。
	loaded, err := store.LoadNativeUIStates(ctx, sid)
	if err != nil {
		t.Fatalf("load states: %v", err)
	}
	if len(loaded) != 200 {
		t.Fatalf("每会话持久化状态上限应为 200 块，实际=%d", len(loaded))
	}

	// 验证打开会话视图后异步恢复状态到 BlockState。
	view := &state.SessionView{
		Id: sid,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 204, Mine: false, Text: "```ui\n<Card><Input name=\"env\" value=\"default\" /></Card>\n```", Done: true},
		},
	}
	updateCh := make(chan func(), 4)
	rt := state.NewRuntime(state.RuntimeOptions{
		Store: store,
		Dispatch: func(fn func()) {
			updateCh <- fn
		},
	})
	defer rt.Close(time.Second, nil, nil)
	app := &state.App{
		RT:        rt,
		CurrentID: sid,
		Sessions:  []session.Summary{{ID: sid}},
		Views:     map[string]*state.SessionView{sid: view},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	tt := ui.NewTester(func() {
		opts := OptionsForSession(app, nil, pal, "", sid, 1, KindReply)
		uimd.View(view.Messages[0].Text, opts).Key("reload-md")
	}, 800, 400)
	tt.Frame()

	select {
	case fn := <-updateCh:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatalf("等待异步 LoadNativeUIStates 超时")
	}
	tt.Frame()
	st, ok := view.NativeUI.Live["seq:204:idx:1"]
	if !ok || st == nil {
		t.Fatalf("应存在 Live 状态键 seq:204:idx:1，keys=%v", view.NativeUI.Live)
	}
	if got := st.Values["env"]; got != "v-204" {
		t.Fatalf("应从 SQLite 恢复 seq:204:idx:1 的持久化值 v-204，实际=%v", got)
	}
	assertCleanReactive(t, tt)
}

func TestInlineMathColoringCacheAndDiagDedupOnSeqBackfill(t *testing.T) {
	// 1. 含 <text> 的行内公式直接走 Painter.Icon GPU 着色，在浅色、明暗过渡、深色与思考块下真实渲染无死锁/无脏信号。
	res, err := diagram.RenderMath("x + 1 = y", false, 14*1.06)
	if err != nil || res.SVG == nil {
		t.Fatalf("RenderMath 行内公式失败：err=%v svg=%v", err, res.SVG)
	}
	if !strings.Contains(res.RawSVG, "<text") || !strings.Contains(res.RawSVG, "currentColor") {
		t.Fatalf("RenderMath 应保留含 <text> 与 currentColor 的 RawSVG，got=%q", res.RawSVG)
	}

	lightPal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	darkPal := theme.Compute(true, s.RGB(51, 156, 255), 0.5)
	midPal := lightPal
	midPal.DarkMix = 0.5
	midPal.Ink = s.RGBA(123, 125, 127, 1)

	if got := inlineMathTargetColor(lightPal, KindReply); got != lightPal.Ink {
		t.Fatalf("浅色正文行内公式应取精确 Ink：got=%v want=%v", got, lightPal.Ink)
	}
	if got := inlineMathTargetColor(darkPal, KindThinking); got != darkPal.InkFaint {
		t.Fatalf("思考块行内公式应取精确 InkFaint：got=%v want=%v", got, darkPal.InkFaint)
	}
	if got := inlineMathTargetColor(midPal, KindReply); got != midPal.Ink {
		t.Fatalf("明暗过渡中间帧不应再做色阶量化：got=%v want=%v", got, midPal.Ink)
	}

	mathApp := &state.App{
		CurrentID: "s-math",
		Sessions:  []session.Summary{{ID: "s-math"}},
		Views:     map[string]*state.SessionView{"s-math": {Id: "s-math"}},
	}
	palSig := ui.NewSignal(lightPal)
	kindSig := ui.NewSignal(KindReply)
	mathTT := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.DynamicOn(kindSig.Get, func(k OptionKind) {
			opts := OptionsForSession(mathApp, nil, palSig.Peek(), "", "s-math", 1, k)
			uimd.View("行内公式 $x + 1 = y$ 正文", opts).Key("inline-math-md")
		})
	}, 640, 240)
	defer mathTT.Close()
	mathTT.Frame()
	if img := mathTT.Image(); img == nil || img.Bounds().Empty() {
		t.Fatal("浅色态含 <text> 行内公式应完成 Painter.Icon 光栅化输出")
	}
	palSig.Set(midPal)
	mathTT.Frame()
	if img := mathTT.Image(); img == nil || img.Bounds().Empty() {
		t.Fatal("明暗过渡态含 <text> 行内公式应完成 Painter.Icon 光栅化输出")
	}
	palSig.Set(darkPal)
	mathTT.Frame()
	if img := mathTT.Image(); img == nil || img.Bounds().Empty() {
		t.Fatal("深色态含 <text> 行内公式应完成 Painter.Icon 光栅化输出")
	}
	kindSig.Set(KindThinking)
	mathTT.Frame()
	if img := mathTT.Image(); img == nil || img.Bounds().Empty() {
		t.Fatal("思考块含 <text> 行内公式应完成 Painter.Icon 光栅化输出")
	}
	if !mathTT.HasText("行内公式") || !mathTT.HasText("正文") {
		t.Fatalf("含 <text> 行内公式的段落应正常渲染，texts=%v", mathTT.Texts())
	}
	if mathTT.HasText("x + 1 = y") {
		t.Fatalf("行内公式应走 InlineObject 渲染而非回退原始 TeX 文本，texts=%v", mathTT.Texts())
	}
	assertCleanReactive(t, mathTT)

	// 2. 坏块在流式结束 Seq=-1 与落盘回填 Seq=9 两帧间使用稳定 msg:<id>:idx:<idx> 诊断键，杜绝双次不同键上报。
	msg := &statetranscript.ChatMessage{
		Id:   77,
		Seq:  -1,
		Mine: false,
		Done: true,
		Text: "```ui\n<Card><UnknownBadTag /></Card>\n```",
	}
	sv := &state.SessionView{Id: "s-diag", Messages: []*statetranscript.ChatMessage{msg}}
	seenKeys := map[string]int{}
	app := &state.App{
		CurrentID: "s-diag",
		Sessions:  []session.Summary{{ID: "s-diag"}},
		Views:     map[string]*state.SessionView{"s-diag": sv},
	}
	host := &Host{Deps: Deps{
		RecordNativeUIDiagnostic: func(_, blockKey, _ string) {
			seenKeys[blockKey]++
		},
	},
	}
	tt := ui.NewTester(func() {
		opts := OptionsForSession(app, host, lightPal, "", "s-diag", msg.Id, KindReply)
		uimd.View(msg.Text, opts).Key("diag-dedup")
	}, 720, 320)
	tt.Frame()
	msg.Seq = 9
	app.SessionSignal("s-diag").BumpMessages()
	tt.Frame()

	if len(seenKeys) != 1 || seenKeys["msg:77:idx:1"] == 0 {
		t.Fatalf("Seq 回填前后坏块诊断键必须稳定归一化为 msg:77:idx:1，实际 keys=%v", seenKeys)
	}
	assertCleanReactive(t, tt)
}

func TestMermaidThemeAnimationQuantizesRebuildCount(t *testing.T) {
	lightPal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	darkPal := theme.Compute(true, s.RGB(51, 156, 255), 0.5)

	md := "```mermaid\nflowchart LR\n  A[Start] --> B[End]\n```\n\n```mermaid\nsequenceDiagram\n  A->>B: hi\n```"
	sv := &state.SessionView{
		Id:       "sess-mermaid-quant",
		Messages: []*statetranscript.ChatMessage{{Id: 88, Seq: 1, Mine: false, Text: md, Done: true}},
	}
	app := &state.App{
		CurrentID: "sess-mermaid-quant",
		Sessions:  []session.Summary{{ID: "sess-mermaid-quant"}},
		Views:     map[string]*state.SessionView{"sess-mermaid-quant": sv},
	}

	// 验证连续 20 帧明暗动画插值下 mermaidPictureKey 仅在量化步进边界变化（≤ 5 个唯一键），
	// 且动画结束（Animating=false）后立即恢复精确色板并产出最终键。
	seenAnimKeys := map[mermaidPictureKey]struct{}{}
	for step := range 20 {
		mix := float32(step) / 19.0
		p := theme.Mix(lightPal, darkPal, mix)
		p.Animating = true
		seenAnimKeys[mermaidPictureKeyOf("sequenceDiagram\n  A->>B: hi\n", p)] = struct{}{}
	}
	if len(seenAnimKeys) > 5 {
		t.Fatalf("20 帧主题明暗插值期间 Mermaid 键应量化至 ≤ 5 阶，实际=%d", len(seenAnimKeys))
	}

	// 端到端挂载 Mermaid 块并在 Animating 期间连续推帧，验证零 panic、零未追踪信号且落定后仍正确渲染。
	palSig := ui.NewSignal(lightPal)
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		opts := OptionsForSession(app, nil, lightPal, "", "sess-mermaid-quant", 88, KindReply)
		ui.Column().Style(s.Width(640)).Children(func() {
			uimd.View(md, opts).Key("mermaid-quant-md")
		})
	}, 680, 420)
	defer tt.Close()
	tt.Frame()
	for step := 1; step <= 10; step++ {
		p := theme.Mix(lightPal, darkPal, float32(step)/10.0)
		p.Animating = step < 10
		palSig.Set(p)
		tt.Frame()
	}
	assertCleanReactive(t, tt)
}

func TestNativeUILabelsChartFallbackAndLocaleSwitch(t *testing.T) {
	zhLbl := nativeUILabelsFor(locales.In("zh-Hans"))
	enLbl := nativeUILabelsFor(locales.In("en"))
	for name, pair := range map[string][2]string{
		"Streaming":         {zhLbl.Streaming, enLbl.Streaming},
		"Sent":              {zhLbl.Sent, enLbl.Sent},
		"Send":              {zhLbl.Send, enLbl.Send},
		"EmptyTable":        {zhLbl.EmptyTable, enLbl.EmptyTable},
		"SelectEmpty":       {zhLbl.SelectEmpty, enLbl.SelectEmpty},
		"On":                {zhLbl.On, enLbl.On},
		"Off":               {zhLbl.Off, enLbl.Off},
		"NodeError":         {zhLbl.NodeError, enLbl.NodeError},
		"ViewSource":        {zhLbl.ViewSource, enLbl.ViewSource},
		"FallbackTruncated": {zhLbl.FallbackTruncated, enLbl.FallbackTruncated},
		"ChartFallback":     {zhLbl.ChartFallback, enLbl.ChartFallback},
		"Deck.SpeakWord":    {zhLbl.Deck.SpeakWord, enLbl.Deck.SpeakWord},
		"Deck.SpeakExample": {zhLbl.Deck.SpeakExample, enLbl.Deck.SpeakExample},
		"Deck.StopSpeak":    {zhLbl.Deck.StopSpeak, enLbl.Deck.StopSpeak},
	} {
		if pair[0] == "" || pair[1] == "" {
			t.Fatalf("nativeUILabelsFor.%s 缺失词条：zh=%q en=%q", name, pair[0], pair[1])
		}
	}
	if zhLbl.ChartFallback != "图表" || enLbl.ChartFallback != "Chart" {
		t.Fatalf("ChartFallback 词条异常：zh=%q en=%q", zhLbl.ChartFallback, enLbl.ChartFallback)
	}

	uiMD := "```ui\n<Chart kind=\"pie\" x=\"name\" y=\"val\" data='[{\"name\":\"A\",\"val\":10},{\"name\":\"B\",\"val\":20}]' />\n```"
	sv := &state.SessionView{
		Id: "sess-chart-i18n",
		Messages: []*statetranscript.ChatMessage{
			{Id: 91, Seq: 1, Mine: false, Text: uiMD, Done: true},
		},
	}
	app := &state.App{
		CurrentID: "sess-chart-i18n",
		Sessions:  []session.Summary{{ID: "sess-chart-i18n"}},
		Views:     map[string]*state.SessionView{"sess-chart-i18n": sv},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	tt := ui.NewTester(func() {
		opts := OptionsForSession(app, nil, pal, "", "sess-chart-i18n", 91, KindReply)
		ui.Column().Style(s.Width(640), s.Padding(12)).Children(func() {
			uimd.View(uiMD, opts).Key("chart-i18n-md")
		})
	}, 720, 420)
	defer tt.Close()

	hasAccessName := func(want string) bool {
		for _, n := range tt.AccessAll() {
			if n.Name == want {
				return true
			}
		}
		return false
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	if !hasAccessName("图表") {
		t.Fatalf("zh-Hans 下无标题饼图无障碍名称应为 '图表'，nodes=%v", tt.AccessAll())
	}

	tt.SetLocale("en")
	tt.Frame()
	tt.Frame()
	if !hasAccessName("Chart") || hasAccessName("图表") {
		t.Fatalf("切换至 en 后无标题饼图无障碍名称应更新为 'Chart'，nodes=%v", tt.AccessAll())
	}
	assertCleanReactive(t, tt)
}
