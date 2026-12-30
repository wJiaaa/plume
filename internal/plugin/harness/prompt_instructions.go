// prompt_instructions.go 负责为内置对话加载项目共用规范与本机个人项目规范，并生成上下文用量的规范文件明细。
package harness

import (
	"strings"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
)

func loadBuiltinProjectInstructions(isolated bool, dataDir, cwd string) ([]prompt.ProjectInstruction, *prompt.ProjectInstruction, []session.MemoryFileToken) {
	if isolated {
		return nil, nil, nil
	}
	projInsts := prompt.LoadProjectInstructions(cwd)
	var personalInst *prompt.ProjectInstruction
	if strings.TrimSpace(dataDir) != "" {
		if pi, ok := prompt.LoadPersonalProjectInstruction(dataDir, cwd); ok {
			personalInst = &pi
		}
	}
	files := make([]session.MemoryFileToken, 0, len(projInsts)+1)
	for _, pi := range projInsts {
		files = append(files, session.MemoryFileToken{
			Path:   pi.Path,
			Kind:   "conventions",
			Chars:  len([]rune(pi.Content)),
			Tokens: compaction.EstimateTextTokens(pi.Content),
		})
	}
	if personalInst != nil {
		files = append(files, session.MemoryFileToken{
			Path:   personalInst.Path,
			Kind:   "conventions",
			Chars:  len([]rune(personalInst.Content)),
			Tokens: compaction.EstimateTextTokens(personalInst.Content),
		})
	}
	return projInsts, personalInst, files
}
