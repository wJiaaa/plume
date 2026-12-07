// diff_parse.go 实现 Unified Diff 解析与 300 文件 × 4000 行/文件硬限裁剪，以及供 DiffView 展示的双边文本提取。
package forge

import (
	"strings"
)

// ParseUnifiedDiff 解析完整 unified diff 文本，按 300 文件 × 4000 行/文件硬限截断。
func ParseUnifiedDiff(raw string) PRDiff {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(raw, "\n")

	var (
		allFiles []DiffFile
		cur      *DiffFile
		patchBuf []string
		lineCnt  int
	)
	flush := func() {
		if cur == nil {
			return
		}
		cur.Patch = strings.Join(patchBuf, "\n")
		allFiles = append(allFiles, *cur)
		cur = nil
		patchBuf = nil
		lineCnt = 0
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git ") {
			flush()
			oldP, newP := parseDiffGitHeaderPaths(line)
			cur = &DiffFile{
				Path:    newP,
				OldPath: oldP,
				Status:  'M',
			}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(line, "new file mode "):
			cur.Status = 'A'
		case strings.HasPrefix(line, "deleted file mode "):
			cur.Status = 'D'
		case strings.HasPrefix(line, "rename from "):
			cur.Status = 'R'
			cur.OldPath = strings.TrimSpace(strings.TrimPrefix(line, "rename from "))
		case strings.HasPrefix(line, "rename to "):
			cur.Status = 'R'
			cur.Path = strings.TrimSpace(strings.TrimPrefix(line, "rename to "))
		case strings.HasPrefix(line, "Binary files ") || strings.HasPrefix(line, "GIT binary patch"):
			cur.Binary = true
		case strings.HasPrefix(line, "--- "):
			if cur.OldPath == "" {
				cur.OldPath = cleanPatchHeaderPath(strings.TrimPrefix(line, "--- "))
			}
		case strings.HasPrefix(line, "+++ "):
			if p := cleanPatchHeaderPath(strings.TrimPrefix(line, "+++ ")); p != "" && p != "/dev/null" {
				cur.Path = p
			}
		default:
			if strings.HasPrefix(line, "@@") || len(patchBuf) > 0 {
				if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
					cur.Added++
				} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
					cur.Removed++
				}
				if lineCnt < MaxDiffLinesPerFile {
					patchBuf = append(patchBuf, line)
					lineCnt++
				} else {
					cur.TruncatedLines = true
				}
			}
		}
	}
	flush()

	return CapPRDiff(allFiles)
}

// CapPRDiff 对按文件列表返回的平台 Diff 强制施加 300 文件 × 4000 行/文件硬上限。
func CapPRDiff(files []DiffFile) PRDiff {
	total := len(files)
	truncatedFiles := false
	if len(files) > MaxDiffFiles {
		files = files[:MaxDiffFiles]
		truncatedFiles = true
	}
	out := make([]DiffFile, len(files))
	for i, f := range files {
		if f.Status == 0 {
			f.Status = 'M'
		}
		if f.Path == "" {
			f.Path = f.OldPath
		}
		f.Patch, f.TruncatedLines = capPatchLines(f.Patch, MaxDiffLinesPerFile, f.TruncatedLines)
		if f.Added == 0 && f.Removed == 0 && f.Patch != "" {
			f.Added, f.Removed = countPatchDelta(f.Patch)
		}
		out[i] = f
	}
	return PRDiff{
		Files:          out,
		TotalFiles:     total,
		TruncatedFiles: truncatedFiles,
	}
}

func capPatchLines(patch string, limit int, alreadyTrunc bool) (string, bool) {
	if patch == "" {
		return "", alreadyTrunc
	}
	norm := strings.ReplaceAll(patch, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) <= limit {
		return norm, alreadyTrunc
	}
	return strings.Join(lines[:limit], "\n"), true
}

func countPatchDelta(patch string) (added, removed int) {
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			added++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			removed++
		}
	}
	return added, removed
}

func parseDiffGitHeaderPaths(line string) (oldP, newP string) {
	rest := strings.TrimPrefix(line, "diff --git ")
	parts := strings.SplitN(rest, " b/", 2)
	if len(parts) == 2 {
		return strings.TrimPrefix(strings.Trim(parts[0], `"`), "a/"), strings.Trim(parts[1], `"`)
	}
	fields := strings.Fields(rest)
	if len(fields) >= 2 {
		return cleanPatchHeaderPath(fields[0]), cleanPatchHeaderPath(fields[1])
	}
	return "", ""
}

func cleanPatchHeaderPath(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '\t'); idx >= 0 {
		s = s[:idx]
	}
	s = strings.Trim(s, `"`)
	s = strings.TrimPrefix(s, "a/")
	s = strings.TrimPrefix(s, "b/")
	return s
}

// PatchToOldNewTexts 将单文件 unified patch 拆解为旧/新两段近似文本，供 editor.DiffState 渲染高亮差异。
func PatchToOldNewTexts(patch string) (oldText, newText string) {
	if strings.TrimSpace(patch) == "" {
		return "", ""
	}
	var oldLines, newLines []string
	hunkCount := 0
	for _, line := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			hunkCount++
			// 仅在多处 hunk 之间保留分隔，避免单 hunk 首行出现多余的 @@ 代码行。
			if hunkCount > 1 {
				oldLines = append(oldLines, line)
				newLines = append(newLines, line)
			}
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			newLines = append(newLines, line[1:])
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			oldLines = append(oldLines, line[1:])
		case strings.HasPrefix(line, " "):
			body := line[1:]
			oldLines = append(oldLines, body)
			newLines = append(newLines, body)
		case strings.HasPrefix(line, `\ No newline`):
			continue
		default:
			if line != "" {
				oldLines = append(oldLines, line)
				newLines = append(newLines, line)
			}
		}
	}
	if len(oldLines) > 0 {
		oldText = strings.Join(oldLines, "\n") + "\n"
	}
	if len(newLines) > 0 {
		newText = strings.Join(newLines, "\n") + "\n"
	}
	return oldText, newText
}

// MergePRGroups 按确定顺序合并去重分组（waiting_review → authored → reviewed）。
func MergePRGroups(existing []PRGroup, add PRGroup) []PRGroup {
	for _, g := range existing {
		if g == add {
			return existing
		}
	}
	out := append(append([]PRGroup(nil), existing...), add)
	order := map[PRGroup]int{
		GroupWaitingReview: 0,
		GroupAuthored:      1,
		GroupReviewed:      2,
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if order[out[j]] < order[out[i]] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
