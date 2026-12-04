// workspace_edit.go 负责解析 LSP WorkspaceEdit，提供带边界/大小/脱敏护栏的只读重命名预览，
// 以及强制工作区硬边界、全量内存预检与防软链原子落盘的批量应用能力。
package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/infra/redact"
)

const (
	maxPreviewReadBytes       int64 = 1024 * 1024
	maxWorkspaceEditFileBytes int64 = 16 * 1024 * 1024
)

func collectWorkspaceFileEdits(edit *WorkspaceEdit) (map[string][]TextEdit, error) {
	byFile := make(map[string][]TextEdit)
	if edit == nil {
		return byFile, nil
	}
	for uri, edits := range edit.Changes {
		p, err := URIToPath(uri)
		if err != nil {
			return nil, err
		}
		byFile[p] = append(byFile[p], edits...)
	}
	for _, raw := range edit.DocumentChanges {
		var kindProbe struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &kindProbe); err != nil {
			return nil, fmt.Errorf("invalid documentChange entry: %w", err)
		}
		if kind := strings.TrimSpace(kindProbe.Kind); kind != "" {
			return nil, fmt.Errorf("unsupported workspace edit file operation %q", kind)
		}
		var tde TextDocumentEdit
		if err := json.Unmarshal(raw, &tde); err != nil {
			return nil, fmt.Errorf("invalid textDocumentEdit entry: %w", err)
		}
		if strings.TrimSpace(tde.TextDocument.URI) == "" {
			return nil, errors.New("textDocumentEdit missing textDocument.uri")
		}
		if len(tde.Edits) == 0 {
			continue
		}
		p, err := URIToPath(tde.TextDocument.URI)
		if err != nil {
			return nil, err
		}
		byFile[p] = append(byFile[p], tde.Edits...)
	}
	return byFile, nil
}

func defaultQuietReadFilter(workspaceRoot string) func(string) bool {
	canonRoot := workspace.Canonical(strings.TrimSpace(workspaceRoot))
	return func(p string) bool {
		if canonRoot == "" || strings.TrimSpace(p) == "" {
			return false
		}
		canon := workspace.Canonical(p)
		return workspace.WithinOrIs(canonRoot, canon) && !workspace.IsSecretPath(canon)
	}
}

func resolveQuietReadFilter(workspaceRoot string, auth Authorizer) func(string) bool {
	if auth != nil {
		return auth.CanReadQuiet
	}
	return defaultQuietReadFilter(workspaceRoot)
}

func readFileBoundedSafe(absPath string, canRead func(string) bool, maxBytes int64) ([]byte, bool) {
	if strings.TrimSpace(absPath) == "" {
		return nil, false
	}
	if canRead != nil && !canRead(absPath) {
		return nil, false
	}
	linfo, err := os.Lstat(absPath)
	if err != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() || linfo.Size() > maxBytes {
		return nil, false
	}
	f, err := os.Open(absPath)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxBytes {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(raw)) > maxBytes {
		return nil, false
	}
	return raw, true
}

// FormatWorkspaceEditPreview 将重命名返回的 WorkspaceEdit 格式化为带读边界、大小上限与脱敏护栏的只读变更计划。
func FormatWorkspaceEditPreview(workspaceRoot string, edit *WorkspaceEdit, canRead func(string) bool) (string, int, int, error) {
	byFile, err := collectWorkspaceFileEdits(edit)
	if err != nil {
		return "", 0, 0, err
	}
	if len(byFile) == 0 {
		return "未产生任何重命名变更。", 0, 0, nil
	}
	if canRead == nil {
		canRead = defaultQuietReadFilter(workspaceRoot)
	}
	paths := sortedKeys(byFile)
	totalEdits := 0
	var b strings.Builder
	for _, p := range paths {
		edits := append([]TextEdit(nil), byFile[p]...)
		sort.SliceStable(edits, func(i, j int) bool {
			if edits[i].Range.Start.Line != edits[j].Range.Start.Line {
				return edits[i].Range.Start.Line < edits[j].Range.Start.Line
			}
			return edits[i].Range.Start.Character < edits[j].Range.Start.Character
		})
		totalEdits += len(edits)
		shown := workspace.DisplayPath(workspaceRoot, p)
		text := ""
		if raw, ok := readFileBoundedSafe(p, canRead, maxPreviewReadBytes); ok {
			text = string(raw)
		}
		fmt.Fprintf(&b, "\n%s（%d 处）：", shown, len(edits))
		for _, ed := range edits {
			oldSeg := ""
			if text != "" {
				if s, e := PositionToOffset(text, ed.Range.Start), PositionToOffset(text, ed.Range.End); s <= e && e <= len(text) {
					oldSeg = redact.Text(text[s:e])
				}
			}
			fmt.Fprintf(&b, "\n  - %s:%d:%d  %q → %q", shown, ed.Range.Start.Line+1, ed.Range.Start.Character+1, oldSeg, redact.Text(ed.NewText))
		}
	}
	header := fmt.Sprintf("重命名预览（共涉及 %d 个文件、%d 处修改；可使用 edit 逐处应用，或传入 apply=true 自动应用）：", len(paths), totalEdits)
	return redact.Text(header + b.String()), len(paths), totalEdits, nil
}

