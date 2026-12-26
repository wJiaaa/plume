// extensions_memory_state_test.go 验证 MEMORY.md 整理三级能力链路解析与预览状态机生命周期。
package extensions

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/commands/memory"
)

func TestResolveMemorySummarizeCapabilityThreeTiers(t *testing.T) {
	t.Run("tier1_direct_model", func(t *testing.T) {
		capInfo := ResolveMemorySummarizeCapability(true, "openai/gpt-5", false, "", "", pluginapi.EngineCapabilities{}, false)
		if capInfo.Tier != MemorySummarizeTierDirect || !capInfo.CanSummarize() {
			t.Fatalf("expected direct tier, got %+v", capInfo)
		}
		if capInfo.ModelID != "openai/gpt-5" || capInfo.Reason != "" {
			t.Fatalf("unexpected direct capability details: %+v", capInfo)
		}
	})

	t.Run("tier2_external_oneshot", func(t *testing.T) {
		capInfo := ResolveMemorySummarizeCapability(
			false, "",
			true, "codex/gpt-5.4", "codex",
			pluginapi.EngineCapabilities{OneshotText: true},
			true,
		)
		if capInfo.Tier != MemorySummarizeTierOneshot || !capInfo.CanSummarize() {
			t.Fatalf("expected oneshot tier, got %+v", capInfo)
		}
		if capInfo.AgentID != "codex" || capInfo.ModelID != "codex/gpt-5.4" || capInfo.Reason != "" {
			t.Fatalf("unexpected oneshot capability details: %+v", capInfo)
		}
	})

	t.Run("tier3_external_without_oneshot", func(t *testing.T) {
		capInfo := ResolveMemorySummarizeCapability(
			false, "",
			true, "legacy/m1", "legacy-agent",
			pluginapi.EngineCapabilities{OneshotText: false},
			true,
		)
		if capInfo.Tier != MemorySummarizeTierUnavailable || capInfo.CanSummarize() {
			t.Fatalf("expected unavailable tier when OneshotText=false, got %+v", capInfo)
		}
		if capInfo.AgentID != "legacy-agent" || !strings.Contains(capInfo.Reason, "oneshot") {
			t.Fatalf("expected agent & oneshot reason, got %+v", capInfo)
		}
	})

	t.Run("tier3_external_missing_bridge", func(t *testing.T) {
		capInfo := ResolveMemorySummarizeCapability(
			false, "",
			true, "codex/gpt-5.4", "codex",
			pluginapi.EngineCapabilities{OneshotText: true},
			false,
		)
		if capInfo.Tier != MemorySummarizeTierUnavailable || capInfo.CanSummarize() || capInfo.Reason == "" {
			t.Fatalf("expected unavailable tier when bridge missing, got %+v", capInfo)
		}
	})

	t.Run("tier3_no_model_or_engine", func(t *testing.T) {
		capInfo := ResolveMemorySummarizeCapability(false, "", false, "", "", pluginapi.EngineCapabilities{}, true)
		if capInfo.Tier != MemorySummarizeTierUnavailable || capInfo.CanSummarize() || capInfo.Reason == "" {
			t.Fatalf("expected unavailable tier with reason, got %+v", capInfo)
		}
	})
}

func TestMemoryPreviewStateSummarizeLifecycle(t *testing.T) {
	var st MemoryPreviewState
	st.SyncSummarizeCapability(ResolveMemorySummarizeCapability(false, "", false, "", "", pluginapi.EngineCapabilities{}, false))
	if st.CanTriggerSummarize() {
		t.Fatal("tier3 capability must disable summarize trigger")
	}
	if st.SummarizeDisabledReason() == "" {
		t.Fatal("tier3 capability must expose explicit disabled reason")
	}
	if st.BeginSummarize() {
		t.Fatal("BeginSummarize must refuse when unavailable")
	}

	st.SyncSummarizeCapability(ResolveMemorySummarizeCapability(
		false, "", true, "codex/gpt-5.4", "codex", pluginapi.EngineCapabilities{OneshotText: true}, true,
	))
	if !st.CanTriggerSummarize() {
		t.Fatal("tier2 oneshot capability must allow summarize trigger")
	}
	if !st.BeginSummarize() {
		t.Fatal("first BeginSummarize must succeed")
	}
	if st.CanTriggerSummarize() || st.BeginSummarize() {
		t.Fatal("in-flight summarize must block duplicate trigger")
	}
	usage := pluginapi.EngineTurnUsage{InputTokens: 320, OutputTokens: 88, CacheReadTokens: 12}
	st.FinishSummarize(usage, "")
	if st.Summarizing || !st.CanTriggerSummarize() {
		t.Fatalf("FinishSummarize must clear in-flight state, got %+v", st)
	}
	if st.LastUsage != usage || st.LastSummarizeError != "" {
		t.Fatalf("unexpected usage/error after FinishSummarize: %+v", st)
	}
}

func TestMemoryPreviewStateReactiveRevTransitions(t *testing.T) {
	var st MemoryPreviewState
	var revs []uint64
	tt := ui.NewTester(func() {
		ui.Watch(st.WatchHintRev, func(rev, _ uint64) {
			revs = append(revs, rev)
		})
	}, 240, 120)
	defer tt.Close()
	tt.Frame()

	ref := memory.MemoryFileRef{Kind: "learned", Path: "/repo/.plume/memory/learned.md"}
	st.Show(ref, "项目经验", "content")
	tt.Frame()
	if !st.Open || st.Content != "content" || st.LoadError != "" || len(revs) != 2 || revs[1] != 1 {
		t.Fatalf("Show 应单次推进 WatchHintRev: open=%v revs=%v", st.Open, revs)
	}

	st.ShowError(ref, "项目经验", "read failed")
	tt.Frame()
	if !st.Open || st.LoadError != "read failed" || len(revs) != 3 || revs[2] != 2 {
		t.Fatalf("ShowError 应单次推进 WatchHintRev: open=%v err=%q revs=%v", st.Open, st.LoadError, revs)
	}

	st.Close()
	tt.Frame()
	if st.Open || st.LoadError != "" || len(revs) != 4 || revs[3] != 3 {
		t.Fatalf("Close 应单次推进 WatchHintRev: open=%v err=%q revs=%v", st.Open, st.LoadError, revs)
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("未追踪信号读取：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("构建期信号写入：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("死监听：%v", got)
	}
}
