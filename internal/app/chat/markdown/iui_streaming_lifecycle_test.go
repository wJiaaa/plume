package markdown

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	uimd "plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

func buildLargeUIBlock(rows int) string {
	var b strings.Builder
	b.WriteString("<Card title=\"压测趋势看板\">\n")
	b.WriteString("  <Slider name=\"limit\" label=\"阈值\" min=\"0\" max=\"100\" step=\"5\" default=\"20\" unit=\"%\" />\n")
	b.WriteString("  <Text>当前阈值：{limit}%</Text>\n")
	b.WriteString("  <Chart name=\"p\" kind=\"bar\" x=\"day\" y=\"n\" data={[\n")
	for i := 0; i < rows; i++ {
		if i > 0 {
			b.WriteString(",\n")
		}
		fmt.Fprintf(&b, `    {day:"D%02d",n:%d}`, i+1, (i*13)%97+10)
	}
	b.WriteString("\n  ]}/>\n")
	b.WriteString("  <Button send=\"提交阈值 {limit}%\" primary=\"true\">确认提交</Button>\n")
	b.WriteString("</Card>")
	return b.String()
}

func TestSourceLineMatchesBetweenStreamFromAndViewChunk(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&b, "## 第 %d 节\n\n这是一段用于跨越长文档分块阈值的说明文字，确保 ViewChunk 会拆分成多个顶层块渲染。\n\n", i+1)
	}
	b.WriteString("```ui\n<Card title=\"块一\"><Text>A</Text></Card>\n```\n\n")
	for i := 0; i < 6; i++ {
		fmt.Fprintf(&b, "中间过渡段落 %d，包含足够的中文内容以拉高分块权重并把下一个 ui 块推入后面的 Chunk。\n\n", i+1)
	}
	b.WriteString("```ui\n<Card title=\"块二\"><Text>B</Text></Card>\n```\n")
	doc := b.String()

	streamLines := []int{}
	streamOpts := &uimd.Options{
		Code: map[string]func(*uimd.CodeBlockView){
			"ui": func(cb *uimd.CodeBlockView) {
				streamLines = append(streamLines, cb.SourceLine())
			},
		},
	}
	srcSig := ui.NewSignal(doc)
	doneSig := ui.NewSignal(true)
	ttStream := ui.NewTester(func() {
		uimd.StreamFrom(srcSig, doneSig, len(doc), streamOpts).Key("s-lines")
	}, 800, 600)
	ttStream.Frame()
	ttStream.Frame()
	ttStream.Close()

	prep := uimd.PrepareDocument(doc, parser.Default, 100, 2, 2)
	if prep.ChunkCount() < 2 {
		t.Fatalf("期望至少拆成 2 个 Chunk，实际=%d", prep.ChunkCount())
	}
	chunkLines := []int{}
	chunkOpts := &uimd.Options{
		Code: map[string]func(*uimd.CodeBlockView){
			"ui": func(cb *uimd.CodeBlockView) {
				chunkLines = append(chunkLines, cb.SourceLine())
			},
		},
	}
	ttChunk := ui.NewTester(func() {
		ui.Column().Children(func() {
			for i := 0; i < prep.ChunkCount(); i++ {
				uimd.ViewChunk(prep, i, chunkOpts).Key(fmt.Sprintf("ch-%d", i))
			}
		})
	}, 800, 600)
	ttChunk.Frame()
	ttChunk.Frame()
	ttChunk.Close()

	if len(streamLines) != 2 || len(chunkLines) != 2 {
		t.Fatalf("两边都应回调 2 个 ui 块：stream=%v chunk=%v", streamLines, chunkLines)
	}
	for i := range streamLines {
		if streamLines[i] != chunkLines[i] {
			t.Fatalf("第 %d 个 ui 块 SourceLine 不一致：StreamFrom=%d ViewChunk=%d", i, streamLines[i], chunkLines[i])
		}
	}
	t.Logf("SourceLine 一致：stream=%v chunk=%v (chunks=%d)", streamLines, chunkLines, prep.ChunkCount())
}

