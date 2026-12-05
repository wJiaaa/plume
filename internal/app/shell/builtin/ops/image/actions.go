// actions.go 实现生图模型路由解析及卡片/画廊共用的灯箱、复制、下载、改图回送与定位动作。
package image

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
)

func (p *Plugin) resolveModelEndpoint(ctx context.Context, requested string) (domain.ModelEndpoint, error) {
	if p.app == nil {
		return domain.ModelEndpoint{}, errors.New("app unavailable")
	}
	wanted := strings.TrimSpace(requested)
	if wanted == "" {
		wanted = strings.TrimSpace(p.app.Prefs.ImageModel)
	}
	var all []llm.ProviderConfig
	if p.app.Bus.AllDisplayProviders != nil {
		all = p.app.Bus.AllDisplayProviders()
	} else {
		all = append(all, p.app.Providers...)
		all = append(all, p.app.ChatgptProviders...)
	}

	matchProvider := func(prov llm.ProviderConfig, mdl llm.ProviderModel) (domain.ModelEndpoint, error) {
		key := strings.TrimSpace(prov.APIKey)
		if key == "" && prov.TokenSource != nil {
			tok, err := prov.TokenSource(ctx)
			if err != nil {
				return domain.ModelEndpoint{}, err
			}
			key = tok
		}
		return domain.ModelEndpoint{
			BaseURL: prov.BaseURL,
			APIKey:  key,
			ModelID: mdl.ModelID,
			Name:    mdl.Name,
		}, nil
	}

	// 1. 精确匹配 <provider>/<modelId> 或 <modelId>
	if wanted != "" {
		for _, prov := range all {
			if !prov.Enabled || strings.TrimSpace(prov.BaseURL) == "" {
				continue
			}
			for _, mdl := range prov.Models {
				full := prov.ID + "/" + mdl.ModelID
				if strings.EqualFold(wanted, full) || strings.EqualFold(wanted, mdl.ModelID) {
					return matchProvider(prov, mdl)
				}
			}
		}
	}
	// 2. 自动回退到首个已启用的生图模型
	for _, prov := range all {
		if !prov.Enabled || strings.TrimSpace(prov.BaseURL) == "" {
			continue
		}
		for _, mdl := range prov.Models {
			if llm.IsImageModel(mdl) {
				return matchProvider(prov, mdl)
			}
		}
	}
	// 3. 若配置了 Magpie 网关则按 Magpie 网关兜底
	if gw := p.app.Gateway; strings.TrimSpace(gw.BaseURL) != "" {
		mid := wanted
		if mid == "" {
			mid = "gpt-image-1"
		}
		return domain.ModelEndpoint{BaseURL: gw.BaseURL, APIKey: gw.APIKey, ModelID: mid, Name: mid}, nil
	}
	return domain.ModelEndpoint{}, errors.New("no image generation model configured in Settings > Models")
}

func (p *Plugin) openLightboxForRecord(rec domain.Record) {
	if p.app == nil || strings.TrimSpace(rec.MediaPath) == "" {
		return
	}
	title := strings.TrimSpace(rec.Prompt)
	if title == "" {
		title = filepath.Base(rec.MediaPath)
	}
	p.app.OpenImageLightbox([]state.LightboxImage{{
		Title: title,
		Path:  rec.MediaPath,
	}}, 0)
}

