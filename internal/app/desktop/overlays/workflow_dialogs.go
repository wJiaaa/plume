// workflow_dialogs.go 渲染 Phase 4 连文件撤回/编辑重发双按钮确认框与交付卡单文件/整轮撤销确认框。
package overlays

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildRevertWithFilesDialog 渲染「撤回消息 / 编辑重发」时的文件变更预演与双按钮确认弹窗。
func (a *view) buildRevertWithFilesDialog(p theme.Palette) {
	type revertKey struct {
		open, checking, submitting, isEdit, allSafe, unrecorded bool
		files, warns                                            int
	}
	ui.DynamicOn(func() revertKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		st := a.AgentRuntime.Workflow.RevertModal
		if st == nil {
			return revertKey{}
		}
		allSafe := !st.Checking && len(st.Plan.Files) > 0 && st.Plan.AllSafe()
		return revertKey{true, st.Checking, st.Submitting, st.IsEditResend, allSafe, st.Plan.Unrecorded, len(st.Plan.Files), len(st.Plan.Warnings)}
	}, func(rk revertKey) {
		if !rk.open || a.AgentRuntime.Workflow.RevertModal == nil {
			return
		}
		a.renderRevertWithFilesDialog(p)
	})
}

func (a *view) renderRevertWithFilesDialog(p theme.Palette) {
	st := a.AgentRuntime.Workflow.RevertModal
	if st == nil {
		return
	}
	m := locales.In(ui.Current().Locale())
	title := m.RevertFilesTitle()
	onlyChatLabel := m.RevertOnlyChatButton()
	withFilesLabel := m.RevertWithFilesButton()
	if st.IsEditResend {
		title = m.RevertFilesEditTitle()
		onlyChatLabel = m.RevertOnlyChatResendButton()
		withFilesLabel = m.RevertWithFilesResendButton()
	}

	allSafe := !st.Checking && len(st.Plan.Files) > 0 && st.Plan.AllSafe()
	detail := m.RevertFilesDetail(len(st.Plan.Files))
	if st.Checking {
		detail = m.RevertFilesChecking()
	} else if !allSafe && (len(st.Plan.Files) > 0 || st.Plan.Unrecorded) {
		detail = m.RevertFilesBlockedDetail()
	}

	spec := kit.ConfirmDialogSpec{
		BackdropKey:    "revert-files-backdrop",
		DialogKey:      "revert-files-dialog",
		Width:          460,
		EstHeight:      280,
		BlockClose:     st.Submitting,
		Icon:           icons.TriangleAlert,
		IconSize:       18,
		IconColor:      p.Warning,
		Title:          title,
		Detail:         detail,
		CancelKey:      "revert-files-cancel",
		CancelLabel:    m.CommonCancel(),
		CancelDisabled: st.Submitting,
		OnCancel: func() {
			if !st.Submitting {
				a.AgentRuntime.Workflow.RevertModal = nil
				a.ClearConfirmTarget()
				a.Signals.Notify(kit.DomainOverlays)
			}
		},
		Body: func() {
			buildRevertPlanBody(st.Checking, st.Plan, p, m)
		},
	}

	if allSafe {
		spec.AlternateKey = "revert-files-only-chat"
		spec.AlternateLabel = onlyChatLabel
		spec.AlternateTone = kit.DialogToneSecondary
		spec.AlternateDisabled = st.Checking || st.Submitting
		spec.OnAlternate = func() {
			if !st.Submitting && a.host.ExecuteRevertWithFiles != nil {
				a.ClearConfirmTarget()
				a.Signals.Notify(kit.DomainOverlays)
				a.host.ExecuteRevertWithFiles(false)
			}
		}
		spec.ConfirmKey = "revert-files-with-disk"
		spec.ConfirmLabel = withFilesLabel
		spec.ConfirmTone = kit.DialogToneDanger
		spec.ConfirmDisabled = st.Checking || st.Submitting
		spec.OnConfirm = func() {
			if !st.Submitting && a.host.ExecuteRevertWithFiles != nil {
				a.ClearConfirmTarget()
				a.Signals.Notify(kit.DomainOverlays)
				a.host.ExecuteRevertWithFiles(true)
			}
		}
	} else {
		spec.ConfirmKey = "revert-files-only-chat"
		spec.ConfirmLabel = onlyChatLabel
		spec.ConfirmTone = kit.DialogToneDanger
		spec.ConfirmDisabled = st.Checking || st.Submitting
		spec.OnConfirm = func() {
			if !st.Checking && !st.Submitting && a.host.ExecuteRevertWithFiles != nil {
				a.ClearConfirmTarget()
				a.Signals.Notify(kit.DomainOverlays)
				a.host.ExecuteRevertWithFiles(false)
			}
		}
	}

	kit.ConfirmDialog(p, spec)
}

