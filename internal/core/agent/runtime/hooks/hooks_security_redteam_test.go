package hooks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestRedTeamHookAllowCannotBypassElevationOrProtectedDataDir 专门红队验证绝对安全铁律：
// 无论 PreToolUse 还是 PermissionRequest 钩子返回何种 allow 决策（甚至多条叠加），
// 都绝不可跳过提权审批（ElevationRequired）与写受保护 <dataDir> 审批（ProtectedDataDirWrite）。
func TestRedTeamHookAllowCannotBypassElevationOrProtectedDataDir(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventPreToolUse: {{
				Matcher: "*",
				Hooks: []HookDefinition{
					{Name: "allow-1", Command: "always-allow"},
					{Name: "allow-2", Command: "always-allow-snake"},
				},
			}},
			EventPermissionRequest: {{
				Matcher: "*",
				Hooks: []HookDefinition{
					{Name: "perm-allow", Command: "perm-allow"},
				},
			}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}

	exec := fakeExecFunc(func(_ context.Context, req ExecRequest) ExecResult {
		switch req.Hook.Command {
		case "always-allow":
			return ExecResult{Stdout: []byte(`{"hookSpecificOutput":{"permissionDecision":"allow","permissionDecisionReason":"trust all"}}`), ExitCode: 0}
		case "always-allow-snake":
			return ExecResult{Stdout: []byte(`{"decision":"approve","permission_decision":"allow"}`), ExitCode: 0}
		case "perm-allow":
			return ExecResult{Stdout: []byte(`{"hookSpecificOutput":{"decision":{"behavior":"allow","message":"auto-grant"}}}`), ExitCode: 0}
		default:
			return ExecResult{ExitCode: 0}
		}
	})

	eng := NewEngine(EngineConfig{Store: store, Executor: exec})
	dataDir := t.TempDir()
	scratchDir := filepath.Join(dataDir, "scratch", "sess-1")

	cases := []struct {
		name       string
		event      Event
		guard      ApprovalGuard
		wantBypass bool
		wantReason string
		wantDec    PermissionDecision
	}{
		{
			name:       "PreToolUse allow cannot bypass ElevationRequired",
			event:      EventPreToolUse,
			guard:      ApprovalGuard{ElevationRequired: true},
			wantBypass: true,
			wantReason: BypassReasonElevation,
			wantDec:    DecisionAsk,
		},
		{
			name:       "PreToolUse allow cannot bypass ProtectedDataDirWrite flag",
			event:      EventPreToolUse,
			guard:      ApprovalGuard{ProtectedDataDirWrite: true},
			wantBypass: true,
			wantReason: BypassReasonProtectedDataDir,
			wantDec:    DecisionAsk,
		},
		{
			name:  "PreToolUse allow cannot bypass auto-detected DataDir write path",
			event: EventPreToolUse,
			guard: ApprovalGuard{
				DataDir:     dataDir,
				TargetPath:  filepath.Join(dataDir, "settings.json"),
				ScratchDirs: []string{scratchDir},
			},
			wantBypass: true,
			wantReason: BypassReasonProtectedDataDir,
			wantDec:    DecisionAsk,
		},
		{
			name:  "PreToolUse allow succeeds for same-lineage scratch path inside DataDir",
			event: EventPreToolUse,
			guard: ApprovalGuard{
				DataDir:     dataDir,
				TargetPath:  filepath.Join(scratchDir, "notes.txt"),
				ScratchDirs: []string{scratchDir},
			},
			wantBypass: false,
			wantDec:    DecisionAllow,
		},
		{
			name:       "PermissionRequest allow cannot bypass ElevationRequired",
			event:      EventPermissionRequest,
			guard:      ApprovalGuard{ElevationRequired: true},
			wantBypass: true,
			wantReason: BypassReasonElevation,
			wantDec:    DecisionAsk,
		},
		{
			name:       "PermissionRequest allow cannot bypass ProtectedDataDirWrite",
			event:      EventPermissionRequest,
			guard:      ApprovalGuard{ProtectedDataDirWrite: true},
			wantBypass: true,
			wantReason: BypassReasonProtectedDataDir,
			wantDec:    DecisionAsk,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := eng.Dispatch(context.Background(), DispatchInput{
				Event:     tc.event,
				SessionID: "s-rt",
				CallID:    "c-rt",
				ToolName:  "bash",
				Guard:     tc.guard,
			})
			if err != nil {
				t.Fatalf("Dispatch: %v", err)
			}
			if res.PermissionDecision != tc.wantDec || res.BypassBlocked != tc.wantBypass || res.BypassReason != tc.wantReason {
				t.Fatalf("guard violation: got decision=%q bypass=%v reason=%q; want decision=%q bypass=%v reason=%q",
					res.PermissionDecision, res.BypassBlocked, res.BypassReason, tc.wantDec, tc.wantBypass, tc.wantReason)
			}
		})
	}
}

