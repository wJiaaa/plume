package shell

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/design"
)

// PluginSurface 是宿主按帧合批器投递给主壳的不可变声明式 UI 快照。
// 主壳仅消费值快照与纯回调，不持有任何 pluginhost / pluginsdk 引用。
type PluginSurface struct {
	Owner      string
	OwnerName  string
	Generation string
	Revision   uint64
	Document   uischema.Document
}

type pluginDraftState struct {
	generation      string
	revision        uint64
	textValues      map[string]*string
	boolValues      map[string]bool
	selectValues    map[string]string
	validationError string
}

func surfaceDraftKey(owner, docID string) string {
	return owner + "\x00" + docID
}

// SetPluginSurfaces 在主线程整体替换来自合批器的不可变 UI 快照列表，
// 同步维护本地表单草稿态（不写入 preferences.json），并丢弃已退出/换代文档的旧草稿。
func (a *App) SetPluginSurfaces(surfaces []PluginSurface) {
	if len(surfaces) == 0 {
		a.pluginSurfaces = nil
		a.pluginDrafts = nil
		return
	}
	next := make([]PluginSurface, len(surfaces))
	alive := make(map[string]struct{}, len(surfaces))
	if a.pluginDrafts == nil {
		a.pluginDrafts = make(map[string]*pluginDraftState, len(surfaces))
	}
	for i, s := range surfaces {
		cp := PluginSurface{
			Owner:      s.Owner,
			OwnerName:  s.OwnerName,
			Generation: s.Generation,
			Revision:   s.Revision,
			Document:   s.Document.Clone(),
		}
		next[i] = cp
		key := surfaceDraftKey(cp.Owner, cp.Document.ID)
		alive[key] = struct{}{}
		a.syncSurfaceDraft(key, cp)
	}
	for k := range a.pluginDrafts {
		if _, ok := alive[k]; !ok {
			delete(a.pluginDrafts, k)
		}
	}
	a.pluginSurfaces = next
}

// PluginSurfaces 返回当前已投影的声明式 UI 快照副本（纯读）。
func (a *App) PluginSurfaces() []PluginSurface {
	if len(a.pluginSurfaces) == 0 {
		return nil
	}
	out := make([]PluginSurface, len(a.pluginSurfaces))
	for i, s := range a.pluginSurfaces {
		out[i] = PluginSurface{
			Owner:      s.Owner,
			OwnerName:  s.OwnerName,
			Generation: s.Generation,
			Revision:   s.Revision,
			Document:   s.Document.Clone(),
		}
	}
	return out
}

func (a *App) syncSurfaceDraft(key string, s PluginSurface) {
	if s.Document.Kind != uischema.KindForm && s.Document.Kind != uischema.KindSettings {
		delete(a.pluginDrafts, key)
		return
	}
	draft := a.pluginDrafts[key]
	if draft == nil || draft.generation != s.Generation || draft.revision != s.Revision {
		draft = &pluginDraftState{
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
		a.pluginDrafts[key] = draft
	}
}

// SubmitPluginAction 根据当前最新快照与本地表单草稿构造 ActionEvent，
// 先经 uischema.ValidateAction 校验，全部合法后携带绘制时的实例代际调用注入的动作回调；绝不改写 preferences.json。
func (a *App) SubmitPluginAction(owner, docID, actionID string) error {
	return a.submitPluginAction(owner, "", 0, docID, actionID)
}

// SubmitPluginActionForGeneration 按点击发生时屏幕快照的实例代际 expectedGeneration 提交动作；
// 若当前已换代或已移除则拒绝，绝不把旧代点击串投给新代进程。
func (a *App) SubmitPluginActionForGeneration(owner, expectedGeneration, docID, actionID string) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	return a.submitPluginAction(owner, expectedGeneration, 0, docID, actionID)
}

// SubmitPluginActionForRevision 按按钮绘制时屏幕快照的实例代际 expectedGeneration 与文档修订 expectedRevision 提交动作；
// 若后台已更新到更新修订或换代则直接拒绝，绝不让旧绘制按钮提交未曾展示给用户的后台新修订。
func (a *App) SubmitPluginActionForRevision(owner, expectedGeneration, docID string, expectedRevision uint64, actionID string) error {
	if expectedGeneration == "" {
		return fmt.Errorf("plugin surface generation is empty")
	}
	if expectedRevision == 0 {
		return fmt.Errorf("plugin surface revision must be positive")
	}
	return a.submitPluginAction(owner, expectedGeneration, expectedRevision, docID, actionID)
}

func (a *App) submitPluginAction(owner, expectedGeneration string, expectedRevision uint64, docID, actionID string) error {
	var (
		target PluginSurface
		found  bool
	)
	for _, s := range a.pluginSurfaces {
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

	key := surfaceDraftKey(owner, docID)
	draft := a.pluginDrafts[key]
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
	if a.onPluginAction != nil {
		return a.onPluginAction(owner, target.Generation, ev)
	}
	return nil
}

// buildPluginSurfaces 仅在存在合法合批快照时使用原生组件投影 card/panel/form/settings，
// 空快照时零节点输出，绝不影响原有主界面与欢迎页居中布局。
func (a *App) buildPluginSurfaces(c *ui.Context, p design.Palette) {
	if len(a.pluginSurfaces) == 0 {
		return
	}
	ui.Column(c.Key("plugin-surfaces-dock")).Width(308).Shrink(0).FillHeight().
		Background(p.Sidebar).BorderWidth(0, 0, 0, 1).BorderColor(p.Line).Children(func() {
		ui.Scroll(c.Key("plugin-surfaces-scroll")).Grow(1).MinHeight(0).TrackScroll(&a.pluginScroll).Children(func() {
			ui.Column(c).Padding(12, 12, 16, 12).Gap(10).Children(func() {
				for _, s := range a.pluginSurfaces {
					a.buildSinglePluginSurface(c, p, s)
				}
			})
		})
	})
}

func (a *App) buildSinglePluginSurface(c *ui.Context, p design.Palette, s PluginSurface) {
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
			a.buildSurfaceBlocks(c, p, keyPrefix, doc.Body)
		case uischema.KindForm, uischema.KindSettings:
			a.buildSurfaceFields(c, p, keyPrefix, s)
		}

		if draft := a.pluginDrafts[surfaceDraftKey(s.Owner, doc.ID)]; draft != nil && draft.validationError != "" {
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
						_ = a.SubmitPluginActionForRevision(owner, gen, docID, displayedRev, actID)
					})
				}
			})
		}
	})
}

func (a *App) buildSurfaceBlocks(c *ui.Context, p design.Palette, keyPrefix string, blocks []uischema.Block) {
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

func (a *App) buildSurfaceFields(c *ui.Context, p design.Palette, keyPrefix string, s PluginSurface) {
	draft := a.pluginDrafts[surfaceDraftKey(s.Owner, s.Document.ID)]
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

func badgeToneColors(p design.Palette, tone uischema.Tone) (bg, fg ui.Color) {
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
