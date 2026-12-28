// native_deps.go 提供内置原生视图共享的模型选择器选项与弹窗渲染辅助（供 NativeHost 消费），以及跨会话跳转与外部引擎元信息查询。
package collab

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	turnengine "plume/internal/plugin/engine"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
)

type pickerReq struct {
	key, selected                         string
	compact, preferTop                    bool
	noFollow, noEngines                   bool
	width                                 float32
	followDefaultLabel, followDefaultHint func() string
	placeholder                           func() string
	effort                                *modelpicker.EffortSpec
	disabled                              func() bool
	onBeforeOpen                          func()
	onOpenChange                          func(bool)
	openNow                               *ui.Signal[uint64]
	onSelect                              func(string)
}

func (h *Host) newPickerRenderer(v pluginsurface.View) func(pickerReq) {
	states := map[string]*modelpicker.State{}
	ui.OnCleanup(func() {
		for k, st := range states {
			st.Close()
			delete(states, k)
		}
	})
	readOpts := func() []modelpicker.Option {
		if h == nil || h.app == nil {
			return nil
		}
		_ = h.app.ModelCatalogRev()
		return state.ComposerModelPickerOptions(h.app.Models)
	}
	readTextOpts := func() []modelpicker.Option {
		if h == nil || h.app == nil {
			return nil
		}
		_ = h.app.ModelCatalogRev()
		models := make([]state.ComposerModel, 0, len(h.app.Models))
		for _, m := range h.app.Models {
			if !m.EngineMeta().IsExternalEngine() {
				models = append(models, m)
			}
		}
		return state.ComposerModelPickerOptions(models)
	}
	return func(req pickerReq) {
		scopeKey := fmt.Sprintf("%s|%s|%s|%s", v.WindowID, v.PaneID, v.SurfaceID, req.key)
		st := states[scopeKey]
		if st == nil {
			st = &modelpicker.State{}
			states[scopeKey] = st
		}
		sel := strings.TrimSpace(req.selected)
		followLbl := req.followDefaultLabel
		switch {
		case req.noFollow:
			// 空文案让菜单不出现「跟随默认模型」这一项，只能选具体模型。
			followLbl = func() string { return "" }
		case followLbl == nil:
			followLbl = locales.SettingsSideChatModelFollow
		}
		opts := readOpts
		if req.noEngines {
			opts = readTextOpts
		}
		readSel := func() string { return sel }
		notifyOpen := func(open bool) {
			if req.onOpenChange != nil {
				req.onOpenChange(open)
			}
		}
		closeOthers := func() {
			for k, other := range states {
				if k != scopeKey {
					other.Close()
				}
			}
			if req.onBeforeOpen != nil {
				req.onBeforeOpen()
			}
		}
		if req.openNow != nil {
			first := true
			ui.Watch(req.openNow.Get, func(cur, _ uint64) {
				if first {
					first = false
				} else if cur > 0 && !st.IsOpen() {
					closeOthers()
					st.SetOpen(true)
					notifyOpen(true)
				}
			})
		}
		trigLbl := followLbl
		if req.placeholder != nil {
			trigLbl = req.placeholder
		}
		trigSpec := modelpicker.TriggerSpec{
			Key:                scopeKey + "-trigger",
			SelectedID:         readSel,
			Options:            opts,
			FollowDefaultLabel: trigLbl,
			Effort:             req.effort,
			Width:              cmp.Or(req.width, float32(168)),
			Disabled:           req.disabled,
			OnClick: func() {
				if req.disabled == nil || !req.disabled() {
					if !st.IsOpen() {
						closeOthers()
					}
					st.Toggle()
					notifyOpen(st.IsOpen())
				}
			},
		}
		if req.compact {
			modelpicker.BuildCompactTrigger(st, trigSpec)
		} else {
			modelpicker.BuildTrigger(st, trigSpec)
		}
		place := overlay.PlacementBottom
		if req.preferTop {
			place = overlay.PlacementTop
		}
		modelpicker.BuildPopover(st, modelpicker.Spec{
			Key:                scopeKey + "-popover",
			SelectedID:         readSel,
			Options:            opts,
			FollowDefaultLabel: followLbl,
			FollowDefaultHint:  req.followDefaultHint,
			Effort:             req.effort,
			Placement:          place,
			Align:              overlay.AlignEnd,
			OnClose:            func() { notifyOpen(false) },
			OnSelect: func(modelID string) {
				if req.onSelect != nil {
					req.onSelect(strings.TrimSpace(modelID))
				}
				notifyOpen(false)
			},
		})
	}
}

// OpenSession 须在 UI 主线程调用：校验目标会话存在后原地切焦或在分屏窗格打开。
func (h *Host) OpenSession(targetSessionID string, split bool) error {
	sid := strings.TrimSpace(targetSessionID)
	if sid == "" {
		return errors.New("target sessionId is required")
	}
	if h == nil || h.app == nil {
		return errors.New("host unavailable")
	}
	if _, ok := h.app.FindSession(sid); !ok {
		return fmt.Errorf("session %q not found", sid)
	}
	if !split {
		if h.sessions == nil {
			return errors.New("session controller unavailable")
		}
		h.sessions.OpenSession(sid)
		return nil
	}
	if h.deps.OpenSplitSession == nil || !h.deps.OpenSplitSession(sid) {
		return errors.New("failed to open split session")
	}
	return nil
}

// EngineMeta 查询指定外部引擎提供方的展示名称与图标名。
func (h *Host) EngineMeta(provider string) (string, string, bool) {
	if rt := h.pluginRuntime(); rt != nil {
		meta, ok := turnengine.LookupEngineDisplayMeta(rt.AgentRegistry(), provider)
		return meta.DisplayName, meta.Icon, ok
	}
	return "", "", false
}