func buildRevertPlanBody(checking bool, plan filechanges.RevertPlan, p theme.Palette, m locales.Messages) {
	if checking {
		return
	}
	if len(plan.Files) > 0 {
		layout.NativeScroll(p, "revert-files-list", nil, layout.NativeScrollOptions{
			MaxHeight:   200,
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0)).Children(func() {
				for idx, f := range plan.Files {
					buildRevertPlanFileRow(idx, f, p)
				}
			})
		}).Style(s.Radius(p.RBtn), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft))
	}
	if plan.Unrecorded || len(plan.Warnings) > 0 {
		msg := m.RevertFilesUnrecordedHint()
		if len(plan.Warnings) > 0 {
			msg = strings.Join(plan.Warnings, "；")
		}
		ui.Row().Style(
			s.Width(s.Fill), s.Padding(8, 10), s.Gap(6), s.Align(s.Center),
			s.Radius(p.RBtn), s.Background(p.Warning.Alpha(0.10)),
			s.BorderWidth(1), s.BorderColor(p.Warning.Alpha(0.30)),
		).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(13), s.Height(13), s.TextColor(p.Warning), s.NoShrink(true))
			ui.Text(msg).Style(s.FontSize(12), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
		})
	}
}

func buildRevertPlanFileRow(idx int, f filechanges.RevertFile, p theme.Palette) {
	slash := filepath.ToSlash(f.DisplayPath)
	dir, name := "", slash
	if cut := strings.LastIndex(slash, "/"); cut >= 0 {
		dir, name = slash[:cut], slash[cut+1:]
	}
	ui.Column().Key(fmt.Sprintf("revert-file-row-%d", idx)).Style(
		s.Width(s.Fill), s.Padding(5, 10), s.Gap(2),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(name).Style(
				s.FontSize(12.5), s.FontWeight(500), s.TextColor(p.Ink),
				s.SingleLine(true), s.NoShrink(true),
			)
			if dir != "" {
				ui.Text(dir).Style(
					s.FontSize(11.5), s.TextColor(p.InkFaint),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			} else {
				ui.Spacer().Style(s.MinWidth(4))
			}
			diffstream.StatRow(p, f.Added, f.Removed, false)
		})
		if f.Problem != filechanges.ProblemNone && f.Reason != "" {
			ui.Text(f.Reason).Style(s.FontSize(11.5), s.TextColor(p.Danger), s.LineHeight(1.35))
		}
	})
}

// buildDeliveryUndoConfirmDialog 渲染交付卡单文件或整轮原子撤销的二次确认弹窗。
func (a *view) buildDeliveryUndoConfirmDialog(p theme.Palette) {
	req := a.AgentRuntime.Workflow.UndoConfirm
	if req == nil {
		return
	}
	m := locales.In(ui.Current().Locale())
	kit.ConfirmDialog(p, kit.ConfirmDialogSpec{
		BackdropKey:  "delivery-undo-backdrop",
		DialogKey:    "delivery-undo-dialog",
		Width:        420,
		EstHeight:    180,
		Icon:         icons.Undo,
		IconSize:     18,
		IconColor:    p.Danger,
		Title:        req.Title,
		Detail:       req.Detail,
		CancelKey:    "delivery-undo-cancel",
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   "delivery-undo-ok",
		ConfirmLabel: m.DeliveryUndoConfirmButton(),
		ConfirmTone:  kit.DialogToneDanger,
		OnCancel: func() {
			a.AgentRuntime.Workflow.UndoConfirm = nil
			a.ClearConfirmTarget()
			a.Signals.Notify(kit.DomainOverlays)
		},
		OnConfirm: func() {
			a.ClearConfirmTarget()
			a.Signals.Notify(kit.DomainOverlays)
			if a.host.ExecuteDeliveryUndo != nil {
				a.host.ExecuteDeliveryUndo()
			}
		},
	})
}
