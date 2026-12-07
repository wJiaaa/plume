// tool_media.go 在工具卡片下方渲染工具结果图片缩略图（可点开看图器）与 MCP 落盘嵌入文档预览/打开卡片。
package cards

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type mcpMediaDetails struct {
	ShownImages []mcpShownImage   `json:"shownImages,omitempty"`
	Documents   []mcpDocumentItem `json:"documents,omitempty"`
	Spill       *mcpSpillItem     `json:"spill,omitempty"`
}

type mcpShownImage struct {
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Path     string `json:"path,omitempty"`
}

type mcpDocumentItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Bytes int    `json:"bytes"`
}

type mcpSpillItem struct {
	Address    string `json:"address"`
	Path       string `json:"path"`
	Characters int    `json:"characters"`
}

type toolMediaImage struct {
	Title     string
	Path      string
	MediaType string
	Data      string
}

// BuildToolMediaStripForGroup 按工具组内调用 ID 精确匹配关联消息的 ToolImages，并渲染缩略图与 MCP 文档预览卡。
func BuildToolMediaStripForGroup(a *state.App, h *Host, view *state.SessionView, cp *state.ChatPane, sid, groupKey string, members []state.ToolGroupMember, p theme.Palette) {
	BuildToolMediaStripForGroupExcluding(a, h, view, cp, sid, groupKey, members, nil, p)
}

// BuildToolMediaStripForGroupExcluding 按工具组匹配关联消息的 ToolImages，并排除已由插件卡片自绘的图片路径。
func BuildToolMediaStripForGroupExcluding(a *state.App, h *Host, view *state.SessionView, cp *state.ChatPane, sid, groupKey string, members, handled []state.ToolGroupMember, p theme.Palette) {
	skip := collectHandledPluginImagePaths(handled)
	var msgImages []llm.Content
	if view != nil && len(members) > 0 {
		callIDs := map[string]bool{}
		for _, mb := range members {
			if mb.Call != nil && mb.Call.Id != "" {
				callIDs[mb.Call.Id] = true
			}
		}
		if len(callIDs) > 0 {
			for _, m := range view.Messages {
				if m == nil || len(m.ToolImages) == 0 {
					continue
				}
				matched := false
				for _, tc := range m.ToolCalls {
					if tc != nil && callIDs[tc.Id] {
						matched = true
						break
					}
				}
				if matched {
					for _, img := range m.ToolImages {
						if ip := strings.TrimSpace(img.Path); ip != "" && (skip[ip] || skip[filepath.Base(ip)]) {
							continue
						}
						msgImages = append(msgImages, img)
					}
				}
			}
		}
	}
	BuildToolMediaStrip(a, h, cp, sid, groupKey, members, msgImages, p)
}

func collectHandledPluginImagePaths(members []state.ToolGroupMember) map[string]bool {
	if len(members) == 0 {
		return nil
	}
	skip := map[string]bool{}
	for _, mb := range members {
		if mb.Call == nil || len(mb.Call.Details) == 0 {
			continue
		}
		var det struct {
			Records []struct {
				MediaPath string `json:"mediaPath"`
			} `json:"records"`
			Paths []string `json:"paths"`
		}
		if json.Unmarshal(mb.Call.Details, &det) != nil {
			continue
		}
		for _, rec := range det.Records {
			if p := strings.TrimSpace(rec.MediaPath); p != "" {
				skip[p], skip[filepath.Base(p)] = true, true
			}
		}
		for _, p := range det.Paths {
			if clean := strings.TrimSpace(p); clean != "" {
				skip[clean], skip[filepath.Base(clean)] = true, true
			}
		}
	}
	return skip
}

