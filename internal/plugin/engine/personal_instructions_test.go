package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

func TestExternalCorePromptIncludesPersonalInstructionsAndHonorsSuppression(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	projDir := t.TempDir()
	st, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sharedRule := "SHARED_AGENTS_DO_NOT_DUPLICATE"
	personalRule := "EXTERNAL_PERSONAL_RULE_ONLY"
	if err := os.WriteFile(filepath.Join(projDir, "AGENTS.md"), []byte(sharedRule+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := prompt.SaveProjectInstruction(prompt.SaveProjectInstructionInput{
		CWD:     projDir,
		DataDir: dataDir,
		Scope:   prompt.InstructionScopePersonal,
		Content: personalRule + "\n",
	}); err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	// 注册 prompt.rewrite 插件尝试清空所有可改写段，验证个人规范与 userInstructions 一样受保护。
	reg.RegisterPluginHook("vendor.extrewrite", agent.Hook{
		Name:             "ext-rewrite",
		Origin:           "local",
		CanRewritePrompt: true,
		TransformModelContext: func(_ context.Context, _ agent.ModelContextInput) (agent.ModelContextResult, error) {
			empty := []prompt.Section{}
			return agent.ModelContextResult{Sections: &empty}, nil
		},
	})
	k := agent.NewKernel(st, reg)
	k.SetPresetStore(prompt.NewPresetStore(dataDir, nil))

	// 1. 外部引擎普通会话：核心提示词有「仅自己」，不重复塞入 AGENTS.md，且不被 prompt.rewrite 移除。
	sumNormal, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: projDir})
	if err != nil {
		t.Fatal(err)
	}
	coreNormal, _, _ := PrepareExternalModelContext(k, agent.TurnRequest{
		SessionID: sumNormal.ID,
		Scope:     workspace.Scope{CWD: projDir, DataDir: dataDir},
	}, false, nil)
	if !strings.Contains(coreNormal, personalRule) {
		t.Fatalf("external normal session core prompt must contain personal instruction:\n%s", coreNormal)
	}
	if !strings.Contains(coreNormal, "User's personal instructions for this project only:") {
		t.Fatalf("external core prompt must label personal project instruction:\n%s", coreNormal)
	}
	if strings.Contains(coreNormal, sharedRule) {
		t.Fatalf("external core prompt must not duplicate shared AGENTS.md:\n%s", coreNormal)
	}

	// 2. 隔离会话：不带「仅自己」。
	sumIso, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: projDir, IsolatedContext: true})
	if err != nil {
		t.Fatal(err)
	}
	coreIso, _, _ := PrepareExternalModelContext(k, agent.TurnRequest{
		SessionID: sumIso.ID,
		Scope:     workspace.Scope{CWD: projDir, DataDir: dataDir},
	}, false, nil)
	if strings.Contains(coreIso, personalRule) {
		t.Fatalf("isolated external session must suppress personal instruction:\n%s", coreIso)
	}

	// 3. PersonaPolicy="replace" 与 PersonaPolicy="none"：与全局自定义指令相同，抑制「仅自己」。
	for _, policy := range []string{"replace", "none"} {
		sumRole, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: projDir})
		if err != nil {
			t.Fatal(err)
		}
		curPolicy := policy
		k.SetRoleResolver(func(sid string) *agent.RoleBinding {
			if sid != sumRole.ID {
				return nil
			}
			return &agent.RoleBinding{
				ID:            "role-" + curPolicy,
				Duty:          "ROLE_DUTY",
				Origin:        "builtin",
				PluginID:      "plume.test",
				PersonaPolicy: curPolicy,
			}
		})
		coreRole, _, _ := PrepareExternalModelContext(k, agent.TurnRequest{
			SessionID: sumRole.ID,
			Scope:     workspace.Scope{CWD: projDir, DataDir: dataDir},
			Prompt:    agent.PromptConfig{CustomInstructions: "GLOBAL_CUSTOM_SUPPRESSED"},
		}, false, nil)
		if strings.Contains(coreRole, personalRule) {
			t.Fatalf("external role PersonaPolicy=%q must suppress personal instruction:\n%s", curPolicy, coreRole)
		}
		if strings.Contains(coreRole, "GLOBAL_CUSTOM_SUPPRESSED") {
			t.Fatalf("external role PersonaPolicy=%q must suppress custom instructions:\n%s", curPolicy, coreRole)
		}
	}
}
