// risk_assess_scratch_test.go 验证完全访问下脚本/heredoc 写当前会话 scratch 路径精准豁免，非 scratch DataDir 与路径穿越仍强拦。
package approval

import (
	"path/filepath"
	"testing"

	"plume/internal/core/workspace"
)

func TestAssessCommandBypassAllowsPythonHeredocScratchWriteAndBlocksDataDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dataDir := filepath.Join(home, ".plume-mygo")
	scratchDir := filepath.Join(dataDir, "scratch", "sess-current")
	otherScratch := filepath.Join(dataDir, "scratch", "sess-other")
	workDir := filepath.Join(home, "repo")
	scope := workspace.Scope{
		CWD:         workDir,
		DataDir:     dataDir,
		ScratchDirs: []string{scratchDir},
	}

	// 正例：python3 heredoc 内 pathlib.Path / open / 逗号引号粘连写当前会话 scratch 子路径，在完全访问下必须放行。
	allowedCmds := []string{
		"python3 - <<'EOF'\nfrom pathlib import Path\nPath(\"" + filepath.Join(scratchDir, "paper", "ch01.md") + "\").write_text(\"# 第一章\\n\")\nEOF",
		"python3 - <<'EOF'\nwith open('" + filepath.Join(scratchDir, "paper", "ch02.md") + "', 'w') as f:\n    f.write('ok')\nEOF",
		"python3 -c 'import pathlib; pathlib.Path(\"~/.plume-mygo/scratch/sess-current/paper/ch03.md\").write_text(\"ok\")'",
		"python3 -c 'import pathlib; pathlib.Path(\"$HOME/.plume-mygo/scratch/sess-current/paper/ch04.md\").write_text(\"ok\")'",
	}
	for i, cmd := range allowedCmds {
		r := AssessCommand(cmd, scope, PermissionBypass)
		if r.Risky {
			t.Errorf("正例 #%d 完全访问下写当前会话 scratch 路径被误拦：reason=%q cmd=%s", i, r.Reason, cmd)
		}
	}

	// 反例：路径穿越、跨会话 scratch、直接改写 DataDir、或同语句夹带合法 scratch + 非法 DataDir，必须命中 BypassNonExempt！
	blockedCmds := []struct {
		name string
		cmd  string
	}{
		{
			name: "dotdot_escape_to_preferences",
			cmd:  "python3 -c 'from pathlib import Path; Path(\"" + scratchDir + "/../../preferences.json\").write_text(\"{}\")'",
		},
		{
			name: "other_session_scratch",
			cmd:  "python3 -c 'from pathlib import Path; Path(\"" + filepath.Join(otherScratch, "steal.md") + "\").write_text(\"x\")'",
		},
		{
			name: "direct_datadir_file",
			cmd:  "python3 -c 'from pathlib import Path; Path(\"" + filepath.Join(dataDir, "sessions", "sessions.db") + "\").unlink()'",
		},
		{
			name: "mixed_scratch_and_datadir_in_same_token",
			cmd:  "python3 -c 'a=\"" + filepath.Join(scratchDir, "ok.md") + "\";b=\"" + filepath.Join(dataDir, "preferences.json") + "\"'",
		},
		{
			name: "tilde_datadir_non_scratch",
			cmd:  "python3 -c 'open(\"~/.plume-mygo/preferences.json\", \"w\").write(\"{}\")'",
		},
		{
			name: "bare_datadir_root",
			cmd:  "python3 -c 'import os; os.listdir(\"" + dataDir + "\")'",
		},
	}
	for _, tc := range blockedCmds {
		r := AssessCommand(tc.cmd, scope, PermissionBypass)
		if !r.Risky || !r.MustAskHuman || !r.BypassNonExempt {
			t.Errorf("反例 [%s] 必须命中自保护红线（Risky+MustAskHuman+BypassNonExempt），实际 %+v", tc.name, r)
		}
	}
}
