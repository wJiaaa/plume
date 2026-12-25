// harness_test.go 提供「拍档」视图无头测试的内存插件桥、假宿主依赖与同窗口页面+左栏测试器。
package bots

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

var testAvatarKeys = []string{
	"fox", "cat", "shiba", "owl", "bear", "rabbit", "panda", "otter",
	"penguin", "koala", "deer", "squirrel", "whale", "hedgehog", "duck", "sheep",
}

// testModels 是假宿主的模型列表：两个文本模型和一个外部引擎（拍档不能选外部引擎）。
var testModels = []pluginsurface.ModelInfo{
	{ID: "opus", ModelID: "claude-opus", Name: "Opus", Provider: "Anthropic"},
	{ID: "sonnet", ModelID: "claude-sonnet", Name: "Sonnet", Provider: "Anthropic"},
	{ID: "codex", Name: "Codex", Engine: true},
}

var testAvatarNames = map[string]string{"fox": "小狐狸", "cat": "小猫", "bear": "小熊"}

var testNow = time.Date(2026, 12, 17, 15, 30, 0, 0, time.Local)

// fakeBridge 是内存版 plume.bots 插件：记录每次 RPC，按方法注入错误。
type fakeBridge struct {
	bots   []botRecord
	nextID int
	calls  []string
	args   map[string][]json.RawMessage
	subs   []func(string, json.RawMessage)
	errs   map[string]error
	// hold 指定的方法先不回复，等 release 再回，模拟慢请求。
	hold     string
	held     []func()
	clockMs  int64
	unsubbed int
	groups   *groupFake
	skills   map[string]*skillsResult
	// memory 按拍档 ID 存它记住的事。
	memory map[string][]string
}

func newFakeBridge(seed ...botRecord) *fakeBridge {
	return &fakeBridge{
		bots:    append([]botRecord(nil), seed...),
		args:    map[string][]json.RawMessage{},
		errs:    map[string]error{},
		clockMs: testNow.UnixMilli(),
	}
}

func (b *fakeBridge) subscribe(fn func(string, json.RawMessage)) func() {
	idx := len(b.subs)
	b.subs = append(b.subs, fn)
	return func() {
		if b.subs[idx] != nil {
			b.subs[idx] = nil
			b.unsubbed++
		}
	}
}

func (b *fakeBridge) emitChanged() {
	for _, fn := range b.subs {
		if fn != nil {
			fn(topicChanged, json.RawMessage(`{}`))
		}
	}
}

func (b *fakeBridge) count(method string) int {
	n := 0
	for _, m := range b.calls {
		if m == method {
			n++
		}
	}
	return n
}

func (b *fakeBridge) lastArgs(method string) map[string]any {
	list := b.args[method]
	if len(list) == 0 {
		return nil
	}
	out := map[string]any{}
	_ = json.Unmarshal(list[len(list)-1], &out)
	return out
}

func (b *fakeBridge) call(method string, args json.RawMessage, done func(json.RawMessage, error)) {
	b.calls = append(b.calls, method)
	b.args[method] = append(b.args[method], append(json.RawMessage(nil), args...))
	res, err := b.dispatch(method, args)
	if method == b.hold {
		b.held = append(b.held, func() { done(res, err) })
		return
	}
	done(res, err)
}

// release 交回 hold 压住的回复。
func (b *fakeBridge) release() {
	held := b.held
	b.hold, b.held = "", nil
	for _, fn := range held {
		fn()
	}
}

func (b *fakeBridge) find(id string) int {
	return slices.IndexFunc(b.bots, func(x botRecord) bool { return x.ID == id })
}

func (b *fakeBridge) dispatch(method string, raw json.RawMessage) (json.RawMessage, error) {
	if err := b.errs[method]; err != nil {
		return nil, err
	}
	b.clockMs++
	switch method {
	case rpcList:
		list := make([]botRecord, len(b.bots))
		for i, x := range b.bots {
			x.Instructions = ""
			list[i] = x
		}
		return json.Marshal(listResult{Bots: list})
	case rpcGet:
		var req idArgs
		_ = json.Unmarshal(raw, &req)
		if i := b.find(req.ID); i >= 0 {
			return json.Marshal(botResult{Bot: b.bots[i]})
		}
		return nil, errors.New("not found")
	case rpcCreate:
		var req botPatch
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		b.nextID++
		for b.find(fmt.Sprintf("b%012x", b.nextID)) >= 0 {
			b.nextID++
		}
		rec := botRecord{
			ID:        fmt.Sprintf("b%012x", b.nextID),
			SessionID: fmt.Sprintf("s-%d", b.nextID),
			CreatedAt: b.clockMs,
			UpdatedAt: b.clockMs,
		}
		applyPatch(&rec, req)
		b.bots = append(b.bots, rec)
		return json.Marshal(botResult{Bot: rec})
	case rpcUpdate:
		var req botPatch
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		i := b.find(req.ID)
		if i < 0 {
			return nil, errors.New("not found")
		}
		applyPatch(&b.bots[i], req)
		b.bots[i].UpdatedAt = b.clockMs
		return json.Marshal(botResult{Bot: b.bots[i]})
	case rpcDelete:
		var req idArgs
		_ = json.Unmarshal(raw, &req)
		i := b.find(req.ID)
		if i < 0 {
			return nil, errors.New("not found")
		}
		b.bots = slices.Delete(b.bots, i, i+1)
		return json.RawMessage(`{"ok":true,"archived":true}`), nil
	}
	if b.groups != nil {
		if res, err, ok := b.groups.dispatch(b, method, raw); ok {
			return res, err
		}
	}
	if res, err, ok := b.dispatchSkills(method, raw); ok {
		return res, err
	}
	if res, err, ok := b.dispatchMemory(method, raw); ok {
		return res, err
	}
	return nil, errors.New("unknown method " + method)
}

