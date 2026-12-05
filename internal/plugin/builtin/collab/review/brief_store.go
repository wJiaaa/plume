// brief_store.go 负责审阅简报的路径安全校验（防遍历与符号链接逃逸）、会话上下文提取、Markdown 渲染与原子落盘。
package review

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
)

const (
	// IntentRelPath 是审阅简报在会话临时区内的固定相对路径。
	IntentRelPath = "review/intent.md"

	maxUtterancesKept = 12
	maxUtteranceRunes = 800
	maxTotalUttRunes  = 6000
	maxPlanBodyRunes  = 4000
)

// ResolveSafeBriefPath 解析并双重校验审阅简报在会话临时区内的落盘路径，防止相对穿越、绝对路径或符号链接逃逸。
func ResolveSafeBriefPath(mgr *scratch.Manager, sessionID, fallbackScratchDir, relPath string) (string, error) {
	cleanRel, err := validateRelativeBriefPath(relPath)
	if err != nil {
		return "", err
	}

	if mgr != nil && strings.TrimSpace(sessionID) != "" {
		sDir, err := mgr.SessionDir(sessionID)
		if err != nil {
			return "", err
		}
		resolved, err := mgr.ResolveSafePath(sessionID, cleanRel)
		if err != nil {
			return "", err
		}
		// 追加本会话级严格边界：即使软链指向同一 scratch 根目录下的其他会话也必须拦截。
		canonSession := workspace.Canonical(sDir)
		if !workspace.WithinOrIs(canonSession, resolved) || samePathFold(canonSession, resolved) {
			return "", scratch.ErrPathEscape
		}
		if err := ensureNoSymlinkSegments(sDir, cleanRel); err != nil {
			return "", err
		}
		return resolved, nil
	}

	baseDir := strings.TrimSpace(fallbackScratchDir)
	if baseDir == "" {
		return "", scratch.ErrInvalidPath
	}
	if err := ensureNotSymlinkPath(baseDir); err != nil {
		return "", err
	}
	literal := filepath.Join(baseDir, filepath.FromSlash(cleanRel))
	relBack, err := filepath.Rel(baseDir, literal)
	if err != nil || relBack == "." || relBack == ".." ||
		strings.HasPrefix(relBack, ".."+string(filepath.Separator)) || filepath.IsAbs(relBack) {
		return "", scratch.ErrPathEscape
	}
	if err := ensureNoSymlinkSegments(baseDir, cleanRel); err != nil {
		return "", err
	}
	canonBase := workspace.Canonical(baseDir)
	canonTarget := workspace.Canonical(literal)
	if !workspace.WithinOrIs(canonBase, canonTarget) || samePathFold(canonBase, canonTarget) {
		return "", scratch.ErrPathEscape
	}
	return canonTarget, nil
}

func validateRelativeBriefPath(rel string) (string, error) {
	if strings.TrimSpace(rel) == "" || strings.ContainsRune(rel, '\x00') {
		return "", scratch.ErrInvalidPath
	}
	if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", scratch.ErrPathEscape
	}
	if len(rel) >= 2 && ((rel[0] >= 'a' && rel[0] <= 'z') || (rel[0] >= 'A' && rel[0] <= 'Z')) && rel[1] == ':' {
		return "", scratch.ErrPathEscape
	}
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", scratch.ErrPathEscape
	}
	slashed := strings.ReplaceAll(rel, `\`, "/")
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", scratch.ErrPathEscape
		}
	}
	return slashed, nil
}

func ensureNotSymlinkPath(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return scratch.ErrPathEscape
	}
	return nil
}

func ensureNoSymlinkSegments(baseDir, slashRel string) error {
	if err := ensureNotSymlinkPath(baseDir); err != nil {
		return err
	}
	cur := baseDir
	for _, seg := range strings.Split(slashRel, "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		if err := ensureNotSymlinkPath(cur); err != nil {
			return err
		}
	}
	return nil
}

func samePathFold(a, b string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func writeIntentFileAtomic(targetPath string, data []byte) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := ensureNotSymlinkPath(dir); err != nil {
		return err
	}
	if err := ensureNotSymlinkPath(targetPath); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".intent-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func extractUserUtterances(msgs []llm.Message) []string {
	var all []string
	for _, m := range msgs {
		if m.Role != llm.RoleUser || m.Synthetic || m.IsToolResultOnly() {
			continue
		}
		text := strings.TrimSpace(m.SpokenText())
		if text == "" {
			continue
		}
		all = append(all, truncateRunes(text, maxUtteranceRunes))
	}
	if len(all) > maxUtterancesKept {
		all = all[len(all)-maxUtterancesKept:]
	}
	total := 0
	var bounded []string
	for i := len(all) - 1; i >= 0; i-- {
		rLen := len([]rune(all[i]))
		if total+rLen > maxTotalUttRunes && len(bounded) > 0 {
			break
		}
		total += rLen
		bounded = append(bounded, all[i])
	}
	for i, j := 0, len(bounded)-1; i < j; i, j = i+1, j-1 {
		bounded[i], bounded[j] = bounded[j], bounded[i]
	}
	return bounded
}

// RenderIntentMarkdown 生成写入 <scratchDir>/review/intent.md 的结构化审阅意图文档。
func RenderIntentMarkdown(in BriefInput, utterances []string, plan *workflow.PlanDetails) string {
	var b strings.Builder
	b.WriteString("# Review Brief\n")

	writeSection := func(heading, body string) {
		body = strings.TrimSpace(body)
		if body == "" {
			return
		}
		b.WriteString("\n## ")
		b.WriteString(heading)
		b.WriteString("\n\n")
		b.WriteString(body)
		b.WriteString("\n")
	}

	writeSection("Background", in.Background)
	writeSection("Decisions", in.Decisions)
	writeSection("Implementation", in.Implementation)

	if len(in.Files) > 0 {
		b.WriteString("\n## Files\n\n")
		for _, f := range in.Files {
			b.WriteString("- `")
			b.WriteString(f)
			b.WriteString("`\n")
		}
	}

	writeSection("Review Focus", in.Focus)
	writeSection("Out of Scope", in.OutOfScope)
	writeSection("Unverified", in.Unverified)

	if len(utterances) > 0 {
		b.WriteString("\n## Session User Utterances\n\n")
		for i, u := range utterances {
			b.WriteString(fmt.Sprintf("%d. %s\n", i+1, strings.ReplaceAll(u, "\n", "\n   ")))
		}
	}

	if plan != nil && strings.TrimSpace(plan.Plan) != "" {
		b.WriteString("\n## Approved Plan Summary\n\n")
		if title := strings.TrimSpace(plan.Title); title != "" {
			b.WriteString("- Title: " + title + "\n")
		}
		if file := strings.TrimSpace(plan.File); file != "" {
			b.WriteString("- File: `" + filepath.ToSlash(file) + "`\n")
		}
		b.WriteString("\n")
		b.WriteString(truncateRunes(strings.TrimSpace(plan.Plan), maxPlanBodyRunes))
		b.WriteString("\n")
		if notes := strings.TrimSpace(plan.Notes); notes != "" {
			b.WriteString("\n### Approval Notes\n\n")
			b.WriteString(notes)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}