func TestNativeUIStreamFromSliderPersistAcrossDoneSeqAndReload(t *testing.T) {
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

	updateCh := make(chan func(), 8)
	rt := state.NewRuntime(state.RuntimeOptions{
		Store:    store,
		Dispatch: func(fn func()) { updateCh <- fn },
	})
	defer rt.Close(time.Second, nil, nil)

	var saveCalls []string
	saveFn := func(targetSID, key string, raw json.RawMessage) {
		saveCalls = append(saveCalls, key)
		if err := store.SaveNativeUIState(ctx, targetSID, key, raw); err != nil {
			t.Errorf("SaveNativeUIState(%s) failed: %v", key, err)
		}
	}

	prefix := "以下是可调节参数：\n\n```ui\n"
	part1 := prefix + "<Card title=\"流式滑杆\">\n  "
	part2 := part1 + `<Slider name="ratio" label="比例" min="0" max="100" step="10" default="20" unit="%" />` + "\n  <Text>当前：{ratio}%</Text>\n"
	full := part2 + "</Card>\n```"

	msg := &statetranscript.ChatMessage{Id: 301, Seq: -1, Mine: false, Text: prefix, Done: false}
	view := &state.SessionView{Id: sid, Messages: []*statetranscript.ChatMessage{msg}, NativeUI: state.SessionNativeUIStates{Loaded: true}}
	app := &state.App{
		RT:        rt,
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID: sid,
		Sessions:  []session.Summary{sum},
		Views:     map[string]*state.SessionView{sid: view},
	}
	host := &Host{Deps: Deps{SaveNativeUIState: saveFn}}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true

	srcSig := ui.NewSignal(prefix)
	doneSig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts := OptionsForSession(app, host, pal, "", sid, msg.Id, KindReply)
		ui.Column().Style(s.Width(720), s.Padding(16)).Children(func() {
			uimd.StreamFrom(srcSig, doneSig, len(prefix), opts).Key("stream-slider")
		})
	}, 800, 600)
	tt.Frame()
	tt.Frame()

	// 标签写法首节点出现前应显示占位。
	if !tt.HasText("正在生成界面…") {
		t.Fatalf("首节点出现前应显示占位，texts=%q", tt.Texts())
	}

	// 推进到出现 Slider（围栏尚未闭合）。
	srcSig.Set(part1)
	msg.Text = part1
	tt.Frame()
	srcSig.Set(part2)
	msg.Text = part2
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()

	lblRect, ok := tt.Find("比例")
	if !ok {
		t.Fatalf("写作中出现 Slider 后应可找到「比例」，texts=%q", tt.Texts())
	}
	trackY := lblRect.Y + lblRect.H + 16
	targetX := lblRect.X + 420
	tt.Press(ui.Point{X: lblRect.X + 60, Y: trackY}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: targetX, Y: trackY})
	tt.Frame()
	tt.Release(ui.Point{X: targetX, Y: trackY})
	tt.Frame()

	// 无落库序号时只存内存，不写 SQLite。
	if len(saveCalls) != 0 {
		t.Fatalf("无落库序号期间拖动滑杆应只存内存，不得调用落库，saveCalls=%v", saveCalls)
	}
	var draggedVal any
	for k, st := range view.NativeUI.Live {
		if strings.HasPrefix(k, "msg:301:idx:") {
			draggedVal = st.Value("ratio")
		}
	}
	if draggedVal == nil || draggedVal == 20.0 || draggedVal == "20" {
		t.Fatalf("拖动后 ratio 值应改变，got=%v live=%v", draggedVal, view.NativeUI.Live)
	}

	// 写完闭合（仍无落库序号）。
	srcSig.Set(full)
	msg.Text = full
	msg.Done = true
	doneSig.Set(true)
	app.ViewSignal(view.Id, view).BumpMessages()
	tt.Frame()
	tt.Frame()
	if len(saveCalls) != 0 {
		t.Fatalf("写完但未拿到落库序号时仍不得落库，saveCalls=%v", saveCalls)
	}

	// 回填落库序号 Seq=7，应迁移键名并补存一次。
	msg.Seq = 7
	app.ViewSignal(view.Id, view).BumpMessages()
	tt.Frame()
	tt.Frame()
	if len(saveCalls) != 1 || saveCalls[0] != "seq:7:idx:3" {
		t.Fatalf("拿到落库序号后应补存一次到 seq:7:idx:3，saveCalls=%v", saveCalls)
	}
	if _, ok := view.NativeUI.Live["seq:7:idx:3"]; !ok {
		t.Fatalf("Live 状态应已迁移至 seq:7:idx:3，keys=%v", view.NativeUI.Live)
	}
	if got := view.NativeUI.Live["seq:7:idx:3"].Value("ratio"); got != draggedVal {
		t.Fatalf("写完并迁移后滑杆值不应丢失：want=%v got=%v", draggedVal, got)
	}
	tt.Close()

	// 重开会话（全新 SessionView），异步从 SQLite 原地恢复。
	reopenMsg := &statetranscript.ChatMessage{Id: 1, Seq: 7, Mine: false, Text: full, Done: true}
	reopenView := &state.SessionView{Id: sid, Messages: []*statetranscript.ChatMessage{reopenMsg}}
	app.Views[sid] = reopenView
	reopenDone := ui.NewSignal(true)
	reopenSrc := ui.NewSignal(full)
	tt2 := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts := OptionsForSession(app, host, pal, "", sid, reopenMsg.Id, KindReply)
		ui.Column().Style(s.Width(720), s.Padding(16)).Children(func() {
			uimd.StreamFrom(reopenSrc, reopenDone, len(full), opts).Key("reopen-slider")
		})
	}, 800, 600)
	defer tt2.Close()
	tt2.Frame()
	var origPtr *nativeui.BlockState
	if st := reopenView.NativeUI.Live["seq:7:idx:3"]; st != nil {
		origPtr = st
	}
	select {
	case fn := <-updateCh:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("重开会话异步 LoadNativeUIStates 超时")
	}
	tt2.Frame()
	reloaded := reopenView.NativeUI.Live["seq:7:idx:3"]
	if reloaded == nil || reloaded != origPtr {
		t.Fatalf("存档加载应原地恢复原 BlockState 指针，orig=%p got=%p", origPtr, reloaded)
	}
	if got := reloaded.Value("ratio"); got != draggedVal {
		t.Fatalf("重开会话后滑杆值应保持不变：want=%v got=%v", draggedVal, got)
	}
	assertCleanReactive(t, tt2)
}

