package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceDirtyTrackerNilAndZeroValueSafe(t *testing.T) {
	var nilTracker *WorkspaceDirtyTracker
	key := CanonicalDirtyCWD("/tmp/ws")
	nilTracker.MarkDirtyKey(key, "a.go")
	if len(nilTracker.PeekDirtyForSessionKey(key, "").Paths) != 0 ||
		nilTracker.ConsumeIfAcceptedForSessionKey(key, "sess-1", DirtySnapshot{Version: 1, Paths: []string{"a.go"}}) {
		t.Fatal("nil WorkspaceDirtyTracker 所有操作应安全无副作用")
	}
	nilTracker.ForgetSession("sess-1")

	// 零值结构体无需显式构造即可使用。
	var zero WorkspaceDirtyTracker
	dir := t.TempDir()
	dirKey := CanonicalDirtyCWD(dir)
	zero.MarkDirtyKey(dirKey, "main.go")
	if len(zero.byCanonicalCWD) != 1 {
		t.Fatalf("零值追踪器应可正常记脏: len=%d", len(zero.byCanonicalCWD))
	}
	if got := zero.PeekDirtyForSessionKey(dirKey, "").Paths; !slices.Equal(got, []string{"main.go"}) {
		t.Fatalf("PeekDirtyForSessionKey=%v, want [main.go]", got)
	}
}

func TestWorkspaceDirtyTrackerCanonicalCWDNormalization(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(realDir, "sub"), 0o755); err != nil {
		t.Fatalf("创建临时工作区失败: %v", err)
	}
	linkDir := filepath.Join(base, "repo-link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("当前环境不支持创建软链: %v", err)
	}

	tracker := NewWorkspaceDirtyTracker()
	// 通过原始路径 + 尾部斜杠记脏。
	tracker.MarkDirtyKey(CanonicalDirtyCWD(realDir+string(filepath.Separator)), "a.go")
	// 通过软链 + 冗余段再记脏，应归并到同一规范化 CWD。
	tracker.MarkDirtyKey(CanonicalDirtyCWD(linkDir+string(filepath.Separator)+"sub"+string(filepath.Separator)+".."), "b.go", "a.go")

	if len(tracker.byCanonicalCWD) != 1 {
		t.Fatalf("同一真实目录的不同路径写法应归并为 1 个 CWD 槽位，got=%d", len(tracker.byCanonicalCWD))
	}
	want := []string{"a.go", "b.go"}
	for _, alias := range []string{realDir, realDir + "/", linkDir, linkDir + "/", filepath.Join(linkDir, "sub", "..")} {
		if got := tracker.PeekDirtyForSessionKey(CanonicalDirtyCWD(alias), "").Paths; !slices.Equal(got, want) {
			t.Fatalf("路径变体 %q PeekDirtyForSessionKey=%v, want %v", alias, got, want)
		}
	}

	// 通过软链按会话消费带版本快照后，原始路径与软链对该会话均应同步消标。
	linkKey := CanonicalDirtyCWD(linkDir + "/")
	realKey := CanonicalDirtyCWD(realDir)
	snap := tracker.PeekDirtyForSessionKey(linkKey, "sess-link")
	if snap.Version == 0 || !slices.Equal(snap.Paths, want) {
		t.Fatalf("经软链读取带版本快照异常: %+v", snap)
	}
	if !tracker.ConsumeIfAcceptedForSessionKey(linkKey, "sess-link", snap) {
		t.Fatal("经软链按会话消标应成功返回 true")
	}
	if len(tracker.PeekDirtyForSessionKey(realKey, "sess-link").Paths) != 0 || len(tracker.PeekDirtyForSessionKey(linkKey, "sess-link").Paths) != 0 {
		t.Fatal("消标后原始路径与软链不应再对该会话报告脏标记")
	}
	// 无会话归属（空 sessionID）不再走旧路径回退消标。
	if tracker.ConsumeIfAcceptedForSessionKey(realKey, "", snap) {
		t.Fatal("空 sessionID 不应触发消标")
	}
}

