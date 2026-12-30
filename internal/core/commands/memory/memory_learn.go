// memory_learn.go 实现 `learn` 工具核心引擎：校验项目记忆开关、密钥与本机路径脱敏、
// 防重追加/原地更新 learned.md、体积与条数硬限制，以及仅在真实变更时返回提示与转录摘要。
package memory

import (
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

const (
	// LearnToolName 为暴露给模型的项目教训记录工具名。
	LearnToolName = "learn"
	learnedHeader = "# Project Learned Lessons\n\n"
)

// LearnInput 描述一次 `learn` 工具调用的入参与会话写权限边界。
type LearnInput struct {
	ProjectCWD      string    // 当前会话工作目录（工作树会自动归属到主仓）
	Entry           string    // 要记录的新教训/项目约定
	Replace         string    // 可选：要替换的旧教训文本（为空表示防重追加）
	IsolatedContext bool      // 隔离上下文严禁写入长期记忆
	ReadOnly        bool      // 只读会话严禁写入长期记忆
	MemoryAccess    string    // 角色记忆访问权限（非空时仅 "readwrite" 允许写入）
	Ownership       Ownership // 可选写入所有权级别（默认 OwnershipProjectConvention，严禁覆写用户明示条目）
}

// LearnResult 描述 `learn` 工具的执行结果。
type LearnResult struct {
	CanonicalProject string
	LearnedPath      string
	Entry            string
	Changed          bool   // 仅在真实写入变更时为 true
	Updated          bool   // 通过 Replace 原地更新旧条时为 true
	Output           string // 返回给模型的工具文本
	Summary          string // 仅 Changed=true 时非空，格式「学习 <前 40 字>」
}

// Learn 执行 `learn` 工具逻辑：
// - 若项目记忆关闭或无有效项目路径，返回明确错误；
// - 自动对密钥（redact.Text）与本机绝对路径（项目根/家目录）执行脱敏；
// - 严格防重（忽略大小写、空白与列表前缀）并约束单条长度与文件总体积；
// - 不解除既有会话的冻结快照（会话中途 learn 下一轮压缩/新会话生效）；
// - 仅在真实发生写入变更时返回 Changed=true 与转录摘要「学习 <前 40 字>」。
func (s *Store) Learn(in LearnInput) (LearnResult, error) {
	if err := ValidateWrite(WritePolicy{
		IsolatedContext: in.IsolatedContext,
		ReadOnly:        in.ReadOnly,
		MemoryAccess:    in.MemoryAccess,
	}); err != nil {
		return LearnResult{}, err
	}
	incomingOwnership := in.Ownership
	if incomingOwnership == 0 {
		incomingOwnership = OwnershipProjectConvention
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.isScopePausedLocked(ScopeProject) {
		return LearnResult{}, ErrMemoryPaused
	}

	cfg, err := s.readSettingsLocked()
	if err != nil {
		return LearnResult{}, err
	}
	if !cfg.ProjectEnabled {
		return LearnResult{}, ErrProjectMemoryDisabled
	}

	canonical, dir, err := s.ProjectDir(in.ProjectCWD)
	if err != nil {
		return LearnResult{}, err
	}

	sanitized := sanitizeLearnEntry(in.Entry, canonical, in.ProjectCWD, s.homeDir)
	if sanitized == "" {
		return LearnResult{}, ErrEmptyEntry
	}
	if utf8.RuneCountInString(sanitized) > MaxLearnEntryRunes {
		return LearnResult{}, fmt.Errorf("%w: got %d runes, max %d", ErrEntryTooLong, utf8.RuneCountInString(sanitized), MaxLearnEntryRunes)
	}

	learnedPath := filepath.Join(dir, learnedFileName)
	metaPath := filepath.Join(dir, projectMetaName)

	doc, err := s.loadAndSyncProjectEntriesLocked(canonical, dir)
	if err != nil {
		return LearnResult{}, err
	}
	raw, err := readOptionalText(learnedPath)
	if err != nil {
		return LearnResult{}, err
	}
	entries := parseLearnedMarkdown(raw)
	normNew := normalizeMemoryKey(sanitized)
	now := s.clock().UnixMilli()

	replaceTarget := strings.TrimSpace(in.Replace)
	normTarget := ""
	if replaceTarget != "" {
		normTarget = normalizeMemoryKey(sanitizeLearnEntry(replaceTarget, canonical, in.ProjectCWD, s.homeDir))
	}
	// 清理后 Replace 为空串（例如仅含列表符 "- " 或空白）时按新增处理，绝不误匹配覆写 entries[0]。
	if normTarget != "" {
		matchIdx := -1
		for i, item := range entries {
			if normalizeMemoryKey(item) == normTarget || strings.Contains(normalizeMemoryKey(item), normTarget) {
				matchIdx = i
				break
			}
		}
		if matchIdx < 0 {
			return LearnResult{}, fmt.Errorf("%w: no learned entry matches %q", ErrEntryNotFound, replaceTarget)
		}
		// 四级所有权硬保护：禁止低所有权 learn 调用覆写或删除用户明示（OwnershipUserExplicit）条目。
		matchedNorm := normalizeMemoryKey(entries[matchIdx])
		for _, se := range doc.Entries {
			if se.Status == StatusActive && (se.Kind == KindLesson || se.Kind == KindConvention) && normalizeMemoryKey(se.Content) == matchedNorm {
				if !CanOverwrite(incomingOwnership, se.Ownership) {
					return LearnResult{}, fmt.Errorf("%w: learned entry owned by %s", ErrOwnershipProtected, se.Ownership.String())
				}
				break
			}
		}
		if normalizeMemoryKey(entries[matchIdx]) == normNew && entries[matchIdx] == sanitized {
			return LearnResult{
				CanonicalProject: canonical,
				LearnedPath:      learnedPath,
				Entry:            sanitized,
				Changed:          false,
				Output:           "That lesson is already up to date in learned.md; no changes written.",
			}, nil
		}
		// 若更新后的条目已与另一条重复，则合并去重。
		next := make([]string, 0, len(entries))
		for i, item := range entries {
			if i == matchIdx {
				next = append(next, sanitized)
				continue
			}
			if normalizeMemoryKey(item) == normNew {
				continue
			}
			next = append(next, item)
		}
		if err := validateLearnedBudget(next); err != nil {
			return LearnResult{}, err
		}
		updatedStruct := false
		for i := range doc.Entries {
			se := &doc.Entries[i]
			if se.Status != StatusActive || (se.Kind != KindLesson && se.Kind != KindConvention) {
				continue
			}
			k := normalizeMemoryKey(se.Content)
			if k == matchedNorm && !updatedStruct {
				se.Content = sanitized
				se.Ownership = max(se.Ownership, incomingOwnership)
				se.Source = "learn_tool"
				se.Revision++
				se.UpdatedAt = now
				updatedStruct = true
			} else if k == normNew {
				se.Status = StatusRevoked
				se.Revision++
				se.UpdatedAt = now
			}
		}
		if !updatedStruct {
			doc.Entries = append(doc.Entries, Entry{
				ID:        newEntryID(),
				Scope:     ScopeProject,
				Kind:      KindLesson,
				Revision:  1,
				Ownership: incomingOwnership,
				Source:    "learn_tool",
				Status:    StatusActive,
				CreatedAt: now,
				UpdatedAt: now,
				Content:   sanitized,
			})
		}
		if err := s.persistProjectEntriesDocLocked(canonical, dir, doc); err != nil {
			return LearnResult{}, err
		}
		if err := ensureProjectMetaCanonical(metaPath, canonical); err != nil {
			return LearnResult{}, err
		}
		return LearnResult{
			CanonicalProject: canonical,
			LearnedPath:      learnedPath,
			Entry:            sanitized,
			Changed:          true,
			Updated:          true,
			Output:           fmt.Sprintf("Updated project lesson in learned.md: %s", sanitized),
			Summary:          formatLearnSummary(sanitized),
		}, nil
	}

	// 防重追加检查。
	for _, existing := range entries {
		if normalizeMemoryKey(existing) == normNew {
			return LearnResult{
				CanonicalProject: canonical,
				LearnedPath:      learnedPath,
				Entry:            sanitized,
				Changed:          false,
				Output:           "That lesson is already recorded in learned.md; no changes written.",
			}, nil
		}
	}

	next := append(entries, sanitized)
	if err := validateLearnedBudget(next); err != nil {
		return LearnResult{}, err
	}
	doc.Entries = append(doc.Entries, Entry{
		ID:        newEntryID(),
		Scope:     ScopeProject,
		Kind:      KindLesson,
		Revision:  1,
		Ownership: incomingOwnership,
		Source:    "learn_tool",
		Status:    StatusActive,
		CreatedAt: now,
		UpdatedAt: now,
		Content:   sanitized,
	})
	if err := s.persistProjectEntriesDocLocked(canonical, dir, doc); err != nil {
		return LearnResult{}, err
	}
	if err := ensureProjectMetaCanonical(metaPath, canonical); err != nil {
		return LearnResult{}, err
	}
	return LearnResult{
		CanonicalProject: canonical,
		LearnedPath:      learnedPath,
		Entry:            sanitized,
		Changed:          true,
		Output:           fmt.Sprintf("Recorded project lesson in learned.md: %s", sanitized),
		Summary:          formatLearnSummary(sanitized),
	}, nil
}

func sanitizeLearnEntry(raw, canonicalProject, rawCWD, homeDir string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// 1. 密钥与凭据全量脱敏。
	s = redact.Text(s)
	// 2. 将本机工作区绝对路径（含工作树路径与主仓路径）脱敏为相对路径；用户家目录脱敏为 `~`。
	s = redactLocalPaths(s, canonicalProject, rawCWD, homeDir)
	// 3. 压平为单行教训并剥离前导列表符号，保持 learned.md 整洁可读。
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var kept []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t != "" {
			kept = append(kept, t)
		}
	}
	s = strings.Join(kept, " ")
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "- "), "* "))
	if s == "-" || s == "*" {
		return ""
	}
	return s
}

