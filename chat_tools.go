package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
)

// chat_tools.go 对齐旧 Plume ToolGroup.tsx / ToolBody.tsx / call-words.ts / shell-reads.ts /
// streamed-arguments.ts / ApprovalFrame.tsx / ApprovalOverlay.tsx / PermissionPicker.tsx。

type toolCallEntry struct {
	id             string
	name           string
	input          json.RawMessage
	partialInput   string
	pending        bool
	summary        string
	result         string
	liveOutput     string
	isError        bool
	status         string // "stopped" | "denied" | ""
	done           bool
	expanded       bool
	durationMs     int64
	startedAt      time.Time
	finishedAt     time.Time
	diffPath       string
	diffOld        string
	diffNew        string
	diffAdded      int
	diffRemoved    int
	diffTruncated  int
	diffState      *editor.DiffState
	diffFits       bool
	readEdState    *editor.State
	readEdFits     bool
	readEdParsed   bool
	readEdTailNote string
	copiedUntil    time.Time
	outCopiedUntil time.Time
}

// toolGroupMember 是聚合工具组内的单个成员：一次工具调用或穿插在其中的思考块。
type toolGroupMember struct {
	call         *toolCallEntry
	thinkingMsg  *chatMessage
	thinkingLive bool
}

type pendingApproval struct {
	req         agent.ApprovalRequest
	respCh      chan agent.ApprovalDecision
	diffState   *editor.DiffState
	diffFits    bool
	expiresAt   time.Time
	answering   bool
	copiedUntil time.Time
}

type toolCallLabel struct {
	verb    string
	subject string
	note    string
}

func (tc *toolCallEntry) isRealFailure() bool {
	return tc.done && tc.isError && tc.status != "stopped" && tc.status != "denied"
}

func (tc *toolCallEntry) effectiveInput() json.RawMessage {
	if len(tc.input) > 0 {
		return tc.input
	}
	if strings.TrimSpace(tc.partialInput) != "" && json.Valid([]byte(tc.partialInput)) {
		return json.RawMessage(tc.partialInput)
	}
	return nil
}

// extractStreamedJSONString 在不完整流式 JSON 中轻量提取指定 key 的已闭合字符串值（对齐 streamed-arguments.ts）。
func extractStreamedJSONString(partial, key string) string {
	if partial == "" || key == "" {
		return ""
	}
	needle := `"` + key + `"`
	idx := strings.Index(partial, needle)
	if idx < 0 {
		return ""
	}
	rest := partial[idx+len(needle):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return ""
	}
	rest = strings.TrimLeft(rest[colon+1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	var out strings.Builder
	escaped := false
	for i := 1; i < len(rest); i++ {
		ch := rest[i]
		if escaped {
			switch ch {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			case 'r':
				out.WriteByte('\r')
			case '"', '\\', '/':
				out.WriteByte(ch)
			default:
				out.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			return out.String()
		}
		out.WriteByte(ch)
	}
	return ""
}

// countStreamedContentLines 轻量统计流式 write 参数 `"content"` 字段已写出的换行数（对齐 streamedLines）。
func countStreamedContentLines(partial string) int {
	needle := `"content"`
	idx := strings.Index(partial, needle)
	if idx < 0 {
		return 0
	}
	rest := partial[idx+len(needle):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return 0
	}
	rest = strings.TrimLeft(rest[colon+1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '"' {
		return 0
	}
	lines := 1
	hasChar := false
	for i := 1; i < len(rest); i++ {
		ch := rest[i]
		if ch == '\\' && i+1 < len(rest) {
			next := rest[i+1]
			if next == 'n' {
				lines++
			}
			hasChar = true
			i++
			continue
		}
		if ch == '"' {
			break
		}
		hasChar = true
	}
	if !hasChar {
		return 0
	}
	return lines
}

// isUnclassifiedPendingTool 对齐 turn-blocks.ts unclassified：命令尚未出齐的 pending bash 暂缓上屏，防分类跳动。
func isUnclassifiedPendingTool(tc *toolCallEntry) bool {
	if tc == nil || !tc.pending || tc.done {
		return false
	}
	if tc.name != "bash" {
		return false
	}
	cmd := extractToolJSONString(tc.effectiveInput(), "command")
	if cmd == "" {
		cmd = extractStreamedJSONString(tc.partialInput, "command")
	}
	return strings.TrimSpace(cmd) == ""
}

func permissionModeLabel(mode agent.PermissionMode) string {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return "请求批准"
	case agent.PermissionFull:
		return "完全访问"
	default:
		return "帮我批准"
	}
}

func permissionModeDesc(mode agent.PermissionMode) string {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return "编辑文件和运行会改动东西的命令时始终询问"
	case agent.PermissionFull:
		return "可不受限制地访问网络和你电脑上的任何文件"
	default:
		return "仅对检测到的风险操作请求批准"
	}
}

func permissionMenuIcon(mode agent.PermissionMode) *ui.SVG {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return iconHand
	case agent.PermissionFull:
		return iconCircleAlert
	default:
		return iconSquareTerminal
	}
}

// toolSemanticIcon 对齐旧 Plume tool-icons.tsx 的工具语义图标。
func toolSemanticIcon(name string) *ui.SVG {
	switch name {
	case "read":
		return iconFileText
	case "write":
		return iconFilePlus
	case "edit":
		return iconFileCode
	case "ls":
		return iconFolderTree
	case "glob", "grep":
		return iconSearch
	case "bash":
		return iconTerminal
	default:
		return iconTerminal
	}
}

// toolKindCategory 对齐旧 Plume tool-category.ts 的归类。
func toolKindCategory(name string, raw json.RawMessage) string {
	switch name {
	case "read", "ls", "glob", "grep":
		return "explore"
	case "write", "edit":
		return "files"
	case "bash":
		if isReadOnlyShellCommand(extractToolJSONString(raw, "command")) {
			return "explore"
		}
		return "terminal"
	default:
		return name
	}
}

// toolCategoryMerges 对齐旧 Plume turn-blocks.ts MERGES：连续的探索、改文件和终端调用合为同一工作流 Step。
func toolCategoryMerges(cat string) bool {
	return cat == "explore" || cat == "files" || cat == "terminal"
}

// isReadOnlyShellCommand 对齐旧 Plume shell-reads.ts：
// 支持引号、环境变量前缀、cd/pushd、管道 | 与链式 && / || / ; 逐段校验，排除写重定向与 sed -i / find -delete / sort -o。
func isReadOnlyShellCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return false
	}
	segments, ok := splitShellSegments(trimmed)
	if !ok || len(segments) == 0 {
		return false
	}
	hasRealRead := false
	for _, seg := range segments {
		tokens, hasWriteRedir := tokenizeShellSegment(seg)
		if hasWriteRedir {
			return false
		}
		// 跳过前导环境变量赋值（FOO=1 BAR=2 cmd）
		i := 0
		for i < len(tokens) && isShellEnvAssign(tokens[i]) {
			i++
		}
		tokens = tokens[i:]
		if len(tokens) == 0 {
			continue
		}
		head := filepath.Base(tokens[0])
		args := tokens[1:]
		// 纯切目录在链式命令里不改变只读属性（如 cd src && rg foo）
		if head == "cd" || head == "pushd" || head == "popd" {
			continue
		}
		if !isReadOnlySimpleCommand(head, args) {
			return false
		}
		hasRealRead = true
	}
	return hasRealRead
}

func splitShellSegments(cmd string) ([]string, bool) {
	var segs []string
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			segs = append(segs, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if !inSingle && ch == '\\' {
			escaped = true
			cur.WriteByte(ch)
			continue
		}
		if !inDouble && ch == '\'' {
			inSingle = !inSingle
			cur.WriteByte(ch)
			continue
		}
		if !inSingle && ch == '"' {
			inDouble = !inDouble
			cur.WriteByte(ch)
			continue
		}
		if !inSingle && !inDouble {
			// 子命令替换或反引号默认按非只读处理，防止隐含副作用
			if ch == '`' || (ch == '$' && i+1 < len(cmd) && cmd[i+1] == '(') {
				return nil, false
			}
			if ch == ';' || ch == '\n' {
				flush()
				continue
			}
			if ch == '|' {
				if i+1 < len(cmd) && cmd[i+1] == '|' {
					i++
				}
				flush()
				continue
			}
			if ch == '&' {
				if i+1 < len(cmd) && cmd[i+1] == '&' {
					i++
					flush()
					continue
				}
				// 后台运行符 & 不算只读探索
				return nil, false
			}
		}
		cur.WriteByte(ch)
	}
	if inSingle || inDouble {
		return nil, false
	}
	flush()
	return segs, true
}

