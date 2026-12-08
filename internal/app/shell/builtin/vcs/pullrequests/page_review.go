// page_review.go 实现拉取请求底部的审查条与确认弹窗：对齐旧版通透底色、左轻操作（批准/请求修改）右主操作（发表评论）与按 PR 隔离草稿。
package pullrequests

import (
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) reviewDraft(prKey string) *prReviewDraft {
	if p.draftsByPR == nil {
		p.draftsByPR = map[string]*prReviewDraft{}
	}
	d, ok := p.draftsByPR[prKey]
	if !ok {
		d = &prReviewDraft{}
		p.draftsByPR[prKey] = d
	}
	return d
}

func (d *prReviewDraft) ensureBodySig() *ui.Signal[string] {
	if d.bodySig == nil {
		d.bodySig = ui.NewSignal(d.body)
	}
	return d.bodySig
}

// DraftBodyFor 返回指定 PR 键对应的当前未提交草稿正文（供状态查验与隔离回归测试使用）。
func (p *Plugin) DraftBodyFor(prKey string) string {
	if d, ok := p.draftsByPR[prKey]; ok {
		return d.body
	}
	return ""
}

// SetDraftBodyFor 为指定 PR 键写入草稿正文（按 PR 严格隔离）。
func (p *Plugin) SetDraftBodyFor(prKey, text string) {
	d := p.reviewDraft(prKey)
	d.body = text
	d.errText = ""
	if d.bodySig != nil && !p.inBuild {
		d.bodySig.Set(text)
	}
}

func (p *Plugin) buildReviewComposerBar(pal theme.Palette, m locales.Messages, pr forge.PRSummary) {
	prKey := pr.Key()
	d := p.reviewDraft(prKey)
	errText := d.errText
	submitting := d.submitting

	// 对齐旧版 .plume-pr-review：融合在 pal.Shell 底部，无厚重灰底与顶横线
	ui.Column().Key("pr-review-bar-"+prKey).Style(
		s.NoShrink(true), s.Width(s.Fill),
		s.Padding(theme.Space4, theme.Space16, theme.Space12, theme.Space16),
		s.Gap(theme.Space6), s.Background(pal.Shell),
	).Children(func() {
		if errText != "" {
			ui.Text(errText).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger), s.LineHeight(1.4))
		}

		// 多行评论输入框（key 带 prKey 确保切 PR 时独立绑定草稿槽）
		box := ui.Box().Key("pr-review-ta-box-"+prKey).Style(
			s.Width(s.Fill), s.Height(66), s.Radius(pal.RBtn),
			s.Background(pal.Card), s.Padding(theme.Space8, theme.Space12), s.Overflow(s.Clip),
			s.BorderWidth(1), s.BorderColor(pal.LineSoft),
			s.Hover(s.BorderColor(pal.Line)), s.FocusWithin(s.BorderColor(pal.Line)),
		)
		pal.HoverWith(box, motion.FieldFocusSpec())
		box.Children(func() {
			ta := ui.TextAreaBase(d.ensureBodySig()).
				Placeholder(m.PrReviewPlaceholder()).
				ReadOnly(submitting).
				OnChange(func() {
					d.body = d.bodySig.Peek()
				}).
				OnTextKey(func(key ui.TextKey) bool {
					if key.Key == ui.KeyEnter && (key.Mods == ui.Cmd || key.Mods == ui.Ctrl) {
						p.requestReviewConfirm(m, pr, forge.ActionComment)
						return true
					}
					return false
				})
			el := ta.Key("pr-review-ta-"+prKey).
				Style(
					s.Width(s.Fill), s.Height(s.Fill), s.FontSize(theme.FontSmall),
					s.TextColor(pal.Ink), s.CaretColor(pal.Ink), s.PlaceholderColor(pal.InkFaint),
				).
				Label(m.PrReviewPlaceholder()).
				Disabled(submitting).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			layout.ProtectInnerScroll(el)
		})

		// 按钮层级对齐旧版 ReviewBar：左「批准」「请求修改」（克制无框 subtle/ghost），右唯一主按钮「发表评论」
		ui.Row().Key("pr-review-actions-"+prKey).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			action.Button(pal, action.ButtonSpec{
				Key:      "pr-btn-approve-" + prKey,
				Label:    m.PrActionApprove(),
				Icon:     icons.Check,
				IconSize: 13,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(m, pr, forge.ActionApprove)
				},
			})
			action.Button(pal, action.ButtonSpec{
				Key:      "pr-btn-reqchanges-" + prKey,
				Label:    m.PrActionRequestChanges(),
				Tooltip:  m.PrRequestChangesTip(),
				Icon:     icons.Close,
				IconSize: 13,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(m, pr, forge.ActionRequestChanges)
				},
			})
			ui.Spacer()
			action.Button(pal, action.ButtonSpec{
				Key:      "pr-btn-comment-" + prKey,
				Label:    m.PrActionPostComment(),
				Icon:     icons.SendPlane,
				IconSize: 13,
				Tone:     action.TonePrimary,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(m, pr, forge.ActionComment)
				},
			})
		})
	})
}

