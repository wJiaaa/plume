package pluginsurface

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"github.com/wJiaaa/plume/pkg/uischema"
)

// Surface 是宿主按帧合批器投递给 UI 层的不可变声明式快照。
// 本包仅依赖 pkg/uischema 与原生 UI 库，编译期严禁引用 pluginhost 或 pluginsdk。
type Surface struct {
	Owner      string
	OwnerName  string
	Generation string
	Revision   uint64
	Document   uischema.Document
}

// ActionCallback 是宿主注入的纯值动作派发回调，携带点击时屏幕快照的实例代际。
type ActionCallback func(owner, generation string, ev uischema.ActionEvent) error

// Palette 汇总渲染声明式插件表面所需的语义色板与圆角梯度。
type Palette struct {
	Sidebar   ui.Color
	Shell     ui.Color
	Card      ui.Color
	CardHover ui.Color
	Elevated  ui.Color
	Input     ui.Color
	Line      ui.Color
	Ink       ui.Color
	InkMuted  ui.Color
	InkFaint  ui.Color
	Accent    ui.Color
	AccentDim ui.Color
	Ok        ui.Color
	Warning   ui.Color
	Danger    ui.Color
	RSM       float32
	RBtn      float32
	RCard     float32
}

type draftState struct {
	generation      string
	revision        uint64
	textValues      map[string]*string
	boolValues      map[string]bool
	selectValues    map[string]string
	validationError string
}

// State 持有主窗口上的插件声明式表面快照及本地表单草稿态（仅在主 UI 线程读写，绝不写入 preferences.json）。
type State struct {
	surfaces []Surface
	drafts   map[string]*draftState
	scroll   ui.ScrollState
	onAction ActionCallback
}

// NewState 创建声明式插件表面渲染状态。
func NewState(onAction ActionCallback) *State {
	return &State{onAction: onAction}
}

// SetActionCallback 更新动作提交回调。
func (st *State) SetActionCallback(fn ActionCallback) {
	if st == nil {
		return
	}
	st.onAction = fn
}

func draftKey(owner, docID string) string {
	return owner + "\x00" + docID
}

// HasSurfaces 返回当前是否存在已投影的声明式插件文档。
func (st *State) HasSurfaces() bool {
	return st != nil && len(st.surfaces) > 0
}

// SetSurfaces 在主线程整体替换来自合批器的不可变 UI 快照列表，
// 同步维护本地表单草稿态（不写入 preferences.json），并丢弃已退出/换代文档的旧草稿。
func (st *State) SetSurfaces(surfaces []Surface) {
	if st == nil {
		return
	}
	if len(surfaces) == 0 {
		st.surfaces = nil
		st.drafts = nil
		return
	}
	next := make([]Surface, len(surfaces))
	alive := make(map[string]struct{}, len(surfaces))
	if st.drafts == nil {
		st.drafts = make(map[string]*draftState, len(surfaces))
	}
	for i, s := range surfaces {
		cp := Surface{
			Owner:      s.Owner,
			OwnerName:  s.OwnerName,
			Generation: s.Generation,
			Revision:   s.Revision,
			Document:   s.Document.Clone(),
		}
		next[i] = cp
		key := draftKey(cp.Owner, cp.Document.ID)
		alive[key] = struct{}{}
		st.syncDraft(key, cp)
	}
	for k := range st.drafts {
		if _, ok := alive[k]; !ok {
			delete(st.drafts, k)
		}
	}
	st.surfaces = next
}

// Surfaces 返回当前已投影的声明式 UI 快照副本（纯读）。
func (st *State) Surfaces() []Surface {
	if st == nil || len(st.surfaces) == 0 {
		return nil
	}
	out := make([]Surface, len(st.surfaces))
	for i, s := range st.surfaces {
		out[i] = Surface{
			Owner:      s.Owner,
			OwnerName:  s.OwnerName,
			Generation: s.Generation,
			Revision:   s.Revision,
			Document:   s.Document.Clone(),
		}
	}
	return out
}

func (st *State) syncDraft(key string, s Surface) {
	if s.Document.Kind != uischema.KindForm && s.Document.Kind != uischema.KindSettings {
		delete(st.drafts, key)
		return
	}
	draft := st.drafts[key]
	if draft == nil || draft.generation != s.Generation || draft.revision != s.Revision {
		draft = &draftState{
			generation:   s.Generation,
			revision:     s.Revision,
			textValues:   make(map[string]*string),
			boolValues:   make(map[string]bool),
			selectValues: make(map[string]string),
		}
		for _, fld := range s.Document.Fields {
			switch fld.Kind {
			case uischema.FieldText:
				v, _ := fld.StringValue()
				val := v
				draft.textValues[fld.ID] = &val
			case uischema.FieldToggle:
				v, _ := fld.BoolValue()
				draft.boolValues[fld.ID] = v
			case uischema.FieldSelect:
				v, _ := fld.StringValue()
				draft.selectValues[fld.ID] = v
			}
		}
		st.drafts[key] = draft
	}
}