func tokenizeShellSegment(seg string) (tokens []string, hasWriteRedir bool) {
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(seg); i++ {
		ch := seg[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if !inSingle && ch == '\\' {
			escaped = true
			continue
		}
		if !inDouble && ch == '\'' {
			inSingle = !inSingle
			continue
		}
		if !inSingle && ch == '"' {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble {
			if ch == '>' {
				// 允许 2>/dev/null 或 2>&1 等常见 stderr 静音/合并，其余重定向均视为写入
				rest := strings.TrimSpace(seg[i:])
				if strings.HasPrefix(rest, ">/dev/null") || strings.HasPrefix(rest, ">&1") || strings.HasPrefix(rest, "> /dev/null") {
					if strings.HasPrefix(rest, ">/dev/null") {
						i += len(">/dev/null") - 1
					} else if strings.HasPrefix(rest, ">&1") {
						i += len(">&1") - 1
					} else {
						i += len("> /dev/null") - 1
					}
					if cur.String() == "2" || cur.String() == "1" {
						cur.Reset()
					}
					continue
				}
				return nil, true
			}
			if ch == ' ' || ch == '\t' {
				flush()
				continue
			}
		}
		cur.WriteByte(ch)
	}
	flush()
	return tokens, false
}

func isShellEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := tok[i]
		if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func isReadOnlySimpleCommand(head string, args []string) bool {
	switch head {
	case "ls", "cat", "head", "tail", "wc", "file", "stat", "pwd", "which", "type",
		"env", "printenv", "uname", "id", "whoami", "date", "tree", "rg", "grep",
		"egrep", "fgrep", "ag", "fd", "jq", "yq", "awk", "cut", "tr", "uniq",
		"diff", "cmp", "md5", "md5sum", "shasum", "sha256sum", "realpath",
		"dirname", "basename", "echo", "printf", "nl", "column", "xargs":
		if head == "xargs" {
			// xargs 默认可能执行写命令，仅当其子命令明确只读才放行
			for _, a := range args {
				if !strings.HasPrefix(a, "-") {
					return isReadOnlySimpleCommand(filepath.Base(a), nil)
				}
			}
			return false
		}
		return true
	case "find":
		for _, a := range args {
			switch a {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fls", "-fprint", "-fprint0", "-fprintf":
				return false
			}
		}
		return true
	case "sed":
		for _, a := range args {
			if a == "-i" || strings.HasPrefix(a, "-i") || a == "--in-place" || strings.HasPrefix(a, "--in-place=") {
				return false
			}
		}
		return true
	case "sort":
		for _, a := range args {
			if a == "-o" || strings.HasPrefix(a, "-o") || a == "--output" || strings.HasPrefix(a, "--output=") {
				return false
			}
		}
		return true
	case "git":
		// 跳过 -C <dir> / --no-pager 等全局选项找到真正子命令
		i := 0
		for i < len(args) {
			a := args[i]
			if a == "-C" || a == "--git-dir" || a == "--work-tree" || a == "-c" {
				i += 2
				continue
			}
			if strings.HasPrefix(a, "-") {
				i++
				continue
			}
			break
		}
		if i >= len(args) {
			return false
		}
		switch args[i] {
		case "status", "log", "diff", "show", "rev-parse", "ls-files", "ls-tree",
			"blame", "describe", "shortlog", "cat-file", "merge-base", "rev-list":
			return true
		case "branch", "tag", "remote":
			for _, flag := range args[i+1:] {
				if flag == "-d" || flag == "-D" || flag == "-m" || flag == "-M" || flag == "add" || flag == "remove" || flag == "set-url" {
					return false
				}
			}
			return true
		}
	}
	return false
}

// computeDiffCounts 计算旧新文本的增删行数，供工具行尾与工具组汇总的 +N −M 展示。
func computeDiffCounts(oldText, newText string) (added, removed int) {
	if oldText == newText {
		return 0, 0
	}
	splitLines := func(s string) []string {
		if s == "" {
			return nil
		}
		s = strings.TrimSuffix(s, "\n")
		return strings.Split(s, "\n")
	}
	a := splitLines(oldText)
	b := splitLines(newText)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a = a[1:]
		b = b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a = a[:len(a)-1]
		b = b[:len(b)-1]
	}
	m, n := len(a), len(b)
	if m == 0 {
		return n, 0
	}
	if n == 0 {
		return 0, m
	}
	if m*n > 250_000 {
		counts := make(map[string]int, m)
		for _, line := range a {
			counts[line]++
		}
		common := 0
		for _, line := range b {
			if counts[line] > 0 {
				counts[line]--
				common++
			}
		}
		return n - common, m - common
	}
	prev := make([]int, n+1)
	cur := make([]int, n+1)
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	lcs := prev[n]
	return n - lcs, m - lcs
}

const maxInlineDiffLines = 600

func clampLines(text string, limit int) (string, int) {
	if limit <= 0 || text == "" {
		return text, 0
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= limit {
		return text, 0
	}
	return strings.Join(lines[:limit], "\n"), len(lines) - limit
}

// buildInlineDiffState 为工具调用结果或审批卡构造高亮 DiffState：
// 使用 editor.DiffBars（左缘实色增删条）与词级行内高亮，超过 600 行温和截断防卡顿。
func buildInlineDiffState(path, oldText, newText string) (ds *editor.DiffState, fitContent bool) {
	ds, fitContent, _ = buildInlineDiffStateWithClamp(path, oldText, newText)
	return ds, fitContent
}

func buildInlineDiffStateWithClamp(path, oldText, newText string) (ds *editor.DiffState, fitContent bool, omitted int) {
	cOld, dropOld := clampLines(oldText, maxInlineDiffLines)
	cNew, dropNew := clampLines(newText, maxInlineDiffLines)
	omitted = max(dropOld, dropNew)

	oldBuf := editor.NewBuffer(cOld)
	newBuf := editor.NewBuffer(cNew)
	if lang := editor.LanguageFor(filepath.Base(path)); lang != nil {
		oldBuf.SetLanguage(lang)
		newBuf.SetLanguage(lang)
	}
	lines := max(strings.Count(cOld, "\n"), strings.Count(cNew, "\n")) + 1
	fit := lines <= 120
	return &editor.DiffState{
		Old:          oldBuf,
		New:          newBuf,
		Layout:       editor.DiffUnified,
		Inline:       editor.DiffInlineWordAlt,
		Indicators:   editor.DiffBars,
		ContextLines: 3,
		Wrap:         true,
		FitContent:   fit,
	}, fit, omitted
}

// parseReadToolOutput 解析 read 工具输出的 "%d: %s" 编号行和尾部省略说明，用于构造语法高亮 + 独立行号栏视图。
func parseReadToolOutput(raw string) (code string, startLine int, tailNote string, ok bool) {
	if strings.TrimSpace(raw) == "" {
		return "", 0, "", false
	}
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	var codeLines []string
	var notes []string
	firstNum := 0
	parsedCount := 0
	for idx, line := range lines {
		colon := strings.Index(line, ": ")
		if colon > 0 && colon <= 8 {
			numStr := strings.TrimSpace(line[:colon])
			if n, err := strconv.Atoi(numStr); err == nil && n > 0 {
				if firstNum == 0 {
					firstNum = n
				}
				codeLines = append(codeLines, line[colon+2:])
				parsedCount++
				continue
			}
		}
		// 末尾的非行号附注（例如 "… 还有 120 行"）单独收集
		if parsedCount > 0 && idx >= len(lines)-2 {
			if t := strings.TrimSpace(line); t != "" {
				notes = append(notes, t)
			}
			continue
		}
		return "", 0, "", false
	}
	if parsedCount == 0 {
		return "", 0, "", false
	}
	return strings.Join(codeLines, "\n"), firstNum, strings.Join(notes, " "), true
}

func (a *app) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision) {
	pa := &pendingApproval{
		req:    req,
		respCh: respCh,
	}
	if req.DiffPath != "" && (req.DiffOld != "" || req.DiffNew != "") {
		pa.diffState, pa.diffFits = buildInlineDiffState(req.DiffPath, req.DiffOld, req.DiffNew)
	}
	a.approvals = append(a.approvals, pa)
}

func (a *app) cancelApproval(id string) {
	for i, pa := range a.approvals {
		if pa.req.ID == id {
			a.approvals = append(a.approvals[:i], a.approvals[i+1:]...)
			if a.collapsedApprovalID == id {
				a.collapsedApprovalID = ""
			}
			return
		}
	}
}

func (a *app) resolveApproval(id string, dec agent.ApprovalDecision) {
	for i, pa := range a.approvals {
		if pa.req.ID == id {
			if pa.answering {
				return
			}
			pa.answering = true
			a.approvals = append(a.approvals[:i], a.approvals[i+1:]...)
			if a.collapsedApprovalID == id {
				a.collapsedApprovalID = ""
			}
			select {
			case pa.respCh <- dec:
			default:
			}
			return
		}
	}
}

func (a *app) hasPendingApprovalForCurrent() bool {
	for _, pa := range a.approvals {
		if pa.req.SessionID == "" || pa.req.SessionID == a.currentID {
			return true
		}
	}
	return false
}

func (a *app) requestPermissionModeChange(mode agent.PermissionMode) {
	mode = agent.NormalizePermissionMode(mode)
	if mode == a.prefs.permissionMode() {
		return
	}
	if mode == agent.PermissionFull {
		a.fullAccessConfirm = true
		return
	}
	a.prefs.PermissionMode = string(mode)
	a.savePreferences()
	if cwd := a.currentSessionCWD(); cwd != "" {
		a.refreshProjectConfigFor(cwd)
	}
}

func (a *app) confirmEnableFullAccess() {
	a.fullAccessConfirm = false
	a.prefs.PermissionMode = string(agent.PermissionFull)
	a.savePreferences()
	if cwd := a.currentSessionCWD(); cwd != "" {
		a.refreshProjectConfigFor(cwd)
	}
	a.pushToast(ui.Toast{Title: "已切换为「完全访问」权限模式"})
}

func relativeDisplayPath(cwd, rawPath string) string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return ""
	}
	if cwd != "" && filepath.IsAbs(rawPath) {
		if rel, err := filepath.Rel(cwd, rawPath); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return shortenHomePath(rawPath)
}