func (p *Plugin) requestReviewConfirm(m locales.Messages, pr forge.PRSummary, act forge.ReviewAction) {
	prKey := pr.Key()
	d := p.reviewDraft(prKey)
	sub := domain.ReviewSubmission{
		AccountID:    pr.AccountID,
		AccountLabel: pr.AccountLabel,
		RepoFullName: pr.RepoFullName,
		Number:       pr.Number,
		Action:       act,
		Body:         d.body,
	}
	if err := domain.ValidateReviewSubmission(sub); err != nil {
		switch {
		case errors.Is(err, domain.ErrReasonRequired):
			d.errText = m.PrReviewReasonRequired()
		case errors.Is(err, domain.ErrCommentRequired):
			d.errText = m.PrReviewCommentRequired()
		default:
			d.errText = err.Error()
		}
		p.bumpPage()
		return
	}
	d.errText = ""
	p.pendingConfirm = &sub
	p.bumpPage()
}

func (p *Plugin) buildReviewConfirmDialog(pal theme.Palette, m locales.Messages) {
	pending := p.pendingConfirm
	if pending == nil {
		return
	}
	sub := *pending
	title := m.PrConfirmTitleComment()
	tone := overlay.DialogTonePrimary
	switch sub.Action {
	case forge.ActionApprove:
		title = m.PrConfirmTitleApprove()
	case forge.ActionRequestChanges:
		title = m.PrConfirmTitleRequestChanges()
		tone = overlay.DialogToneDanger
	}
	acctLabel := strings.TrimSpace(sub.AccountLabel)
	if acctLabel == "" {
		acctLabel = sub.AccountID
	}
	meta := m.PrConfirmMeta(acctLabel, sub.RepoFullName, sub.Number)
	bodyPreview := strings.TrimSpace(sub.Body)
	if bodyPreview == "" {
		bodyPreview = m.PrConfirmBodyEmpty()
	}

	overlay.ConfirmDialog(pal, overlay.ConfirmDialogSpec{
		BackdropKey:  "pr-confirm-backdrop",
		DialogKey:    "pr-confirm-dialog",
		Label:        title,
		Width:        460,
		Title:        title,
		Detail:       meta,
		CancelKey:    "pr-confirm-cancel",
		CancelLabel:  m.PrConfirmCancel(),
		ConfirmKey:   "pr-confirm-ok",
		ConfirmLabel: m.PrConfirmSubmit(),
		ConfirmTone:  tone,
		Body: func() {
			ui.Box().Key("pr-confirm-body-box").Style(
				s.Width(s.Fill), s.MaxHeight(180), s.Padding(theme.Space10, theme.Space12),
				s.Radius(pal.RSM), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
				s.Overflow(s.Clip),
			).Children(func() {
				ui.Text(bodyPreview).Style(s.FontSize(theme.FontSmall), s.LineHeight(1.5), s.TextColor(pal.Ink))
			})
		},
		OnCancel: func() {
			p.pendingConfirm = nil
			p.bumpPage()
		},
		OnConfirm: func() {
			p.executeReviewSubmission(m, sub)
		},
	})
}

func (p *Plugin) executeReviewSubmission(m locales.Messages, sub domain.ReviewSubmission) {
	svc := p.Service()
	if svc == nil {
		return
	}
	prKey := sub.PRKey()
	p.pendingConfirm = nil
	d := p.reviewDraft(prKey)
	if d.submitting {
		return
	}
	d.submitting = true
	d.errText = ""
	p.bumpPage()

	submittedBody := sub.Body
	run := func() {
		err := svc.SubmitReview(p.activeCtx(), sub)
		p.dispatchUI(func() {
			draft := p.reviewDraft(prKey)
			draft.submitting = false
			if err != nil {
				// 失败时严禁清空草稿，完整保留正文并在该 PR 下内联提示失败原因。
				draft.errText = m.PrSubmitFailed(err.Error())
			} else {
				// 仅当提交飞行期间草稿未被改写时才清空，避免抹掉用户新敲内容。
				if draft.body == submittedBody {
					draft.body = ""
					if draft.bodySig != nil {
						draft.bodySig.Set("")
					}
				}
				draft.errText = ""
				delete(p.details, prKey)
			}

			if err != nil {
				p.notifyToast(m.PrSubmitFailed(err.Error()), true)
			} else {
				p.notifyToast(m.PrSubmitSuccess(sub.Number), false)
				for _, item := range svc.Snapshot().Items {
					if item.Key() == prKey {
						p.loadPRDetailAsync(item, true)
						break
					}
				}
			}
			p.requestRepaint()
		})
	}

	if p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
		go run()
		return
	}
	run()
}
