package pane

import "testing"

func TestChatFindStateLifecycleAndWrapAround(t *testing.T) {
	st := NewChatFindState()
	if st.IsOpen() {
		t.Fatal("默认查找状态应为关闭")
	}

	refocusCalls := 0
	unbind := st.BindFocus(func() { refocusCalls++ })
	st.OpenWithSeed("timeout")
	if !st.IsOpen() || st.Query() != "timeout" || refocusCalls != 0 {
		t.Fatalf("首次 OpenWithSeed 后状态异常：open=%v query=%q refocus=%d", st.IsOpen(), st.Query(), refocusCalls)
	}
	st.OpenWithSeed("")
	if refocusCalls != 1 {
		t.Fatalf("查找条已开时再次 OpenWithSeed 应直接触发重聚焦回调，实际=%d", refocusCalls)
	}
	unbind()
	st.OpenWithSeed("")
	if refocusCalls != 1 {
		t.Fatalf("解绑后再次 OpenWithSeed 不应触发已失效重聚焦回调，实际=%d", refocusCalls)
	}

	matches := []ChatFindMatch{
		{RoundIdx: 0, MsgID: 1, ItemKey: "user-1", BlockIdx: 1, OccInBlock: 0, IsUser: true},
		{RoundIdx: 1, MsgID: 2, ItemKey: "reply-2", BlockIdx: 2, OccInBlock: 0},
		{RoundIdx: 2, MsgID: 3, ItemKey: "reply-3-c1", BlockIdx: 5, OccInBlock: 1},
	}
	if !st.SetMatches(matches, true) {
		t.Fatal("首次写入命中集应返回变更 true")
	}
	if act, ok := st.ActiveMatch(); !ok || act.MsgID != 1 || st.ScrollGen != 1 {
		t.Fatalf("首处命中应停在 MsgID=1 且 ScrollGen=1，实际 ok=%v act=%+v gen=%d", ok, act, st.ScrollGen)
	}

	// 向前与反向循环切换。
	if act, ok := st.Step(+1); !ok || act.MsgID != 2 || st.ActiveIdx != 1 {
		t.Fatalf("Step(+1) 应到 MsgID=2，实际 ok=%v act=%+v idx=%d", ok, act, st.ActiveIdx)
	}
	if act, ok := st.Step(+1); !ok || act.MsgID != 3 || st.ActiveIdx != 2 {
		t.Fatalf("Step(+1) 应到 MsgID=3，实际 ok=%v act=%+v idx=%d", ok, act, st.ActiveIdx)
	}
	if act, ok := st.Step(+1); !ok || act.MsgID != 1 || st.ActiveIdx != 0 {
		t.Fatalf("末项 Step(+1) 应回绕至首项，实际 ok=%v act=%+v idx=%d", ok, act, st.ActiveIdx)
	}
	if act, ok := st.Step(-1); !ok || act.MsgID != 3 || st.ActiveIdx != 2 {
		t.Fatalf("首项 Step(-1) 应回绕至末项，实际 ok=%v act=%+v idx=%d", ok, act, st.ActiveIdx)
	}

	// 非滚动刷新命中集时应维持原激活命中身份。
	extended := append(append([]ChatFindMatch(nil), matches...), ChatFindMatch{RoundIdx: 3, MsgID: 4, ItemKey: "reply-4", BlockIdx: 1})
	st.SetMatches(extended, false)
	if act, ok := st.ActiveMatch(); !ok || act.MsgID != 3 {
		t.Fatalf("新增后续消息后应保持原激活命中 MsgID=3，实际 %+v", act)
	}

	// Swap 与 CopyFrom 保持状态独立且保留信号身份。
	other := NewChatFindState()
	other.OpenWithSeed("other")
	SwapChatFindState(st, other)
	if st.Query() != "other" || other.Query() != "timeout" || len(other.Matches) != 4 {
		t.Fatalf("SwapChatFindState 状态互换异常：st=%q other=%q", st.Query(), other.Query())
	}

	dst := NewChatFindState()
	dst.CopyFrom(other)
	if !dst.IsOpen() || dst.Query() != "timeout" || len(dst.Matches) != 4 {
		t.Fatalf("CopyFrom 复制异常：%+v", dst)
	}

	if !dst.Close() || dst.IsOpen() || dst.Query() != "" || len(dst.Matches) != 0 {
		t.Fatalf("Close 后应彻底清态：%+v", dst)
	}
	if dst.Close() {
		t.Fatal("重复 Close 应返回 false")
	}
}