func formatToolCallLabel(tc *toolCallEntry, running bool, cwd string) toolCallLabel {
	raw := tc.effectiveInput()
	strField := func(k string) string {
		if v := extractToolJSONString(raw, k); v != "" {
			return v
		}
		return extractStreamedJSONString(tc.partialInput, k)
	}

	switch tc.name {
	case "read":
		fp := relativeDisplayPath(cwd, strField("path"))
		if fp == "" {
			if running {
				return toolCallLabel{verb: "正在查看文件"}
			}
			return toolCallLabel{verb: "查看文件"}
		}
		verb := "查看"
		if running {
			verb = "正在查看"
		}
		var note string
		if offset, ok := extractToolJSONInt(raw, "offset"); ok && offset > 0 {
			if limit, ok2 := extractToolJSONInt(raw, "limit"); ok2 && limit > 0 {
				note = fmt.Sprintf("(%d–%d)", offset, offset+limit-1)
			} else {
				note = fmt.Sprintf("(%d–)", offset)
			}
		}
		return toolCallLabel{verb: verb, subject: fp, note: note}
	case "write":
		fp := strField("path")
		if fp != "" {
			fp = filepath.Base(fp)
		}
		var note string
		if tc.pending && !tc.done {
			if lines := countStreamedContentLines(tc.partialInput); lines > 0 {
				note = fmt.Sprintf("已写 %d 行", lines)
			}
		}
		if fp == "" {
			if running {
				return toolCallLabel{verb: "正在新建文件", note: note}
			}
			return toolCallLabel{verb: "新建文件", note: note}
		}
		verb := "新建"
		if running {
			verb = "正在新建"
		}
		return toolCallLabel{verb: verb, subject: fp, note: note}
	case "edit":
		fp := strField("path")
		if fp != "" {
			fp = filepath.Base(fp)
		}
		if fp == "" {
			if running {
				return toolCallLabel{verb: "正在修改文件"}
			}
			return toolCallLabel{verb: "修改文件"}
		}
		verb := "修改"
		if running {
			verb = "正在修改"
		}
		return toolCallLabel{verb: verb, subject: fp}
	case "ls":
		fp := relativeDisplayPath(cwd, strField("path"))
		if fp == "" {
			// 参数还在写且尚未收到目录时，不先猜成 ./（对齐 call-words.ts locationOf）。
			if tc.pending && !tc.done {
				return toolCallLabel{verb: "正在浏览目录"}
			}
			fp = "./"
		} else if !strings.HasSuffix(fp, "/") {
			fp += "/"
		}
		verb := "浏览"
		if running {
			verb = "正在浏览"
		}
		return toolCallLabel{verb: verb, subject: fp}
	case "glob":
		// 对齐旧 Plume call-words.ts（lineNote）：模型写了 description 就直接说它，不拼动作前缀。
		if desc := strings.TrimSpace(strField("description")); desc != "" {
			return toolCallLabel{verb: desc}
		}
		pat := strings.TrimSpace(strField("pattern"))
		if pat == "" {
			if running {
				return toolCallLabel{verb: "正在查找文件"}
			}
			return toolCallLabel{verb: "查找文件"}
		}
		verb := "查找"
		if running {
			verb = "正在查找"
		}
		return toolCallLabel{verb: verb, subject: pat}
	case "grep":
		if desc := strings.TrimSpace(strField("description")); desc != "" {
			return toolCallLabel{verb: desc}
		}
		pat := strings.TrimSpace(strField("pattern"))
		if pat == "" {
			if running {
				return toolCallLabel{verb: "正在搜索内容"}
			}
			return toolCallLabel{verb: "搜索内容"}
		}
		verb := "搜索"
		if running {
			verb = "正在搜索"
		}
		return toolCallLabel{verb: verb, subject: pat}
	case "bash":
		// 对齐旧 Plume call-words.ts（lineNote）：模型写了 description 就直接说它，不拼「运行 / 正在运行」前缀。
		if desc := strings.TrimSpace(strField("description")); desc != "" {
			return toolCallLabel{verb: desc}
		}
		sub := ""
		if len(raw) > 0 {
			sub = summarizeToolInput("bash", raw)
		} else if cmd := strings.TrimSpace(strField("command")); cmd != "" {
			if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
				cmd = cmd[:idx] + " …"
			}
			if r := []rune(cmd); len(r) > 60 {
				cmd = string(r[:60]) + "…"
			}
			sub = cmd
		}
		if sub == "" {
			if running {
				return toolCallLabel{verb: "正在运行命令"}
			}
			return toolCallLabel{verb: "运行命令"}
		}
		verb := "运行"
		if running {
			verb = "正在运行"
		}
		return toolCallLabel{verb: verb, subject: sub}
	default:
		verb := toolDisplayName(tc.name)
		if running {
			verb = "正在" + verb
		}
		return toolCallLabel{verb: verb, subject: summarizeToolInput(tc.name, raw)}
	}
}

func (l toolCallLabel) plainText() string {
	var parts []string
	if l.verb != "" {
		parts = append(parts, l.verb)
	}
	if l.subject != "" {
		parts = append(parts, l.subject)
	}
	if l.note != "" {
		parts = append(parts, l.note)
	}
	return strings.Join(parts, " ")
}

// buildToolGroup 对齐旧 Plume ToolGroup.tsx：
// - 支持工作流聚合（连续 explore/files/terminal 及穿插在其中的思考合为一段 Step）；
// - 标题无框按字宽，pending 单调用不显箭头不可点开；展开/收起走 Collapse 过渡；
// - 多调用汇总句支持「思考 N 次」、末尾正在思考时尾部紧跟 LiveThought。
func (a *app) buildToolGroup(c *ui.Context, view *sessionView, groupKey string, members []toolGroupMember, p palette) {
	if len(members) == 0 {
		return
	}
	cwd := a.currentSessionCWD()
	var calls []*toolCallEntry
	var tailLiveThink *chatMessage
	completedThoughts := 0
	for _, mb := range members {
		if mb.call != nil {
			if isUnclassifiedPendingTool(mb.call) {
				continue
			}
			calls = append(calls, mb.call)
		} else if mb.thinkingMsg != nil {
			if mb.thinkingLive {
				tailLiveThink = mb.thinkingMsg
			} else {
				completedThoughts++
			}
		}
	}
	if len(calls) == 0 {
		if tailLiveThink != nil {
			a.buildThinkingBlock(c, view, tailLiveThink, true, p)
		}
		return
	}

	runningCount, failedCount, stoppedCount, deniedCount := 0, 0, 0, 0
	totalAdded, totalRemoved := 0, 0
	for _, tc := range calls {
		if !tc.done {
			runningCount++
		}
		switch {
		case tc.status == "stopped":
			stoppedCount++
		case tc.status == "denied":
			deniedCount++
		case tc.isRealFailure():
			failedCount++
		}
		totalAdded += tc.diffAdded
		totalRemoved += tc.diffRemoved
	}
	isLive := runningCount > 0 || tailLiveThink != nil
	single := len(calls) == 1 && completedThoughts == 0 && tailLiveThink == nil
	expandable := !single || !calls[0].pending || calls[0].done
	open := expandable && view.isGroupOpen(groupKey)
	if single && expandable && calls[0].expanded {
		open = true
	}

	// 只有一次调用时标题说它；跑着的这一段前面挂着推理也还是说它，跑完才收成总的那一句（对齐 ToolGroup.tsx want）。
	showOne := single || (isLive && len(calls) == 1)
	var headlinePlain string
	var singleLbl toolCallLabel
	if showOne {
		singleLbl = formatToolCallLabel(calls[0], !calls[0].done, cwd)
		headlinePlain = singleLbl.plainText()
	} else {
		thoughtFirst := members[0].thinkingMsg != nil
		headlinePlain = toolGroupHeadlineWithThoughts(calls, completedThoughts, thoughtFirst)
	}

	reduced := a.reduceMotion(c)
	wrap := ui.Column(c.Key("toolgrp-" + groupKey)).FillWidth()
	if isLive {
		// 一轮还在跑时新出现的工具组淡入（对齐旧 Plume useArrival 的 tool-fade-in，300ms --plume-e-out）；
		// 翻回历史、打开会话时已经在的组原样出现。
		animateArrivalFade(c, wrap, plumeDurationSlow, easePlumeOut, reduced)
	}
	shownHeadline := headlinePlain
	if isLive && !single {
		shownHeadline = plumeHeldKey(c, wrap, "grp-headline", headlinePlain, 650*time.Millisecond, reduced)
	}

	wrap.Children(func() {
		// 标题行：按字宽贴紧、无框无底色，悬停或展开文字深一档（对齐 .tool-group-head）。
		hdr := ui.ButtonBase(c.Key("toolgrp-hdr-"+groupKey)).AlignSelf(ui.Start).MaxWidthPercent(100).MinHeight(26).
			Padding(2, 0).AlignItems(ui.Center).Label(shownHeadline).Disabled(!expandable)
		if expandable {
			hdr.Cursor(ui.CursorPointer)
		}

		baseFg := p.inkMuted
		if (expandable && hdr.Hovered()) || open {
			baseFg = p.ink
		}
		hdr.Transition(motion.HoverColors()).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
				if single {
					iconCol := p.inkFaint
					if calls[0].isRealFailure() {
						iconCol = p.danger
					} else if (expandable && hdr.Hovered()) || open || isLive {
						iconCol = baseFg
					}
					ui.Icon(c, toolSemanticIcon(calls[0].name)).Size(13, 13).TextColor(iconCol).Shrink(0)
				}

				if isLive {
					if single {
						plumeGlideText(c, shownHeadline, 13.5, p.inkMuted, p.ink, reduced)
					} else {
						plumeSwapText(c, "grp-swap-"+groupKey, shownHeadline, 13.5, p.inkMuted, p.ink, true, reduced)
					}
				} else if single {
					a.renderToolLabelWords(c, singleLbl, baseFg, p.ink, p.inkFaint, 13.5)
				} else {
					ui.Text(c, shownHeadline).FontSize(13.5).TextColor(baseFg).SingleLine().Shrink(1).MinWidth(0)
				}

				// 末尾若有正在写的思考，在组标题后紧接 LiveThought 提示。
				if tailLiveThink != nil && runningCount == 0 {
					var elapsed time.Duration
					if !tailLiveThink.thinkingStartedAt.IsZero() {
						elapsed = max(time.Duration(0), c.Now().Sub(tailLiveThink.thinkingStartedAt))
						c.After(250 * time.Millisecond)
					}
					word := liveThinkingWord(elapsed)
					ui.Box(c).Size(2, 2).Radius(1).Background(p.inkFaint.Alpha(0.45)).Shrink(0)
					plumeRollText(c, "grp-think-"+groupKey, word, 12.5, p.inkFaint, p.ink, true, reduced)
					if elapsed >= time.Second {
						ui.Text(c, formatElapsed(elapsed)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				}

				if !isLive {
					statusMark := ""
					if failedCount > 0 {
						statusMark = "failed"
					} else if single {
						statusMark = calls[0].status
					} else if stoppedCount > 0 && stoppedCount == len(calls) {
						statusMark = "stopped"
					} else if deniedCount > 0 && deniedCount == len(calls) {
						statusMark = "denied"
					}
					a.renderToolMarks(c, statusMark, totalAdded, totalRemoved, p)
				}

				if expandable {
					rotatingChevron(c, open, 12, baseFg.Alpha(0.80), 0.25, reduced)
				}
			})
		})
		// 卡片上一帧露出的高度；OnClick 在这次构建完才跑，读得到下面赋的值。
		var cardShown float32
		if expandable {
			hdr.OnClick(func() {
				next := !open
				shrinking := float32(0)
				if !next {
					shrinking = cardShown
				}
				view.holdTranscript(c.Now(), shrinking)
				view.setGroupOpen(groupKey, next)
				if single {
					calls[0].expanded = next
				}
			})
		}

		// 展开后才出现带框卡片（.tool-group-card），高度随 Collapse 长出、收回。
		if expandable {
			cardShown = plumeCollapse(c, "toolgrp-body-"+groupKey, open, reduced, func() {
				ui.Box(c).FillWidth().Padding(6, 0, 0, 0).Children(func() {
					card := ui.Column(c.Key("toolgrp-card-"+groupKey)).FillWidth().Radius(p.rCard).
						Border(1, p.line).Clip()
					card.Children(func() {
						if single {
							ui.Box(c).FillWidth().Padding(8).Children(func() {
								a.buildToolCallDetail(c, groupKey+"-single", calls[0], cwd, p)
							})
							return
						}
						// 卡片打开时已经有几行：之后在跑的这一轮里新来的行才淡入（对齐旧 Plume useArrival）。
						rowsAtOpen := ui.Local(card, "rows-at-open", func() int { return -1 })
						rowIdx := 0
						for _, mb := range members {
							isCall := mb.call != nil && !isUnclassifiedPendingTool(mb.call)
							isThought := mb.call == nil && mb.thinkingMsg != nil
							if !isCall && !isThought {
								continue
							}
							idx := rowIdx
							rowIdx++
							rowWrap := ui.Box(c.Key(fmt.Sprintf("toolgrp-row-%s-%d", groupKey, idx))).FillWidth()
							if isLive && *rowsAtOpen >= 0 && idx >= *rowsAtOpen {
								animateArrivalFade(c, rowWrap, plumeDurationSlow, easePlumeOut, reduced)
							}
							rowWrap.Children(func() {
								if isCall {
									a.buildToolCallRow(c, view, groupKey, idx, mb.call, cwd, p)
								} else {
									a.buildInlineGroupThought(c, view, groupKey, idx, mb.thinkingMsg, mb.thinkingLive, p)
								}
							})
						}
						*rowsAtOpen = max(*rowsAtOpen, rowIdx)
					})
				})
			})
		}
	})
}

