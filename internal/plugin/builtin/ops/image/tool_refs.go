// tool_refs.go 负责 image_generate 的参考图输入解析：支持 #1/#2 历史图索引、本地路径安全校验与项目外审批。
package image

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	imgclient "plume/internal/core/llm/images"
)

const (
	maxRefImageBytes = 20 * 1024 * 1024
	maxAskRunes      = 600
)

var hashRefRe = regexp.MustCompile(`^#(\d+)$`)

type resolvedInputImages struct {
	Inputs        []imgclient.InputImage
	ParentImageID string
	SourceMedias  []string
	ShapeHint     float64
	GivenNodes    []Record
}

type sessionImageCandidate struct {
	Path      string
	Data      string
	MediaType string
	RecordID  string
	AskText   string
	At        time.Time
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
			// 与旧版 pictures.ts 对齐：按消息从新到旧遍历，消息内保持原顺序并同时收齐顶层图片与 tool_result 嵌套图片（生成图/读图），确保 #1 恒为最新一张。
			for i := len(msgs) - 1; i >= 0; i-- {
				msg := msgs[i]
				msgAsk := ""
				if isHumanUserMessage(msg) {
					msgAsk = extractUserAskText(msg)
				}
				var msgAt time.Time
				if msg.Timestamp > 0 {
					msgAt = time.UnixMilli(msg.Timestamp)
				}
				addImg := func(img llm.Content) {
					if img.Path == "" && img.Data == "" {
						return
					}
					recID := ""
					if t.host.Store != nil && img.Path != "" {
						if rec, ok := t.host.Store.FindByMediaPath(tc.SessionID, img.Path); ok {
							recID = rec.ID
						}
					}
					add(sessionImageCandidate{Path: img.Path, Data: img.Data, MediaType: img.MediaType, RecordID: recID, AskText: msgAsk, At: msgAt})
				}
				for _, blk := range msg.Content {
					if blk.Type == "image" {
						addImg(blk)
					} else if blk.Type == "tool_result" {
						for _, img := range blk.Images {
							addImg(img)
						}
					}
				}
			}
		}
	}
	if t.host.Store != nil && tc != nil && tc.SessionID != "" {
		recs := t.host.Store.SessionRecords(tc.SessionID)
		for i := len(recs) - 1; i >= 0; i-- {
			rec := recs[i]
			add(sessionImageCandidate{Path: rec.MediaPath, MediaType: rec.MediaType, RecordID: rec.ID})
		}
	}
	return out
}

func isHumanUserMessage(msg llm.Message) bool {
	return msg.Role == llm.RoleUser && !msg.Synthetic && len(msg.ToolResults()) == 0
}

func extractUserAskText(msg llm.Message) string {
	raw := msg.DisplayText
	if raw == "" {
		var parts []string
		for _, blk := range msg.Content {
			if blk.Type == "text" {
				parts = append(parts, blk.Text)
			}
		}
		raw = strings.Join(parts, "\n\n")
	}
	var attNames []string
	appendName := func(label, name string) {
		if n := strings.TrimSpace(label); n != "" {
			attNames = append(attNames, n)
		} else if n := strings.TrimSpace(name); n != "" {
			attNames = append(attNames, n)
		}
	}
	for _, blk := range msg.Content {
		if blk.Type == "image" {
			appendName(blk.Label, blk.Name)
		}
	}
	for _, att := range msg.Attachments {
		appendName(att.Label, att.Name)
	}
	cleaned := CleanAskText(raw, attNames)
	if runes := []rune(cleaned); len(runes) > maxAskRunes {
		return string(runes[:maxAskRunes])
	}
	return cleaned
}

func (t *Tool) latestUserAskText(ctx context.Context, tc *agent.ToolContext) string {
	if tc == nil || tc.Store == nil || tc.SessionID == "" {
		return ""
	}
	msgs, err := tc.Store.Messages(ctx, tc.SessionID)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if isHumanUserMessage(msgs[i]) {
			return extractUserAskText(msgs[i])
		}
	}
	return ""
}