// BuildToolMediaStrip 在工具组下方渲染工具结果图片缩略图与 MCP 嵌入文档预览卡；无媒体/文档时零开销返回。
func BuildToolMediaStrip(a *state.App, h *Host, cp *state.ChatPane, sid, groupKey string, members []state.ToolGroupMember, msgImages []llm.Content, p theme.Palette) {
	if a == nil {
		return
	}
	host := h.orEmpty()
	images, docs := collectToolMediaItems(members, msgImages)
	if len(images) == 0 && len(docs) == 0 {
		return
	}
	paneID := ""
	if cp != nil {
		paneID = cp.ID
	}
	keyPrefix := "tmedia-" + groupKey
	if cp != nil {
		keyPrefix = cp.ScopedKey(keyPrefix)
	}

	ui.Column().Key(keyPrefix).Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0), s.Gap(6)).Children(func() {
		if len(images) > 0 {
			buildToolImageThumbRow(a, host, paneID, keyPrefix, images, p)
		}
		if len(docs) > 0 {
			buildToolDocumentCards(a, host, cp, sid, keyPrefix, docs, p)
		}
	})
}

func collectToolMediaItems(members []state.ToolGroupMember, msgImages []llm.Content) ([]toolMediaImage, []mcpDocumentItem) {
	seenImg := map[string]bool{}
	var images []toolMediaImage
	addImg := func(img toolMediaImage) {
		sig := img.Path
		if sig == "" && len(img.Data) > 0 {
			head := img.Data
			if len(head) > 64 {
				head = head[:64]
			}
			sig = fmt.Sprintf("b64:%d:%s", len(img.Data), head)
		}
		if sig == "" || seenImg[sig] {
			return
		}
		seenImg[sig] = true
		if img.Title == "" {
			if img.Path != "" {
				img.Title = filepath.Base(img.Path)
			} else {
				img.Title = "工具结果图片"
			}
		}
		images = append(images, img)
	}
	for _, img := range msgImages {
		addImg(toolMediaImage{
			Title:     img.Name,
			Path:      strings.TrimSpace(img.Path),
			MediaType: img.MediaType,
			Data:      img.Data,
		})
	}
	seenDoc := map[string]bool{}
	var docs []mcpDocumentItem
	for _, mb := range members {
		if mb.Call == nil || len(mb.Call.Details) == 0 {
			continue
		}
		var det mcpMediaDetails
		if json.Unmarshal(mb.Call.Details, &det) != nil {
			continue
		}
		for _, si := range det.ShownImages {
			addImg(toolMediaImage{
				Path:      strings.TrimSpace(si.Path),
				MediaType: si.MimeType,
				Data:      si.Data,
			})
		}
		for _, doc := range det.Documents {
			id := strings.TrimSpace(doc.ID)
			if id == "" || seenDoc[id] {
				continue
			}
			seenDoc[id] = true
			docs = append(docs, doc)
		}
	}
	return images, docs
}

func buildToolImageThumbRow(a *state.App, h *Host, paneID, keyPrefix string, images []toolMediaImage, p theme.Palette) {
	lbImages := make([]state.LightboxImage, len(images))
	for i, img := range images {
		lbImages[i] = state.LightboxImage{Title: img.Title, Path: img.Path, Data: img.Data, FromBubble: true}
	}
	ui.Row().Key(keyPrefix+"-imgs").Style(
		s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center),
	).Children(func() {
		for idx, item := range images {
			img := item
			imgIdx := idx
			tile := ui.ButtonBase().Key(fmt.Sprintf("%s-img-%d", keyPrefix, idx)).Style(
				s.Width(76), s.Height(76), s.Radius(p.RBtn),
				s.BorderWidth(1), s.BorderColor(p.Line), s.Background(p.Card), s.Overflow(s.Clip),
				s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
				s.Hover(s.BorderColor(p.LineFloat), s.Opacity(0.92)),
				theme.HoverAttr(p.Animating),
			).Label(img.Title).Tooltip(img.Title)
			src := resolveToolMediaImageSource(h, img)
			tile.Children(func() {
				if src != nil {
					ui.Image(func() ui.ImageSource { return src }).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
				} else {
					ui.Icon(icons.Image).Style(s.Width(18), s.Height(18), s.TextColor(p.InkMuted))
				}
			})
			tile.OnClick(func() {
				if img.Path != "" || img.Data != "" {
					a.OpenImageLightboxFor(paneID, lbImages, imgIdx)
				}
			})
		}
	})
}