func (a *app) buildInlineGroupThought(c *ui.Context, view *sessionView, groupKey string, idx int, m *chatMessage, live bool, p palette) {
	box := ui.Box(c.Key(fmt.Sprintf("tthink-%s-%d-%d", groupKey, idx, m.id))).FillWidth().Padding(4, 10)
	if idx > 0 {
		box.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
	}
	box.Children(func() {
		a.buildThinkingBlock(c, view, m, live, p)
	})
}

func (a *app) renderToolLabelWords(c *ui.Context, lbl toolCallLabel, verbCol, subjectCol, noteCol ui.Color, fontSize float32) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if lbl.verb != "" {
			vt := ui.Text(c, lbl.verb).FontSize(fontSize).TextColor(verbCol).SingleLine()
			if lbl.subject == "" {
				vt.Shrink(1).MinWidth(0)
			} else {
				vt.Shrink(0)
			}
		}
		if lbl.subject != "" {
			ui.Text(c, lbl.subject).FontSize(fontSize).TextColor(subjectCol).SingleLine().Shrink(1).MinWidth(0)
		}
		if lbl.note != "" {
			ui.Text(c, lbl.note).FontSize(fontSize - 0.5).TextColor(noteCol).FontFeatures("tnum").SingleLine().Shrink(0)
		}
	})
}

func (a *app) renderToolMarks(c *ui.Context, status string, added, removed int, p palette) {
	switch status {
	case "failed":
		ui.Text(c, "失败").FontSize(12.5).TextColor(p.danger).SingleLine().Shrink(0)
	case "stopped":
		ui.Text(c, "已停止").FontSize(12.5).TextColor(p.inkFaint).SingleLine().Shrink(0)
	case "denied":
		ui.Text(c, "已取消").FontSize(12.5).TextColor(p.inkFaint).SingleLine().Shrink(0)
	}
	diffStat(c, p, added, removed, 12, 4, false, false)
}

func (a *app) buildToolCallRow(c *ui.Context, view *sessionView, groupKey string, idx int, tc *toolCallEntry, cwd string, p palette) {
	itemKey := fmt.Sprintf("tcall-%s-%d-%s", groupKey, idx, tc.id)
	running := !tc.done
	expandable := !tc.pending || tc.done
	lbl := formatToolCallLabel(tc, running, cwd)

	reduced := a.reduceMotion(c)
	item := ui.Column(c.Key(itemKey)).FillWidth()
	if idx > 0 {
		item.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
	}
	item.Children(func() {
		row := ui.ButtonBase(c.Key(itemKey+"-row")).FillWidth().MinHeight(32).Padding(5, 10).
			AlignItems(ui.Center).Label(lbl.plainText()).Disabled(!expandable).Transition(motion.HoverColors())
		if expandable {
			row.Cursor(ui.CursorPointer)
		}
		hovered := expandable && row.Hovered()
		if hovered {
			row.Background(p.cardHover)
		}

		// 对齐 tool-group.css：跑完的行淡一档、对象略深一档；开跑/展开/悬停的行正文色。
		verbCol, subjectCol := p.inkFaint, p.inkMuted
		if running || tc.expanded || hovered {
			verbCol, subjectCol = p.ink, p.ink
		}
		iconCol := p.inkFaint
		if tc.isRealFailure() {
			iconCol = p.danger
		} else if running || tc.expanded || hovered {
			iconCol = p.ink
		}

		row.Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				if running {
					drawStatusSpinner(c, 13, p.ink, reduced)
				} else {
					ui.Icon(c, toolSemanticIcon(tc.name)).Size(13, 13).TextColor(iconCol).Shrink(0)
				}

				if running {
					plumeGlideText(c, lbl.plainText(), 13.5, p.inkMuted, p.ink, reduced)
				} else {
					a.renderToolLabelWords(c, lbl, verbCol, subjectCol, p.inkFaint, 13.5)
					statusMark := tc.status
					if tc.isRealFailure() {
						statusMark = "failed"
					}
					a.renderToolMarks(c, statusMark, tc.diffAdded, tc.diffRemoved, p)
				}

				if expandable {
					rotatingChevron(c, tc.expanded, 11.5, p.inkFaint, 0.25, reduced)
				}

				// 跑着的那一行行尾数着跑了几秒，靠右（对齐 .tool-row-elapsed）。
				if running && !tc.startedAt.IsZero() {
					ui.Spacer(c)
					elapsed := max(time.Duration(0), c.Now().Sub(tc.startedAt))
					c.After(time.Second - elapsed%time.Second)
					ui.Text(c, formatElapsed(elapsed)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
			})
		})
		// 详情上一帧露出的高度；OnClick 在这次构建完才跑，读得到下面赋的值。
		var detailShown float32
		if expandable {
			row.OnClick(func() {
				shrinking := float32(0)
				if tc.expanded {
					shrinking = detailShown
				}
				view.holdTranscript(c.Now(), shrinking)
				tc.expanded = !tc.expanded
			})
		}

		if expandable {
			detailShown = plumeCollapse(c, itemKey+"-body", tc.expanded, reduced, func() {
				ui.Box(c).FillWidth().Padding(0, 8, 8, 8).Children(func() {
					a.buildToolCallDetail(c, itemKey, tc, cwd, p)
				})
			})
		}
	})
}