func validateWorkspaceEditTarget(canonRoot, dataDir, rawTarget string) (string, error) {
	if canonRoot == "" {
		return "", fmt.Errorf("%w: workspace root is empty", ErrUnauthorized)
	}
	if strings.TrimSpace(rawTarget) == "" {
		return "", fmt.Errorf("%w: empty target path", ErrUnauthorized)
	}
	scope := workspace.Scope{CWD: canonRoot, DataDir: dataDir}
	if realEsc, escaped := workspace.CheckSymlinkWriteEscape(scope, rawTarget); escaped {
		return "", fmt.Errorf("%w: symlink write escape rejected (%s -> %s)", ErrUnauthorized, rawTarget, realEsc)
	}
	canon := workspace.Canonical(rawTarget)
	if !workspace.WithinOrIs(canonRoot, canon) {
		return "", fmt.Errorf("%w: refusing to edit outside workspace root: %s", ErrUnauthorized, rawTarget)
	}
	if dataDir != "" && workspace.IsDataDirPath(dataDir, canon) {
		return "", fmt.Errorf("%w: refusing to edit inside data directory: %s", ErrUnauthorized, rawTarget)
	}
	linfo, err := os.Lstat(rawTarget)
	if err != nil {
		return "", fmt.Errorf("stat target %s: %w", rawTarget, err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: refusing to write symlink target: %s", ErrUnauthorized, rawTarget)
	}
	if !linfo.Mode().IsRegular() {
		return "", fmt.Errorf("%w: refusing to write non-regular file: %s", ErrUnauthorized, rawTarget)
	}
	if !workspace.SameFilePath(rawTarget, canon) {
		cinfo, cerr := os.Lstat(canon)
		if cerr != nil {
			return "", fmt.Errorf("stat canonical target %s: %w", canon, cerr)
		}
		if cinfo.Mode()&os.ModeSymlink != 0 || !cinfo.Mode().IsRegular() {
			return "", fmt.Errorf("%w: refusing to write non-regular canonical target: %s", ErrUnauthorized, canon)
		}
	}
	return canon, nil
}

// ApplyWorkspaceEdit 在强制工作区硬边界、写权限审批与全量内存预检均通过后，按文件原子应用 WorkspaceEdit 并保真 BOM/CRLF。
func ApplyWorkspaceEdit(ctx context.Context, workspaceRoot string, edit *WorkspaceEdit, auth Authorizer) (string, []string, error) {
	byFile, err := collectWorkspaceFileEdits(edit)
	if err != nil {
		return "", nil, err
	}
	if len(byFile) == 0 {
		return "未产生任何重命名变更。", nil, nil
	}
	canonRoot := workspace.Canonical(strings.TrimSpace(workspaceRoot))
	if canonRoot == "" {
		return "", nil, fmt.Errorf("%w: workspace root is required", ErrUnauthorized)
	}
	dataDir := authorizerDataDir(auth)

	paths := sortedKeys(byFile)
	targets := make(map[string]string, len(paths))
	// 1. 无论 Authorizer 是否为空或权限档位如何，先对全部目标文件执行工作区硬边界与防软链校验。
	for _, p := range paths {
		canon, verr := validateWorkspaceEditTarget(canonRoot, dataDir, p)
		if verr != nil {
			return "", nil, verr
		}
		targets[p] = canon
	}
	// 2. 若配置了 Authorizer，逐一完成全部目标文件写审批并复核返回路径仍在硬边界内。
	if auth != nil {
		for _, p := range paths {
			abs, aerr := auth.AuthorizeWrite(ctx, targets[p], "LSP rename 批量修改文件")
			if aerr != nil {
				return "", nil, aerr
			}
			canon, verr := validateWorkspaceEditTarget(canonRoot, dataDir, abs)
			if verr != nil {
				return "", nil, verr
			}
			targets[p] = canon
		}
	}

	// 3. 内存全量预读与编辑预检：任一文件读取失败、超限或重叠编辑则零文件落盘直接报错。
	type plannedWrite struct {
		path  string
		data  []byte
		count int
	}
	plans := make([]plannedWrite, 0, len(paths))
	totalEdits := 0
	for _, p := range paths {
		target := targets[p]
		raw, ok := readFileBoundedSafe(target, nil, maxWorkspaceEditFileBytes)
		if !ok {
			return "", nil, fmt.Errorf("read %s: file unreadable, non-regular, symlink, or exceeds limit", target)
		}
		updated, count, aerr := applyTextEditsPreserveLayout(raw, byFile[p])
		if aerr != nil {
			return "", nil, fmt.Errorf("apply edits to %s: %w", target, aerr)
		}
		plans = append(plans, plannedWrite{path: target, data: updated, count: count})
		totalEdits += count
	}

	// 4. 所有校验全部通过后统一原子落盘。
	modified := make([]string, 0, len(plans))
	for _, pl := range plans {
		if err := writeFileAtomic(pl.path, pl.data); err != nil {
			return "", modified, fmt.Errorf("write %s: %w", pl.path, err)
		}
		modified = append(modified, pl.path)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "已通过语言服务器完成重命名（共更新 %d 个文件、%d 处）：", len(modified), totalEdits)
	for _, p := range modified {
		fmt.Fprintf(&b, "\n  - %s", workspace.DisplayPath(workspaceRoot, p))
	}
	return b.String(), modified, nil
}

func applyTextEditsPreserveLayout(raw []byte, edits []TextEdit) ([]byte, int, error) {
	hasBOM := bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	body := raw
	if hasBOM {
		body = raw[3:]
	}
	eol := "\n"
	if bytes.Contains(body, []byte("\r\n")) && bytes.Count(body, []byte("\r\n"))*2 >= bytes.Count(body, []byte("\n")) {
		eol = "\r\n"
	}
	norm := strings.ReplaceAll(string(body), "\r\n", "\n")

	type spanEdit struct {
		start, end int
		newText    string
	}
	spans := make([]spanEdit, 0, len(edits))
	for _, ed := range edits {
		s, e := PositionToOffset(norm, ed.Range.Start), PositionToOffset(norm, ed.Range.End)
		if s > e || s < 0 || e > len(norm) {
			return nil, 0, errors.New("invalid edit range")
		}
		spans = append(spans, spanEdit{start: s, end: e, newText: strings.ReplaceAll(ed.NewText, "\r\n", "\n")})
	}
	sort.SliceStable(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start > spans[j].start
		}
		return spans[i].end > spans[j].end
	})
	prevStart, out := len(norm)+1, norm
	for _, sp := range spans {
		if sp.end > prevStart {
			return nil, 0, errors.New("overlapping text edits returned by language server")
		}
		out = out[:sp.start] + sp.newText + out[sp.end:]
		prevStart = sp.start
	}
	if eol == "\r\n" {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	res := []byte(out)
	if hasBOM {
		res = append([]byte{0xEF, 0xBB, 0xBF}, res...)
	}
	return res, len(spans), nil
}

func writeFileAtomic(dst string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Lstat(dst); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: refusing atomic write to symlink: %s", ErrUnauthorized, dst)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: refusing atomic write to non-regular file: %s", ErrUnauthorized, dst)
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".plume-lsp-*")
	if err != nil {
		return err
	}
	tmpPath, cleanup := tmp.Name(), true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath) // 失败路径尽力清理临时文件，保留原始错误。
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Rename 前再次 Lstat 缩小软链替换竞态窗口，且严禁回退到非原子 os.WriteFile。
	if info, err := os.Lstat(dst); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("%w: target changed to symlink or non-regular file: %s", ErrUnauthorized, dst)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