func TestWorkspaceDirtyTrackerDedupeOrderAndBounds(t *testing.T) {
	dirKey := CanonicalDirtyCWD(t.TempDir())
	tracker := NewWorkspaceDirtyTrackerWithLimit(3)

	// 空白/无效输入不应创建脏条目。
	tracker.MarkDirtyKey(CanonicalDirtyCWD(""), "a.go")
	tracker.MarkDirtyKey(CanonicalDirtyCWD("   "), "a.go")
	tracker.MarkDirtyKey(dirKey, "", "   ", ".")
	if len(tracker.byCanonicalCWD) != 0 {
		t.Fatalf("空路径或无效文件不应产生脏记录: len=%d", len(tracker.byCanonicalCWD))
	}

	// 去重保序（含 ./ 与双斜杠清洗）。
	tracker.MarkDirtyKey(dirKey, "./src/a.go", "src//b.go", "src/a.go", "  src/b.go  ")
	want := []string{filepath.Join("src", "a.go"), filepath.Join("src", "b.go")}
	got := tracker.PeekDirtyForSessionKey(dirKey, "").Paths
	if !slices.Equal(got, want) {
		t.Fatalf("去重保序结果不符: got=%v want=%v", got, want)
	}

	// 修改返回切片不应污染内部状态。
	got[0] = "tampered.go"
	if after := tracker.PeekDirtyForSessionKey(dirKey, "").Paths; !slices.Equal(after, want) {
		t.Fatalf("PeekDirtyForSessionKey 返回值应为副本，内部状态被污染: %v", after)
	}

	// 超出上限 3 时淘汰最旧条目，保留最新 3 条并保持顺序。
	tracker.MarkDirtyKey(dirKey, "c.go", "d.go", "e.go")
	wantBounded := []string{"c.go", "d.go", "e.go"}
	if bounded := tracker.PeekDirtyForSessionKey(dirKey, "").Paths; !slices.Equal(bounded, wantBounded) {
		t.Fatalf("超限淘汰结果不符: got=%v want=%v", bounded, wantBounded)
	}
}

func TestWorkspaceDirtyTrackerConsumePreservesConcurrentAdditions(t *testing.T) {
	keyA := CanonicalDirtyCWD(t.TempDir())
	keyB := CanonicalDirtyCWD(t.TempDir())
	tracker := NewWorkspaceDirtyTracker()

	tracker.MarkDirtyKey(keyA, "a.go", "b.go")
	tracker.MarkDirtyKey(keyB, "other.go")

	// 1. 回合启动前拍照读取待同步带版本脏路径快照，PeekDirtyForSessionKey 绝不提前消标。
	snapshot := tracker.PeekDirtyForSessionKey(keyA, "sess-a")
	if snapshot.Version == 0 || !slices.Equal(snapshot.Paths, []string{"a.go", "b.go"}) {
		t.Fatalf("启动前快照不符: %+v", snapshot)
	}

	// 2. 模拟外部引擎回合启动失败（不调用 ConsumeIfAcceptedForSessionKey）：脏路径必须保持待同步。
	if !slices.Equal(tracker.PeekDirtyForSessionKey(keyA, "sess-a").Paths, []string{"a.go", "b.go"}) {
		t.Fatal("未受理消标前脏路径必须完整保留")
	}

	// 3. 模拟在回合启动期间同一工作区发生新的撤回/分支切换，新增 c.go 与 d.go。
	tracker.MarkDirtyKey(keyA, "c.go", "d.go")

	// 4. 外部引擎回合最终成功启动受理，按启动前快照版本推进水位：
	//    必须精准确认 a.go、b.go，完整保留中途新增的 c.go、d.go，且不影响 dirB。
	if !tracker.ConsumeIfAcceptedForSessionKey(keyA, "sess-a", snapshot) {
		t.Fatal("有效快照消标应返回 true")
	}
	if got := tracker.PeekDirtyForSessionKey(keyA, "sess-a").Paths; !slices.Equal(got, []string{"c.go", "d.go"}) {
		t.Fatalf("中途新增脏路径不应被误清: got=%v want=[c.go d.go]", got)
	}
	if !slices.Equal(tracker.PeekDirtyForSessionKey(keyB, "sess-a").Paths, []string{"other.go"}) {
		t.Fatalf("其他工作区脏路径不应受影响: %v", tracker.PeekDirtyForSessionKey(keyB, "sess-a").Paths)
	}

	// 5. 重复用同一旧快照消标应返回 false 且不误伤剩余路径。
	if tracker.ConsumeIfAcceptedForSessionKey(keyA, "sess-a", snapshot) {
		t.Fatal("重复消费旧快照不应返回 true")
	}
	if got := tracker.PeekDirtyForSessionKey(keyA, "sess-a").Paths; !slices.Equal(got, []string{"c.go", "d.go"}) {
		t.Fatalf("重复消标后剩余路径不应变化: %v", got)
	}

	// 6. 下一轮成功受理剩余快照后彻底消标该会话在 dirA 的待同步路径。
	nextSnap := tracker.PeekDirtyForSessionKey(keyA, "sess-a")
	if !tracker.ConsumeIfAcceptedForSessionKey(keyA, "sess-a", nextSnap) {
		t.Fatal("二轮消标应返回 true")
	}
	if tracker.PeekDirtyForSessionKey(keyA, "sess-a").Paths != nil {
		t.Fatal("全部消标后 sess-a 在 dirA 应无残留")
	}
}