func (a *app) buildToolCallDetail(c *ui.Context, itemKey string, tc *toolCallEntry, cwd string, p palette) {
	rawInput := tc.effectiveInput()
	ui.Column(c.Key(itemKey + "-detail")).FillWidth().Gap(6).Children(func() {
		// 1. edit / write 带前后文本：路径行 + 内嵌 DiffView（DiffBars 左缘色条 + 词级差异）。
		if tc.diffPath != "" && (tc.diffOld != "" || tc.diffNew != "") {
			if tc.diffState == nil {
				tc.diffState, tc.diffFits, tc.diffTruncated = buildInlineDiffStateWithClamp(tc.diffPath, tc.diffOld, tc.diffNew)
			}
			diffPath := tc.diffPath
			a.buildToolPathHeader(c, itemKey+"-diffpath", relativeDisplayPath(cwd, diffPath), diffPath, p)
			tc.diffState.Theme = a.plumeEditorTheme(p, p.shell)
			tc.diffState.Font = ui.Font{Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
			box := ui.Box(c.Key(itemKey+"-diffbox")).FillWidth().Radius(p.rBtn).Border(1, p.lineSoft).Background(p.shell).Clip()
			if !tc.diffFits {
				box.Height(260)
				diffState := tc.diffState
				guardNestedEditorScroll(c, box, diffState.ScrollY)
			}
			box.Children(func() {
				dv := editor.DiffView(c.Key(itemKey+"-diff"), tc.diffState).FillWidth()
				if !tc.diffFits {
					dv.FillHeight()
				}
			})
			if tc.diffTruncated > 0 {
				ui.Text(c, fmt.Sprintf("改动较长，已省略后 %d 行，点击上方路径可在文件面板查看完整内容。", tc.diffTruncated)).
					FontSize(11.5).TextColor(p.inkFaint)
			}
			return
		}

		// 2. read 工具：路径头 + 语法高亮只读 editor.View（带独立行号栏，复制不粘行号）。
		if tc.name == "read" {
			fp := extractToolJSONString(rawInput, "path")
			resolved := fp
			if resolved != "" && !filepath.IsAbs(resolved) && cwd != "" {
				resolved = filepath.Join(cwd, resolved)
			}
			if resolved != "" {
				a.buildToolPathHeader(c, itemKey+"-readpath", relativeDisplayPath(cwd, resolved), resolved, p)
			}
			if tc.done && !tc.isError && tc.result != "" {
				if !tc.readEdParsed {
					tc.readEdParsed = true
					if code, _, note, ok := parseReadToolOutput(tc.result); ok {
						buf := editor.NewBuffer(code)
						if lang := editor.LanguageFor(filepath.Base(resolved)); lang != nil {
							buf.SetLanguage(lang)
						}
						visualRows := 0
						for _, line := range strings.Split(code, "\n") {
							visualRows += max(1, (len(line)+71)/72)
						}
						fit := visualRows <= 18
						tc.readEdFits = fit
						tc.readEdTailNote = note
						tc.readEdState = &editor.State{
							Buffer:          buf,
							ReadOnly:        true,
							SoftWrap:        true,
							LineNumbers:     editor.LineNumbersOn,
							NoFolding:       true,
							NoActiveLine:    true,
							NoScrollPastEnd: true,
							FitContent:      fit,
						}
					}
				}
				if tc.readEdState != nil {
					tc.readEdState.Theme = a.plumeEditorTheme(p, p.shell)
					tc.readEdState.Font = ui.Font{Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
					tc.readEdState.LineHeight = 1.5
					edBox := ui.Box(c.Key(itemKey+"-readbox")).FillWidth().Radius(p.rBtn).Border(1, p.lineSoft).Background(p.shell).Clip()
					if !tc.readEdFits {
						edBox.Height(260)
						readEdState := tc.readEdState
						guardNestedEditorScroll(c, edBox, readEdState.ScrollY)
					}
					edBox.Children(func() {
						ev := editor.View(c.Key(itemKey+"-readview"), tc.readEdState).FillWidth()
						if !tc.readEdFits {
							ev.FillHeight()
						}
					})
					if tc.readEdTailNote != "" {
						ui.Text(c, tc.readEdTailNote).FontSize(12).TextColor(p.inkFaint)
					}
					return
				}
			}
		}

		// 3. bash 命令框（对齐 CommandBox：$ 淡色前缀 + shell 词法着色 + 悬停复制按钮）。
		if tc.name == "bash" {
			cmd := extractToolJSONString(rawInput, "command")
			if cmd == "" {
				cmd = extractStreamedJSONString(tc.partialInput, "command")
			}
			if cmd != "" {
				a.buildCommandCodeBox(c, itemKey+"-cmd", cmd, &tc.copiedUntil, p)
			}
		} else if tc.name != "read" && len(rawInput) > 0 && string(bytes.TrimSpace(rawInput)) != "{}" {
			// 4. 通用工具（ls / glob / grep 等）：展示带 JSON 词法着色的参数框（对齐 JsonBox）。
			a.buildJSONCodeBox(c, itemKey+"-args", rawInput, p)
		}

		// 5. 输出区：运行中展示实时流式输出 + 计时；完成后展示带悬停复制键的输出框（上限 20,000 字）。
		const maxOutputRunes = 20000
		if !tc.done {
			if tc.liveOutput != "" {
				a.buildToolOutputBox(c, itemKey+"-liveout", tc.liveOutput, false, &tc.outCopiedUntil, maxOutputRunes, p)
			}
			elapsedText := "等待输出…"
			if !tc.startedAt.IsZero() {
				elapsed := max(time.Duration(0), c.Now().Sub(tc.startedAt))
				c.After(time.Second - elapsed%time.Second)
				elapsedText = "运行中 · " + formatElapsed(elapsed)
			}
			ui.Text(c, elapsedText).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum")
			return
		}
		if tc.result != "" {
			a.buildToolOutputBox(c, itemKey+"-out", tc.result, tc.isRealFailure(), &tc.outCopiedUntil, maxOutputRunes, p)
			return
		}
		switch tc.status {
		case "stopped":
			ui.Text(c, "已停止").FontSize(12).TextColor(p.inkFaint)
		case "denied":
			ui.Text(c, "已取消").FontSize(12).TextColor(p.inkFaint)
		default:
			ui.Text(c, "没有输出").FontSize(12).TextColor(p.inkFaint)
		}
	})
}

func (a *app) buildToolOutputBox(c *ui.Context, key, raw string, isErr bool, copiedUntil *time.Time, maxRunes int, p palette) {
	out := raw
	if r := []rune(out); len(r) > maxRunes {
		out = string(r[:maxRunes]) + "\n…（输出过长，已截断显示）"
	}
	col := p.ink
	if isErr {
		col = p.danger
	}
	copied := copiedUntil != nil && c.Now().Before(*copiedUntil)
	if copied {
		c.After(copiedUntil.Sub(c.Now()))
	}
	// 对齐旧 Plume ToolBody.tsx Output：输出区无背景色、无外框，直接以等宽文本呈现。
	wrap := ui.Box(c.Key(key + "-wrap")).FillWidth()
	hovered := wrap.Hovered()
	wrap.Children(func() {
		sc := ui.Scroll(c.Key(key + "-scroll")).FillWidth().MaxHeight(300)
		guardNestedScroll(sc)
		sc.Children(func() {
			// 右侧为滚动条轨道（8px）与悬停复制按钮（22px，Right(15)）留出余量，避免互相遮挡。
			ui.Box(c).FillWidth().Padding(2, 40, 2, 2).Children(func() {
				ui.Text(c, out).Font("monospace").FontSize(max(float32(11.5), a.prefs.codeFontSizeValue()-1)).
					LineHeight(1.5).TextColor(col).Selectable()
			})
		})
		if hovered || copied {
			btn, _ := copyIconButton(c, p, copyButtonSpec{
				key:      key + "-copy",
				label:    "复制输出",
				text:     raw,
				until:    copiedUntil,
				size:     22,
				iconSize: 12,
				radius:   p.rSM,
			})
			btn.Absolute().Top(2).Right(15)
		}
	})
}

func (a *app) buildToolPathHeader(c *ui.Context, key, shownPath, openPath string, p palette) {
	btn := ui.ButtonBase(c.Key(key)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(22).Padding(0, 4).
		Radius(p.rSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("打开文件：" + shownPath).Tooltip("在预览面板打开").
		Transition(motion.HoverColors())
	fg := p.inkFaint
	if btn.Hovered() {
		btn.Background(p.cardHover)
		fg = p.ink
	}
	btn.Children(func() {
		ui.Text(c, shownPath).Font("monospace").FontSize(11.5).TextColor(fg).SingleLine().TruncateMiddle()
	})
	btn.OnClick(func() { a.openFilePreview(c, openPath) })
}

func (a *app) buildCommandCodeBox(c *ui.Context, key, cmd string, copiedUntil *time.Time, p palette) {
	// 右侧常驻留出复制按钮的位置：按钮悬停才出现，若参与排版会挤窄命令文字、让折行来回跳。
	// 对齐旧 Plume CommandBox：沿用页面底色，不铺 Markdown 代码块的下沉灰底。
	box := ui.Row(c.Key(key)).FillWidth().Padding(6, 32, 6, 10).Gap(6).Radius(p.rBtn).
		Border(1, p.lineSoft).AlignItems(ui.Start)
	copied := copiedUntil != nil && c.Now().Before(*copiedUntil)
	if copied {
		c.After(copiedUntil.Sub(c.Now()))
	}
	codeSize := max(float32(11.5), a.prefs.codeFontSizeValue()-1)
	spans := tokenizeShellSpans(cmd, codeSize, a.replyMarkdownTheme(p).CodeColors, p)
	box.Children(func() {
		ui.Text(c, "$").Font("monospace").FontSize(codeSize).LineHeight(1.5).TextColor(p.inkFaint).Shrink(0)
		ui.RichText(c, spans...).LineHeight(1.5).Selectable().Grow(1).MinWidth(0)
		if box.Hovered() || copied {
			btn, _ := copyIconButton(c, p, copyButtonSpec{
				key:      key + "-copy",
				label:    "复制命令",
				text:     cmd,
				until:    copiedUntil,
				size:     22,
				iconSize: 12,
				radius:   p.rSM,
			})
			btn.Absolute().Top(6).Right(6)
		}
	})
}

func (a *app) buildJSONCodeBox(c *ui.Context, key string, raw json.RawMessage, p palette) {
	var pretty bytes.Buffer
	src := strings.TrimSpace(string(raw))
	if json.Indent(&pretty, raw, "", "  ") == nil {
		src = pretty.String()
	}
	if src == "" || src == "{}" {
		return
	}
	codeSize := max(float32(11.5), a.prefs.codeFontSizeValue()-1)
	spans := tokenizeJSONSpans(src, codeSize, a.replyMarkdownTheme(p).CodeColors, p)
	sc := ui.Scroll(c.Key(key)).FillWidth().MaxHeight(160).Radius(p.rBtn).Border(1, p.lineSoft)
	guardNestedScroll(sc)
	sc.Children(func() {
		ui.Box(c).FillWidth().Padding(7, 10).Children(func() {
			ui.RichText(c, spans...).LineHeight(1.5).Selectable()
		})
	})
}

const (
	// nestedScrollIdleGap 区分“同一波连续滚动推到边界”与“停顿后再次主动滚动”。
	nestedScrollIdleGap = 220 * time.Millisecond
	// nestedScrollMomentumGap 容忍连续惯性帧间隔（macOS 触控板惯性约 8–16ms 一帧）。
	nestedScrollMomentumGap = 500 * time.Millisecond
	// nestedScrollWheelGlideWindow 覆盖 MyGo 鼠标滚轮平滑动画时长（150ms），避免连滚提前穿透外层。
	nestedScrollWheelGlideWindow = 160 * time.Millisecond
)

// nestedScrollLock 阻止内嵌滚动区在单次滑动或惯性滑到底/到顶时顺带滚走外层对话流；
// 仅在停顿后或惯性结束后再次主动滚动时才放行给外层容器。
type nestedScrollLock struct {
	lockDir         int
	lastEventAt     time.Time
	lastWasMomentum bool
	glideDir        int
	glideTarget     float64
	glideUntil      time.Time
	lastPos         float64
	posInit         bool
}

func guardNestedScroll(sc ui.Element) {
	st := ui.Local(sc, "scroll-state", func() ui.ScrollState { return ui.ScrollState{} })
	sc.TrackScroll(st)
	lock := ui.Local(sc, "scroll-lock", func() nestedScrollLock { return nestedScrollLock{} })
	sc.HandleInput(func(ev ui.InputEvent) bool {
		return lock.handleScroll(ev, float64(st.Y), float64(st.MaxY))
	})
}

func guardNestedEditorScroll(c *ui.Context, box ui.Element, scrollY func() float64) {
	lock := ui.Local(box, "scroll-lock", func() nestedScrollLock { return nestedScrollLock{} })
	lock.observePosition(c.Now(), scrollY())
	box.HandleInput(func(ev ui.InputEvent) bool {
		return lock.handleBubbledScroll(ev, scrollY())
	})
}

func isVerticalScrollInput(ev ui.InputEvent) bool {
	if ev.Kind != ui.InputScroll || ev.DY == 0 {
		return false
	}
	// Shift + 滚轮在 MyGo 内会被转成横向滚动，不纳入竖向边界锁。
	if ev.Mods&ui.Shift != 0 && ev.DX == 0 {
		return false
	}
	return true
}

func (l *nestedScrollLock) handleScroll(ev ui.InputEvent, pos, maxY float64) bool {
	if !isVerticalScrollInput(ev) {
		return false
	}
	if maxY <= 0.5 {
		l.lockDir = 0
		l.glideDir = 0
		return false
	}
	dir := 1
	if ev.DY < 0 {
		dir = -1
	}

	effectivePos := pos
	if !ev.Precise && l.glideDir == dir && ev.Time.Before(l.glideUntil) {
		if dir > 0 && l.glideTarget > effectivePos {
			effectivePos = l.glideTarget
		} else if dir < 0 && l.glideTarget < effectivePos {
			effectivePos = l.glideTarget
		}
	}

	canMove := (dir > 0 && effectivePos < maxY-0.5) || (dir < 0 && effectivePos > 0.5)
	if canMove {
		l.lockDir = dir
		l.lastEventAt = ev.Time
		l.lastWasMomentum = ev.Momentum
		if !ev.Precise {
			l.glideDir = dir
			l.glideTarget = max(0, min(effectivePos+float64(ev.DY), maxY))
			l.glideUntil = ev.Time.Add(nestedScrollWheelGlideWindow)
		} else {
			l.glideDir = 0
		}
		return false
	}

	return l.handleBoundaryHit(ev, dir)
}

func (l *nestedScrollLock) observePosition(now time.Time, pos float64) {
	if !l.posInit {
		l.lastPos = pos
		l.posInit = true
		return
	}
	delta := pos - l.lastPos
	if delta > 0.5 {
		l.lockDir = 1
		l.lastEventAt = now
		l.lastWasMomentum = false
		l.lastPos = pos
	} else if delta < -0.5 {
		l.lockDir = -1
		l.lastEventAt = now
		l.lastWasMomentum = false
		l.lastPos = pos
	}
}

func (l *nestedScrollLock) handleBubbledScroll(ev ui.InputEvent, pos float64) bool {
	if !isVerticalScrollInput(ev) {
		return false
	}
	l.observePosition(ev.Time, pos)
	dir := 1
	if ev.DY < 0 {
		dir = -1
	}
	return l.handleBoundaryHit(ev, dir)
}

func (l *nestedScrollLock) handleBoundaryHit(ev ui.InputEvent, dir int) bool {
	if l.lockDir != dir {
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	gap := ev.Time.Sub(l.lastEventAt)
	if ev.Momentum {
		if gap < nestedScrollMomentumGap {
			l.lastEventAt = ev.Time
			l.lastWasMomentum = true
			return true
		}
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	if l.lastWasMomentum || gap >= nestedScrollIdleGap {
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	l.lastEventAt = ev.Time
	l.lastWasMomentum = false
	return true
}

// tokenizeShellSpans 对齐旧 Plume detail/tokens.ts tokenizeShell：对命令名、flag、字符串、变量、运算符和注释做词法着色。
func tokenizeShellSpans(cmd string, size float32, ct *editor.Theme, p palette) []ui.Span {
	colOf := func(kind editor.TokenKind, fallback ui.Color) ui.Color {
		if ct != nil && ct.Tokens[kind].Color.A > 0 {
			return ct.Tokens[kind].Color
		}
		return fallback
	}
	colCmd := colOf(editor.TokenFunction, p.ink)
	colFlag := colOf(editor.TokenProperty, p.inkMuted)
	colStr := colOf(editor.TokenString, p.ok)
	colVar := colOf(editor.TokenVariable, p.accent)
	colOp := colOf(editor.TokenOperator, p.violet)
	colNum := colOf(editor.TokenNumber, p.accent)
	colCmt := colOf(editor.TokenComment, p.inkFaint)
	colPlain := p.ink

	var out []ui.Span
	emit := func(text string, col ui.Color) {
		if text == "" {
			return
		}
		out = append(out, ui.Span{Text: text, Font: "monospace", Size: size, Color: col})
	}

	atCmdStart := true
	n := len(cmd)
	for i := 0; i < n; {
		ch := cmd[i]
		// 空白
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			j := i + 1
			for j < n && (cmd[j] == ' ' || cmd[j] == '\t' || cmd[j] == '\r' || cmd[j] == '\n') {
				if cmd[j] == '\n' {
					atCmdStart = true
				}
				j++
			}
			if ch == '\n' {
				atCmdStart = true
			}
			emit(cmd[i:j], colPlain)
			i = j
			continue
		}
		// 注释
		if ch == '#' && (i == 0 || cmd[i-1] == ' ' || cmd[i-1] == '\t' || cmd[i-1] == '\n') {
			j := i + 1
			for j < n && cmd[j] != '\n' {
				j++
			}
			emit(cmd[i:j], colCmt)
			i = j
			continue
		}
		// 字符串
		if ch == '\'' || ch == '"' {
			quote := ch
			j := i + 1
			for j < n {
				if quote == '"' && cmd[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if cmd[j] == quote {
					j++
					break
				}
				j++
			}
			emit(cmd[i:j], colStr)
			atCmdStart = false
			i = j
			continue
		}
		// 运算符
		if ch == '|' || ch == '&' || ch == ';' || ch == '>' || ch == '<' {
			j := i + 1
			if j < n && (cmd[j] == ch || (ch == '>' && cmd[j] == '&')) {
				j++
			}
			emit(cmd[i:j], colOp)
			if ch == '|' || ch == '&' || ch == ';' {
				atCmdStart = true
			}
			i = j
			continue
		}
		// 环境变量 $VAR / ${VAR}
		if ch == '$' {
			j := i + 1
			if j < n && cmd[j] == '{' {
				for j < n && cmd[j] != '}' {
					j++
				}
				if j < n {
					j++
				}
			} else {
				for j < n && (cmd[j] == '_' || unicode.IsLetter(rune(cmd[j])) || unicode.IsDigit(rune(cmd[j]))) {
					j++
				}
			}
			emit(cmd[i:j], colVar)
			atCmdStart = false
			i = j
			continue
		}
		// 常规词
		j := i + 1
		for j < n && !strings.ContainsRune(" \t\r\n|&;><'\"#", rune(cmd[j])) {
			j++
		}
		word := cmd[i:j]
		switch {
		case atCmdStart && !isShellEnvAssign(word):
			emit(word, colCmd)
			atCmdStart = false
		case strings.HasPrefix(word, "-"):
			emit(word, colFlag)
		case isAllDigits(word):
			emit(word, colNum)
		default:
			emit(word, colPlain)
			if !isShellEnvAssign(word) {
				atCmdStart = false
			}
		}
		i = j
	}
	return out
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// tokenizeJSONSpans 对齐旧 Plume detail/tokens.ts tokenizeJson：对 JSON key/string/number/keyword/标点着色。
func tokenizeJSONSpans(src string, size float32, ct *editor.Theme, p palette) []ui.Span {
	colOf := func(kind editor.TokenKind, fallback ui.Color) ui.Color {
		if ct != nil && ct.Tokens[kind].Color.A > 0 {
			return ct.Tokens[kind].Color
		}
		return fallback
	}
	colKey := colOf(editor.TokenProperty, p.accent)
	colStr := colOf(editor.TokenString, p.ok)
	colNum := colOf(editor.TokenNumber, p.accent)
	colKw := colOf(editor.TokenKeyword, p.violet)
	colPunc := colOf(editor.TokenPunctuation, p.inkFaint)

	var out []ui.Span
	emit := func(text string, col ui.Color) {
		if text == "" {
			return
		}
		out = append(out, ui.Span{Text: text, Font: "monospace", Size: size, Color: col})
	}
	n := len(src)
	for i := 0; i < n; {
		ch := src[i]
		if ch == '"' {
			j := i + 1
			for j < n {
				if src[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if src[j] == '"' {
					j++
					break
				}
				j++
			}
			k := j
			for k < n && (src[k] == ' ' || src[k] == '\t') {
				k++
			}
			if k < n && src[k] == ':' {
				emit(src[i:j], colKey)
			} else {
				emit(src[i:j], colStr)
			}
			i = j
			continue
		}
		if (ch >= '0' && ch <= '9') || (ch == '-' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			j := i + 1
			for j < n && strings.ContainsRune("0123456789.eE+-", rune(src[j])) {
				j++
			}
			emit(src[i:j], colNum)
			i = j
			continue
		}
		if strings.HasPrefix(src[i:], "true") {
			emit("true", colKw)
			i += 4
			continue
		}
		if strings.HasPrefix(src[i:], "false") {
			emit("false", colKw)
			i += 5
			continue
		}
		if strings.HasPrefix(src[i:], "null") {
			emit("null", colKw)
			i += 4
			continue
		}
		if strings.ContainsRune("{}[]:,", rune(ch)) {
			emit(src[i:i+1], colPunc)
			i++
			continue
		}
		j := i + 1
		for j < n && !strings.ContainsRune("\"{}[]:,-0123456789tfn", rune(src[j])) {
			j++
		}
		emit(src[i:j], p.inkMuted)
		i = j
	}
	return out
}

func approvalKindLabel(toolName string) string {
	switch toolName {
	case "bash":
		return "执行命令"
	case "write":
		return "写入文件"
	case "edit":
		return "修改文件"
	case "read", "ls", "glob", "grep":
		return "读取文件"
	default:
		return ""
	}
}

// buildApprovalBanner 对齐旧 Plume ApprovalFrame.tsx + ApprovalOverlay.tsx：
// 92% 毛玻璃 + 浅色顶边 1px 内高光 + 整条可折叠标题栏 + 失效倒计时 + 类型标签与 +N + 「拒绝推左 / 克制黑底允许一次推右」。
func (a *app) buildApprovalBanner(c *ui.Context, p palette) {
	if len(a.approvals) == 0 {
		return
	}
	var current []*pendingApproval
	var other *pendingApproval
	for _, pa := range a.approvals {
		if pa.req.SessionID == "" || pa.req.SessionID == a.currentID {
			current = append(current, pa)
		} else if other == nil {
			other = pa
		}
	}

	if len(current) == 0 && other != nil {
		sid := other.req.SessionID
		title := a.sessionTitleByID(sid)
		ui.Row(c.Key("approval-other-banner")).FillWidth().Padding(8, 12).Gap(8).Radius(p.rCard).
			Background(p.float).Border(1, p.line).AlignItems(ui.Center).
			Transition(plumeCollapseTransition()).Children(func() {
			ui.Icon(c, iconTriangleAlert).Size(15, 15).TextColor(p.accent).Shrink(0)
			ui.Text(c, fmt.Sprintf("来自「%s」的请求：%s", title, other.req.Title)).
				FontSize(13).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
			a.gitSmallPillButton(c, "approval-jump", "前往审批", p, false, func() {
				a.openSession(sid)
			})
		})
		return
	}
	if len(current) == 0 {
		return
	}

	pa := current[0]
	req := pa.req
	extraCount := len(current) - 1
	collapsed := a.collapsedApprovalID == req.ID
	kindLabel := approvalKindLabel(req.ToolName)

	var expiryText string
	if !pa.expiresAt.IsZero() {
		rem := pa.expiresAt.Sub(c.Now())
		if rem > 0 {
			secs := int(rem.Seconds())
			expiryText = fmt.Sprintf("%d:%02d 后失效", secs/60, secs%60)
			c.After(time.Second - rem%time.Second)
		}
	}

	card := ui.Column(c.Key("approval-card-"+req.ID)).FillWidth().Radius(p.rCard).
		Border(1, p.line).Clip().
		Transition(plumeCollapseTransition()).Role(ui.RoleDialog).Label("操作审批：" + req.Title)
	if p.dark {
		card.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, 0.50)).
			Shadow(0, 1, 6, -2, ui.RGBA(0, 0, 0, 0.38))
	} else {
		card.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, 0.14)).
			Shadow(0, 1, 6, -2, ui.RGBA(0, 0, 0, 0.08))
	}
	reduced := a.reduceMotion(c)
	glassTint := p.float.Alpha(0.92)
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		drawFrostedSurface(painter, r, 12, glassTint, p.float.Alpha(0.96), p.rCard)
		if !p.dark {
			// 浅色玻璃卡片顶部 1px 内高光（对齐 --plume-shadow-glass inset highlight）。
			painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: 1}, ui.RGBA(255, 255, 255, 0.45), 0)
		}
	})

	card.Children(func() {
		toggleLabel := "收起确认卡片"
		if collapsed {
			toggleLabel = "展开确认卡片"
		}
		hdr := ui.ButtonBase(c.Key("approval-head-"+req.ID)).FillWidth().Padding(10, 16).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(toggleLabel).Tooltip(req.Title)
		hdr.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconTriangleAlert).Size(15, 15).TextColor(p.accent).Shrink(0)
				ui.Text(c, req.Title).FontSize(14).FontWeight(500).TextColor(p.ink).MaxLines(2).Grow(1).MinWidth(0)
				if kindLabel != "" {
					ui.Text(c, kindLabel).FontSize(12).TextColor(p.inkFaint).SingleLine().Shrink(0)
				}
				if expiryText != "" {
					ui.Text(c, expiryText).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				if extraCount > 0 {
					ui.Text(c, fmt.Sprintf("+%d", extraCount)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				caretCol := p.inkFaint
				if hdr.Hovered() {
					caretCol = p.ink
				}
				ui.Box(c).Size(24, 24).Center().Shrink(0).Children(func() {
					rotatingChevron(c, !collapsed, 14, caretCol, 0, reduced)
				})
			})
		})
		hdr.OnClick(func() {
			if a.collapsedApprovalID == req.ID {
				a.collapsedApprovalID = ""
			} else {
				a.collapsedApprovalID = req.ID
			}
		})

		plumeCollapsibleBlock(c, "approval-collapse-"+req.ID, !collapsed, reduced, func() {
			ui.Scroll(c.Key("approval-body-scroll-" + req.ID)).FillWidth().MaxHeight(260).Children(func() {
				ui.Column(c).FillWidth().Padding(4, 16, 10, 16).Gap(8).Children(func() {
					if req.Reason != "" && strings.TrimSpace(req.Reason) != strings.TrimSpace(req.Detail) {
						ui.Text(c, req.Reason).FontSize(13.5).LineHeight(1.5).TextColor(p.ink)
					}
					if pa.diffState != nil {
						pa.diffState.Theme = a.plumeEditorTheme(p, p.shell)
						pa.diffState.Font = ui.Font{Size: max(float32(11.5), a.prefs.codeFontSizeValue()-1)}
						diffBox := ui.Box(c.Key("approval-diffbox-"+req.ID)).FillWidth().Radius(p.rBtn).
							Border(1, p.lineSoft).Background(p.shell).Clip()
						if !pa.diffFits {
							diffBox.Height(220)
						} else {
							diffBox.MaxHeight(240)
						}
						diffBox.Children(func() {
							dv := editor.DiffView(c.Key("approval-diff-"+req.ID), pa.diffState).FillWidth()
							if !pa.diffFits {
								dv.FillHeight()
							}
						})
					} else if req.Detail != "" {
						if req.ToolName == "bash" {
							a.buildCommandCodeBox(c, "approval-cmd-"+req.ID, req.Detail, &pa.copiedUntil, p)
						} else {
							ui.Box(c).FillWidth().Padding(8, 10).Radius(p.rBtn).Border(1, p.lineSoft).Children(func() {
								ui.Text(c, req.Detail).Font("monospace").FontSize(12).LineHeight(1.5).TextColor(p.inkMuted).Selectable()
							})
						}
					}
				})
			})

			// 按钮栏：「拒绝」推到最左，「允许一次」采用原版克制 bg-ink text-shell 实底。
			reqID := req.ID
			ui.Row(c).FillWidth().Padding(4, 16, 12, 16).Gap(6).AlignItems(ui.Center).Children(func() {
				a.approvalButton(c, "approve-deny-"+reqID, iconClose, "拒绝", "", false, pa.answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionDeny)
					if len(a.approvals) == 0 {
						a.inputHandle.Focus(c)
					}
				})
				ui.Spacer(c)
				if req.AllowAlways {
					alwaysTip := "以后不再询问此类操作"
					if req.Subject != "" {
						alwaysTip = "本次会话不再询问：" + req.Subject
					}
					a.approvalButton(c, "approve-always-"+reqID, iconShieldCheck, "以后不再问", alwaysTip, false, pa.answering, p, func() {
						a.resolveApproval(reqID, agent.DecisionAlwaysAllow)
						if len(a.approvals) == 0 {
							a.inputHandle.Focus(c)
						}
					})
				}
				a.approvalButton(c, "approve-once-"+reqID, iconCheck, "允许一次", "", true, pa.answering, p, func() {
					a.resolveApproval(reqID, agent.DecisionAllowOnce)
					if len(a.approvals) == 0 {
						a.inputHandle.Focus(c)
					}
				})
			})
		})
	})
}

