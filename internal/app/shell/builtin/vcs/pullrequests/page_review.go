// page_review.go 实现拉取请求底部的审查条与确认弹窗：对齐旧版通透底色、左轻操作（批准/请求修改）右主操作（发表评论）与按 PR 隔离草稿。
package pullrequests

import (
	"errors"
	"strings"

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
}

func (p *Plugin) buildReviewComposerBar(c *ui.Context, pal theme.Palette, m locales.Messages, pr forge.PRSummary) {
	prKey := pr.Key()
	d := p.reviewDraft(prKey)
	errText := d.errText
	submitting := d.submitting

	// 对齐旧版 .plume-pr-review：融合在 pal.Shell 底部，无厚重灰底与顶横线
	ui.Column(c.Key("pr-review-bar-"+prKey)).Shrink(0).FillWidth().
		Padding(theme.Space4, theme.Space16, theme.Space12, theme.Space16).Gap(theme.Space6).
		Background(pal.Shell).Children(func() {
		if errText != "" {
			ui.Text(c, errText).FontSize(theme.FontCaption).TextColor(pal.Danger).LineHeight(1.4)
		}

		// 多行评论输入框（key 带 prKey 确保切 PR 时独立绑定草稿槽）
		box := ui.Box(c.Key("pr-review-ta-box-"+prKey)).FillWidth().Height(66).Radius(pal.RBtn).
			Background(pal.Card).Padding(theme.Space8, theme.Space12).Clip()
		borderCol := pal.LineSoft
		if box.Hovered() {
			borderCol = pal.Line
		}
		pal.HoverWith(box.Border(1, borderCol), motion.FieldFocus())
		box.Children(func() {
			ta := ui.TextAreaBase(c.Key("pr-review-ta-"+prKey), &d.body).Fill().
				FontSize(theme.FontSmall).TextColor(pal.Ink).CaretColor(pal.Ink).
				Placeholder(m.PrReviewPlaceholder()).PlaceholderColor(pal.InkFaint).
				Label(m.PrReviewPlaceholder()).ReadOnly(submitting).Disabled(submitting).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			ta.OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEnter && (key.Mods == ui.Cmd || key.Mods == ui.Ctrl) {
					p.requestReviewConfirm(c, m, pr, forge.ActionComment)
					return true
				}
				return false
			})
			layout.ProtectInnerScroll(c, ta)
		})

		// 按钮层级对齐旧版 ReviewBar：左「批准」「请求修改」（克制无框 subtle/ghost），右唯一主按钮「发表评论」
		ui.Row(c.Key("pr-review-actions-" + prKey)).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:      "pr-btn-approve-" + prKey,
				Label:    m.PrActionApprove(),
				Icon:     icons.Check,
				IconSize: 13,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(c, m, pr, forge.ActionApprove)
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:      "pr-btn-reqchanges-" + prKey,
				Label:    m.PrActionRequestChanges(),
				Tooltip:  m.PrRequestChangesTip(),
				Icon:     icons.Close,
				IconSize: 13,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(c, m, pr, forge.ActionRequestChanges)
				},
			})
			ui.Spacer(c)
			action.Button(c, pal, action.ButtonSpec{
				Key:      "pr-btn-comment-" + prKey,
				Label:    m.PrActionPostComment(),
				Icon:     icons.SendPlane,
				IconSize: 13,
				Tone:     action.TonePrimary,
				Size:     action.SizeSM,
				Disabled: submitting,
				OnClick: func() {
					p.requestReviewConfirm(c, m, pr, forge.ActionComment)
				},
			})
		})
	})
}

func (p *Plugin) requestReviewConfirm(c *ui.Context, m locales.Messages, pr forge.PRSummary, act forge.ReviewAction) {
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
		if c != nil {
			c.Invalidate()
		}
		return
	}
	d.errText = ""
	p.pendingConfirm = &sub
	if c != nil {
		c.Invalidate()
	}
}

func (p *Plugin) buildReviewConfirmDialog(c *ui.Context, pal theme.Palette, m locales.Messages) {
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
			p.pendingConfirm = nil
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
	p.pendingConfirm = nil
	d := p.reviewDraft(prKey)
	if d.submitting {
		return
	}
	d.submitting = true
	d.errText = ""
	if c != nil {
		c.Invalidate()
	}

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
