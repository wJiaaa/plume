// title_refresh.go 在回合正常空闲收尾后按克制门槛异步检测会话标题是否过期，并通过单事务写入非侵入式改名建议。
package turnctl

import (
	"cmp"
	"context"
	"log"
	"strings"
	"time"

	setproviders "plume/internal/app/settings/providers"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	turnengine "plume/internal/plugin/engine"
)

type titleRefreshTarget struct {
	apiModel  agent.Model
	provider  string
	modelID   string
	pricing   *llm.ModelPricing
	useEngine bool
	mainModel pane.ComposerModel
}

// ScheduleTitleRefreshForView 在本轮正常结束且队列为空时按门槛调度后台过期标题检测。
// 仅在主线程调用，不阻塞交互帧；命中门槛后先记录检查进度再异步试算，绝不自动覆盖现有标题。
func (t *Controller) ScheduleTitleRefreshForView(view *state.SessionView) {
	if t == nil || t.App == nil || t.App.RT == nil || t.App.RT.Data == nil || t.App.RT.Data.Store == nil {
		return
	}
	a := t.App
	if !a.Prefs.AutoTitleEnabled() {
		return
	}
	if view == nil || view.Id == "" || view.Disposed || view.Cancel != nil || view.Compacting || view.Truncating || len(view.Queue) > 0 || view.TitleCancel != nil {
		return
	}
	sid := strings.TrimSpace(view.Id)
	if a.Views[sid] != view {
		return
	}
	summary, ok := a.FindSession(sid)
	if !ok || summary.SessionKind() != session.SessionKindTop || summary.Archived || summary.TitleEdited || strings.TrimSpace(summary.Steward) != "" {
		return
	}
	expectedTitle := strings.TrimSpace(summary.Title)
	if expectedTitle == "" {
		return
	}
	if summary.TitleRefresh != nil && summary.TitleRefresh.SuggestionsOff {
		return
	}

	samples, completedTurns := collectTitleRefreshSamples(view.Messages)
	now := time.Now()
	ordinal := workflow.NextTitleRefreshOrdinal(summary.TitleRefresh, completedTurns, now)
	if ordinal == 0 {
		return
	}
	snippet := workflow.BuildTitleRefreshSnippet(samples, workflow.TitleRefreshSnippetMaxRunes)
	if len([]rune(snippet)) < workflow.TitleRefreshSnippetMinRunes {
		return
	}
	mainModel, ok := a.ModelForSession(sid)
	if !ok {
		return
	}
	target, ok := t.resolveTitleRefreshTarget(mainModel)
	if !ok {
		return
	}
	notify := a.RT.DispatchFn()
	if notify == nil {
		return
	}

	nowMs := now.UnixMilli()
	// 先在主线程推进内存中的检测序号与时间，阻止同一轮次或相邻空闲事件重复并发触发。
	a.PatchSessionSummary(sid, func(cur *session.Summary) {
		if cur.TitleRefresh == nil {
			cur.TitleRefresh = &session.TitleRefreshState{}
		}
		if ordinal > cur.TitleRefresh.CheckCount {
			cur.TitleRefresh.CheckCount = ordinal
		}
		cur.TitleRefresh.LastCheckTurn = completedTurns
		cur.TitleRefresh.LastCheckAt = nowMs
	})
	t.startTitleRefreshAsync(view, sid, expectedTitle, snippet, ordinal, completedTurns, nowMs, target, notify)
}

func (t *Controller) resolveTitleRefreshTarget(mainModel pane.ComposerModel) (titleRefreshTarget, bool) {
	a := t.App
	if prefID := strings.TrimSpace(a.Prefs.TitleModel()); prefID != "" {
		idx := a.ModelIndexByID(prefID)
		if idx < 0 {
			log.Printf("plume: configured titleModel %q is unavailable; skipping title refresh without fallback", prefID)
			return titleRefreshTarget{}, false
		}
		chosen := a.Models()[idx]
		if !chosen.EngineMeta().CanDirectAPI() {
			return titleRefreshTarget{}, false
		}
		return titleRefreshTarget{
			apiModel:  setproviders.CreateTurnModel(a, chosen),
			provider:  chosen.ProviderID,
			modelID:   chosen.ModelID,
			pricing:   sidebarsess.ResolveComposerModelPricing(a, t.SidebarSess, chosen),
			mainModel: chosen,
		}, true
	}
	if mainModel.EngineMeta().CanDirectAPI() {
		return titleRefreshTarget{
			apiModel:  setproviders.CreateTurnModel(a, mainModel),
			provider:  mainModel.ProviderID,
			modelID:   mainModel.ModelID,
			pricing:   sidebarsess.ResolveComposerModelPricing(a, t.SidebarSess, mainModel),
			mainModel: mainModel,
		}, true
	}
	if t.EngineRunner != nil && mainModel.EngineMeta().IsExternalEngine() && mainModel.EngineMeta().SupportsAutoTitle() {
		return titleRefreshTarget{
			useEngine: true,
			mainModel: mainModel,
		}, true
	}
	return titleRefreshTarget{}, false
}