func (a *app) approvalButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, primary, disabled bool, p palette, onClick func()) {
	tone := actionToneGhost
	if primary {
		tone = actionTonePrimary
	}
	actionButton(c, p, actionButtonSpec{
		key:        key,
		label:      label,
		tooltip:    tip,
		icon:       icon,
		iconSize:   14,
		tone:       tone,
		size:       actionSizeLG,
		fontWeight: 500,
		disabled:   disabled,
		onClick:    onClick,
	})
}

// buildPermissionTrigger 对齐旧 Plume PermissionChip（PermissionPicker.tsx）：
// 14px 字号 + 下拉箭头；项目收紧用 FolderLock，其余用 CircleAlert；完全访问用红色 danger。
func (a *app) buildPermissionTrigger(c *ui.Context, p palette) {
	eff, tightened, _ := a.effectivePermission()
	label := permissionModeLabel(eff)
	tip := label
	icon := iconCircleAlert
	if tightened {
		icon = iconFolderLock
		tip = fmt.Sprintf("%s（由项目配置限定）", label)
	}
	btn := ui.ButtonBase(c.Key("composer-perm-btn")).Height(28).Padding(0, 8).Radius(p.rBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Label("权限模式：" + label).Tooltip(tip).
		Bind(&a.permBtnHandle).Transition(motion.HoverColors())
	fg := p.inkMuted
	if a.permMenuOpen || btn.Hovered() {
		fg = p.ink
	}
	if eff == agent.PermissionFull {
		fg = p.danger
		if a.permMenuOpen || btn.Hovered() {
			btn.Background(p.danger.Alpha(0.10))
		}
	} else if a.permMenuOpen || btn.Hovered() {
		btn.Background(p.cardHover)
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(fg).Shrink(0)
		ui.Text(c, label).FontSize(14).TextColor(fg).SingleLine()
		chevronCol := p.inkMuted
		if eff == agent.PermissionFull {
			chevronCol = p.danger
		}
		ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(chevronCol).Shrink(0)
	})
	btn.OnClick(func() {
		open := !a.permMenuOpen
		a.closeTransientPopovers()
		a.permMenuOpen = open
	})
}