func redactLocalPaths(text, canonicalProject, rawCWD, homeDir string) string {
	out := text
	foldCase := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	replacePrefix := func(base, repl string) {
		base = strings.TrimSpace(base)
		if base == "" {
			return
		}
		clean := filepath.Clean(base)
		candidates := []string{clean}
		if slash := filepath.ToSlash(clean); slash != clean {
			candidates = append(candidates, slash)
		}
		// macOS 上 /var 与 /tmp 指向 /private/var 与 /private/tmp，脱敏时一并覆盖非 /private 别名。
		if runtime.GOOS == "darwin" {
			low := strings.ToLower(clean)
			for _, priv := range []string{"/private/var/", "/private/tmp/", "/private/etc/"} {
				if strings.HasPrefix(low, priv) {
					candidates = append(candidates, clean[len("/private"):])
					break
				}
			}
		}
		for _, c := range candidates {
			if c == "/" || c == "." {
				continue
			}
			out = replaceAllCaseAware(out, c+string(filepath.Separator), repl, foldCase)
			out = replaceAllCaseAware(out, c+"/", repl, foldCase)
			out = replaceAllCaseAware(out, c, strings.TrimSuffix(repl, "/"), foldCase)
		}
	}
	// 优先脱敏更具体的项目/工作树路径，再脱敏家目录。
	if rawCWD != "" && !sameCanonicalPath(rawCWD, canonicalProject) {
		replacePrefix(rawCWD, "./")
	}
	if canonicalProject != "" {
		replacePrefix(canonicalProject, "./")
	}
	if homeDir != "" {
		replacePrefix(homeDir, "~/")
	}
	return out
}

