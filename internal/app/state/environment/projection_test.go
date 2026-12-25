// projection_test.go 验证 SessionEnvProjection 增量投影与重建、EnvPrefsSig 切片判等去重，
// 以及 State/RuntimeState.CopyStateFrom 原地拷贝保持信号指针不断链。
package environment

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
)

func mustPlanDetailsJSON(t *testing.T, det corewf.PlanDetails) []byte {
	t.Helper()
	raw, err := json.Marshal(det)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestEnvPrefsSigEqualityAndClone(t *testing.T) {
	var sig EnvPrefsSig
	initPrefs := Prefs{Open: true, Hidden: []string{" openIn ", "openIn"}, Collapsed: []string{"references"}}

	renders := 0
	var seen Prefs
	tt := ui.NewTester(func() {
		ui.Dynamic(func() {
			renders++
			seen = sig.Get(initPrefs)
		})
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	if renders != 1 || !seen.Open || !slices.Equal(seen.Hidden, []string{"openIn"}) || !slices.Equal(seen.Collapsed, []string{"references"}) {
		t.Fatalf("首次读取应归一化初始偏好，renders=%d seen=%+v", renders, seen)
	}

	// 写入等价偏好（含空白与重复项）时，PrefsEqual + slices.Equal 必须抑制多余重建。
	sig.Set(Prefs{Open: true, Hidden: []string{"openIn", " openIn "}, Collapsed: []string{"references"}})
	tt.Frame()
	if renders != 1 {
		t.Fatalf("等价 Prefs 写入不应触发重绘，renders=%d", renders)
	}

	// 修改调用方切片不得污染信号内部快照。
	srcHidden := []string{"openIn", "gitBranch"}
	sig.Set(Prefs{Open: true, Hidden: srcHidden, Collapsed: []string{"references"}})
	srcHidden[0] = "mutated"
	tt.Frame()
	if renders != 2 || !slices.Equal(seen.Hidden, []string{"openIn", "gitBranch"}) {
		t.Fatalf("新增隐藏项后应刷新且隔离外部切片，renders=%d seen=%+v", renders, seen)
	}

	// 切换 Open 触发刷新。
	sig.Set(Prefs{Open: false, Hidden: []string{"openIn", "gitBranch"}, Collapsed: []string{"references"}})
	tt.Frame()
	if renders != 3 || seen.Open {
		t.Fatalf("切换 Open 后应刷新，renders=%d seen=%+v", renders, seen)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("EnvPrefsSig 响应式检查异常：untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}

func TestSessionEnvProjectionIncrementalAndRebuild(t *testing.T) {
	var proj SessionEnvProjection
	refsBumps, plansBumps, compBumps := 0, 0, 0

	tt := ui.NewTester(func() {
		ui.DynamicOn(proj.RefsRev, func(uint64) { refsBumps++ })
		ui.DynamicOn(proj.PlansRev, func(uint64) { plansBumps++ })
		ui.DynamicOn(proj.CompactionRev, func(uint64) { compBumps++ })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()
	if refsBumps != 1 || plansBumps != 1 || compBumps != 1 {
		t.Fatalf("初始挂载各分区应建树 1 次：refs=%d plans=%d comp=%d", refsBumps, plansBumps, compBumps)
	}

	// 1. 用户消息携带文件与图片引用：仅递增 RefsRev，不惊动 PlansRev / CompactionRev。
	proj.RecordMessage(ProjectionMessage{
		Mine:     true,
		FileRefs: []llm.FileAttachment{{Path: "/repo/a.go"}, {Path: "/repo/a.go", Name: "dup"}},
		Images:   []llm.Content{{Path: "/repo/shot.png", Name: "shot.png"}},
	})
	tt.Frame()
	if refsBumps != 2 || plansBumps != 1 || compBumps != 1 {
		t.Fatalf("新增引用应只推进 RefsRev：refs=%d plans=%d comp=%d", refsBumps, plansBumps, compBumps)
	}
	if files := proj.FileRefs(); len(files) != 1 || files[0].Name != "a.go" || files[0].Path != "/repo/a.go" {
		t.Fatalf("文件引用去重异常：%+v", files)
	}
	if imgs := proj.ImageRefs(); len(imgs) != 1 || imgs[0].Path != "/repo/shot.png" {
		t.Fatalf("图片引用异常：%+v", imgs)
	}

	// 2. 重复引用与普通助手消息不得推进任何修订号。
	proj.RecordMessage(ProjectionMessage{
		Mine:     true,
		FileRefs: []llm.FileAttachment{{Path: "/repo/a.go"}},
		Images:   []llm.Content{{Path: "/repo/shot.png"}},
	})
	proj.RecordToolImages([]llm.Content{{Path: "/repo/shot.png"}})
	tt.Frame()
	if refsBumps != 2 {
		t.Fatalf("重复文件/图片引用不应推进 RefsRev，got=%d", refsBumps)
	}

	// 3. 工具返回新图片仅推进 RefsRev。
	proj.RecordToolImages([]llm.Content{{Path: "/repo/tool.png", Name: "tool.png"}})
	tt.Frame()
	if refsBumps != 3 || plansBumps != 1 || compBumps != 1 || len(proj.ImageRefs()) != 2 {
		t.Fatalf("工具图片应只推进 RefsRev：refs=%d plans=%d comp=%d imgs=%d", refsBumps, plansBumps, compBumps, len(proj.ImageRefs()))
	}

	// 4. 非已批准或报错的 submit_plan 不推进 PlansRev；approved 计划仅推进 PlansRev。
	reviseRaw := mustPlanDetailsJSON(t, corewf.PlanDetails{Title: "草稿", Status: "revise"})
	approvedRaw := mustPlanDetailsJSON(t, corewf.PlanDetails{
		Title:  "重构计划",
		Plan:   "# Plan",
		File:   "/repo/plan.md",
		Status: "approved",
	})
	proj.RecordApprovedPlanTool("tc-rev", "submit_plan", false, reviseRaw)
	proj.RecordApprovedPlanTool("tc-err", "submit_plan", true, approvedRaw)
	tt.Frame()
	if plansBumps != 1 {
		t.Fatalf("非批准或报错计划不应推进 PlansRev，got=%d", plansBumps)
	}
	proj.RecordApprovedPlanTool("tc-ok", "submit_plan", false, approvedRaw)
	tt.Frame()
	if refsBumps != 3 || plansBumps != 2 || compBumps != 1 {
		t.Fatalf("已批准计划应只推进 PlansRev：refs=%d plans=%d comp=%d", refsBumps, plansBumps, compBumps)
	}
	if plans := proj.ApprovedPlans(); len(plans) != 1 || plans[0].ToolCallID != "tc-ok" || plans[0].Title != "重构计划" {
		t.Fatalf("已批准计划投影异常：%+v", plans)
	}

	// 5. 同步压缩次数仅在数量变化时推进 CompactionRev。
	proj.SyncCompactionCount(2)
	tt.Frame()
	proj.SyncCompactionCount(2)
	tt.Frame()
	if refsBumps != 3 || plansBumps != 2 || compBumps != 2 || proj.CompactionCount() != 2 {
		t.Fatalf("压缩计数应只推进 CompactionRev 一次：refs=%d plans=%d comp=%d count=%d", refsBumps, plansBumps, compBumps, proj.CompactionCount())
	}

	// 6. Rebuild（如切版本/撤回）：保留引用与压缩不变、仅移除计划时，只推进 PlansRev。
	proj.Rebuild([]ProjectionMessage{
		{
			Mine:       true,
			FileRefs:   []llm.FileAttachment{{Path: "/repo/a.go"}},
			Images:     []llm.Content{{Path: "/repo/shot.png", Name: "shot.png"}},
			ToolImages: []llm.Content{{Path: "/repo/tool.png", Name: "tool.png"}},
		},
	}, 2)
	tt.Frame()
	if refsBumps != 3 || plansBumps != 3 || compBumps != 2 || len(proj.ApprovedPlans()) != 0 {
		t.Fatalf("局部 Rebuild 应仅推进变更分区 PlansRev：refs=%d plans=%d comp=%d plansLen=%d",
			refsBumps, plansBumps, compBumps, len(proj.ApprovedPlans()))
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("SessionEnvProjection 响应式检查异常：untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}

func TestSessionEnvProjectionHydrateQuietZeroWrites(t *testing.T) {
	var proj SessionEnvProjection
	approvedRaw := mustPlanDetailsJSON(t, corewf.PlanDetails{Title: "水合计划", Status: "approved"})
	msgs := []ProjectionMessage{
		{Mine: true, FileRefs: []llm.FileAttachment{{Path: "/repo/x.go"}}},
		{Mine: false, ToolCalls: []ProjectionToolCall{{ID: "tc-h", Name: "submit_plan", Details: approvedRaw}}},
	}

	tt := ui.NewTester(func() {
		ui.DynamicOn(func() uint64 {
			proj.HydrateQuiet(msgs, 3)
			return proj.RefsRev() + proj.PlansRev() + proj.CompactionRev()
		}, func(uint64) {})
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	if !proj.Initialized() || len(proj.FileRefs()) != 1 || len(proj.ApprovedPlans()) != 1 || proj.CompactionCount() != 3 {
		t.Fatalf("HydrateQuiet 水合结果异常：init=%v files=%d plans=%d comp=%d",
			proj.Initialized(), len(proj.FileRefs()), len(proj.ApprovedPlans()), proj.CompactionCount())
	}
	if len(tt.OwnedWrites()) != 0 || len(tt.Untracked()) != 0 {
		t.Fatalf("HydrateQuiet 不得触发 OwnedWrites/Untracked：writes=%v untracked=%v", tt.OwnedWrites(), tt.Untracked())
	}
}

func TestStateCopyStateFromPreservesSignals(t *testing.T) {
	var dst, src State
	revPtr := dst.RevSignal()
	queryPtr := dst.BranchQuerySignal()
	dockPtr := dst.RightPlanDockedSignal()

	var gotVer uint64
	var gotQuery string
	var gotDock, gotComposerAlive, gotRightAlive bool
	tt := ui.NewTester(func() {
		ui.DynamicOn(dst.Version, func(v uint64) { gotVer = v })
		ui.DynamicOn(queryPtr.Get, func(q string) { gotQuery = q })
		ui.DynamicOn(dockPtr.Get, func(d bool) { gotDock = d })
		ui.DynamicOn(dst.IsComposerPlanAlive, func(a bool) { gotComposerAlive = a })
		ui.DynamicOn(dst.IsRightPlanAlive, func(a bool) { gotRightAlive = a })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	composerPtr := dst.composerPlanAlive
	rightPtr := dst.rightPlanAlive

	src.ActiveSessionID = "sess-pop"
	src.ActiveCWD = "/repo/pop"
	src.OverlayOpen = true
	src.DockedActive = true
	src.SetBranchQuery("feat/env")
	src.SetRightPlanDocked(true)
	src.SetComposerPlanAlive(true)
	src.SetRightPlanAlive(true)
	src.GitWork.ConfirmDefault = &PendingDefaultBranchConfirm{Action: GitActionPush, Branch: "main"}

	dst.CopyStateFrom(&src)
	tt.Frame()

	if dst.rev != revPtr || dst.branchQuerySig != queryPtr || dst.rightPlanDockedSig != dockPtr ||
		dst.composerPlanAlive != composerPtr || dst.rightPlanAlive != rightPtr {
		t.Fatal("State.CopyStateFrom 不得替换 5 个内部信号指针")
	}
	if gotVer == 0 || gotQuery != "feat/env" || !gotDock || !gotComposerAlive || !gotRightAlive {
		t.Fatalf("State.CopyStateFrom 应唤醒既有信号订阅者：ver=%d query=%q dock=%v composer=%v right=%v",
			gotVer, gotQuery, gotDock, gotComposerAlive, gotRightAlive)
	}
	if dst.ActiveSessionID != "sess-pop" || dst.ActiveCWD != "/repo/pop" || !dst.OverlayOpen || !dst.DockedActive {
		t.Fatalf("State.CopyStateFrom 应同步非信号字段：%+v", dst)
	}

	// 修改 src 不得穿透影响 dst。
	src.GitWork.ConfirmDefault.Branch = "mutated"
	src.SetBranchQuery("other")
	tt.Frame()
	if dst.GitWork.ConfirmDefault == nil || dst.GitWork.ConfirmDefault.Branch != "main" || gotQuery != "feat/env" {
		t.Fatalf("CopyStateFrom 后修改 src 不得影响 dst：confirm=%+v query=%q", dst.GitWork.ConfirmDefault, gotQuery)
	}
}

func TestRuntimeStateCopyStateFromPreservesSignals(t *testing.T) {
	var dst, src RuntimeState
	revPtr := dst.RevSignal()
	menuPtr := dst.PluginsMenuSignal()

	var gotVer uint64
	var gotPluginsOpen bool
	tt := ui.NewTester(func() {
		ui.DynamicOn(dst.Version, func(v uint64) { gotVer = v })
		ui.DynamicOn(menuPtr.Get, func(open bool) { gotPluginsOpen = open })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	src.ScriptsMenuOpen = true
	src.PluginsMenuOpen = true
	src.PluginsMenuSignal().Set(true)
	src.BusyJobID = "job-42"
	src.BusyScriptID = "sc-1"

	dst.CopyStateFrom(&src)
	tt.Frame()

	if dst.rev != revPtr || dst.pluginsMenuSig != menuPtr {
		t.Fatal("RuntimeState.CopyStateFrom 不得替换内部信号指针")
	}
	if gotVer == 0 || !gotPluginsOpen || !dst.ScriptsMenuOpen || dst.BusyJobID != "job-42" || dst.BusyScriptID != "sc-1" {
		t.Fatalf("RuntimeState.CopyStateFrom 同步异常：ver=%d plugins=%v dst=%+v", gotVer, gotPluginsOpen, dst)
	}

	// 修改 src 不得影响 dst 信号。
	src.PluginsMenuSignal().Set(false)
	tt.Frame()
	if !gotPluginsOpen {
		t.Fatal("修改 src.PluginsMenuSignal 不得穿透影响 dst")
	}
}