// buildPermissionMenu 对齐旧 Plume PermissionPicker 弹出菜单。
func (a *app) buildPermissionMenu(c *ui.Context, p palette) {
	if !a.permMenuOpen {
		return
	}
	eff, tightened, warnings := a.effectivePermission()
	globalMode := a.prefs.permissionMode()
	opts := []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
	rowRadius := popoverRowRadius(p)

	a.buildPopover(c, p, popoverSpec{
		key:          "permission-menu",
		anchorHandle: a.permBtnHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthWide,
		role:         ui.RoleMenu,
		label:        "选择权限模式",
		onClose:      func() { a.permMenuOpen = false },
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				popoverMenuSectionLabel(c, "", "权限模式", 4, p)
				if tightened {
					ui.Row(c).FillWidth().Padding(6, 10).Gap(6).Radius(rowRadius).Background(p.card).AlignItems(ui.Start).Children(func() {
						ui.Icon(c, iconFolderLock).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
						ui.Text(c, fmt.Sprintf("这个项目的 .plume/config.json 要求「%s」，这里的对话都按它来。", permissionModeLabel(eff))).
							FontSize(12).LineHeight(1.4).TextColor(p.inkMuted).Grow(1).MinWidth(0)
					})
				}
				for _, m := range opts {
					mode := m
					popoverMenuItem(c, p, popoverMenuItemSpec{
						key:               "perm-opt-" + string(mode),
						icon:              permissionMenuIcon(mode),
						iconSize:          14,
						iconSlotWidth:     -1,
						title:             permissionModeLabel(mode),
						subtitle:          permissionModeDesc(mode),
						multilineSubtitle: true,
						titleSize:         13.5,
						selected:          mode == globalMode,
						danger:            mode == agent.PermissionFull,
						onClick: func() {
							a.permMenuOpen = false
							a.requestPermissionModeChange(mode)
						},
					})
				}
				if len(warnings) > 0 {
					ui.Column(c).FillWidth().Padding(6, 10, 4, 10).Gap(2).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
						ui.Text(c, warnings[0]).FontSize(11.5).TextColor(p.warning)
					})
				}
			})
		},
	})
}

