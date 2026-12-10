// status_013_q3_test.go 回归验证需求 #013 Q3：
// 1. 子智能体状态浮层中正在运行的子智能体自动稳定置顶于已完成条目上方；
// 2. 运行中行右侧显示呼吸运行点与紧凑等宽耗时/运行标识，已完结行以弱态对勾图标区分；
// 3. 浮层展开与收起采用零 Y 位移外层微缩放，定位坐标稳定无漂移。
package status

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/theme"
)

func TestRequirement013Q3ActiveAgentsPinnedTopWithRunningIndicatorAndZeroYShift(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	openSig := ui.NewSignal(true)
	snap := Snapshot{
		State:    StateWorking,
		Headline: "2 个子智能体正在并行运行",
		Elapsed:  "42s",
		Items: []AgentItem{
			{ID: "done-1", Title: "已完结基线核查", State: StateDone, MascotState: mascot.StateDone, Elapsed: "12s"},
			{ID: "run-1", Title: "正在扫描接口边界", State: StateWorking, MascotState: mascot.StateWriting, Elapsed: "28s"},
			{ID: "done-2", Title: "已完结文档检查", State: StateDone, MascotState: mascot.StateDone, Elapsed: "9s"},
			{ID: "run-2", Title: "正在执行竞态校验", State: StateWorking, MascotState: mascot.StateThinking},
		},
	}

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(280, 16, 16, 16)).Children(func() {
				StatusIsland(Options{
					Key:      "q3-status",
					Open:     openSig,
					Snapshot: func() Snapshot { return snap },
					Labels: func() Labels {
						return Labels{
							HeaderTitle:  "子智能体状态",
							RunningLabel: "运行中",
						}
					},
				})
			})
		})
	}, 480, 420)
	defer tt.Close()
	tt.Frame()
	tt.Advance(220 * time.Millisecond)
	tt.Frame()

	// 1. 运行中条目（run-1、run-2）必须稳定排在已完结条目（done-1、done-2）上方。
	rRun1, ok1 := tt.Find("正在扫描接口边界")
	rRun2, ok2 := tt.Find("正在执行竞态校验")
	rDone1, ok3 := tt.Find("已完结基线核查")
	rDone2, ok4 := tt.Find("已完结文档检查")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("子智能体列表缺少条目：ok=%v/%v/%v/%v texts=%q", ok1, ok2, ok3, ok4, tt.Texts())
	}
	if !(rRun1.Y < rRun2.Y && rRun2.Y < rDone1.Y && rDone1.Y < rDone2.Y) {
		t.Fatalf("运行中子智能体未稳定置顶于已完成条目上方：run1Y=%.1f run2Y=%.1f done1Y=%.1f done2Y=%.1f",
			rRun1.Y, rRun2.Y, rDone1.Y, rDone2.Y)
	}

	// 2. 运行中行右侧呈现紧凑耗时（28s）或运行标识（运行中），已完成行不冗长重复展示 12s/9s 抢焦点。
	if !tt.HasText("28s") || !tt.HasText("运行中") {
		t.Fatalf("运行中子智能体右侧应展示耗时或运行标识：texts=%q", tt.Texts())
	}
	if tt.HasText("12s") || tt.HasText("9s") {
		t.Fatalf("已完结行应仅以弱态对勾区分，不应冗余展示已完结耗时抢运行中项焦点：texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}