// SubmitAction 根据当前最新快照与本地表单草稿构造 ActionEvent，
// 先经 uischema.ValidateAction 校验，全部合法后携带绘制时的实例代际调用注入的动作回调；绝不改写 preferences.json。
func (st *State) SubmitAction(owner, docID, actionID string) error {
	return st.submitAction(owner, "", 0, docID, actionID)
}

// SubmitActionForGeneration 按点击发生时屏幕快照的实例代际 expectedGeneration 提交动作；
// 若当前已换代或已移除则拒绝，绝不把旧代点击串投给新代进程。
func (st *State) SubmitActionForGeneration(owner, expectedGeneration, docID, actionID string) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	return st.submitAction(owner, expectedGeneration, 0, docID, actionID)
}

// SubmitActionForRevision 按按钮绘制时屏幕快照的实例代际 expectedGeneration 与文档修订 expectedRevision 提交动作；
// 若后台已更新到更新修订或换代则直接拒绝，绝不让旧绘制按钮提交未曾展示给用户的后台新修订。
func (st *State) SubmitActionForRevision(owner, expectedGeneration, docID string, expectedRevision uint64, actionID string) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	if expectedRevision == 0 {
		return fmt.Errorf("plugin surface revision must be positive")
	}
	return st.submitAction(owner, expectedGeneration, expectedRevision, docID, actionID)
}

