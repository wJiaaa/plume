// bar.go 导出共享原生旋钮参数栏渲染入口 BuildBar，覆盖 6 类参数控件与重置/发送操作条。
package tweakbar

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BarSpec 定义共享原生旋钮参数栏的渲染输入与响应式只读判定（Theme 为 nil 时自动取当前主题读口）。
type BarSpec struct {
	KeyPrefix  string
	SnapshotID string
	Schema     *Schema
	Theme      ui.Reader[theme.Palette]
	ReadOnly   func() bool
}

// BuildBar 在 UI 主线程渲染指定快照的 6 类原生参数控件分组与重置/发送操作条。
func BuildBar(store *Store, spec BarSpec) {
	if store == nil || spec.Schema == nil || len(spec.Schema.Groups) == 0 {
		return
	}
	r := spec.Theme
	if r == nil {
		r = theme.Reader()
	}
	dirtySig := store.dirtySignal()
	isReadOnly := func() bool { return spec.ReadOnly != nil && spec.ReadOnly() }
	disabledFn := func() bool { return isReadOnly() || !dirtySig.Get() || store.busySig.Get() }

	ui.Column().Key(spec.KeyPrefix+"-tweak-bar").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space10),
		s.BorderWidth(1, 0, 0, 0),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Sidebar), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		for gi, grp := range spec.Schema.Groups {
			g := grp
			grpID := cmp.Or(strings.TrimSpace(g.ID), fmt.Sprintf("grp-%d", gi))
			grpTitle := cmp.Or(strings.TrimSpace(g.Title), grpID)
			ui.Column().Key(spec.KeyPrefix+"-tg-"+SanitizeKey(grpID)).Style(
				s.Width(s.Fill), s.Gap(theme.Space6),
			).Children(func() {
				ui.Text(grpTitle).Style(
					s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.TextMuted),
				)
				for _, ctrl := range g.Controls {
					ct := ctrl
					initVal := store.committed[ct.Key]
					if initVal == nil {
						initVal = ct.Value
					}
					buildControlRow(store, spec.SnapshotID, spec.KeyPrefix+"-tc-"+SanitizeKey(ct.Key), ct, initVal)
				}
			})
		}

		ui.Row().Key(spec.KeyPrefix+"-tweak-actions").Style(
			s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(theme.Space6),
		).Children(func() {
			action.Button(action.ButtonSpec{
				Key:      spec.KeyPrefix + "-tweak-reset",
				Label:    locales.PreviewWebTweakReset,
				Icon:     icons.RotateCcw,
				Tone:     action.ToneGhost,
				Size:     action.SizeXS,
				Disabled: disabledFn,
				OnClick:  func() { store.Reset(spec.SnapshotID) },
			})
			action.Button(action.ButtonSpec{
				Key:      spec.KeyPrefix + "-tweak-send",
				Label:    locales.PreviewWebTweakSend,
				Icon:     icons.Send,
				Tone:     action.TonePrimary,
				Size:     action.SizeXS,
				Disabled: disabledFn,
				OnClick:  func() { store.Send(spec.SnapshotID, ui.Untrack(isReadOnly)) },
			})
		})
	})
}

func buildControlRow(store *Store, snapID, key string, ctrl Control, initVal any) {
	lbl := cmp.Or(strings.TrimSpace(ctrl.Label), strings.TrimSpace(ctrl.Key))
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
		ui.Text(lbl).Style(
			s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Text), s.Width(112),
			s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true),
		)
		buildControlInput(store, snapID, key, lbl, ctrl, initVal)
	})
}

func buildControlInput(store *Store, snapID, key, lbl string, ctrl Control, initVal any) {
	lblFn := func() string { return lbl }
	switch ctrl.Type {
	case ControlToggle:
		checked, _ := initVal.(bool)
		sig := ensureSignal(store.boolSigs, snapID, ctrl.Key, checked)
		form.Switch(key+"-sw", lbl, sig, func(bool) { store.OnEdit(snapID, ctrl.Key) })
	case ControlSlider:
		sig := ensureSignal(store.floatSigs, snapID, ctrl.Key, toFloat64(initVal, ctrl.Min))
		form.Slider(form.SliderSpec{
			Key: key + "-sl", Label: lbl, Value: sig, Min: ctrl.Min, Max: ctrl.Max, Step: ctrl.Step, Width: 148,
			OnPreview: func(float64) { store.OnEdit(snapID, ctrl.Key) },
		})
		ui.Text(func() string { return fmt.Sprintf("%.2g", sig.Get()) }).Style(
			s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted),
		)
	case ControlNumber:
		sig := ensureSignal(store.floatSigs, snapID, ctrl.Key, toFloat64(initVal, ctrl.Min))
		form.NumberField(form.NumberFieldSpec{
			Key: key + "-num", Label: lblFn, Value: sig, Min: ctrl.Min, Max: ctrl.Max, Step: ctrl.Step,
			OnChange: func(float64) { store.OnEdit(snapID, ctrl.Key) },
		})
	case ControlSelect:
		sig := ensureSignal(store.textSigs, snapID, ctrl.Key, stringifyValue(initVal))
		ui.Row().Style(s.Grow(1), s.Wrap(true), s.Gap(theme.Space4)).Children(func() {
			for _, opt := range ctrl.Options {
				o := opt
				lbl := cmp.Or(strings.TrimSpace(o.Label), strings.TrimSpace(o.Value))
				action.Chip(action.ChipSpec{
					Key:      key + "-opt-" + SanitizeKey(o.Value),
					Label:    func() string { return lbl },
					Selected: func() bool { return sig.Get() == o.Value },
					OnClick: func() {
						sig.Set(o.Value)
						store.OnEdit(snapID, ctrl.Key)
					},
				})
			}
		})
	case ControlColor:
		sig := ensureSignal(store.textSigs, snapID, ctrl.Key, stringifyValue(initVal))
		_, _ = form.ColorField(form.ColorFieldSpec{
			Key: key + "-col", Label: lblFn, Value: sig, Width: 124,
			OnChange: func(string) { store.OnEdit(snapID, ctrl.Key) },
		})
	default:
		sig := ensureSignal(store.textSigs, snapID, ctrl.Key, stringifyValue(initVal))
		ui.Row().Style(s.Grow(1), s.MinWidth(100)).Children(func() {
			_, _ = form.TextField(form.TextFieldSpec{
				BoxKey: key + "-box", InputKey: key + "-in", Value: sig, Label: lblFn,
				Height: theme.HeightSM, FontSize: theme.FontCaption,
				OnChange: func(string) { store.OnEdit(snapID, ctrl.Key) },
			})
		})
	}
}
