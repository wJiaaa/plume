// ext_hub_connector_tools_list.go 承载连接器工具免审批弹窗的分组滚动列表、原生开关行、
// 高风险原生确认框、批量审批写盘逻辑，以及连接器卡片上的工具摘要入口按钮。
package extensions

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func buildToolsModalList(
	lc extmarket.LiveColors,
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	readItem func() (stateext.ConnectorItem, bool),
	ms *toolsModalState,
	ic Icons,
) {
	// 因为分组归属仅依赖工具清单与搜索词而非开关状态，所以按组缓存主题列表，
	// 拨动单个开关时无需重建行节点，完整保留原生 Switch 弹性过渡动画。
	groupMemos := [toolGroupCount]*ui.Memo[[]string]{}
	for g := toolRiskGroup(0); g < toolGroupCount; g++ {
		group := g
		groupMemos[group] = ui.NewMemoFunc(func() []string {
			_ = sig.Rev.Get()
			cur, ok := readItem()
			if !ok {
				return nil
			}
			return filteredGroupSubjects(cur, ms.query.Get(), group)
		}, slices.Equal)
	}
	hasMatched := func() bool {
		for _, m := range groupMemos {
			if len(m.Get()) > 0 {
				return true
			}
		}
		return false
	}

	var listView ui.Element
	ms.holdHeight = func() {
		if h := listView.LayoutBounds().H; h > ms.floor.Peek() {
			ms.floor.Set(h)
		}
	}
	extmarket.WatchAfterInit(ms.query.Get, func(string) {
		ms.holdHeight()
		ms.scroll.ScrollTo(0, 0)
	})

	listView = layout.NativeScroll("ext-conn-tools-scroll-"+serverID, ms.scroll, layout.NativeScrollOptions{
		MinHeight:      96,
		MaxHeight:      480,
		Grow:           true,
		Shrink:         true,
		AlwaysShowBar:  true,
		EdgeFadeColor:  theme.ColorOf(lc.R, func(cur theme.Palette) s.Color { return cur.Float }),
		EdgeFadeHeight: 20,
		OnScrollElement: func(sc ui.Element) {
			sc.Label(locales.ExtConnectorToolsToggle)
		},
	}, func() {
		ui.Column().Key("ext-conn-tools-body-"+serverID).Style(
			s.Width(s.Fill), s.MinHeight(func() s.Length { return s.Px(ms.floor.Get()) }),
		).Children(func() {
			buildToolsModalEmptyOrFallback(lc, sig, host, serverID, readItem, ms, ic)
			ui.Show(func() bool {
				_ = sig.Rev.Get()
				cur, ok := readItem()
				return ok && len(cur.Tools) > 0 && !hasMatched()
			}, func() {
				ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Padding(theme.Space24, 0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(locales.ExtConnectorToolsEmptyFilter).Style(s.FontSize(theme.FontSmall), s.TextColor(lc.InkMuted))
				})
			})
			ui.Show(hasMatched, func() {
				groupTitles := [toolGroupCount]func() string{
					locales.ExtConnectorToolReadOnly,
					locales.ExtConnectorGroupWrite,
					locales.ExtConnectorToolDestructive,
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space16), s.Padding(theme.Space4, theme.Space10, theme.Space4, 0)).Children(func() {
					for g := toolRiskGroup(0); g < toolGroupCount; g++ {
						group := g
						memo := groupMemos[group]
						titleFn := groupTitles[group]
						ui.Show(func() bool { return len(memo.Get()) > 0 }, func() {
							buildToolsGroupSection(lc, sig, host, serverID, group, titleFn, memo, readItem, ms)
						})
					}
				})
			})
		})
	})
}