func (st *State) submitAction(owner, expectedGeneration string, expectedRevision uint64, docID, actionID string) error {
	if st == nil {
		return fmt.Errorf("plugin surface state is nil")
	}
	var (
		target Surface
		found  bool
	)
	for _, s := range st.surfaces {
		if s.Owner == owner && s.Document.ID == docID {
			if expectedGeneration != "" && s.Generation != expectedGeneration {
				return fmt.Errorf("plugin surface %s/%s generation mismatch: displayed=%s current=%s", owner, docID, expectedGeneration, s.Generation)
			}
			if expectedRevision != 0 && s.Revision != expectedRevision {
				return fmt.Errorf("plugin surface %s/%s revision mismatch: displayed=%d current=%d", owner, docID, expectedRevision, s.Revision)
			}
			target = s
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("plugin surface %s/%s not found", owner, docID)
	}

	key := draftKey(owner, docID)
	draft := st.drafts[key]
	values := make(map[string]json.RawMessage)

	if target.Document.Kind == uischema.KindForm || target.Document.Kind == uischema.KindSettings {
		for _, fld := range target.Document.Fields {
			switch fld.Kind {
			case uischema.FieldText:
				val := ""
				if draft != nil && draft.textValues[fld.ID] != nil {
					val = *draft.textValues[fld.ID]
				} else if sv, ok := fld.StringValue(); ok {
					val = sv
				}
				raw, err := json.Marshal(val)
				if err != nil {
					return err
				}
				values[fld.ID] = raw
			case uischema.FieldToggle:
				val := false
				if draft != nil {
					val = draft.boolValues[fld.ID]
				} else if bv, ok := fld.BoolValue(); ok {
					val = bv
				}
				raw, err := json.Marshal(val)
				if err != nil {
					return err
				}
				values[fld.ID] = raw
			case uischema.FieldSelect:
				val := ""
				if draft != nil {
					val = draft.selectValues[fld.ID]
				} else if sv, ok := fld.StringValue(); ok {
					val = sv
				}
				raw, err := json.Marshal(val)
				if err != nil {
					return err
				}
				values[fld.ID] = raw
			}
		}
	}

	ev := uischema.ActionEvent{
		DocumentID: target.Document.ID,
		Revision:   target.Revision,
		ActionID:   actionID,
		Values:     values,
	}
	if err := uischema.ValidateAction(target.Document, ev); err != nil {
		if draft != nil {
			draft.validationError = "请检查必填字段与有效选项"
		}
		return err
	}
	if draft != nil {
		draft.validationError = ""
	}
	if st.onAction != nil {
		return st.onAction(owner, target.Generation, ev)
	}
	return nil
}

// BuildDock 仅在存在合法合批快照时使用原生组件投影 card/panel/form/settings，
// 空快照时零节点输出，绝不影响原有主界面、欢迎页与右侧面板布局。
func (st *State) BuildDock(c *ui.Context, p Palette) {
	if st == nil || len(st.surfaces) == 0 {
		return
	}
	ui.Column(c.Key("plugin-surfaces-dock")).Width(308).Shrink(0).FillHeight().
		Background(p.Sidebar).BorderWidth(0, 0, 0, 1).BorderColor(p.Line).Children(func() {
		ui.Scroll(c.Key("plugin-surfaces-scroll")).Grow(1).MinHeight(0).TrackScroll(&st.scroll).Children(func() {
			ui.Column(c).Padding(12, 12, 16, 12).Gap(10).Children(func() {
				for _, s := range st.surfaces {
					st.buildSingleSurface(c, p, s)
				}
			})
		})
	})
}

func (st *State) buildSingleSurface(c *ui.Context, p Palette, s Surface) {
	doc := s.Document
	// 控件键纳入实例代际与文档修订，确保后台换代/换修订后旧按下按钮不会复用新控件身份触发新修订动作。
	keyPrefix := fmt.Sprintf("psurf-%s-%s-%s-r%d", s.Owner, s.Generation, doc.ID, s.Revision)
	ownerLabel := strings.TrimSpace(s.OwnerName)
	if ownerLabel == "" {
		ownerLabel = s.Owner
	}

	bg := p.Card
	if doc.Kind == uischema.KindPanel || doc.Kind == uischema.KindSettings {
		bg = p.Shell
	}

	ui.Column(c.Key(keyPrefix)).FillWidth().Padding(12, 12, 12, 12).Gap(8).
		Radius(p.RCard).Background(bg).Border(1, p.Line).Children(func() {
		// 宿主统一标注来源插件名与表面类型，防止插件冒充宿主系统提示。
		ui.Row(c.Key(keyPrefix + "-meta")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "插件 · "+ownerLabel).FontSize(11).FontWeight(500).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, string(doc.Kind)).FontSize(10.5).TextColor(p.InkFaint).SingleLine()
		})
		ui.Text(c, doc.Title).FontSize(14).FontWeight(600).TextColor(p.Ink)

		switch doc.Kind {
		case uischema.KindCard, uischema.KindPanel:
			st.buildBlocks(c, p, keyPrefix, doc.Body)
		case uischema.KindForm, uischema.KindSettings:
			st.buildFields(c, p, keyPrefix, s)
		}

		if draft := st.drafts[draftKey(s.Owner, doc.ID)]; draft != nil && draft.validationError != "" {
			ui.Text(c, draft.validationError).FontSize(12).TextColor(p.Danger)
		}

		if len(doc.Actions) > 0 {
			ui.Row(c.Key(keyPrefix + "-actions")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				for _, act := range doc.Actions {
					btnKey := keyPrefix + "-act-" + act.ID
					btn := ui.ButtonBase(c.Key(btnKey)).Height(28).Padding(0, 10).Radius(p.RBtn).Center().
						Cursor(ui.CursorPointer).Label(act.Label).Transition(motion.HoverColors())
					if act.EffectiveStyle() == uischema.StylePrimary {
						btn.Background(p.Accent)
						btn.Children(func() {
							ui.Text(c, act.Label).FontSize(12.5).FontWeight(500).TextColor(ui.RGB(255, 255, 255)).SingleLine()
						})
					} else {
						bgBtn := p.CardHover
						if btn.Hovered() {
							bgBtn = p.Elevated
						}
						btn.Background(bgBtn).Border(1, p.Line)
						btn.Children(func() {
							ui.Text(c, act.Label).FontSize(12.5).TextColor(p.Ink).SingleLine()
						})
					}
					owner, gen, docID, displayedRev, actID := s.Owner, s.Generation, doc.ID, s.Revision, act.ID
					btn.OnClick(func() {
						_ = st.SubmitActionForRevision(owner, gen, docID, displayedRev, actID)
					})
				}
			})
		}
	})
}

func (st *State) buildBlocks(c *ui.Context, p Palette, keyPrefix string, blocks []uischema.Block) {
	ui.Column(c.Key(keyPrefix + "-body")).FillWidth().Gap(6).Children(func() {
		for i, blk := range blocks {
			bKey := fmt.Sprintf("%s-blk-%d", keyPrefix, i)
			switch blk.Kind {
			case uischema.BlockText:
				// 文本严格原样按纯文本渲染，禁止 HTML/Markdown/脚本执行。
				ui.Text(c, blk.Text).FontSize(13).LineHeight(1.45).TextColor(p.Ink)
			case uischema.BlockBadge:
				badgeBg, badgeFg := badgeToneColors(p, blk.EffectiveTone())
				ui.Row(c.Key(bKey)).Padding(2, 8, 2, 8).Radius(p.RSM).Background(badgeBg).Children(func() {
					ui.Text(c, blk.Text).FontSize(11.5).FontWeight(500).TextColor(badgeFg).SingleLine()
				})
			}
		}
	})
}