func TestNativeUIOver2500BytesZeroNodeRebuildAndRectStable(t *testing.T) {
	var builds int
	restore := nativeui.SetNodeBuildObserverForTest(func(_, _ string) {
		builds++
	})
	defer restore()

	var mdB strings.Builder
	mdB.WriteString("以下是完整趋势分析：\n\n```ui\n")
	mdB.WriteString(buildLargeUIBlock(120))
	mdB.WriteString("\n```\n")
	full := mdB.String()
	if len(full) <= 2500 {
		t.Fatalf("测试回复必须 > 2500 字节，实际=%d", len(full))
	}

	msg := &statetranscript.ChatMessage{Id: 401, Seq: 1, Mine: false, Text: full, Done: false}
	sv := &state.SessionView{Id: "sess-zero-rebuild", Messages: []*statetranscript.ChatMessage{msg}, NativeUI: state.SessionNativeUIStates{Loaded: true}}
	app := &state.App{
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID: sv.Id,
		Sessions:  []session.Summary{{ID: sv.Id}},
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	var sendCalls int
	host := &Host{Deps: Deps{
		SendNativeUIMessage: func(_, _, _, _ string, _ uint64) bool {
			sendCalls++
			return true
		},
	},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true
	srcSig := ui.NewSignal(full)
	doneSig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts := OptionsForSession(app, host, pal, "", sv.Id, msg.Id, KindReply)
		ui.Column().Style(s.Width(760), s.Padding(16)).Children(func() {
			uimd.StreamFrom(srcSig, doneSig, len(full), opts).Key("over-2500")
		})
	}, 840, 1100)
	defer tt.Close()
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	btnBefore, ok := tt.Find("确认提交")
	if !ok {
		t.Fatalf("应找到「确认提交」按钮，texts=%q", tt.Texts())
	}
	titleBefore, ok := tt.Find("压测趋势看板")
	if !ok {
		t.Fatalf("应找到「压测趋势看板」标题，texts=%q", tt.Texts())
	}

	// 完成前点击 send 不触发。
	tt.ClickAt(ui.Point{X: btnBefore.X + btnBefore.W/2, Y: btnBefore.Y + btnBefore.H/2})
	tt.Frame()
	if sendCalls != 0 {
		t.Fatalf("消息完成前点击 send 严禁触发，sendCalls=%d", sendCalls)
	}

	// 切换为完成态（模拟写完帧）。
	builds = 0
	msg.Done = true
	doneSig.Set(true)
	app.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Frame()

	if builds != 0 {
		t.Fatalf("超过 2500 字节的回复在写完前后块内重建节点数应为 0，实际=%d", builds)
	}
	btnAfter, ok := tt.Find("确认提交")
	if !ok {
		t.Fatalf("完成帧应仍保留「确认提交」按钮")
	}
	titleAfter, ok := tt.Find("压测趋势看板")
	if !ok {
		t.Fatalf("完成帧应仍保留标题")
	}
	if btnAfter != btnBefore || titleAfter != titleBefore {
		t.Fatalf("消息完成帧节点矩形必须不变：title %+v->%+v btn %+v->%+v", titleBefore, titleAfter, btnBefore, btnAfter)
	}

	// 完成后点击 send 触发且只触发一次。
	tt.ClickAt(ui.Point{X: btnAfter.X + btnAfter.W/2, Y: btnAfter.Y + btnAfter.H/2})
	tt.Frame()
	tt.ClickAt(ui.Point{X: btnAfter.X + btnAfter.W/2, Y: btnAfter.Y + btnAfter.H/2})
	tt.Frame()
	if sendCalls != 1 {
		t.Fatalf("完成后连续点击 send 应触发且只触发一次，sendCalls=%d", sendCalls)
	}
	assertCleanReactive(t, tt)
}