func (p *Plugin) copyRecordImage(c *ui.Context, m locales.Messages, rec domain.Record) {
	if p.app == nil || strings.TrimSpace(rec.MediaPath) == "" {
		return
	}
	if p.app.Bus.CopyImageToClipboard != nil && c != nil {
		if err := p.app.Bus.CopyImageToClipboard(c.Services(), rec.MediaPath); err != nil {
			p.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			return
		}
		p.app.PushToast(ui.Toast{Title: m.ImgGenCopiedToast(), Type: "success"})
		return
	}
	full := filepath.Join(domain.MediaDir(p.resolveDataDir(nil)), filepath.Base(rec.MediaPath))
	raw, err := os.ReadFile(full)
	if err != nil {
		p.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	writer := p.app.WriteClipboardImage
	if writer == nil {
		writer = mygo.Clipboard.WriteImage
	}
	if err := writer(raw); err != nil {
		p.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	p.app.PushToast(ui.Toast{Title: m.ImgGenCopiedToast(), Type: "success"})
}

func (p *Plugin) downloadRecordImage(m locales.Messages, rec domain.Record) {
	if p.app == nil || strings.TrimSpace(rec.MediaPath) == "" {
		return
	}
	full := filepath.Join(domain.MediaDir(p.resolveDataDir(nil)), filepath.Base(rec.MediaPath))
	raw, err := os.ReadFile(full)
	if err != nil {
		p.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	saveDlg := p.app.SaveFileDialog
	if saveDlg == nil {
		saveDlg = mygo.Dialog.Save
	}
	update := p.app.Update
	defName := filepath.Base(rec.MediaPath)
	go func() {
		dst, dlgErr := saveDlg(mygo.SaveDialogOptions{
			Title:       m.ImgGenHoverDownload(),
			DefaultPath: defName,
		})
		if dlgErr != nil || strings.TrimSpace(dst) == "" {
			return
		}
		wErr := os.WriteFile(dst, raw, 0o644)
		notify := func() {
			if wErr != nil {
				p.app.PushToast(ui.Toast{Title: wErr.Error(), Type: "error"})
				return
			}
			p.app.PushToast(ui.Toast{Title: m.ImgGenSavedToast(filepath.Base(dst)), Type: "success"})
		}
		if update != nil {
			update(notify)
		} else {
			notify()
		}
	}()
}

// sendEditDraftToSession 把改图指令与来源图片回填到所属会话输入框草稿并切换过去。
func (p *Plugin) sendEditDraftToSession(m locales.Messages, rec domain.Record, instruction string) {
	if p.app == nil {
		return
	}
	sid := strings.TrimSpace(rec.SessionID)
	if sid != "" {
		p.app.ActivePluginRailPage = ""
		if p.app.Bus.OpenSession != nil {
			p.app.Bus.OpenSession(sid)
		}
	}
	draftText := strings.TrimSpace(instruction)
	if draftText == "" {
		draftText = fmt.Sprintf("基于这张图继续修改：%s\n", strings.TrimSpace(rec.Prompt))
	}
	if rec.MediaPath != "" {
		full := filepath.Join(domain.MediaDir(p.resolveDataDir(nil)), filepath.Base(rec.MediaPath))
		if p.app.Bus.AttachFilePaths != nil {
			p.app.Bus.AttachFilePaths([]string{full})
		}
	}
	p.app.Input = draftText
	p.app.PendingDraft = draftText
	p.app.PendingDraftSet = true
	p.app.PendingFocusEnd = true
	p.app.PendingFocus = true
	p.app.PushToast(ui.Toast{Title: m.ImgGenEditDraftSent(), Type: "success"})
}

func (p *Plugin) locateInTranscript(rec domain.Record) {
	if p.app == nil {
		return
	}
	p.uiMu.Lock()
	p.flashCallID = rec.ToolCallID
	p.flashMedia = rec.MediaPath
	p.flashUntil = time.Now().Add(2200 * time.Millisecond)
	p.scrolledCall = ""
	p.uiMu.Unlock()

	p.app.ActivePluginRailPage = ""
	if strings.TrimSpace(rec.SessionID) != "" && p.app.Bus.OpenSession != nil {
		p.app.Bus.OpenSession(rec.SessionID)
	}
	p.requestRepaint()
}

func (p *Plugin) openInGallery(rec domain.Record) {
	if p.app == nil {
		return
	}
	p.uiMu.Lock()
	p.selectedID = rec.ID
	p.editDraft = ""
	p.uiMu.Unlock()
	p.app.AgentRuntime.LeaveExtensions()
	p.app.ActivePluginRailPage = galleryRailPageID
	p.requestRepaint()
}