func applyPatch(rec *botRecord, p botPatch) {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&rec.Name, p.Name)
	set(&rec.Avatar, p.Avatar)
	set(&rec.Description, p.Description)
	set(&rec.Instructions, p.Instructions)
	set(&rec.Permission, p.Permission)
	set(&rec.Model, p.Model)
	if p.Pinned != nil {
		rec.Pinned = *p.Pinned
	}
	if p.Muted != nil {
		rec.Muted = *p.Muted
	}
	if p.MemoryOff != nil {
		rec.MemoryOff = *p.MemoryOff
	}
	if p.AllowPeerContact != nil {
		rec.AllowPeerContact = *p.AllowPeerContact
	}
}

// fakeHost 是假宿主：会话状态、全局权限、私聊与模型菜单都只留痕不落地。
type fakeHost struct {
	metas      map[string]sessionMeta
	metaRev    *ui.Signal[uint64]
	global     *ui.Signal[string]
	models     []pluginsurface.ModelInfo
	chats      []string
	chatSpecs  map[string]chatSpec
	pickerSel  map[string]string
	pickerPick map[string]func(string)
	bmp        *ui.Bitmap
	readOnly   []string
	lives      map[string]memberLive
	// picks 是选择文件对话框要「选中」的路径；为空时视作用户取消。
	picks []string
	// strip 是宿主的附件条；为 nil 时群输入框退回文件名芯片。
	strip func(spec pluginsurface.AttachmentStripSpec)
	// projects 是 Plume 里的项目；folder 是选择文件夹对话框要「选中」的目录，为空时视作取消。
	projects []pluginsurface.ProjectInfo
	folder   string
	// panelScopes 记下页面每次声明的面板作用域；panelTabs 记下每次在右侧面板打开的页签。
	panelScopes []pluginsurface.PanelScope
	panelTabs   []pluginsurface.PanelTabSpec
	// requests 按 Key 记下页面挂上的请求卡。
	requests map[string]pluginsurface.RequestsSpec
}

func newFakeHost() *fakeHost {
	return &fakeHost{
		metas:      map[string]sessionMeta{},
		metaRev:    ui.NewSignal(uint64(0)),
		global:     ui.NewSignal("auto"),
		models:     testModels,
		chatSpecs:  map[string]chatSpec{},
		pickerSel:  map[string]string{},
		pickerPick: map[string]func(string){},
		bmp:        ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8))),
		lives:      map[string]memberLive{},
		requests:   map[string]pluginsurface.RequestsSpec{},
	}
}

func (h *fakeHost) setLive(sid string, l memberLive) {
	h.lives[sid] = l
	h.metaRev.Set(h.metaRev.Peek() + 1)
}

func (h *fakeHost) setMeta(sid string, m sessionMeta) {
	h.metas[sid] = m
	h.metaRev.Set(h.metaRev.Peek() + 1)
}

// native 返回宿主交给视图的通用能力与拍档专属头像依赖；kit 是视图内部包了一层判空与默认值的同一份能力。
func (h *fakeHost) native() Deps {
	return Deps{
		Avatar: AvatarHost{
			Keys: testAvatarKeys,
			Bitmap: func(key string) *ui.Bitmap {
				if slices.Contains(testAvatarKeys, key) {
					return h.bmp
				}
				return nil
			},
			Name: func(key string) string { return testAvatarNames[key] },
		},
		NativeHost: pluginsurface.NativeHost{
			ListRow: fakeListRow,
			Session: func(sid string) sessionMeta {
				_ = h.metaRev.Get()
				return h.metas[sid]
			},
			Chat: func(spec chatSpec) {
				h.chats = append(h.chats, spec.SessionID)
				h.chatSpecs[spec.SessionID] = spec
				if spec.ReadOnly {
					h.readOnly = append(h.readOnly, spec.SessionID)
				}
				ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
					ui.Text(func() string { return "chat:" + spec.SessionID })
					if spec.EmptySlot != nil {
						spec.EmptySlot()
					}
					if spec.AboveComposer != nil {
						spec.AboveComposer()
					}
				})
			},
			Models: func() []pluginsurface.ModelInfo {
				_ = h.metaRev.Get()
				return h.models
			},
			DefaultModel: func() string { return "opus" },
			ModelMenu: func(o modelMenuSpec) {
				h.pickerSel[o.Key] = o.Selected
				h.pickerPick[o.Key] = o.OnSelect
				ui.Text(func() string { return "model:" + o.Selected })
			},
			Permission:      h.global.Get,
			AttachmentStrip: h.strip,
			Projects:        func() []pluginsurface.ProjectInfo { return h.projects },
			PickFolder: func(done func(string)) {
				if h.folder != "" {
					done(h.folder)
				}
			},
			PickFiles: func(done func([]string)) {
				if len(h.picks) > 0 {
					done(h.picks)
				}
			},
			Live: func(sid string) memberLive {
				_ = h.metaRev.Get()
				return h.lives[sid]
			},
			PanelScope:   func(sc pluginsurface.PanelScope) { h.panelScopes = append(h.panelScopes, sc) },
			OpenPanelTab: func(spec pluginsurface.PanelTabSpec) { h.panelTabs = append(h.panelTabs, spec) },
			Requests:     func(spec pluginsurface.RequestsSpec) { h.requests[spec.Key] = spec },
		},
	}
}