func resolveToolMediaImageSource(h *Host, img toolMediaImage) ui.ImageSource {
	if img.Path != "" && !filepath.IsAbs(img.Path) && h.MediaThumbBitmapState != nil {
		if bmp, _ := h.MediaThumbBitmapState(img.Path, state.MediaThumbLargeMax); bmp != nil {
			return bmp
		}
	}
	var raw []byte
	if img.Path != "" && filepath.IsAbs(img.Path) {
		if info, err := os.Stat(img.Path); err == nil && info.Mode().IsRegular() && info.Size() <= 10<<20 {
			raw, _ = os.ReadFile(img.Path)
		}
	} else if img.Data != "" {
		raw, _ = base64.StdEncoding.DecodeString(img.Data)
	}
	if len(raw) == 0 {
		return nil
	}
	if strings.Contains(strings.ToLower(img.MediaType), "svg") || strings.EqualFold(filepath.Ext(img.Path), ".svg") {
		if svg, err := ui.ParseSVG(raw); err == nil {
			return svg
		}
	}
	if bmp, err := ui.DecodeBitmap(raw); err == nil {
		return bmp
	}
	return nil
}

func buildToolDocumentCards(a *state.App, h *Host, cp *state.ChatPane, sid, keyPrefix string, docs []mcpDocumentItem, p theme.Palette) {
	popoutPane := a.WindowPopoutPane()
	if popoutPane == nil && cp != nil && cp.IsPopout() {
		popoutPane = cp
	}
	ui.Column().Key(keyPrefix+"-docs").Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		for idx, item := range docs {
			doc := item
			name := strings.TrimSpace(doc.Name)
			if name == "" {
				name = doc.ID
			}
			sizeText := formatToolDocBytes(doc.Bytes)
			rowKey := fmt.Sprintf("%s-doc-%d", keyPrefix, idx)
			docPath := resolveMCPDocumentPath(a.DataDir, sid, doc.ID)

			row := ui.Row().Key(rowKey).Style(
				s.Width(s.Fill), s.MinHeight(34), s.Padding(5, 10), s.Gap(8),
				s.Radius(p.RBtn), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft),
				s.Align(s.Center), theme.HoverAttr(p.Animating),
			)
			row.Children(func() {
				ui.Icon(icons.FileText).Style(s.Width(14), s.Height(14), s.TextColor(p.Accent), s.Shrink(0))
				ui.Text(name).Style(
					s.FontSize(12.5), s.FontWeight(500), s.TextColor(p.Ink),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				).Tooltip(name)
				if sizeText != "" {
					ui.Text(sizeText).Style(
						s.FontSize(11.5), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.Shrink(0),
					)
				}
				action.Button(p, action.ButtonSpec{
					Key:      rowKey + "-preview",
					Label:    "预览",
					Icon:     icons.Eye,
					IconSize: 12,
					Tone:     action.ToneGhost,
					Size:     action.SizeSM,
					OnClick: func() {
						if docPath == "" {
							a.PushToast(ui.Toast{Title: "文档快照不可用", Type: "warning"})
							return
						}
						if h.OpenFilePreview != nil {
							h.OpenFilePreview(docPath)
							focusMainFromPopoutPane(a, popoutPane)
						}
					},
				})
				action.IconButton(p, action.IconSpec{
					Key:        rowKey + "-open",
					Icon:       icons.ExternalLink,
					Label:      "打开",
					Tooltip:    "用外部应用打开",
					Size:       22,
					IconSize:   12,
					Radius:     p.RSM,
					ShrinkZero: true,
					OnClick: func() {
						if docPath == "" {
							a.PushToast(ui.Toast{Title: "文档快照不可用", Type: "warning"})
							return
						}
						if err := mygo.Shell.OpenPath(docPath); err != nil {
							a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						}
					},
				})
			})
		}
	})
}

func resolveMCPDocumentPath(dataDir, sessionID, docID string) string {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(docID) == "" {
		return ""
	}
	base := filepath.Base(docID)
	if base != docID || base == "." || base == ".." || strings.ContainsAny(docID, `/\`) {
		return ""
	}
	sum := sha256.Sum256([]byte(sessionID))
	cand := filepath.Join(dataDir, "documents", hex.EncodeToString(sum[:]), base)
	info, err := os.Lstat(cand)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return ""
	}
	return cand
}

func formatToolDocBytes(n int) string {
	if n <= 0 {
		return ""
	}
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024.0*1024.0))
	}
}
