// panel_test.go 验证原生子智能体右侧面板 BuildSubagentsPane：
// 单智能体 AI Mascot 详情头、本地子会话 6 钩子、停止报错恢复、外部原生只读活动流折叠、
// 结构化回报与 WayBack 续跑草稿填入以及双主题双语零重建。
package subagents

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newPanelTestPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func assertPanelCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态效果：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在渲染期非法写信号 OwnedWrites：%v", got)
	}
}

func TestSubagentsPanelHeaderChildHooksAndStop(t *testing.T) {
	nowMs := time.Now().Add(-15 * time.Second).UnixMilli()
	snap := collabdata.SubagentPanelSnapshot{
		ParentSessionID: "sess-p1",
		SelectedTaskID:  "sa-run-1",
		Tasks: []collabdata.TaskSnapshot{{
			TaskRecord: delivery.TaskRecord{
				ID:              "sa-run-1",
				ParentSessionID: "sess-p1",
				ChildSessionID:  "sess-c1",
				Agent:           "explore",
				Description:     "检索路由定义",
				Prompt:          "定位主路由并总结模块边界",
				State:           delivery.TaskRunning,
				Origin:          delivery.TaskOriginLocal,
				ToolCallCount:   3,
				StartedAt:       nowMs,
			},
		}},
	}
	var (
		watchFn   func()
		gotCfg    ChildPaneConfig
		stopErr   = errors.New("stop rpc rejected")
		stopCalls int
		selected  string
	)
	host := &Host{
		Deps: Deps{
			LoadSnapshot: func(string, string) collabdata.SubagentPanelSnapshot { return snap },
			WatchTasks: func(_ *ui.Context, fn func()) func() {
				watchFn = fn
				return func() { watchFn = nil }
			},
			StopTask: func(string, string) error {
				stopCalls++
				return stopErr
			},
			OnSelectedTask: func(_, tid string) { selected = tid },
			BuildChild: func(childSID string, cfg ChildPaneConfig) {
				gotCfg = cfg
				ui.Column().Key("stub-child-" + childSID).Children(func() {
					cfg.RenderFirstUserMsg("定位主路由并总结模块边界", 1, 480)
					cfg.RenderTurnFooter(480)
				})
			},
		},
	}

	ref := statewf.PanelTabRef{
		ID: 3, Kind: PanelKind,
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-p1"},
	}
	palSig := ui.NewSignal(newPanelTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildSubagentsPane(PaneOptions{TabRef: ref, PaneID: "main"}, host)
	}, 520, 640)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if selected != "sa-run-1" {
		t.Fatalf("OnSelectedTask 未收到 sa-run-1，实际=%q", selected)
	}
	if gotCfg.ComposerDisabled || !gotCfg.ReadOnlyModelBadge {
		t.Fatalf("运行中本地子任务 ChildPaneConfig 状态异常：%+v", gotCfg)
	}
	for _, want := range []string{"检索路由定义", "@explore", locales.In("zh-Hans").SubagentsBriefTitle()} {
		if !tt.HasText(want) {
			t.Fatalf("面板缺少期望文案 %q，实际=%v", want, tt.Texts())
		}
	}

	// 触发停止报错应显示错误条；清空错误并转为终态回报后应触发 FilterReplyText 去重。
	if err := tt.Click(locales.In("zh-Hans").CommonStop()); err != nil {
		t.Fatalf("点击停止按钮失败：%v", err)
	}
	tt.Frame()
	if stopCalls != 1 || !tt.HasText("stop rpc rejected") {
		t.Fatalf("停止失败未展示错误横幅：calls=%d texts=%v", stopCalls, tt.Texts())
	}

	snap.Tasks[0].State = delivery.TaskDone
	snap.Tasks[0].Yielded = json.RawMessage(`{"summary":"已定位全部路由入口","files":[{"path":"main.go","why":"入口"}]}`)
	if watchFn != nil {
		watchFn()
	}
	tt.Frame()
	tt.Frame()
	if got := gotCfg.FilterReplyText(2, true, "已定位全部路由入口"); got != "" {
		t.Fatalf("终末重复正文应被 FilterReplyText 折叠去重，实际=%q", got)
	}

	palSig.Set(newPanelTestPalette(true))
	tt.SetLocale("en")
	tt.Frame()
	assertPanelCleanReactive(t, tt)
}

