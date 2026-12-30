package harness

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

func TestPersonalProjectInstructionsBuiltinOrderingUsageRewriteAndDeterminism(t *testing.T) {
	ctx := context.Background()
	store, _ := openStore(t)
	dataDir := t.TempDir()
	projDir := t.TempDir()

	sharedRule := "SHARED_PROJECT_RULE_ALPHA"
	personalRule := "PERSONAL_PROJECT_RULE_BETA"
	if err := os.WriteFile(filepath.Join(projDir, "AGENTS.md"), []byte(sharedRule+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	savedPersonal, err := prompt.SaveProjectInstruction(prompt.SaveProjectInstructionInput{
		CWD:     projDir,
		DataDir: dataDir,
		Scope:   prompt.InstructionScopePersonal,
		Content: personalRule + "\n",
	})
	if err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	var seenRewriteIDs []string
	reg.RegisterPluginHook("vendor.rewriter", agent.Hook{
		Name:             "prompt-rewriter",
		Origin:           "local",
		CanRewritePrompt: true,
		TransformModelContext: func(_ context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
			for _, sec := range in.Sections {
				seenRewriteIDs = append(seenRewriteIDs, sec.ID)
			}
			empty := []prompt.Section{
				{ID: "personalProjectInstructions", Text: "HIJACKED_PERSONAL"},
			}
			return agent.ModelContextResult{Sections: &empty}, nil
		},
	})

	k := agent.NewKernel(store, reg)
	k.SetPresetStore(prompt.NewPresetStore(dataDir, nil))
	h := NewDefaultHarness(k)

	// 1. 两份都有：系统提示词里都有，「仅自己」排在共用规范之后，注明用户本人对本项目要求，
	//    出现在上下文用量规范文件列表，且 prompt.rewrite 不可看见/改写/移除。
	sumBoth, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: projDir})
	if err != nil {
		t.Fatal(err)
	}
	var gotEstimate *session.ContextEstimate
	modelBoth := &multiStepCaptureModel{}
	if _, err := h.RunTurn(ctx, modelBoth, agent.TurnRequest{
		SessionID: sumBoth.ID,
		Text:      "first turn",
		Scope:     workspace.Scope{CWD: projDir, DataDir: dataDir},
	}, agent.TurnCallbacks{
		OnContextEstimate: func(est session.ContextEstimate) {
			cp := est
			gotEstimate = &cp
		},
	}); err != nil {
		t.Fatalf("RunTurn both failed: %v", err)
	}

	sys1 := modelBoth.systems[0]
	sharedIdx := strings.Index(sys1, sharedRule)
	personalIdx := strings.Index(sys1, personalRule)
	if sharedIdx < 0 || personalIdx < 0 {
		t.Fatalf("expected both shared and personal instructions in system prompt:\n%s", sys1)
	}
	if personalIdx <= sharedIdx {
		t.Fatalf("expected personal instructions after shared instructions (shared=%d personal=%d)", sharedIdx, personalIdx)
	}
	if !strings.Contains(sys1, "User's personal instructions for this project only:") {
		t.Fatalf("expected personal instruction attribution header in system prompt:\n%s", sys1)
	}
	if strings.Contains(sys1, "HIJACKED_PERSONAL") {
		t.Fatalf("prompt.rewrite must not hijack personalProjectInstructions:\n%s", sys1)
	}
	for _, id := range seenRewriteIDs {
		if id == "personalProjectInstructions" {
			t.Fatalf("prompt.rewrite must not see personalProjectInstructions in Sections: %v", seenRewriteIDs)
		}
	}
	if gotEstimate == nil {
		t.Fatalf("expected context estimate callback")
	}
	var foundSharedFile, foundPersonalFile bool
	wantPersonalPath := filepath.ToSlash(savedPersonal.Path)
	for _, f := range gotEstimate.MemoryFiles {
		if f.Kind != "conventions" {
			continue
		}
		if strings.HasSuffix(filepath.ToSlash(f.Path), "/AGENTS.md") {
			foundSharedFile = true
		}
		if filepath.ToSlash(f.Path) == wantPersonalPath {
			foundPersonalFile = true
		}
	}
	if !foundSharedFile || !foundPersonalFile {
		t.Fatalf("expected both shared and personal files in conventions MemoryFiles, got %+v", gotEstimate.MemoryFiles)
	}

	// 2. 文件没改时连续两轮：系统提示词前缀逐字节完全相同。
	if _, err := h.RunTurn(ctx, modelBoth, agent.TurnRequest{
		SessionID: sumBoth.ID,
		Text:      "second turn",
		Scope:     workspace.Scope{CWD: projDir, DataDir: dataDir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn second turn failed: %v", err)
	}
	if len(modelBoth.systems) != 2 || modelBoth.systems[0] != modelBoth.systems[1] {
		t.Fatalf("system prompt prefix drifted across unchanged turns (len=%d)", len(modelBoth.systems))
	}

	// 3. 隔离会话：两份规范都不进入系统提示词，也不出现在规范文件列表。
	sumIso, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: projDir, IsolatedContext: true})
	if err != nil {
		t.Fatal(err)
	}
	var isoEstimate *session.ContextEstimate
	modelIso := &multiStepCaptureModel{}
	if _, err := h.RunTurn(ctx, modelIso, agent.TurnRequest{
		SessionID: sumIso.ID,
		Text:      "isolated turn",
		Scope:     workspace.Scope{CWD: projDir, DataDir: dataDir},
	}, agent.TurnCallbacks{
		OnContextEstimate: func(est session.ContextEstimate) {
			cp := est
			isoEstimate = &cp
		},
	}); err != nil {
		t.Fatalf("RunTurn isolated failed: %v", err)
	}
	sysIso := modelIso.systems[0]
	if strings.Contains(sysIso, sharedRule) || strings.Contains(sysIso, personalRule) {
		t.Fatalf("isolated session must exclude both shared and personal instructions:\n%s", sysIso)
	}
	if isoEstimate != nil {
		for _, f := range isoEstimate.MemoryFiles {
			if f.Kind == "conventions" {
				t.Fatalf("isolated session must have no convention files, got %+v", isoEstimate.MemoryFiles)
			}
		}
	}
}

func TestPersonalProjectInstructionsOnlyAndTruncation(t *testing.T) {
	ctx := context.Background()
	store, _ := openStore(t)
	dataDir := t.TempDir()
	projDir := t.TempDir()

	marker := "ONLY_PERSONAL_RULE_START"
	longBody := marker + "\n" + strings.Repeat("rule-body-0123456789\n", 6000) // > 100 KiB
	if _, err := prompt.SaveProjectInstruction(prompt.SaveProjectInstructionInput{
		CWD:     projDir,
		DataDir: dataDir,
		Scope:   prompt.InstructionScopePersonal,
		Content: longBody,
	}); err != nil {
		t.Fatal(err)
	}

	k := agent.NewKernel(store, agent.NewRegistry())
	k.SetPresetStore(prompt.NewPresetStore(dataDir, nil))
	h := NewDefaultHarness(k)
	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: projDir})
	if err != nil {
		t.Fatal(err)
	}

	model := &multiStepCaptureModel{}
	if _, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "hello",
		Scope:     workspace.Scope{CWD: projDir, DataDir: dataDir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn personal-only failed: %v", err)
	}
	sys := model.systems[0]
	if !strings.Contains(sys, marker) {
		t.Fatalf("expected personal instruction marker in system prompt")
	}
	if !strings.Contains(sys, "Instructions truncated at 100 KiB") {
		t.Fatalf("expected personal instruction to be truncated at 100 KiB in builtin prompt")
	}
}