// buildFullAccessConfirmDialog 对齐旧 Plume PermissionPicker.tsx 的「开启完全访问？」确认框（480px、bg-card 三项说明）。
func (a *app) buildFullAccessConfirmDialog(c *ui.Context, p palette) {
	if !a.fullAccessConfirm {
		return
	}
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey: "fullaccess-backdrop",
		dialogKey:   "fullaccess-dialog",
		width:       480,
		minWidth:    320,
		estHeight:   340,
		icon:        iconTriangleAlert,
		iconSize:    17,
		iconColor:   p.danger,
		title:       "开启完全访问？",
		titleSize:   15,
		detail:      "Plume 将直接执行操作，不再逐项请求批准。",
		detailSize:  13.5,
		body: func() {
			scopeRow := func(ic *ui.SVG, icCol ui.Color, title, detail string) {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Padding(1, 0, 0, 0).Shrink(0).Children(func() {
						ui.Icon(c, ic).Size(20, 20).TextColor(icCol)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink)
						ui.Text(c, detail).FontSize(12).LineHeight(1.45).TextColor(p.inkFaint)
					})
				})
			}
			ui.Column(c).FillWidth().Gap(12).Padding(14, 16).Radius(p.rCard).Background(p.card).Children(func() {
				scopeRow(iconFolder, p.accent, "文件和文件夹", "读写、上传或删除此电脑上的文件，不限于当前项目。")
				scopeRow(iconTerminal, p.inkMuted, "终端与 Git", "运行命令、安装软件、更改系统设置与 Git 历史。")
				scopeRow(iconGlobe, p.accent, "网络与插件", "访问网络、发送数据及调用已连接的工具。")
			})
			ui.Text(c, "可能造成数据丢失或泄露。可随时切回「帮我批准」。").FontSize(12).LineHeight(1.45).TextColor(p.inkFaint)
		},
		cancelKey:    "fullaccess-cancel",
		confirmKey:   "fullaccess-ok",
		confirmLabel: "确认开启",
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.fullAccessConfirm = false },
		onConfirm:    a.confirmEnableFullAccess,
	})
}

func toolDisplayName(name string) string {
	switch name {
	case "read":
		return "查看"
	case "write":
		return "新建"
	case "edit":
		return "修改"
	case "ls":
		return "浏览"
	case "glob":
		return "查找文件"
	case "grep":
		return "搜索"
	case "bash":
		return "运行"
	default:
		return name
	}
}

func toolGroupHeadline(calls []*toolCallEntry, running bool) string {
	return toolGroupHeadlineWithThoughts(calls, 0, false)
}

// toolGroupHeadlineWithThoughts 对齐旧 Plume call-words.ts 的 summarizeCalls：
// 按种类计数，文件类按路径去重，失败附注（N 个失败），夹带思考附注「思考 N 次」；不再硬拼「正在」前缀。
// thoughtFirst：这一段从推理开头，「思考 N 次」排在最前——先有的那半句不被后来的挤开。
func toolGroupHeadlineWithThoughts(calls []*toolCallEntry, thoughts int, thoughtFirst bool) string {
	type bucket struct {
		kind   string
		seen   map[string]bool
		count  int
		failed int
	}
	order := []string{}
	buckets := map[string]*bucket{}
	add := func(kind, key string, failed bool) {
		b, ok := buckets[kind]
		if !ok {
			b = &bucket{kind: kind, seen: map[string]bool{}}
			buckets[kind] = b
			order = append(order, kind)
		}
		if key != "" {
			if !b.seen[key] {
				b.seen[key] = true
				b.count++
			}
		} else {
			b.count++
		}
		if failed {
			b.failed++
		}
	}

	for _, tc := range calls {
		failed := tc.isRealFailure()
		raw := tc.effectiveInput()
		switch tc.name {
		case "read", "write", "edit":
			fp := extractToolJSONString(raw, "path")
			if fp == "" {
				fp = extractStreamedJSONString(tc.partialInput, "path")
			}
			// 流式 pending 还未出路径时不先占虚位，防数字回跳
			if fp == "" && tc.pending && !tc.done {
				continue
			}
			if fp == "" {
				fp = tc.id
			}
			add(tc.name, fp, failed)
		case "ls", "glob", "grep", "bash":
			add(tc.name, "", failed)
		default:
			add("other", "", failed)
		}
	}

	var parts []string
	for _, kind := range order {
		b := buckets[kind]
		var phrase string
		switch kind {
		case "read":
			phrase = fmt.Sprintf("查看 %d 个文件", b.count)
		case "ls":
			phrase = fmt.Sprintf("浏览 %d 个目录", b.count)
		case "glob":
			phrase = fmt.Sprintf("查找文件 %d 次", b.count)
		case "grep":
			phrase = fmt.Sprintf("搜索 %d 次", b.count)
		case "write":
			phrase = fmt.Sprintf("新建 %d 个文件", b.count)
		case "edit":
			phrase = fmt.Sprintf("修改 %d 个文件", b.count)
		case "bash":
			phrase = fmt.Sprintf("运行 %d 个命令", b.count)
		default:
			phrase = fmt.Sprintf("另外 %d 个调用", b.count)
		}
		if b.failed > 0 {
			phrase += fmt.Sprintf("（%d 个失败）", b.failed)
		}
		parts = append(parts, phrase)
	}
	if thoughts > 0 {
		thought := fmt.Sprintf("思考 %d 次", thoughts)
		if thoughtFirst {
			parts = append([]string{thought}, parts...)
		} else {
			parts = append(parts, thought)
		}
	}
	return strings.Join(parts, "，")
}

// describeRunningCalls 对齐旧 Plume RunningIndicator 的工具进行态短语。
func describeRunningCalls(active []*toolCallEntry, cwd string) string {
	if len(active) == 0 {
		return ""
	}
	if len(active) == 1 {
		return formatToolCallLabel(active[0], true, cwd).plainText()
	}
	return "正在" + toolGroupHeadlineWithThoughts(active, 0, false)
}

func extractToolJSONString(raw json.RawMessage, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func extractToolJSONInt(raw json.RawMessage, key string) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0, false
	}
	if f, ok := m[key].(float64); ok {
		return int(f), true
	}
	return 0, false
}

func summarizeToolInput(name string, raw json.RawMessage) string {
	switch name {
	case "read", "write", "edit", "ls":
		return extractToolJSONString(raw, "path")
	case "glob", "grep":
		return extractToolJSONString(raw, "pattern")
	case "bash":
		cmd := strings.TrimSpace(extractToolJSONString(raw, "command"))
		if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
			cmd = cmd[:idx] + " …"
		}
		if r := []rune(cmd); len(r) > 60 {
			cmd = string(r[:60]) + "…"
		}
		return cmd
	default:
		return ""
	}
}

func formatDurationMs(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
}