func replaceAllCaseAware(s, oldStr, newStr string, foldCase bool) string {
	if oldStr == "" {
		return s
	}
	if !foldCase {
		return strings.ReplaceAll(s, oldStr, newStr)
	}
	// 使用 RE2 大小写不敏感匹配与字面替换，避免 strings.ToLower 对 İ/Ⱥ/Ⱦ 等变长 Unicode 改变字节数触发越界 panic。
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(oldStr))
	if err != nil {
		return strings.ReplaceAll(s, oldStr, newStr)
	}
	return re.ReplaceAllLiteralString(s, newStr)
}

const userMemoryHeader = "# User Memory\n\n"

func parseLearnedMarkdown(raw string) []string {
	var out []string
	curIdx := -1
	blankRun := 0
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if curIdx >= 0 {
			// 因为外部编辑器常会去掉空行的缩进空格，所以空行先暂存，后面仍有缩进续行时才并回同一条。
			if line == "" {
				blankRun++
				continue
			}
			cont, ok := strings.CutPrefix(line, "  ")
			if !ok {
				cont, ok = strings.CutPrefix(line, "\t")
			}
			if ok {
				out[curIdx] += strings.Repeat("\n", blankRun+1) + cont
				blankRun = 0
				continue
			}
		}
		blankRun = 0
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			curIdx = -1
			continue
		}
		var item string
		switch {
		case strings.HasPrefix(line, "- "):
			item = line[2:]
			if strings.TrimSpace(item) == "" {
				curIdx = -1
				continue
			}
		case strings.HasPrefix(trimmed, "- "):
			item = strings.TrimSpace(trimmed[2:])
		case strings.HasPrefix(trimmed, "* "):
			item = strings.TrimSpace(trimmed[2:])
		default:
			item = trimmed
		}
		if item == "" {
			curIdx = -1
			continue
		}
		out = append(out, item)
		curIdx = len(out) - 1
	}
	return out
}