func buildToolsGroupSection(
	lc extmarket.LiveColors,
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	group toolRiskGroup,
	titleFn func() string,
	subjects *ui.Memo[[]string],
	readItem func() (stateext.ConnectorItem, bool),
	ms *toolsModalState,
) {
	ui.Column().Key("ext-conn-group-"+strconv.Itoa(int(group))).Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Padding(0, theme.Space4, theme.Space4, theme.Space4)).Children(func() {
			titleAttr := s.TextColor(lc.InkMuted)
			if group == toolGroupDanger {
				titleAttr = s.TextColor(lc.Danger)
			}
			ui.Text(titleFn).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), titleAttr)
			ui.Text(func() string { return strconv.Itoa(len(subjects.Get())) }).Style(
				s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.TextColor(lc.InkFaint),
			)
		})
		ui.For(subjects, func(subj string) string { return subj }, func(subject string) {
			buildToolsModalRow(lc, sig, host, serverID, subject, readItem, ms)
		})
	})
}

func buildToolsModalRow(
	lc extmarket.LiveColors,
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	subject string,
	readItem func() (stateext.ConnectorItem, bool),
	ms *toolsModalState,
) {
	initTool, initAllow, ok := lookupConnectorTool(readItem, subject)
	if !ok {
		return
	}
	allowSig := ui.NewSignal(initAllow)
	extmarket.SyncSignalOnRev(sig.Rev, allowSig, func() bool {
		if _, allowed, found := lookupConnectorTool(readItem, subject); found {
			return allowed
		}
		return allowSig.Peek()
	})

	rawName := firstNonEmpty(initTool.RawName, initTool.Name)
	desc := strings.TrimSpace(initTool.Description)
	ui.Row().Key("ext-conn-tool-row-"+serverID+"-"+subject).Style(
		s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween),
		s.Gap(theme.Space12), s.Padding(theme.Space6, theme.Space4),
		theme.StyleOf(lc.R, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RSM),
				s.Hover(s.Background(cur.CardHover)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Children(func() {
		text := ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2))
		if desc != "" {
			theme.AttachTooltip(text, func() string { return desc }, theme.TooltipTop)
		}
		text.Children(func() {
			ui.Text(rawName).Style(
				s.Font("monospace"), s.FontSize(theme.FontSmall),
				s.FontWeight(theme.WeightMedium), s.TextColor(lc.Ink),
				s.SingleLine(true), s.Ellipsis("…"),
			)
			if desc != "" {
				ui.Text(desc).Style(
					s.FontSize(theme.FontCaption), s.TextColor(lc.InkFaint),
					s.SingleLine(true), s.Ellipsis("…"),
				)
			}
		})
		form.Switch(
			"ext-conn-tool-sw-"+serverID+"-"+subject,
			func() string { return locales.ExtConnectorToolSwitchAria(rawName) },
			allowSig,
			func(next bool) {
				curTool, _, found := lookupConnectorTool(readItem, subject)
				if !found {
					return
				}
				if next && curTool.Approval.DestructiveHint {
					// 因为 SwitchBase 在回调前已把信号置为 true，所以高风险工具先拨回关闭，待确认框通过后再写入授权。
					allowSig.Set(false)
					ms.pendingDanger.Set(subject)
					return
				}
				commitSingleToolAllow(sig, host, serverID, subject, next, allowSig, ms)
			},
		)
	})
}

