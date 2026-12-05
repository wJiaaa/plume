// tool_refs.go 负责 image_generate 的参考图输入解析：支持 #1/#2 历史图索引、本地路径安全校验与项目外审批。
package image

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"plume/internal/core/agent"
	imgclient "plume/internal/core/llm/images"
)

const maxRefImageBytes = 20 * 1024 * 1024

var hashRefRe = regexp.MustCompile(`^#(\d+)$`)

type sessionImageCandidate struct {
	Path      string
	Data      string
	MediaType string
	RecordID  string
}

func (t *Tool) collectSessionHistoryImages(ctx context.Context, tc *agent.ToolContext) []sessionImageCandidate {
	var out []sessionImageCandidate
	seen := map[string]bool{}
	add := func(cand sessionImageCandidate) {
		key := cand.Path
		if key == "" {
			key = "inline:" + cand.Data
		}
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, cand)
	}
	if tc != nil && tc.Store != nil && tc.SessionID != "" {
		if msgs, err := tc.Store.Messages(ctx, tc.SessionID); err == nil {
			for _, msg := range msgs {
				for _, blk := range msg.Content {
					if blk.Type == "image" && (blk.Path != "" || blk.Data != "") {
						recID := ""
						if t.host.Store != nil && blk.Path != "" {
							if rec, ok := t.host.Store.FindByMediaPath(tc.SessionID, blk.Path); ok {
								recID = rec.ID
							}
						}
						add(sessionImageCandidate{
							Path:      blk.Path,
							Data:      blk.Data,
							MediaType: blk.MediaType,
							RecordID:  recID,
						})
					}
				}
			}
		}
	}
	if t.host.Store != nil && tc != nil && tc.SessionID != "" {
		for _, rec := range t.host.Store.SessionRecords(tc.SessionID) {
			add(sessionImageCandidate{
				Path:      rec.MediaPath,
				MediaType: rec.MediaType,
				RecordID:  rec.ID,
			})
		}
	}
	return out
}

func (t *Tool) resolveInputImages(ctx context.Context, tc *agent.ToolContext, refs []string) ([]imgclient.InputImage, string, bool, error) {
	if len(refs) == 0 {
		return nil, "", false, nil
	}
	var history []sessionImageCandidate
	historyLoaded := false
	var out []imgclient.InputImage
	var parentID string

	for _, rawRef := range refs {
		ref := strings.TrimSpace(rawRef)
		if ref == "" {
			continue
		}
		if m := hashRefRe.FindStringSubmatch(ref); len(m) == 2 {
			if !historyLoaded {
				history = t.collectSessionHistoryImages(ctx, tc)
				historyLoaded = true
			}
			idx, _ := strconv.Atoi(m[1])
			if idx < 1 || idx > len(history) {
				return nil, "", false, fmt.Errorf("reference %s out of range (session has %d image(s))", ref, len(history))
			}
			cand := history[idx-1]
			if parentID == "" && cand.RecordID != "" {
				parentID = cand.RecordID
			}
			data, mt, err := t.readCandidateBytes(cand)
			if err != nil {
				return nil, "", false, fmt.Errorf("read %s: %w", ref, err)
			}
			name := filepath.Base(cand.Path)
			if name == "" || name == "." {
				name = fmt.Sprintf("ref-%d.png", idx)
			}
			out = append(out, imgclient.InputImage{Name: name, MediaType: mt, Data: data})
			continue
		}

		// 本地路径：项目外路径必须经人工审批确认
		resolved, outside, err := resolveLocalRefPath(tc, ref)
		if err != nil {
			return nil, "", false, err
		}
		if outside {
			if tc == nil {
				return nil, "", true, nil
			}
			allowed, appErr := tc.Approve(ctx, agent.ApprovalRequest{
				ToolName:    ToolName,
				Title:       "Read image outside project",
				Summary:     resolved,
				Reason:      "image_generate requested a reference image outside the current workspace.",
				Detail:      resolved,
				Subject:     "image_read:" + filepath.Dir(resolved),
				Plugin:      PluginID,
				AllowAlways: true,
			})
			if appErr != nil {
				return nil, "", false, appErr
			}
			if !allowed {
				return nil, "", true, nil
			}
		}
		data, err := readBoundedRegularFile(resolved, maxRefImageBytes)
		if err != nil {
			return nil, "", false, fmt.Errorf("invalid image file %q: %w", ref, err)
		}
		mt, _, err := validateImageBytes(data)
		if err != nil {
			return nil, "", false, fmt.Errorf("reference %q is not a valid image: %w", ref, err)
		}
		out = append(out, imgclient.InputImage{Name: filepath.Base(resolved), MediaType: mt, Data: data})
	}
	return out, parentID, false, nil
}

func readBoundedRegularFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // 只读文件关闭错误不覆盖主体返回
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBytes {
		return nil, fmt.Errorf("file must be a regular non-empty file <= %d bytes", maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file size out of bounds (max %d bytes)", maxBytes)
	}
	return data, nil
}

func (t *Tool) readCandidateBytes(cand sessionImageCandidate) ([]byte, string, error) {
	if cand.Path == "" && cand.Data != "" {
		raw, err := base64.StdEncoding.DecodeString(cand.Data)
		if err != nil {
			return nil, "", err
		}
		mt, _, err := validateImageBytes(raw)
		if err != nil {
			return nil, "", err
		}
		return raw, mt, nil
	}
	full := cand.Path
	if !filepath.IsAbs(full) {
		full = filepath.Join(MediaDir(t.host.DataDir), filepath.Base(full))
	}
	raw, err := readBoundedRegularFile(full, maxRefImageBytes)
	if err != nil {
		return nil, "", err
	}
	mt, _, err := validateImageBytes(raw)
	if err != nil {
		return nil, "", err
	}
	return raw, mt, nil
}

func resolveLocalRefPath(tc *agent.ToolContext, raw string) (resolved string, outside bool, err error) {
	p := filepath.Clean(raw)
	if !filepath.IsAbs(p) && tc != nil && strings.TrimSpace(tc.Scope.CWD) != "" {
		p = filepath.Join(tc.Scope.CWD, p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", true, err
	}
	if realPath, err := filepath.EvalSymlinks(abs); err == nil {
		abs = realPath
	}
	if tc == nil {
		return abs, true, nil
	}
	roots := make([]string, 0, 1+len(tc.Scope.ExtraRoots)+len(tc.Scope.AllowedPaths))
	if strings.TrimSpace(tc.Scope.CWD) != "" {
		roots = append(roots, tc.Scope.CWD)
	}
	roots = append(roots, tc.Scope.ExtraRoots...)
	for _, r := range roots {
		if pathWithinDir(r, abs) {
			return abs, false, nil
		}
	}
	for _, allowed := range tc.Scope.AllowedPaths {
		if cleanAllowed, err := filepath.Abs(allowed); err == nil {
			if realA, err := filepath.EvalSymlinks(cleanAllowed); err == nil {
				cleanAllowed = realA
			}
			if cleanAllowed == abs {
				return abs, false, nil
			}
		}
	}
	return abs, true, nil
}

func pathWithinDir(root, target string) bool {
	if strings.TrimSpace(root) == "" {
		return false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	if realRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = realRoot
	}
	rel, err := filepath.Rel(absRoot, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