func (t *Controller) startTitleRefreshAsync(
	view *state.SessionView,
	sid, expectedTitle, snippet string,
	ordinal, completedTurns int,
	nowMs int64,
	target titleRefreshTarget,
	notify func(func()),
) {
	a := t.App
	rt := a.RT
	store := rt.Data.Store
	turnAgent := rt.Agent
	parentCtx := cmp.Or(rt.LifeCtx, context.Background())
	titleCtx, titleCancel := context.WithTimeout(parentCtx, turnengine.AutoTitleTimeout)
	view.TitleCancel = titleCancel

	var eng turnengine.TurnEngine
	if target.useEngine {
		eng = t.TurnEngineFor(target.mainModel, store, turnAgent, nil, nil, nil)
	}

	doneTurn := rt.TrackTurn()
	go func() {
		defer func() {
			titleCancel()
			notify(func() {
				if view.TitleCancel != nil {
					view.TitleCancel = nil
				}
			})
			doneTurn()
		}()
		if titleCtx.Err() != nil {
			return
		}
		if _, err := store.RecordTitleRefreshCheck(titleCtx, sid, ordinal, completedTurns, nowMs); err != nil && titleCtx.Err() == nil {
			log.Printf("plume: record title refresh check failed for session %q: %v", sid, err)
		}
		if titleCtx.Err() != nil {
			return
		}

		var (
			proposed string
			err      error
		)
		if target.useEngine && eng != nil {
			rawTitle, runErr := eng.GenerateTitle(titleCtx, sid, snippet)
			err = runErr
			if err == nil {
				proposed = turnengine.CleanSessionTitle(rawTitle)
			}
		} else {
			var recordSpend workflow.TitleSpendRecorder
			if turnAgent != nil {
				recordSpend = func(rctx context.Context, rsid, rprov, rmdl string, rpr *llm.ModelPricing, reply llm.Message) {
					if err := turnAgent.RecordSpend(rctx, agent.SpendRecordFromReply(rsid, rprov, rmdl, rpr, reply)); err != nil {
						log.Printf("plume: record refreshed title spend (session=%q) failed: %v", rsid, err)
					}
				}
			}
			proposed, err = workflow.ProposeRefreshedTitle(
				titleCtx, target.apiModel, sid, snippet, target.provider, target.modelID, target.pricing, recordSpend,
			)
		}
		if err != nil {
			if titleCtx.Err() == nil {
				log.Printf("plume: title refresh proposal failed for session %q: %v", sid, err)
			}
			return
		}
		if titleCtx.Err() != nil || strings.TrimSpace(proposed) == "" {
			return
		}
		if _, stale := workflow.EvaluateTitleStaleness(expectedTitle, proposed); !stale {
			return
		}

		offer := session.TitleOffer{
			Ordinal:       ordinal,
			ProposedTitle: proposed,
			TitleAtOffer:  expectedTitle,
			At:            time.Now().UnixMilli(),
		}
		// 回到主线程二次校验视图空闲态与轮次未推进，避免竞态把过期建议写进数据库。
		notify(func() {
			t.commitTitleOfferOnUI(view, sid, expectedTitle, completedTurns, offer)
		})
	}()
}

func (t *Controller) commitTitleOfferOnUI(
	view *state.SessionView,
	sid, expectedTitle string,
	completedTurns int,
	offer session.TitleOffer,
) {
	a := t.App
	if a == nil || view == nil || view.Disposed || a.Views[sid] != view || view.Cancel != nil || view.Truncating {
		return
	}
	if _, curTurns := collectTitleRefreshSamples(view.Messages); curTurns != completedTurns {
		return
	}
	cur, ok := a.FindSession(sid)
	if !ok || cur.Archived || cur.TitleEdited || strings.TrimSpace(cur.Steward) != "" {
		return
	}
	if strings.TrimSpace(cur.Title) != strings.TrimSpace(expectedTitle) {
		return
	}
	if cur.TitleRefresh != nil && cur.TitleRefresh.SuggestionsOff {
		return
	}
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		return
	}
	store := a.RT.Data.Store
	accepted := state.SubmitSessionWrite(a.RT, func() (session.Summary, error) {
		updated, applied, err := store.OfferSessionTitle(context.Background(), sid, expectedTitle, offer)
		if err != nil || !applied {
			return session.Summary{}, err
		}
		return updated, nil
	}, func(updated session.Summary, err error) {
		if err != nil {
			log.Printf("plume: persist title offer failed for session %q: %v", sid, err)
			return
		}
		if updated.ID == "" {
			return
		}
		if a.PatchSessionSummary(sid, func(target *session.Summary) {
			if target.TitleEdited || strings.TrimSpace(target.Title) != strings.TrimSpace(expectedTitle) {
				return
			}
			target.TitleRefresh = updated.TitleRefresh.Clone()
		}) {
			a.SidebarSignals().BumpSessions()
			a.ViewSignal(sid, view).BumpMeta()
		}
	})
	if !accepted {
		log.Printf("plume: title offer write queue closed for session %q", sid)
	}
}

func collectTitleRefreshSamples(msgs []*statetranscript.ChatMessage) ([]workflow.TitleTurnSample, int) {
	samples := make([]workflow.TitleTurnSample, 0, len(msgs))
	completedTurns := 0
	for _, msg := range msgs {
		if msg == nil || msg.Delivery != nil || msg.Peer != nil || strings.TrimSpace(msg.FromPlugin) != "" || strings.TrimSpace(msg.Origin) != "" {
			continue
		}
		if msg.Mine {
			text := strings.TrimSpace(msg.SpokenText())
			if text == "" || delivery.IsAutomatedText(text) {
				continue
			}
			samples = append(samples, workflow.TitleTurnSample{Mine: true, Text: text})
			continue
		}
		if !msg.Done || msg.Stopped || strings.TrimSpace(msg.Failed) != "" {
			continue
		}
		completedTurns++
		if text := strings.TrimSpace(msg.Text); text != "" {
			samples = append(samples, workflow.TitleTurnSample{Mine: false, Text: text})
		}
	}
	return samples, completedTurns
}
