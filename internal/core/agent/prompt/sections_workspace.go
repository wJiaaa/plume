// sections_workspace.go 负责系统提示词中工作目录、多根项目与散聊临时工作区语义段拼装。
package prompt

import (
	"path/filepath"
	"strings"

	"plume/internal/core/workspace/resources"
)

func buildWorkspaceSectionText(in SystemPromptInput, cwd string) string {
	safeCWD := resources.EscapeBoundaryText(cwd)
	var b strings.Builder
	switch {
	case in.ChatWorkspace && safeCWD != "":
		b.WriteString("Current working directory (session workspace): ")
		b.WriteString(safeCWD)
		b.WriteString("\nThis is an isolated temporary workspace automatically assigned to this chat session (no local project is bound yet).")
		b.WriteString("\nCreate scripts, prototypes, and project files directly here using relative paths, and run commands here to verify them. Do not invent external directories outside this workspace (such as ~/projects) unless the user explicitly asks for a specific destination path.")
	case safeCWD != "":
		b.WriteString("Current working directory: ")
		b.WriteString(safeCWD)
	default:
		b.WriteString("Current working directory: (none — no project directory is bound)")
	}
	var otherRoots []string
	for _, root := range in.ProjectRoots {
		norm := filepath.ToSlash(strings.TrimSpace(root))
		if norm != "" && norm != cwd {
			otherRoots = append(otherRoots, resources.EscapeBoundaryText(norm))
		}
	}
	if len(otherRoots) > 0 {
		b.WriteString("\n\nThis project also covers these folders — read, search and list them without asking:\n")
		for _, r := range otherRoots {
			b.WriteString("- ")
			b.WriteString(r)
			b.WriteByte('\n')
		}
		b.WriteString("Use absolute paths there; a relative path resolves against the working directory.")
	}
	if scratch := resources.EscapeBoundaryText(filepath.ToSlash(strings.TrimSpace(in.ScratchDir))); scratch != "" {
		b.WriteString("\n\nScratch directory: ")
		b.WriteString(scratch)
		b.WriteString("\nFiles that exist only to get this answer — a script to check a hypothesis, downloaded sample data, output you needed once — go here, whether or not the user said so; it is deleted with the conversation. Files the user will keep, run or commit go in the working directory, and nothing else does: no documentation, README or example files they did not ask for.")
	}
	return b.String()
}