func (t *Tool) resolveInputImages(ctx context.Context, tc *agent.ToolContext, refs []string) (resolvedInputImages, bool, error) {
	var res resolvedInputImages
	if len(refs) == 0 {
		return res, false, nil
	}
	var history []sessionImageCandidate
	historyLoaded := false
	seenSource, seenGiven := map[string]bool{}, map[string]bool{}
	isDrawn := func(mediaName string) bool {
		_, ok := t.host.Store.FindByMediaPath("", mediaName)
		return ok
	}
	recordSource := func(raw []byte, mt, mediaName string, knownDrawn bool, askText string, at time.Time) {
		w, h := 0, 0
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			w, h = cfg.Width, cfg.Height
			if res.ShapeHint <= 0 {
				res.ShapeHint = float64(w) / float64(h)
			}
		}
		resolvedMT := mt
		if mediaName == "" && strings.TrimSpace(t.host.DataDir) != "" {
			if savedName, sw, sh, smt, err := SaveContentAddressed(t.host.DataDir, raw, mt); err == nil {
				mediaName, resolvedMT = savedName, smt
				if sw > 0 && sh > 0 {
					w, h = sw, sh
				}
			}
		}
		mediaName = normalizeMediaName(mediaName)
		if mediaName == "" {
			return
		}
		if !seenSource[mediaName] {
			seenSource[mediaName] = true
			res.SourceMedias = append(res.SourceMedias, mediaName)
		}
		if !knownDrawn && !seenGiven[mediaName] && !isDrawn(mediaName) {
			seenGiven[mediaName] = true
			res.GivenNodes = append(res.GivenNodes, Record{
				Kind:      RecordKindGiven,
				MediaPath: mediaName,
				MediaType: resolvedMT,
				Width:     w,
				Height:    h,
				AskText:   askText,
				CreatedAt: at,
			})
		}
	}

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
				return resolvedInputImages{}, false, fmt.Errorf("reference %s out of range (session has %d image(s))", ref, len(history))
			}
			cand := history[idx-1]
			if res.ParentImageID == "" && cand.RecordID != "" {
				res.ParentImageID = cand.RecordID
			}
			data, mt, err := t.readCandidateBytes(cand)
			if err != nil {
				return resolvedInputImages{}, false, fmt.Errorf("read %s: %w", ref, err)
			}
			name := filepath.Base(cand.Path)
			if name == "" || name == "." {
				name = fmt.Sprintf("ref-%d.png", idx)
			}
			mediaName := ""
			if cand.Path != "" && (!filepath.IsAbs(cand.Path) || (t.host.DataDir != "" && pathWithinDir(MediaDir(t.host.DataDir), cand.Path))) {
				mediaName = filepath.Base(cand.Path)
			}
			recordSource(data, mt, mediaName, cand.RecordID != "", cand.AskText, cand.At)
			res.Inputs = append(res.Inputs, imgclient.InputImage{Name: name, MediaType: mt, Data: data})
			continue
		}

		// 本地路径：项目外路径必须经人工审批确认
		resolved, outside, err := resolveLocalRefPath(tc, ref)
		if err != nil {
			return resolvedInputImages{}, false, err
		}
		if outside {
			if tc == nil {
				return resolvedInputImages{}, true, nil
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
				return resolvedInputImages{}, false, appErr
			}
			if !allowed {
				return resolvedInputImages{}, true, nil
			}
		}
		data, err := readBoundedRegularFile(resolved, maxRefImageBytes)
		if err != nil {
			return resolvedInputImages{}, false, fmt.Errorf("invalid image file %q: %w", ref, err)
		}
		mt, _, err := validateImageBytes(data)
		if err != nil {
			return resolvedInputImages{}, false, fmt.Errorf("reference %q is not a valid image: %w", ref, err)
		}
		mediaName := ""
		knownDrawn := false
		if t.host.DataDir != "" && pathWithinDir(MediaDir(t.host.DataDir), resolved) {
			mediaName = filepath.Base(resolved)
			if rec, ok := t.host.Store.FindByMediaPath("", mediaName); ok {
				knownDrawn = true
				if res.ParentImageID == "" {
					res.ParentImageID = rec.ID
				}
			}
		}
		recordSource(data, mt, mediaName, knownDrawn, "", time.Time{})
		res.Inputs = append(res.Inputs, imgclient.InputImage{Name: filepath.Base(resolved), MediaType: mt, Data: data})
	}
	return res, false, nil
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
	var raw []byte
	var err error
	if cand.Path == "" && cand.Data != "" {
		raw, err = base64.StdEncoding.DecodeString(cand.Data)
	} else {
		full := cand.Path
		if !filepath.IsAbs(full) {
			full = filepath.Join(MediaDir(t.host.DataDir), filepath.Base(full))
		}
		raw, err = readBoundedRegularFile(full, maxRefImageBytes)
	}
	if err != nil {
		return nil, "", err
	}
	mt, _, err := validateImageBytes(raw)
	if err != nil {
		return nil, "", err
	}
	return raw, mt, nil
}

func resolveAbsRealPath(raw string) (string, error) {
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	if realPath, err := filepath.EvalSymlinks(abs); err == nil {
		return realPath, nil
	}
	return abs, nil
}

func resolveLocalRefPath(tc *agent.ToolContext, raw string) (resolved string, outside bool, err error) {
	p := filepath.Clean(raw)
	if !filepath.IsAbs(p) && tc != nil && strings.TrimSpace(tc.Scope.CWD) != "" {
		p = filepath.Join(tc.Scope.CWD, p)
	}
	abs, err := resolveAbsRealPath(p)
	if err != nil {
		return "", true, err
	}
	if tc == nil {
		return abs, true, nil
	}
	roots := make([]string, 0, 1+len(tc.Scope.ExtraRoots))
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
		if cleanAllowed, err := resolveAbsRealPath(allowed); err == nil && cleanAllowed == abs {
			return abs, false, nil
		}
	}
	return abs, true, nil
}

func pathWithinDir(root, target string) bool {
	if strings.TrimSpace(root) == "" {
		return false
	}
	absRoot, err := resolveAbsRealPath(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