func TestSubagentsPanelReadOnlyActivityReportAndWayBack(t *testing.T) {
	// 1. 外部引擎原生只读活动流 + 结构化报告 + 校验告警。
	nativeSnap := collabdata.SubagentPanelSnapshot{
		ParentSessionID: "sess-p2",
		SelectedTaskID:  "sa-nat-1",
		Tasks: []collabdata.TaskSnapshot{{
			TaskRecord: delivery.TaskRecord{
				ID:              "sa-nat-1",
				ParentSessionID: "sess-p2",
				Agent:           "eng-com-plumeai-codex",
				Provider:        "eng-codex",
				Model:           "codex-mini",
				Description:     "外部审计",
				Prompt:          "检查模块依赖",
				State:           delivery.TaskDone,
				Origin:          delivery.TaskOriginProviderNative,
				ActivityLog: []string{
					"[pending] go test ./...",
					"[in_progress] go test ./...",
					"[completed] go test ./...",
				},
				Yielded:       json.RawMessage(`{"passed":true,"summary":"全部通过","failures":[]}`),
				YieldWarnings: []string{"extra field ignored"},
			},
		}},
	}
	hostNative := &Host{
		Deps: Deps{
			LoadSnapshot: func(string, string) collabdata.SubagentPanelSnapshot { return nativeSnap },
			EngineMeta: func(provider string) (string, string, bool) {
				if provider == "eng-codex" {
					return "Codex", "terminal", true
				}
				return "", "", false
			},
		},
	}
	palSig := ui.NewSignal(newPanelTestPalette(false))
	refNative := statewf.PanelTabRef{ID: 4, Kind: PanelKind, Owner: statewf.PanelOwnerKey{SessionID: "sess-p2"}}
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildSubagentsPane(PaneOptions{TabRef: refNative, PaneID: "main"}, hostNative)
	}, 520, 680)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	assertPanelCleanReactive(t, tt)

	mZH := locales.In("zh-Hans")
	joined := strings.Join(tt.Texts(), " ")
	for _, want := range []string{"@codex", "go test ./...", mZH.SubagentsFlagPassed(), "全部通过", mZH.SubagentsYieldWarningsCount(1), mZH.SubagentsNativeManagedBy("Codex")} {
		if !strings.Contains(joined, want) {
			t.Fatalf("只读详情缺少期望文案 %q，实际=%q", want, joined)
		}
	}

	// 2. 失败可续跑本地任务（无 ChildPane 回调时落入只读详情展示 WayBack）：点击填入父输入框并切禁用态。
	var draftedText string
	wbSnap := collabdata.SubagentPanelSnapshot{
		ParentSessionID: "sess-p3",
		SelectedTaskID:  "sa-fail-1",
		Tasks: []collabdata.TaskSnapshot{{
			TaskRecord: delivery.TaskRecord{
				ID:              "sa-fail-1",
				ParentSessionID: "sess-p3",
				ChildSessionID:  "sess-c3",
				Agent:           "verify",
				Description:     "执行全量单测",
				State:           delivery.TaskFailed,
				Origin:          delivery.TaskOriginLocal,
				Error:           "timeout waiting for db",
				Resumable:       true,
			},
		}},
	}
	hostWB := &Host{
		Deps: Deps{
			LoadSnapshot:  func(string, string) collabdata.SubagentPanelSnapshot { return wbSnap },
			DraftInParent: func(_, text, _ string) { draftedText = text },
		},
	}
	refWB := statewf.PanelTabRef{ID: 5, Kind: PanelKind, Owner: statewf.PanelOwnerKey{SessionID: "sess-p3"}}
	tt2 := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildSubagentsPane(PaneOptions{TabRef: refWB, PaneID: "main"}, hostWB)
	}, 520, 560)
	t.Cleanup(tt2.Close)
	tt2.SetLocale("zh-Hans")
	tt2.Frame()
	tt2.Frame()

	if err := tt2.Click(mZH.SubagentsWayBackContinue()); err != nil {
		t.Fatalf("点击 WayBack 续跑按钮失败：%v", err)
	}
	tt2.Frame()
	if !strings.Contains(draftedText, "sa-fail-1") || !tt2.HasText(mZH.SubagentsWayBackPlaced()) {
		t.Fatalf("WayBack 续跑草稿未生效：draft=%q texts=%v", draftedText, tt2.Texts())
	}
	assertPanelCleanReactive(t, tt2)
}

func TestSubagentsPanelUpdateTabOwnerRefreshesParentSnapshot(t *testing.T) {
	snaps := map[string]collabdata.SubagentPanelSnapshot{
		"sess-draft": {ParentSessionID: "sess-draft"},
		"sess-real": {
			ParentSessionID: "sess-real",
			SelectedTaskID:  "sa-real-1",
			Tasks: []collabdata.TaskSnapshot{{
				TaskRecord: delivery.TaskRecord{
					ID:              "sa-real-1",
					ParentSessionID: "sess-real",
					ChildSessionID:  "sess-c-real",
					Agent:           "review",
					Description:     "过户后的真实审阅",
					State:           delivery.TaskRunning,
					Origin:          delivery.TaskOriginLocal,
				},
			}},
		},
	}
	var (
		selectedParent string
		selectedTask   string
		stoppedParent  string
	)
	host := &Host{
		Deps: Deps{
			LoadSnapshot: func(parentID, _ string) collabdata.SubagentPanelSnapshot {
				return snaps[parentID]
			},
			OnSelectedTask: func(parentID, taskID string) {
				selectedParent, selectedTask = parentID, taskID
			},
			StopTask: func(parentID, _ string) error {
				stoppedParent = parentID
				return nil
			},
		},
	}

	ref := statewf.PanelTabRef{
		ID:    11,
		Kind:  PanelKind,
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-draft"},
	}
	palSig := ui.NewSignal(newPanelTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildSubagentsPane(PaneOptions{TabRef: ref, PaneID: "main"}, host)
	}, 520, 560)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if !tt.HasText(locales.In("zh-Hans").SubagentsEmptyTitle()) {
		t.Fatalf("草稿态应展示空态：%v", tt.Texts())
	}

	// 草稿过户到 sess-real：面板须热刷新到最新父会话，并把后续操作归属到 sess-real。
	UpdateTabOwner(host, ref.ID, statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-real"})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("过户后的真实审阅") || selectedParent != "sess-real" || selectedTask != "sa-real-1" {
		t.Fatalf("UpdateTabOwner 后未热刷新新父会话快照：parent=%q task=%q texts=%v", selectedParent, selectedTask, tt.Texts())
	}
	if err := tt.Click(locales.In("zh-Hans").CommonStop()); err != nil {
		t.Fatalf("点击停止按钮失败：%v", err)
	}
	tt.Frame()
	if stoppedParent != "sess-real" {
		t.Fatalf("停止操作应使用过户后的 sess-real，实际=%q", stoppedParent)
	}
	assertPanelCleanReactive(t, tt)
}