func buildDangerToolConfirmDialog(
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	readItem func() (stateext.ConnectorItem, bool),
	ms *toolsModalState,
	ic Icons,
) {
	ui.DynamicOn(ms.pendingDanger.Get, func(subject string) {
		if subject == "" {
			return
		}
		if subject == pendingDangerAll {
			cur, ok := readItem()
			if !ok {
				return
			}
			dangerCount := computeToolStats(cur).dangerAsk
			overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
				BackdropKey:  "ext-conn-danger-backdrop",
				DialogKey:    "ext-conn-danger-dialog",
				Icon:         ic.Warning,
				Title:        locales.ExtConnectorDangerConfirmAllTitle,
				Detail:       func() string { return locales.ExtConnectorDangerConfirmAllDetail(dangerCount) },
				CancelKey:    "ext-conn-danger-cancel",
				CancelLabel:  locales.ExtCancel,
				ConfirmKey:   "ext-conn-danger-ok",
				ConfirmLabel: locales.ExtConnectorDangerConfirmAction,
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel:     func() { ms.pendingDanger.Set("") },
				OnConfirm: func() {
					ms.pendingDanger.Set("")
					applyBatchToolApproval(sig, host, serverID, readItem, ms, batchAllowAll)
				},
			})
			return
		}
		tool, _, found := lookupConnectorTool(readItem, subject)
		if !found {
			return
		}
		rawName := firstNonEmpty(tool.RawName, tool.Name)
		desc := strings.TrimSpace(tool.Description)
		detailText := rawName
		if desc != "" {
			detailText = rawName + "\n" + desc
		}
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			BackdropKey:  "ext-conn-danger-backdrop",
			DialogKey:    "ext-conn-danger-dialog",
			Icon:         ic.Warning,
			Title:        locales.ExtConnectorDangerConfirmTitle,
			Detail:       func() string { return detailText },
			CancelKey:    "ext-conn-danger-cancel",
			CancelLabel:  locales.ExtCancel,
			ConfirmKey:   "ext-conn-danger-ok",
			ConfirmLabel: locales.ExtConnectorDangerConfirmAction,
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel:     func() { ms.pendingDanger.Set("") },
			OnConfirm: func() {
				ms.pendingDanger.Set("")
				commitSingleToolAllow(sig, host, serverID, subject, true, nil, ms)
			},
		})
	})
}

func commitSingleToolAllow(
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	subject string,
	allow bool,
	allowSig *ui.Signal[bool],
	ms *toolsModalState,
) {
	if host.OnToggleToolAlwaysAllow == nil {
		return
	}
	if err := host.OnToggleToolAlwaysAllow(serverID, subject, allow); err != nil {
		if allowSig != nil {
			allowSig.Set(!allow)
		}
		ms.errMsg.Set(err.Error())
		sig.SyncFromState()
		return
	}
	ms.errMsg.Set("")
	if allowSig != nil {
		allowSig.Set(allow)
	}
	sig.SyncFromState()
}

func applyBatchToolApproval(
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	readItem func() (stateext.ConnectorItem, bool),
	ms *toolsModalState,
	kind batchApprovalKind,
) {
	if host.OnToggleToolAlwaysAllow == nil {
		return
	}
	cur, ok := readItem()
	if !ok {
		return
	}
	ms.pendingDanger.Set("")
	changed := 0
	for _, t := range cur.Tools {
		subj := connectorToolSubject(t)
		allowed := cur.AlwaysAllowed[subj]
		wantAllow, shouldApply := batchDecisionForTool(kind, t, allowed)
		if !shouldApply {
			continue
		}
		if err := host.OnToggleToolAlwaysAllow(serverID, subj, wantAllow); err != nil {
			ms.errMsg.Set(err.Error())
			sig.SyncFromState()
			return
		}
		changed++
	}
	ms.errMsg.Set("")
	sig.SyncFromState()
	if changed == 0 {
		return
	}
	if kind == batchDisableAll {
		emitHubNotice(host, locales.ExtConnectorBatchResetNotice(changed))
		return
	}
	emitHubNotice(host, locales.ExtConnectorBatchAllowedNotice(changed))
}

func batchDecisionForTool(kind batchApprovalKind, t mcp.ToolEntry, allowed bool) (wantAllow, shouldApply bool) {
	switch kind {
	case batchAllowAll:
		if !allowed {
			return true, true
		}
	case batchAllowReadOnly:
		if classifyToolRiskGroup(t) == toolGroupReadOnly && !allowed {
			return true, true
		}
	case batchDisableAll:
		if allowed {
			return false, true
		}
	}
	return false, false
}

func lookupConnectorTool(readItem func() (stateext.ConnectorItem, bool), subject string) (mcp.ToolEntry, bool, bool) {
	cur, ok := readItem()
	if !ok {
		return mcp.ToolEntry{}, false, false
	}
	for _, t := range cur.Tools {
		if connectorToolSubject(t) == subject {
			return t, cur.AlwaysAllowed[subject], true
		}
	}
	return mcp.ToolEntry{}, false, false
}

func connectorToolSubject(t mcp.ToolEntry) string {
	return firstNonEmpty(t.Approval.Subject, t.Name)
}

