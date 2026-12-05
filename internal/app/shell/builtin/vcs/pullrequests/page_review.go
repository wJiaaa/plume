// page_review.go 实现拉取请求底部的评论/批准/请求修改操作栏与确认弹窗（按 PR 隔离草稿、失败保草稿、防切 PR 串发）。
package pullrequests

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/vcs/pullrequests"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) reviewDraftLocked(prKey string) *prReviewDraft {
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

// DraftBodyFor 返回指定 PR 键对应的当前未提交草稿正文（供状态查验与隔离回归测试使用）。
func (p *Plugin) DraftBodyFor(prKey string) string {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	if d, ok := p.draftsByPR[prKey]; ok {
		return d.body
	}
	return ""
}

// SetDraftBodyFor 为指定 PR 键写入草稿正文（按 PR 严格隔离）。
func (p *Plugin) SetDraftBodyFor(prKey, text string) {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	d := p.reviewDraftLocked(prKey)
	d.body = text
	d.errText = ""
}

func (p *Plugin) buildReviewComposerBar(c *ui.Context, pal theme.Palette, m locales.Messages, pr forge.PRSummary) {
	prKey := pr.Key()
	p.uiMu.Lock()
	d := p.reviewDraftLocked(prKey)
	errText := d.errText
	submitting := d.submitting
	p.uiMu.Unlock()

	ui.Column(c.Key("pr-review-bar-"+prKey)).Shrink(0).FillWidth().
		Padding(theme.Space10, theme.Space16).Gap(theme.Space8).
		Background(pal.Sidebar).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
		// 多行评论输入框：key 带 prKey 确保切 PR 时立即绑定对应 PR 的独立草稿槽，杜绝串草稿。
		box := ui.Box(c.Key("pr-review-ta-box-"+prKey)).FillWidth().Height(68).Radius(pal.RBtn).
			Background(pal.Input).Border(1, pal.LineSoft).Padding(theme.Space6, theme.Space10).Clip()
		box.Children(func() {
			ta := ui.TextAreaBase(c.Key("pr-review-ta-"+prKey), &d.body).Fill().
				FontSize(theme.FontSmall).TextColor(pal.Ink).
				Placeholder(m.PrReviewPlaceholder()).Label(m.PrReviewPlaceholder()).
				ReadOnly(submitting).Disabled(submitting)
			layout.ProtectInnerScroll(c, ta)
		})

		if errText != "" {
			ui.Text(c, errText).FontSize(theme.FontLabel).TextColor(pal.Danger).LineHeight(1.4)
		}

		ui.Row(c.Key("pr-review-actions-" + prKey)).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Spacer(c)
			action.Button(c, pal, action.ButtonSpec{
				Key:      "pr-btn-comment-" + prKey,
				Label:    m.PrActionComment(),
				Icon:     icons.MessageSquare,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(c, m, pr, forge.ActionComment)
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:      "pr-btn-reqchanges-" + prKey,
				Label:    m.PrActionRequestChanges(),
				Icon:     icons.XCircle,
				Tone:     action.ToneDanger,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(c, m, pr, forge.ActionRequestChanges)
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:      "pr-btn-approve-" + prKey,
				Label:    m.PrActionApprove(),
				Icon:     icons.CheckCircle,
				Tone:     action.TonePrimary,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(c, m, pr, forge.ActionApprove)
				},
			})
		})
	})
}

func (p *Plugin) requestReviewConfirm(c *ui.Context, m locales.Messages, pr forge.PRSummary, act forge.ReviewAction) {
	prKey := pr.Key()
	p.uiMu.Lock()
	d := p.reviewDraftLocked(prKey)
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
		p.uiMu.Unlock()
		if c != nil {
			c.Invalidate()
		}
		return
	}
	d.errText = ""
	p.pendingConfirm = &sub
	p.uiMu.Unlock()
	if c != nil {
		c.Invalidate()
	}
}

func (p *Plugin) buildReviewConfirmDialog(c *ui.Context, pal theme.Palette, m locales.Messages) {
	p.uiMu.Lock()
	pending := p.pendingConfirm
	p.uiMu.Unlock()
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

	overlay.ConfirmDialog(c, pal, overlay.ConfirmDialogSpec{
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
			ui.Box(c.Key("pr-confirm-body-box")).FillWidth().MaxHeight(180).Padding(theme.Space10, theme.Space12).
				Radius(pal.RSM).Background(pal.Card).Border(1, pal.LineSoft).Clip().Children(func() {
				ui.Text(c, bodyPreview).FontSize(theme.FontSmall).LineHeight(1.5).TextColor(pal.Ink)
			})
		},
		OnCancel: func() {
			p.uiMu.Lock()
			p.pendingConfirm = nil
			p.uiMu.Unlock()
			c.Invalidate()
		},
		OnConfirm: func() {
			p.executeReviewSubmission(c, m, sub)
		},
	})
}

func (p *Plugin) executeReviewSubmission(c *ui.Context, m locales.Messages, sub domain.ReviewSubmission) {
	svc := p.Service()
	if svc == nil {
		return
	}
	prKey := sub.PRKey()
	p.uiMu.Lock()
	p.pendingConfirm = nil
	d := p.reviewDraftLocked(prKey)
	if d.submitting {
		p.uiMu.Unlock()
		return
	}
	d.submitting = true
	d.errText = ""
	p.uiMu.Unlock()
	if c != nil {
		c.Invalidate()
	}

	submittedBody := sub.Body
	run := func() {
		err := svc.SubmitReview(p.activeCtx(), sub)
		p.dispatchUI(func() {
			p.uiMu.Lock()
			draft := p.reviewDraftLocked(prKey)
			draft.submitting = false
			if err != nil {
				// 失败时严禁清空草稿，完整保留正文并在该 PR 下内联提示失败原因。
				draft.errText = m.PrSubmitFailed(err.Error())
			} else {
				// 仅当提交飞行期间草稿未被改写时才清空，避免抹掉用户新敲内容。
				if draft.body == submittedBody {
					draft.body = ""
				}
				draft.errText = ""
				delete(p.details, prKey)
			}
			p.uiMu.Unlock()

			if err != nil {
				p.notifyToast(m.PrSubmitFailed(err.Error()), true)
			} else {
				p.notifyToast(m.PrSubmitSuccess(sub.Number), false)
				// 重新拉取该 PR 最新评论与状态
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

	if p.app != nil && p.app.Update != nil {
		go run()
		return
	}
	run()
}