func renderMarkdownBullets(header string, entries []string) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(header)
	for _, item := range entries {
		norm := strings.ReplaceAll(item, "\r\n", "\n")
		lines := strings.Split(norm, "\n")
		b.WriteString("- ")
		b.WriteString(lines[0])
		b.WriteByte('\n')
		for _, cont := range lines[1:] {
			b.WriteString("  ")
			b.WriteString(cont)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func renderLearnedMarkdown(entries []string) string {
	return renderMarkdownBullets(learnedHeader, entries)
}

func renderUserMemoryMarkdown(entries []string) string {
	return renderMarkdownBullets(userMemoryHeader, entries)
}

func validateLearnedBudget(entries []string) error {
	if len(entries) > MaxLearnEntries {
		return fmt.Errorf("%w: %d entries exceeds max %d", ErrStorageLimitExceeded, len(entries), MaxLearnEntries)
	}
	rendered := renderLearnedMarkdown(entries)
	if len(rendered) > MaxLearnedFileBytes {
		return fmt.Errorf("%w: %d bytes exceeds max %d", ErrStorageLimitExceeded, len(rendered), MaxLearnedFileBytes)
	}
	return nil
}

func writeLearnedEntriesFile(path string, entries []string) error {
	rendered := renderLearnedMarkdown(entries)
	return atomicWriteFile(path, []byte(rendered), 0o600)
}

func ensureProjectMetaCanonical(metaPath, canonical string) error {
	meta, err := readProjectMetaFile(metaPath)
	if err != nil {
		return err
	}
	if meta.CanonicalPath == canonical {
		return nil
	}
	meta.CanonicalPath = canonical
	return writeProjectMetaFile(metaPath, meta)
}

func formatLearnSummary(entry string) string {
	runes := []rune(entry)
	if len(runes) <= LearnSummaryPreviewRunes {
		return "学习 " + entry
	}
	return "学习 " + string(runes[:LearnSummaryPreviewRunes]) + "…"
}
