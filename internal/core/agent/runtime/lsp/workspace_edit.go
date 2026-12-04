// workspace_edit.go 负责解析 LSP WorkspaceEdit，提供只读重命名预览与带全量写权限校验的 BOM/CRLF 保真原子落盘。
package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/core/workspace"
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
		var tde TextDocumentEdit
		if json.Unmarshal(raw, &tde) != nil || tde.TextDocument.URI == "" || len(tde.Edits) == 0 {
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

// FormatWorkspaceEditPreview 将重命名返回的 WorkspaceEdit 格式化为只读变更计划（对齐原版由 agent 用 edit 逐个修改）。
func FormatWorkspaceEditPreview(workspaceRoot string, edit *WorkspaceEdit) (string, int, int, error) {
	byFile, err := collectWorkspaceFileEdits(edit)
	if err != nil {
		return "", 0, 0, err
	}
	if len(byFile) == 0 {
		return "未产生任何重命名变更。", 0, 0, nil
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
		// 只读预览若文件暂不可读仍输出范围行号，不中断整体预览列表。
		raw, _ := os.ReadFile(p)
		text := string(raw)
		fmt.Fprintf(&b, "\n%s（%d 处）：", shown, len(edits))
		for _, ed := range edits {
			oldSeg := ""
			if text != "" {
				if s, e := PositionToOffset(text, ed.Range.Start), PositionToOffset(text, ed.Range.End); s <= e && e <= len(text) {
					oldSeg = text[s:e]
				}
			}
			fmt.Fprintf(&b, "\n  - %s:%d:%d  %q → %q", shown, ed.Range.Start.Line+1, ed.Range.Start.Character+1, oldSeg, ed.NewText)
		}
	}
	header := fmt.Sprintf("重命名预览（共涉及 %d 个文件、%d 处修改；可使用 edit 逐处应用，或传入 apply=true 自动应用）：", len(paths), totalEdits)
	return header + b.String(), len(paths), totalEdits, nil
}

// ApplyWorkspaceEdit 在校验全部目标文件写权限通过后，按文件原子应用 WorkspaceEdit 并保真 BOM/CRLF。
func ApplyWorkspaceEdit(ctx context.Context, workspaceRoot string, edit *WorkspaceEdit, auth Authorizer) (string, []string, error) {
	byFile, err := collectWorkspaceFileEdits(edit)
	if err != nil {
		return "", nil, err
	}
	if len(byFile) == 0 {
		return "未产生任何重命名变更。", nil, nil
	}
	paths := sortedKeys(byFile)
	authorized := make(map[string]string, len(paths))
	for _, p := range paths {
		if auth != nil {
			abs, err := auth.AuthorizeWrite(ctx, p, "LSP rename 批量修改文件")
			if err != nil {
				return "", nil, err
			}
			authorized[p] = abs
		} else {
			authorized[p] = p
		}
	}

	totalEdits := 0
	modified := make([]string, 0, len(paths))
	for _, p := range paths {
		target := authorized[p]
		raw, err := os.ReadFile(target)
		if err != nil {
			return "", modified, fmt.Errorf("read %s: %w", target, err)
		}
		updated, count, err := applyTextEditsPreserveLayout(raw, byFile[p])
		if err != nil {
			return "", modified, fmt.Errorf("apply edits to %s: %w", target, err)
		}
		if err := writeFileAtomic(target, updated); err != nil {
			return "", modified, fmt.Errorf("write %s: %w", target, err)
		}
		totalEdits += count
		modified = append(modified, target)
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
	if info, err := os.Stat(dst); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".plume-lsp-*")
	if err != nil {
		return err
	}
	tmpPath, cleanup := tmp.Name(), true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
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
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		if werr := os.WriteFile(dst, data, mode); werr != nil {
			return err
		}
		return nil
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