func (h *fakeHost) kit() hostKit { return hostKit{h.native()} }

type botsEnv struct {
	t      *testing.T
	bridge *fakeBridge
	host   *fakeHost
	tt     *ui.Tester
	shown  *ui.Signal[bool]
	dark   *ui.Signal[bool]
	// motion 为真时按正常动效渲染；nil 或假时减少动效。
	motion *ui.Signal[bool]
}

func (e *botsEnv) view(slotID, surfaceID string, cache *pluginsurface.ViewCache) pluginsurface.View {
	return pluginsurface.View{
		PluginID: "plume.bots", SlotID: slotID, SurfaceID: surfaceID, WindowID: "w-test",
		InstanceGeneration: "gen-1", MountSeq: 1,
		Width: ui.NewSignal(float32(840)), Height: ui.NewSignal(float32(720)), Shown: e.shown,
		Call: e.bridge.call, Subscribe: e.bridge.subscribe, Cache: cache,
	}
}

// newBotsEnv 在同一窗口里并排挂载左栏与主区，二者共享工作区。
func newBotsEnv(t *testing.T, bridge *fakeBridge, host *fakeHost) *botsEnv {
	t.Helper()
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })
	e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(false)}
	cache := pluginsurface.NewMemoryViewCache()
	sideView := e.view("bots-sidebar", "ext:plume.bots:bots-sidebar", cache)
	pageView := e.view("bots", "ext:plume.bots:bots", cache)
	native := host.native()
	e.tt = ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: true}
		}))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(260), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
				BuildSidebar(sideView, native)
			})
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				BuildPage(pageView, native)
			})
		})
	}, 1100, 760)
	e.tt.SetLocale("zh-Hans")
	t.Cleanup(e.tt.Close)
	e.settle()
	return e
}

func (e *botsEnv) settle() {
	for range 4 {
		e.tt.Frame()
	}
}

func (e *botsEnv) workspace() *botsWorkspace {
	return botsWorkspaces["win:w-test"]
}

func (e *botsEnv) click(label string) {
	e.t.Helper()
	if err := e.tt.Click(label); err != nil {
		e.t.Fatalf("点击 %q 失败: %v\ntexts=%q", label, err, e.tt.Texts())
	}
	e.settle()
}

// focusField 按无障碍名称点中文本框：可见字段标题与输入框同名时，按文字查找会先命中标题。
func (e *botsEnv) focusField(name string) {
	e.t.Helper()
	info, ok := e.tt.AccessByRole(ui.RoleTextField, name)
	if !ok {
		e.t.Fatalf("找不到文本框 %q", name)
	}
	e.tt.ClickAt(info.Bounds.Center())
	e.settle()
}

// fieldValue 按无障碍名称读文本框里现在的文字。
func (e *botsEnv) fieldValue(name string) string {
	e.t.Helper()
	info, ok := e.tt.AccessByRole(ui.RoleTextField, name)
	if !ok {
		e.t.Fatalf("找不到文本框 %q", name)
	}
	return info.Value
}

func (e *botsEnv) assertClean() {
	e.t.Helper()
	if u := e.tt.Untracked(); len(u) > 0 {
		e.t.Fatalf("未追踪的信号读取: %v", u)
	}
	if w := e.tt.OwnedWrites(); len(w) > 0 {
		e.t.Fatalf("构建体内写信号: %v", w)
	}
	if se := e.tt.StaticEffects(); len(se) > 0 {
		e.t.Fatalf("没有依赖的副作用: %v", se)
	}
}

func seedBot(id, name, avatar, sessionID string, createdAt int64) botRecord {
	return botRecord{ID: id, Name: name, Avatar: avatar, Model: "opus", SessionID: sessionID, CreatedAt: createdAt, UpdatedAt: createdAt}
}
