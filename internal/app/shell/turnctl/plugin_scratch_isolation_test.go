// plugin_scratch_isolation_test.go 验证归属插件工作目录隔离与 .plume/config.json、.plume/skills/* 硬保护边界。
package turnctl

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

func TestOwnedPluginScratchDirIsolationAndPlumeHardFence(t *testing.T) {
	dataDir := t.TempDir()
	ws := t.TempDir()
	alphaDataDir, err := pluginapi.PluginDataDir(dataDir, "com.acme.alpha")
	if err != nil {
		t.Fatalf("PluginDataDir(alpha): %v", err)
	}
	alphaWorkDir, err := pluginapi.PluginWorkDir(dataDir, "com.acme.alpha")
	if err != nil {
		t.Fatalf("PluginWorkDir(alpha): %v", err)
	}
	betaWorkDir, err := pluginapi.PluginWorkDir(dataDir, "com.acme.beta")
	if err != nil {
		t.Fatalf("PluginWorkDir(beta): %v", err)
	}
	botsDataDir, err := pluginapi.PluginDataDir(dataDir, "com.plumeai.bots")
	if err != nil {
		t.Fatalf("PluginDataDir(com.plumeai.bots): %v", err)
	}
	botsWorkDir, err := pluginapi.PluginWorkDir(dataDir, "com.plumeai.bots")
	if err != nil {
		t.Fatalf("PluginWorkDir(com.plumeai.bots): %v", err)
	}
	for _, dir := range []string{
		filepath.Join(botsWorkDir, "partner-a", ".plume", "skills", "demo"),
		filepath.Join(alphaWorkDir, ".plume", "skills", "demo"),
		betaWorkDir,
		filepath.Join(ws, ".plume", "skills", "ws-skill"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %q: %v", dir, err)
		}
	}

	// 1. 普通会话（无 Owner）绝不获得任何插件数据目录；已退役的 <DataDir>/bots 与旧 plume.bots 特判也不再生效。
	if got := resolveOwnedPluginScratchDirs(dataDir, ""); len(got) != 0 {
		t.Fatalf("普通会话不得获得任何插件免审批目录，got=%v", got)
	}
	if got := resolveOwnedPluginScratchDirs(dataDir, "../escape"); len(got) != 0 {
		t.Fatalf("非法插件标识不得解析出任何免审批目录，got=%v", got)
	}

	normalScope := workspace.Scope{CWD: ws, DataDir: dataDir}
	for _, foreignTarget := range []string{
		filepath.Join(dataDir, "bots", "partner-a", "notes.md"),
		filepath.Join(botsWorkDir, "partner-a", "notes.md"),
		filepath.Join(botsDataDir, "groups", "g1.jsonl"),
		filepath.Join(alphaWorkDir, "draft.md"),
		filepath.Join(alphaDataDir, "store.json"),
	} {
		dec := workspace.CheckWrite(normalScope, foreignTarget)
		if dec.Verdict != workspace.VerdictAsk || !dec.MustAskHuman || !dec.BypassNonExempt || dec.AllowAlways {
			t.Fatalf("普通会话写插件目录 %q 必须需人审且不可 bypass，got=%+v", foreignTarget, dec)
		}
		eval := approval.EvaluateWrite(normalScope, foreignTarget, approval.PermissionBypass, false)
		if !eval.NeedAsk || !eval.MustAskHuman || !eval.BypassNonExempt {
			t.Fatalf("bypass 下普通会话写插件目录 %q 仍须审批，got=%+v", foreignTarget, eval)
		}
		rawIn, _ := json.Marshal(map[string]string{"path": foreignTarget})
		guard := agent.CheckProtectedToolInput(normalScope, agent.PermissionBypass, false, "write", rawIn, nil)
		if !guard.Protected() || !guard.BypassNonExempt || !guard.MustAskHuman {
			t.Fatalf("普通会话写插件目录 %q 必须命中受保护护栏，got=%+v", foreignTarget, guard)
		}
	}

	// 2. 归属插件会话仅放行自身 work 子目录，不放行其他插件、旧 <DataDir>/bots 或自身根数据目录（store.json / groups）。
	alphaDirs := resolveOwnedPluginScratchDirs(dataDir, "com.acme.alpha")
	if !slices.Equal(alphaDirs, []string{alphaWorkDir}) {
		t.Fatalf("com.acme.alpha 仅应放行自身 work 目录 %q，got=%v", alphaWorkDir, alphaDirs)
	}
	alphaScope := workspace.Scope{CWD: ws, DataDir: dataDir, ScratchDirs: alphaDirs}
	if dec := workspace.CheckWrite(alphaScope, filepath.Join(alphaWorkDir, "draft.md")); dec.Verdict != workspace.VerdictAllow {
		t.Fatalf("归属插件会话写自身 work 普通文件应放行，got=%+v", dec)
	}
	for _, blocked := range []string{
		filepath.Join(alphaDataDir, "store.json"),
		filepath.Join(betaWorkDir, "secret.md"),
		filepath.Join(dataDir, "bots", "partner-a", "notes.md"),
	} {
		dec := workspace.CheckWrite(alphaScope, blocked)
		if dec.Verdict != workspace.VerdictAsk || !dec.BypassNonExempt || !dec.MustAskHuman {
			t.Fatalf("归属插件会话越界写 %q 必须阻断审批，got=%+v", blocked, dec)
		}
	}

	// 3. 即便是外置 com.plumeai.bots 或通用外部插件归属会话，也仅放行自身 plugin-data/<id>/work，
	// 且写任何位置下的 .plume/config.json 或 .plume/skills/* 均必须走人工审批（BypassNonExempt=true, AllowAlways=false）。
	botsDirs := resolveOwnedPluginScratchDirs(dataDir, "com.plumeai.bots")
	if !slices.Equal(botsDirs, []string{botsWorkDir}) {
		t.Fatalf("com.plumeai.bots 归属会话应仅包含自身 work 目录 %q，got=%v", botsWorkDir, botsDirs)
	}
	botsScope := workspace.Scope{CWD: ws, DataDir: dataDir, ScratchDirs: botsDirs}
	if dec := workspace.CheckWrite(botsScope, filepath.Join(botsWorkDir, "partner-a", "notes.md")); dec.Verdict != workspace.VerdictAllow {
		t.Fatalf("com.plumeai.bots 归属会话写自身 work 笔记应放行，got=%+v", dec)
	}
	if dec := workspace.CheckWrite(botsScope, filepath.Join(botsDataDir, "groups", "g1.jsonl")); dec.Verdict != workspace.VerdictAsk || !dec.BypassNonExempt {
		t.Fatalf("com.plumeai.bots 归属会话不得免审批写 work 之外的群聊日志，got=%+v", dec)
	}
	legacyDirs := resolveOwnedPluginScratchDirs(dataDir, "plume.bots")
	if slices.Contains(legacyDirs, filepath.Join(dataDir, "bots")) {
		t.Fatalf("旧 plume.bots 特判已退役，绝不得放行 <DataDir>/bots，got=%v", legacyDirs)
	}

	for _, tc := range []struct {
		name  string
		scope workspace.Scope
		path  string
	}{
		{"workspace_config", botsScope, filepath.Join(ws, ".plume", "config.json")},
		{"workspace_skill", botsScope, filepath.Join(ws, ".plume", "skills", "ws-skill", "SKILL.md")},
		{"bots_work_config", botsScope, filepath.Join(botsWorkDir, "partner-a", ".plume", "config.json")},
		{"bots_work_skill", botsScope, filepath.Join(botsWorkDir, "partner-a", ".plume", "skills", "demo", "SKILL.md")},
		{"plugin_work_config", alphaScope, filepath.Join(alphaWorkDir, ".plume", "config.json")},
		{"plugin_work_skill", alphaScope, filepath.Join(alphaWorkDir, ".plume", "skills", "demo", "SKILL.md")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dec := workspace.CheckWrite(tc.scope, tc.path)
			if dec.Verdict != workspace.VerdictAsk || !dec.MustAskHuman || !dec.BypassNonExempt || dec.AllowAlways {
				t.Fatalf("CheckWrite(%q) 必须硬保护且禁止永久授权，got=%+v", tc.path, dec)
			}
			eval := approval.EvaluateWrite(tc.scope, tc.path, approval.PermissionBypass, false)
			if !eval.NeedAsk || !eval.MustAskHuman || !eval.BypassNonExempt || eval.MaxGrant != approval.GrantOnce {
				t.Fatalf("EvaluateWrite(bypass, %q) 必须走人审，got=%+v", tc.path, eval)
			}
			bashCmd := "echo hacked > " + tc.path
			bashDec := approval.EvaluateBash(tc.scope, bashCmd, approval.PermissionBypass, false, false, "")
			if !bashDec.NeedAsk || !bashDec.MustAskHuman || !bashDec.BypassNonExempt {
				t.Fatalf("EvaluateBash(bypass, %q) 必须走人审，got=%+v", bashCmd, bashDec)
			}
			rawWrite, _ := json.Marshal(map[string]string{"path": tc.path})
			guardWrite := agent.CheckProtectedToolInput(tc.scope, agent.PermissionBypass, false, "write", rawWrite, nil)
			if !guardWrite.BypassNonExempt || !guardWrite.MustAskHuman {
				t.Fatalf("CheckProtectedToolInput(write, %q) 必须硬拦截，got=%+v", tc.path, guardWrite)
			}
			rawBash, _ := json.Marshal(map[string]string{"command": bashCmd})
			guardBash := agent.CheckProtectedToolInput(tc.scope, agent.PermissionBypass, false, "bash", rawBash, nil)
			if !guardBash.BypassNonExempt || !guardBash.MustAskHuman {
				t.Fatalf("CheckProtectedToolInput(bash, %q) 必须硬拦截，got=%+v", tc.path, guardBash)
			}
		})
	}
}