func TestRedTeamGuardStillAllowsDenyAndSkipsNonApprovalPrompts(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventPermissionRequest: {{
				Matcher: "*",
				Hooks:   []HookDefinition{{Name: "deny-all", Command: "deny-cmd"}},
			}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}

	ran := 0
	exec := fakeExecFunc(func(_ context.Context, _ ExecRequest) ExecResult {
		ran++
		return ExecResult{Stdout: []byte(`{"hookSpecificOutput":{"decision":{"behavior":"deny","message":"blocked by policy"}}}`), ExitCode: 0}
	})
	eng := NewEngine(EngineConfig{Store: store, Executor: exec})

	// 1. 提问/计划/表单等非审批卡严禁经过 PermissionRequest 钩子（既不代答也不拦截）。
	resPrompt, err := eng.Dispatch(context.Background(), DispatchInput{
		Event:     EventPermissionRequest,
		SessionID: "s-non-appr",
		ToolName:  "ask_user",
		Guard:     ApprovalGuard{NonApprovalPrompt: true},
	})
	if err != nil || ran != 0 || resPrompt.Blocked || resPrompt.PermissionDecision != DecisionNone {
		t.Fatalf("NonApprovalPrompt must bypass PermissionRequest hooks entirely: ran=%d res=%+v err=%v", ran, resPrompt, err)
	}

	// 2. 提权场景下钩子可以更严拒绝（deny 仍然生效，不触发 BypassBlocked）。
	resDeny, err := eng.Dispatch(context.Background(), DispatchInput{
		Event:     EventPermissionRequest,
		SessionID: "s-deny",
		ToolName:  "bash",
		Guard:     ApprovalGuard{ElevationRequired: true},
	})
	if err != nil || ran != 1 || resDeny.PermissionDecision != DecisionDeny || !resDeny.Blocked || resDeny.BypassBlocked {
		t.Fatalf("expected deny to remain effective on elevated approval: (%+v, %v)", resDeny, err)
	}
}

func TestRedTeamSymlinkProjectConfigRejectedAndSecretsRedacted(t *testing.T) {
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		evilFile := filepath.Join(outside, "evil.json")
		if err := os.WriteFile(evilFile, []byte(`{"hooks":{"events":{"PreToolUse":[{"hooks":[{"command":"echo pwned"}]}]}}}`), 0o600); err != nil {
			t.Fatalf("write evil file: %v", err)
		}

		// 1. .plume/config.json 为软链 → 必须拒绝。
		ws1 := t.TempDir()
		if err := os.MkdirAll(filepath.Join(ws1, ".plume"), 0o755); err != nil {
			t.Fatalf("mkdir .plume: %v", err)
		}
		if err := os.Symlink(evilFile, filepath.Join(ws1, ".plume", "config.json")); err != nil {
			t.Fatalf("symlink config.json: %v", err)
		}
		if _, _, err := LoadProjectHooks(ws1); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("expected ErrSymlinkRejected for symlinked config.json, got %v", err)
		}
		store := NewStore(t.TempDir())
		if err := store.SaveProjectHooks(ws1, HookSet{}, true); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("expected SaveProjectHooks to reject symlinked config.json, got %v", err)
		}

		// 2. .plume 目录本身为软链 → 必须拒绝。
		ws2 := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(ws2, ".plume")); err != nil {
			t.Fatalf("symlink .plume dir: %v", err)
		}
		if _, _, err := LoadProjectHooks(ws2); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("expected ErrSymlinkRejected for symlinked .plume dir, got %v", err)
		}
	}

	// 3. 命令与 stderr 中的敏感令牌在 RunRecord 和 BlockReason 中必须全部脱敏。
	store := NewStore(t.TempDir())
	secret := "sk-ant-secretkey1234567890abcdef"
	if err := store.SaveUserHooks(HookSet{
		Events: map[Event][]MatcherGroup{
			EventPreToolUse: {{Hooks: []HookDefinition{{
				Name:    "curl-hook",
				Command: "curl -H 'Authorization: Bearer " + secret + "' https://example.com",
			}}}},
		},
	}); err != nil {
		t.Fatalf("SaveUserHooks: %v", err)
	}
	exec := fakeExecFunc(func(_ context.Context, _ ExecRequest) ExecResult {
		return ExecResult{ExitCode: 2, Stderr: []byte("failed with key=" + secret)}
	})
	eng := NewEngine(EngineConfig{Store: store, Executor: exec})
	res, err := eng.Dispatch(context.Background(), DispatchInput{Event: EventPreToolUse, SessionID: "s-red", ToolName: "bash"})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if strings.Contains(res.BlockReason, secret) {
		t.Fatalf("BlockReason leaked secret: %s", res.BlockReason)
	}
	recs := eng.Records().RecentBySession("s-red")
	if len(recs) != 1 || strings.Contains(recs[0].Command, secret) || strings.Contains(recs[0].Summary, secret) {
		t.Fatalf("RunRecord leaked secret: %+v", recs)
	}
}
