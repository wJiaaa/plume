// workflow_dialogs.go 渲染 Phase 4 连文件撤回/编辑重发双按钮确认框与交付卡单文件/整轮撤销确认框。
package overlays

import (
	"fmt"
	"path/filepath"
	"strings"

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
func (a *view) buildRevertWithFilesDialog(c *ui.Context, p theme.Palette) {
	st := a.AgentRuntime.Workflow.RevertModal
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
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
			}
		},
		Body: func() {
			buildRevertPlanBody(c, st.Checking, st.Plan, p, m)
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
				a.host.ExecuteRevertWithFiles(c, false)
			}
		}
		spec.ConfirmKey = "revert-files-with-disk"
		spec.ConfirmLabel = withFilesLabel
		spec.ConfirmTone = kit.DialogToneDanger
		spec.ConfirmDisabled = st.Checking || st.Submitting
		spec.OnConfirm = func() {
			if !st.Submitting && a.host.ExecuteRevertWithFiles != nil {
				a.ClearConfirmTarget()
				a.host.ExecuteRevertWithFiles(c, true)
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
				a.host.ExecuteRevertWithFiles(c, false)
			}
		}
	}

	kit.ConfirmDialog(c, p, spec)
}

func buildRevertPlanBody(c *ui.Context, checking bool, plan filechanges.RevertPlan, p theme.Palette, m locales.Messages) {
	if checking {
		return
	}
	if len(plan.Files) > 0 {
		layout.NativeScroll(c, p, "revert-files-list", nil, layout.NativeScrollOptions{
			MaxHeight:   200,
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column(c).FillWidth().Padding(4, 0).Children(func() {
				for idx, f := range plan.Files {
					buildRevertPlanFileRow(c, idx, f, p)
				}
			})
		}).Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft)
	}
	if plan.Unrecorded || len(plan.Warnings) > 0 {
		msg := m.RevertFilesUnrecordedHint()
		if len(plan.Warnings) > 0 {
			msg = strings.Join(plan.Warnings, "；")
		}
		ui.Row(c).FillWidth().Padding(8, 10).Gap(6).AlignItems(ui.Center).
			Radius(p.RBtn).Background(p.Warning.Alpha(0.10)).Border(1, p.Warning.Alpha(0.30)).Children(func() {
			ui.Icon(c, icons.TriangleAlert).Size(13, 13).TextColor(p.Warning).Shrink(0)
			ui.Text(c, msg).FontSize(12).TextColor(p.InkMuted).Grow(1).MinWidth(0)
		})
	}
}

func buildRevertPlanFileRow(c *ui.Context, idx int, f filechanges.RevertFile, p theme.Palette) {
	slash := filepath.ToSlash(f.DisplayPath)
	dir, name := "", slash
	if cut := strings.LastIndex(slash, "/"); cut >= 0 {
		dir, name = slash[:cut], slash[cut+1:]
	}
	ui.Column(c.Key(fmt.Sprintf("revert-file-row-%d", idx))).FillWidth().Padding(5, 10).Gap(2).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, name).FontSize(12.5).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(0)
			if dir != "" {
				ui.Text(c, dir).FontSize(11.5).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
			} else {
				ui.Spacer(c).MinWidth(4)
			}
			diffstream.StatRow(c, p, f.Added, f.Removed, false)
		})
		if f.Problem != filechanges.ProblemNone && f.Reason != "" {
			ui.Text(c, f.Reason).FontSize(11.5).TextColor(p.Danger).LineHeight(1.35)
		}
	})
}

// buildDeliveryUndoConfirmDialog 渲染交付卡单文件或整轮原子撤销的二次确认弹窗。
func (a *view) buildDeliveryUndoConfirmDialog(c *ui.Context, p theme.Palette) {
	req := a.AgentRuntime.Workflow.UndoConfirm
	if req == nil {
		return
	}
	m := locales.In(c.Locale())
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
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
		},
		OnConfirm: func() {
			a.ClearConfirmTarget()
			if a.host.ExecuteDeliveryUndo != nil {
				a.host.ExecuteDeliveryUndo(c)
			}
		},
	})
}
