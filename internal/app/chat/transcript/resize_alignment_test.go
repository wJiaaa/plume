// resize_alignment_test.go 验证窗口缩放、宽屏切换与右侧停靠栏开合时，对话流、输入框与浮动审批卡严格同宽同轴对齐。
package transcript

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func assertRectAligned(t *testing.T, label string, got, want ui.Rect, tol float32) {
	t.Helper()
	if float32(math.Abs(float64(got.X-want.X))) > tol || float32(math.Abs(float64(got.W-want.W))) > tol {
		t.Fatalf("%s 未对齐：got=(X=%.1f W=%.1f) want=(X=%.1f W=%.1f) tol=%.1f",
			label, got.X, got.W, want.X, want.W, tol)
	}
}

// TestFloatingApprovalCardMatchesComposerOnWideChatToggleAndZoom 验证切换宽屏对话宽度并放大窗口后，
// 浮动审批卡能响应式同步更新最大宽度与左右留白，始终与下方输入框同宽同轴。
func TestFloatingApprovalCardMatchesComposerOnWideChatToggleAndZoom(t *testing.T) {
	sv := makeMultiRoundView("sess-wide-align", 4, false)
	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("on")
	a.Prefs.SetWideChat(false)
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "宽屏对齐回归", CWD: "/tmp/proj"}})
	a.Views[sv.Id] = sv

	cp := a.PrimaryPane()
	cp.SessionID = sv.Id

	const approvalTitle = "宽屏切换对齐校验命令"
	a.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Req: agent.ApprovalRequest{
			ID: "apr-wide-1", SessionID: sv.Id, ToolName: "bash",
			Title: approvalTitle, Detail: "echo wide-align",
		},
		RespCh:    make(chan agent.ApprovalDecision, 1),
		ExpiresAt: time.Now().Add(5 * time.Minute),
	})

	host := &Host{Deps: Deps{Composer: &composer.Host{Tools: &chattools.Host{}}}}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildChatPaneFor(a, host, cp)
	}, 1280, 720)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	cardBefore, ok := tt.AccessByRole(ui.RoleDialog, "操作审批："+approvalTitle)
	if !ok {
		t.Fatalf("未找到初始内联审批卡，texts=%v", tt.Texts())
	}
	compBefore := cp.EnsureComposer().ComposerHandle.Bounds()
	// 主对话内联审批卡与正文列左缘同轴且限宽 480px。
	assertRectAligned(t, "初始常规宽度下内联审批卡与正文左缘", cardBefore.Bounds, ui.Rect{X: compBefore.X, W: 480}, 1.5)

	// 切换至宽屏对话宽度并模拟双击放大窗口至 1440×900。
	a.Prefs.SetWideChat(true)
	tt.Resize(1440, 900)
	advanceFrames(tt, 6, 16*time.Millisecond)

	cardAfter, ok := tt.AccessByRole(ui.RoleDialog, "操作审批："+approvalTitle)
	if !ok {
		t.Fatalf("宽屏放大后找不到内联审批卡")
	}
	compAfter := cp.EnsureComposer().ComposerHandle.Bounds()
	if compAfter.W < kit.ContentWideMaxWidth-4 {
		t.Fatalf("宽屏下输入框应扩展至 %.0f，实际 W=%.1f", kit.ContentWideMaxWidth, compAfter.W)
	}
	assertRectAligned(t, "宽屏放大后内联审批卡与正文左缘", cardAfter.Bounds, ui.Rect{X: compAfter.X, W: 480}, 1.5)
}