func TestNativeUIJSONPlaceholderAndClosedDiagnosticsMerged(t *testing.T) {
	jsonOpen := "```ui\n" + `{"type":"Card","props":{"title":"JSON卡片"},"children":[{"type":"Text","text":"内容"`
	jsonClosed := jsonOpen + `}]}` + "\n```"
	var diags []string

	msg := &statetranscript.ChatMessage{Id: 501, Seq: 1, Mine: false, Text: jsonOpen, Done: false}
	sv := &state.SessionView{Id: "sess-json", Messages: []*statetranscript.ChatMessage{msg}, NativeUI: state.SessionNativeUIStates{Loaded: true}}
	app := &state.App{
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID: sv.Id,
		Sessions:  []session.Summary{{ID: sv.Id}},
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	host := &Host{Deps: Deps{
		RecordNativeUIDiagnostic: func(_, _, m string) { diags = append(diags, m) },
	},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true
	srcSig := ui.NewSignal(jsonOpen)
	doneSig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts := OptionsForSession(app, host, pal, "", sv.Id, msg.Id, KindReply)
		uimd.StreamFrom(srcSig, doneSig, 0, opts).Key("json-ui")
	}, 800, 600)
	defer tt.Close()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("正在生成界面…") {
		t.Fatalf("JSON 写法闭合前应显示占位，texts=%q", tt.Texts())
	}
	if len(diags) != 0 {
		t.Fatalf("流式未闭合前不得上报诊断，diags=%v", diags)
	}

	// 闭合含多处修补问题的块，应合并成一条上报。
	repaired := "```ui\n<Card title=\"修补\"><UnknownA/><UnknownB/><Button send=\"ok\">确定</Button>\n```"
	srcSig.Set(repaired)
	msg.Text = repaired
	msg.Done = true
	doneSig.Set(true)
	app.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Frame()
	if len(diags) != 1 {
		t.Fatalf("闭合后每块诊断应合并成一条上报，实际=%d diags=%v", len(diags), diags)
	}
	if !strings.Contains(diags[0], "mismatched_tag") && !strings.Contains(diags[0], "unknown") {
		t.Fatalf("诊断应包含被修补的问题描述，got=%q", diags[0])
	}
	// JSON 闭合测试仅校验 JSON 解析本身可正常渲染。
	srcSig.Set(jsonClosed)
	msg.Text = jsonClosed
	tt.Frame()
	if !tt.HasText("JSON卡片") || !tt.HasText("内容") {
		t.Fatalf("JSON 写法闭合后应正常渲染，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestNativeUIStickToBottomScrollNoBacktrackAnd3KBPause(t *testing.T) {
	prefix := "数据正在实时输出：\n\n```ui\n"
	body := buildLargeUIBlock(130)
	full := prefix + body + "\n```\n"
	if len(body) < 3000 {
		t.Fatalf("需要约 3KB 界面块，实际=%d", len(body))
	}

	msg := &statetranscript.ChatMessage{Id: 601, Seq: 1, Mine: false, Text: prefix, Done: false}
	sv := &state.SessionView{Id: "sess-scroll", Messages: []*statetranscript.ChatMessage{msg}, NativeUI: state.SessionNativeUIStates{Loaded: true}}
	app := &state.App{
		Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
		CurrentID: sv.Id,
		Sessions:  []session.Summary{{ID: sv.Id}},
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true
	srcSig := ui.NewSignal(prefix)
	doneSig := ui.NewSignal(false)
	scrollSt := ui.NewScrollState()

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		opts := OptionsForSession(app, nil, pal, "", sv.Id, msg.Id, KindReply)
		ui.ScrollView().Style(s.Width(760), s.Height(300), s.Overflow(s.Scroll)).TrackScroll(scrollSt).FollowEnd().Children(func() {
			// 顶部垫高保证出现滚动条。
			ui.Box().Style(s.Height(260))
			uimd.StreamFrom(srcSig, doneSig, 0, opts).Key("scroll-3k")
		})
	}, 800, 320)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	prevY := scrollSt.Y()
	stepSize := 240
	var maxFrame time.Duration
	totalStart := time.Now()
	for pos := len(prefix); pos <= len(full); pos += stepSize {
		cur := full[:pos]
		srcSig.Set(cur)
		msg.Text = cur
		frameStart := time.Now()
		tt.Frame()
		if maxY := kit.ScrollMaxY(scrollSt); maxY > 0 {
			scrollSt.ScrollTo(0, maxY)
			tt.Frame()
		}
		if d := time.Since(frameStart); d > maxFrame {
			maxFrame = d
		}
		y := scrollSt.Y()
		maxY := kit.ScrollMaxY(scrollSt)
		if y+0.5 < prevY {
			t.Fatalf("贴底逐帧滚动位置发生回退：prev=%.2f cur=%.2f maxY=%.2f pos=%d/%d tail=%q", prevY, y, maxY, pos, len(full), cur[max(0, len(cur)-60):])
		}
		prevY = y
	}
	srcSig.Set(full)
	msg.Text = full
	msg.Done = true
	doneSig.Set(true)
	endStart := time.Now()
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if maxY := kit.ScrollMaxY(scrollSt); maxY > 0 {
		scrollSt.ScrollTo(0, maxY)
		tt.Frame()
	}
	if d := time.Since(endStart); d > maxFrame {
		maxFrame = d
	}
	totalPause := time.Since(totalStart)
	if scrollSt.Y()+0.5 < prevY {
		t.Fatalf("收尾帧滚动位置发生回退：prev=%.2f cur=%.2f", prevY, scrollSt.Y())
	}
	if math.IsNaN(float64(scrollSt.Y())) {
		t.Fatal("ScrollY 不应为 NaN")
	}
	t.Logf("3KB 界面块(%dB)首字到显示完：total=%s maxFrame=%s finalScrollY=%.1f", len(body), totalPause, maxFrame, scrollSt.Y())
	assertCleanReactive(t, tt)
}

func TestNativeUIBranchRegenerateStopAndLegacyBlock(t *testing.T) {
	uiMD := "```ui\n<Card title=\"交互卡\"><Slider name=\"n\" label=\"数量\" min=\"0\" max=\"10\" step=\"1\" default=\"2\" /><Button send=\"数量={n}\">发送</Button></Card>\n```"
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = true

	t.Run("branch_isolation", func(t *testing.T) {
		svA := &state.SessionView{Id: "branch-a", Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 1, Text: uiMD, Done: true}}, NativeUI: state.SessionNativeUIStates{Loaded: true}}
		svB := &state.SessionView{Id: "branch-b", Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 1, Text: uiMD, Done: true}}, NativeUI: state.SessionNativeUIStates{Loaded: true}}
		app := &state.App{
			Prefs:    prefs.NewStore(prefs.DefaultPreferences()),
			Sessions: []session.Summary{{ID: "branch-a"}, {ID: "branch-b"}},
			Views:    map[string]*state.SessionView{"branch-a": svA, "branch-b": svB},
		}
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Children(func() {
				uimd.View(uiMD, OptionsForSession(app, nil, pal, "", "branch-a", 1, KindReply)).Key("ba")
				uimd.View(uiMD, OptionsForSession(app, nil, pal, "", "branch-b", 1, KindReply)).Key("bb")
			})
		}, 800, 700)
		defer tt.Close()
		tt.Frame()
		svA.NativeUI.Live["seq:1:idx:1"].SetValue("n", 9)
		tt.Frame()
		if gotB := svB.NativeUI.Live["seq:1:idx:1"].Value("n"); gotB == 9 {
			t.Fatalf("分支会话 B 不应受分支 A 状态修改影响，gotB=%v", gotB)
		}
		assertCleanReactive(t, tt)
	})

	t.Run("regenerate_fresh_state", func(t *testing.T) {
		ctx := context.Background()
		dbPath := filepath.Join(t.TempDir(), "regen.db")
		store, err := session.Open(ctx, dbPath)
		if err != nil {
			t.Fatal(err)
		}
		sum, err := store.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Append(ctx, sum.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "问"}}}); err != nil {
			t.Fatal(err)
		}
		if err := store.Append(ctx, sum.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: uiMD}}}); err != nil {
			t.Fatal(err)
		}
		recs, err := store.Records(ctx, sum.ID)
		if err != nil || len(recs) != 2 || recs[1].Seq != 1 {
			t.Fatalf("初始记录异常：recs=%+v err=%v", recs, err)
		}

		sv := &state.SessionView{
			Id:       sum.ID,
			Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: recs[1].Seq, Text: uiMD, Done: true}},
			NativeUI: state.SessionNativeUIStates{Loaded: true, Raw: map[string]json.RawMessage{}},
		}
		app := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences()), Sessions: []session.Summary{sum}, Views: map[string]*state.SessionView{sum.ID: sv}}
		msgID := ui.NewSignal(1)
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.DynamicOn(msgID.Get, func(id int) {
				uimd.View(uiMD, OptionsForSession(app, nil, pal, "", sum.ID, id, KindReply)).Key(fmt.Sprintf("rg-%d", id))
			})
		}, 800, 500)
		defer tt.Close()
		tt.Frame()
		oldSt := sv.NativeUI.Live["seq:1:idx:1"]
		if oldSt == nil {
			t.Fatalf("旧回答应创建 seq:1:idx:1 状态，keys=%v", sv.NativeUI.Live)
		}
		oldSt.SetValue("n", float64(8))
		oldRaw := oldSt.MarshalState()
		sv.NativeUI.Raw["seq:1:idx:1"] = oldRaw
		if err := store.SaveNativeUIState(ctx, sum.ID, "seq:1:idx:1", oldRaw); err != nil {
			t.Fatal(err)
		}
		tt.Frame()

		// 截断并重新生成：新回答将真实复用 Seq=1。
		if _, err := store.TruncateFrom(ctx, sum.ID, 1); err != nil {
			t.Fatal(err)
		}
		sv.NativeUI.PruneFromSeq(1)
		if err := store.Append(ctx, sum.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: uiMD}}}); err != nil {
			t.Fatal(err)
		}
		recs2, err := store.Records(ctx, sum.ID)
		if err != nil || len(recs2) != 2 || recs2[1].Seq != 1 {
			t.Fatalf("重新生成后新回答应复用 Seq=1：recs=%+v err=%v", recs2, err)
		}
		sv.Messages = []*statetranscript.ChatMessage{{Id: 2, Seq: recs2[1].Seq, Text: uiMD, Done: true}}
		msgID.Set(2)
		tt.Frame()

		newSt := sv.NativeUI.Live["seq:1:idx:1"]
		if newSt == nil {
			t.Fatalf("新回答应创建 seq:1:idx:1 状态，keys=%v", sv.NativeUI.Live)
		}
		if got := newSt.Value("n"); got != float64(2) {
			t.Fatalf("重新生成复用同一序号后应使用默认值 2，不应串用旧值 8，got=%v", got)
		}

		// 改新回答值并验证复制、导出及重开会话均得到新值 6。
		newSt.SetValue("n", float64(6))
		newRaw := newSt.MarshalState()
		sv.NativeUI.Raw["seq:1:idx:1"] = newRaw
		if err := store.SaveNativeUIState(ctx, sum.ID, "seq:1:idx:1", newRaw); err != nil {
			t.Fatal(err)
		}
		copied := nativeui.RenderMarkdownForCopyAtLine(uiMD, func(line int) *nativeui.BlockState {
			return sv.NativeUI.Live[fmt.Sprintf("seq:1:idx:%d", line)]
		})
		if !strings.Contains(copied, "数量: 6") {
			t.Fatalf("复制结果应包含新值 6，got=%q", copied)
		}
		_ = store.Close()

		reopened, err := session.Open(ctx, dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reopened.Close() }()
		saved, err := reopened.LoadNativeUIStates(ctx, sum.ID)
		if err != nil {
			t.Fatal(err)
		}
		reloaded := nativeui.UnmarshalState(saved["seq:1:idx:1"])
		if got := reloaded.Value("n"); got != float64(6) {
			t.Fatalf("重开会话后应恢复新值 6，got=%v raw=%q", got, string(saved["seq:1:idx:1"]))
		}
		assertCleanReactive(t, tt)
	})

	t.Run("stop_local_interactive_but_no_send", func(t *testing.T) {
		var sends int
		sv := &state.SessionView{Id: "stopped", Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 1, Text: uiMD, Done: true, Stopped: true}}, NativeUI: state.SessionNativeUIStates{Loaded: true}}
		app := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences()), Sessions: []session.Summary{{ID: "stopped"}}, Views: map[string]*state.SessionView{"stopped": sv}}
		host := &Host{Deps: Deps{SendNativeUIMessage: func(_, _, _, _ string, _ uint64) bool { sends++; return true }}}
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			uimd.View(uiMD, OptionsForSession(app, host, pal, "", "stopped", 1, KindReply)).Key("stp")
		}, 800, 500)
		defer tt.Close()
		tt.Frame()
		lbl, ok := tt.Find("数量")
		if !ok {
			t.Fatal("停止后的块仍应渲染滑杆")
		}
		y := lbl.Y + lbl.H + 16
		tt.Press(ui.Point{X: lbl.X + 40, Y: y}, 0)
		tt.Frame()
		tt.MoveTo(ui.Point{X: lbl.X + 350, Y: y})
		tt.Frame()
		tt.Release(ui.Point{X: lbl.X + 350, Y: y})
		tt.Frame()
		if got := sv.NativeUI.Live["seq:1:idx:1"].Value("n"); got == 2 || got == 2.0 {
			t.Fatalf("停止后的回复本地滑杆仍应可操作，got=%v", got)
		}
		if btn, ok := tt.Find("发送"); ok {
			tt.ClickAt(ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2})
			tt.Frame()
		}
		if sends != 0 {
			t.Fatalf("停止后的回复点击 send 严禁触发，sends=%d", sends)
		}
		assertCleanReactive(t, tt)
	})

	t.Run("legacy_block_renders_normally", func(t *testing.T) {
		legacyMD := "```ui\n<Card title=\"旧版历史块\"><Stat label=\"耗时\" value=\"12\" unit=\"ms\" /></Card>\n```"
		sv := &state.SessionView{Id: "legacy", Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 1, Text: legacyMD, Done: true}}, NativeUI: state.SessionNativeUIStates{Loaded: true}}
		app := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences()), Sessions: []session.Summary{{ID: "legacy"}}, Views: map[string]*state.SessionView{"legacy": sv}}
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			uimd.View(legacyMD, OptionsForSession(app, nil, pal, "", "legacy", 1, KindReply)).Key("leg")
		}, 800, 400)
		defer tt.Close()
		tt.Frame()
		if !tt.HasText("旧版历史块") || !tt.HasText("12") {
			t.Fatalf("旧块应照常渲染，texts=%q", tt.Texts())
		}
		assertCleanReactive(t, tt)
	})
}