func classifyToolRiskGroup(t mcp.ToolEntry) toolRiskGroup {
	if t.Approval.DestructiveHint {
		return toolGroupDanger
	}
	if t.Approval.EffectiveReadOnly || t.ReadOnly {
		return toolGroupReadOnly
	}
	return toolGroupWrite
}

func computeToolStats(item stateext.ConnectorItem) toolStats {
	st := toolStats{total: len(item.Tools)}
	for _, t := range item.Tools {
		group := classifyToolRiskGroup(t)
		if group == toolGroupReadOnly {
			st.readOnly++
		}
		if item.AlwaysAllowed[connectorToolSubject(t)] {
			st.allowed++
			continue
		}
		if group == toolGroupReadOnly {
			st.readOnlyAsk++
		} else if group == toolGroupDanger {
			st.dangerAsk++
		}
	}
	return st
}

func filteredGroupSubjects(item stateext.ConnectorItem, query string, group toolRiskGroup) []string {
	needle := strings.ToLower(strings.TrimSpace(query))
	var out []string
	for _, t := range item.Tools {
		if classifyToolRiskGroup(t) != group {
			continue
		}
		if needle != "" && !matchesToolQuery(t, needle) {
			continue
		}
		out = append(out, connectorToolSubject(t))
	}
	return out
}

func matchesToolQuery(t mcp.ToolEntry, needle string) bool {
	return strings.Contains(strings.ToLower(t.RawName), needle) ||
		strings.Contains(strings.ToLower(t.Name), needle) ||
		strings.Contains(strings.ToLower(t.Description), needle)
}

func formatConnectorToolsTriggerLabel(item stateext.ConnectorItem) string {
	total := item.ToolCount()
	if total == 0 && item.Status.State != mcp.StateConnected {
		return locales.ExtConnectorToolsUnconnected()
	}
	if allowed := item.AllowedToolCount(); allowed > 0 && total > 0 {
		return locales.ExtConnectorApprovalProgress(allowed, total)
	}
	return locales.ExtConnectorToolsCount(total)
}

func buildConnectorToolsTrigger(
	lc extmarket.LiveColors,
	st *stateext.HubState,
	sig *extmarket.HubSignals,
	serverID string,
	curItem func() stateext.ConnectorItem,
	ic Icons,
) {
	labelFn := extmarket.OnRev(sig.Rev, func() string {
		return formatConnectorToolsTriggerLabel(curItem())
	})
	hasAllowedFn := extmarket.OnRev(sig.Rev, func() bool {
		return curItem().AllowedToolCount() > 0
	})
	dotColorFn := theme.ColorOf(lc.R, func(cur theme.Palette) s.Color {
		it := curItem()
		_ = sig.Rev.Get()
		if it.ToolCount() == 0 && it.Status.State != mcp.StateConnected {
			return cur.Warning
		}
		if it.AllowedToolCount() > 0 {
			return cur.Ok
		}
		return cur.InkFaint.Alpha(0.6)
	})
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        "ext-conn-tools-btn-" + serverID,
		Label:      labelFn,
		Tone:       primitive.ToneCard,
		Radius:     primitive.RadiusSM,
		Height:     theme.HeightCompact,
		Padding:    s.Padding(0, theme.Space10),
		ShrinkZero: true,
		ExtraStyle: []s.Attr{
			s.BorderWidth(1),
			s.Dynamic(func() s.Attr {
				cur := lc.R.Get()
				border := cur.Line
				if hasAllowedFn() {
					border = cur.Ok.Alpha(0.35)
				}
				return s.Of(s.Background(cur.Input), s.BorderColor(border))
			}),
		},
		OnClick: func() {
			st.OpenToolsModal(serverID)
			sig.SyncFromState()
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Background(dotColorFn))
				ui.Text(labelFn).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
					s.FontFeatures("tnum"), s.TextColor(lc.Ink), s.SingleLine(true),
				)
				ui.Icon(ic.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(lc.InkFaint), s.NoShrink(true))
			})
		},
	})
}