func TestWorkspaceDirtyTrackerDefaultLimitEnforced(t *testing.T) {
	dirKey := CanonicalDirtyCWD(t.TempDir())
	tracker := NewWorkspaceDirtyTracker()
	for i := 0; i < MaxDirtyPathsPerCWD+20; i++ {
		tracker.MarkDirtyKey(dirKey, fmt.Sprintf("f-%03d.go", i))
	}
	got := tracker.PeekDirtyForSessionKey(dirKey, "").Paths
	if len(got) != MaxDirtyPathsPerCWD {
		t.Fatalf("默认上限应截断至 %d，got=%d", MaxDirtyPathsPerCWD, len(got))
	}
	if got[0] != "f-020.go" || got[len(got)-1] != fmt.Sprintf("f-%03d.go", MaxDirtyPathsPerCWD+19) {
		t.Fatalf("应保留最新写入的窗口: first=%q last=%q", got[0], got[len(got)-1])
	}
}

func TestWorkspaceDirtyTrackerPerSessionVersionedAckAndSamePathRemutation(t *testing.T) {
	dirKey := CanonicalDirtyCWD(t.TempDir())
	tracker := NewWorkspaceDirtyTracker()

	// 同 CWD 分屏下 Pane A 与 Pane B 应各自独立收到一次脏路径通知。
	tracker.MarkDirtyKey(dirKey, "a.go", "b.go")
	snapA := tracker.PeekDirtyForSessionKey(dirKey, "pane-a")
	snapB := tracker.PeekDirtyForSessionKey(dirKey, "pane-b")
	if snapA.Version == 0 || !slices.Equal(snapA.Paths, []string{"a.go", "b.go"}) {
		t.Fatalf("pane-a snapshot mismatch: %+v", snapA)
	}
	if snapB.Version != snapA.Version || !slices.Equal(snapB.Paths, []string{"a.go", "b.go"}) {
		t.Fatalf("pane-b snapshot mismatch: %+v", snapB)
	}

	// Pane A 受理消费后，Pane A 不再重复收到，但 Pane B 仍完整保留未确认的脏路径。
	if !tracker.ConsumeIfAcceptedForSessionKey(dirKey, "pane-a", snapA) {
		t.Fatal("pane-a consume should succeed")
	}
	if len(tracker.PeekDirtyForSessionKey(dirKey, "pane-a").Paths) != 0 {
		t.Fatal("pane-a should be clean after ack")
	}
	if gotB := tracker.PeekDirtyForSessionKey(dirKey, "pane-b"); !slices.Equal(gotB.Paths, []string{"a.go", "b.go"}) {
		t.Fatalf("pane-b must still see dirty paths after pane-a consumed, got %+v", gotB)
	}

	// 在 Pane B 尚未消费期间，同一路径 a.go 再次发生撤回变更 -> 必须推进版本号，不被 Pane B 的旧快照误消。
	tracker.MarkDirtyKey(dirKey, "a.go")
	if !tracker.ConsumeIfAcceptedForSessionKey(dirKey, "pane-b", snapB) {
		t.Fatal("pane-b consume old version should advance watermark")
	}
	remB := tracker.PeekDirtyForSessionKey(dirKey, "pane-b")
	if remB.Version <= snapB.Version || !slices.Equal(remB.Paths, []string{"a.go"}) {
		t.Fatalf("same-path re-mutation must survive old snapshot ack: got %+v (old ver=%d)", remB, snapB.Version)
	}
	remA := tracker.PeekDirtyForSessionKey(dirKey, "pane-a")
	if !slices.Equal(remA.Paths, []string{"a.go"}) {
		t.Fatalf("pane-a must also see re-mutated a.go, got %+v", remA)
	}
	tracker.ForgetSession("pane-a")
}