func (st *State) buildFields(c *ui.Context, p Palette, keyPrefix string, s Surface) {
	draft := st.drafts[draftKey(s.Owner, s.Document.ID)]
	if draft == nil {
		return
	}
	ui.Column(c.Key(keyPrefix + "-fields")).FillWidth().Gap(8).Children(func() {
		for _, fld := range s.Document.Fields {
			fKey := keyPrefix + "-fld-" + fld.ID
			switch fld.Kind {
			case uischema.FieldText:
				ptr := draft.textValues[fld.ID]
				if ptr == nil {
					initVal, _ := fld.StringValue()
					ptr = &initVal
					draft.textValues[fld.ID] = ptr
				}
				ui.Column(c.Key(fKey)).FillWidth().Gap(4).Children(func() {
					label := fld.Label
					if fld.Required {
						label += " *"
					}
					ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(p.InkMuted)
					ui.Row(c.Key(fKey+"-box")).FillWidth().Height(30).Padding(0, 8).AlignItems(ui.Center).
						Radius(p.RBtn).Background(p.Input).Border(1, p.Line).Children(func() {
						ui.TextInputBase(c.Key(fKey+"-input"), ptr).
							Label(fld.Label).
							PlaceholderColor(p.InkFaint).
							FontSize(13).TextColor(p.Ink).
							Grow(1).MinWidth(0)
					})
				})

			case uischema.FieldToggle:
				val := draft.boolValues[fld.ID]
				fieldID := fld.ID
				row := ui.ButtonBase(c.Key(fKey)).FillWidth().Height(30).Padding(0, 8).Radius(p.RBtn).
					Cursor(ui.CursorPointer).Label(fld.Label).Transition(motion.HoverColors())
				bg := ui.Transparent
				if row.Hovered() {
					bg = p.CardHover
				}
				row.Background(bg)
				row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, fld.Label).FontSize(13).TextColor(p.Ink).Grow(1).MinWidth(0)
						stateLabel := "关"
						pillBg := p.Elevated
						pillFg := p.InkMuted
						if val {
							stateLabel = "开"
							pillBg = p.AccentDim
							pillFg = p.Accent
						}
						ui.Row(c).Padding(2, 8, 2, 8).Radius(p.RSM).Background(pillBg).Children(func() {
							ui.Text(c, stateLabel).FontSize(11.5).FontWeight(500).TextColor(pillFg).SingleLine()
						})
					})
				})
				row.OnClick(func() {
					draft.boolValues[fieldID] = !draft.boolValues[fieldID]
				})

			case uischema.FieldSelect:
				cur := draft.selectValues[fld.ID]
				fieldID := fld.ID
				ui.Column(c.Key(fKey)).FillWidth().Gap(4).Children(func() {
					ui.Text(c, fld.Label).FontSize(12).FontWeight(500).TextColor(p.InkMuted)
					ui.Row(c.Key(fKey + "-opts")).FillWidth().Gap(6).Children(func() {
						for _, opt := range fld.Options {
							selected := cur == opt.ID
							optID := opt.ID
							ob := ui.ButtonBase(c.Key(fKey+"-opt-"+opt.ID)).Height(26).Padding(0, 8).Radius(p.RSM).Center().
								Cursor(ui.CursorPointer).Label(opt.Label).Transition(motion.HoverColors())
							if selected {
								ob.Background(p.AccentDim).Border(1, p.Accent)
								ob.Children(func() {
									ui.Text(c, opt.Label).FontSize(12).FontWeight(500).TextColor(p.Accent).SingleLine()
								})
							} else {
								ob.Background(p.Input).Border(1, p.Line)
								ob.Children(func() {
									ui.Text(c, opt.Label).FontSize(12).TextColor(p.InkMuted).SingleLine()
								})
							}
							ob.OnClick(func() {
								draft.selectValues[fieldID] = optID
							})
						}
					})
				})
			}
		}
	})
}

func badgeToneColors(p Palette, tone uischema.Tone) (bg, fg ui.Color) {
	switch tone {
	case uischema.ToneInfo:
		return p.AccentDim, p.Accent
	case uischema.ToneSuccess:
		return p.Ok.Alpha(0.14), p.Ok
	case uischema.ToneWarning:
		return p.Warning.Alpha(0.16), p.Warning
	default:
		return p.Elevated, p.InkMuted
	}
}