// TestComposerMatchesTranscriptWithRightDockAndStaleStageW 验证当窗格带有未扣除右侧停靠栏的 StageW 时，
// 底部输入框优先采用宿主自身实时宽度（扣除 dockW），与上方消息流左右边距和宽度严格一致。
func TestComposerMatchesTranscriptWithRightDockAndStaleStageW(t *testing.T) {
	sv := makeMultiRoundView("sess-dock-align", 2, false)
	const replySentinel = "DOCK-ALIGN-REPLY-SENTINEL 用于校验右侧停靠栏打开时消息流与输入框宽度一致的较长回复正文内容"
	sv.Messages[len(sv.Messages)-1].Text = replySentinel

	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("on")
	a.Prefs.SetWideChat(false)
	envPrefs := a.Prefs.EnvironmentCardPrefs()
	envPrefs.Open = true
	a.Prefs.SetEnvironmentCard(&envPrefs)
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "右停靠对齐回归", CWD: "/tmp/proj"}})
	a.Views[sv.Id] = sv

	// 分屏激活窗格（cp.StageW=1120 为整窗格宽）在右侧环境停靠栏（292px）展开后，主列实际宽度为 828px：
	// ChatColumnInsets(828, 760) = (34, 34) -> 内宽 760px；
	// 若输入框误用未扣除停靠栏的 cp.StageW=1120，则会算出 (48, 48) -> 内宽仅 732px，少 24px。
	const stageW float32 = 1120
	a.EnsurePanes()
	cp := pane.NewChatPane(pane.SecondaryID, pane.ModeFull)
	cp.SessionID = sv.Id
	cp.StageW = stageW
	a.Composer.Panes.Secondary = cp
	a.Composer.Panes.ActiveID = cp.ID

	host := &Host{Deps: Deps{
		Composer: &composer.Host{Tools: &chattools.Host{}},
		BuildEnvironmentCard: func(_ *state.SessionView, _ float32) {
			ui.Box().Key("mock-env-dock-card").Style(s.Width(s.Fill), s.Height(160))
		},
	},
	}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildChatPaneFor(a, host, cp)
	}, stageW, 720)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	advanceFrames(tt, 6, 16*time.Millisecond)

	if !a.MainWindow().EnvCard.PeekDockedActive() {
		t.Fatalf("1120px 下打开环境卡应进入右侧并排停靠态")
	}
	compRect := cp.EnsureComposer().ComposerHandle.Bounds()
	availW := stageW - a.MainWindow().EnvCard.DockLaneWidth()
	wantPL, wantPR := kit.ChatColumnInsets(availW, a.ChatMaxWidth())
	wantW := min(a.ChatMaxWidth(), availW-wantPL-wantPR)
	wantRect := ui.Rect{X: wantPL, W: wantW}
	assertRectAligned(t, "右侧停靠栏展开时底部输入框与消息流主列", compRect, wantRect, 1.5)
}

// TestNarrowResizeAcross520Keeps24pxInsetsContinuous 验证窄屏拖动跨过 520px 阈值时，
// 消息流正文与底部输入框统一保持 24px 对称留白，不发生旧 28px 分支引发的 8px 宽度突变。
func TestNarrowResizeAcross520Keeps24pxInsetsContinuous(t *testing.T) {
	sv := makeMultiRoundView("sess-narrow-520", 2, false)
	const replySentinel = "NARROW-520-CONTINUOUS-SENTINEL"
	sv.Messages[len(sv.Messages)-1].Text = replySentinel

	a := newWiringTestApp()
	a.Prefs.SetReduceMotion("on")
	a.Prefs.SetWideChat(false)
	a.CurrentID = sv.Id
	a.ReplaceSessionList([]session.Summary{{ID: sv.Id, Title: "窄屏连续缩放回归", CWD: "/tmp/proj"}})
	a.Views[sv.Id] = sv

	cp := a.PrimaryPane()
	cp.SessionID = sv.Id
	cp.SetStageW(524)

	host := &Host{Deps: Deps{Composer: &composer.Host{Tools: &chattools.Host{}}}}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildChatPaneFor(a, host, cp)
	}, 524, 720)
	defer tt.Close()
	tt.SetLocale("zh-Hans")

	for _, w := range []float32{524, 516, 420, 524} {
		cp.SetStageW(w)
		a.ChatSplit.SetStageWidth(w)
		tt.Resize(w, 720)
		advanceFrames(tt, 4, 16*time.Millisecond)

		compRect := cp.EnsureComposer().ComposerHandle.Bounds()
		assertRectAligned(t, "窄屏输入框留白", compRect, ui.Rect{X: 24, W: w - 48}, 1.5)

		replyRect, ok := tt.Find(replySentinel)
		if !ok {
			t.Fatalf("宽度 %.0fpx 下未找到回复正文", w)
		}
		if math.Abs(float64(replyRect.X-24)) > 2 {
			t.Fatalf("宽度 %.0fpx 下消息流左留白发生跳变：got=%.1f want=24", w, replyRect.X)
		}
	}
	assertCleanReactive(t, tt)
}
