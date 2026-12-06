// Package annotate 实现全屏看图器与本地图片的原图像素标注模态浮层：
// 气泡内图标注完以「标注图.png」回填输入框附件，气泡外图支持保存原图或另存为。
package annotate

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"plume/internal/app/desktop/media"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	eng "plume/internal/ui/engines/annotate"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Session 保存当前打开的看图器标注会话（主线程独占，由 annotate.Host 持有）。
type Session struct {
	SrcPath    string
	FromBubble bool
	SessionID  string
	// OnAttach 当设置回调时，完成标注将直接把合成 PNG 交给调用方而非写回对话输入框。
	OnAttach func(rawPNG []byte)
	SrcImg   image.Image
	SrcBmp   *ui.Bitmap
	Doc      *eng.Document
	Canvas   eng.CanvasState
}

func openAnnotate(a *state.App, h *Host, srcPath string, fromBubble bool, sessionID string) {
	openAnnotateSession(a, h, srcPath, fromBubble, sessionID, nil)
}

func openAnnotateWithCallback(a *state.App, h *Host, srcPath, sessionID string, onAttach func(rawPNG []byte)) {
	openAnnotateSession(a, h, srcPath, false, sessionID, onAttach)
}

func openAnnotateSession(a *state.App, h *Host, srcPath string, fromBubble bool, sessionID string, onAttach func(rawPNG []byte)) {
	if a == nil || h == nil || strings.TrimSpace(srcPath) == "" {
		return
	}
	raw, resolvedPath, err := readSourceImage(a, srcPath)
	if err != nil {
		a.PushToast(ui.Toast{Title: locales.AnnotateFailedToast(err.Error()), Type: "error"})
		return
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		a.PushToast(ui.Toast{Title: locales.AnnotateFailedToast(err.Error()), Type: "error"})
		return
	}
	bmp := ui.NewBitmap(img)
	b := img.Bounds()
	h.session = &Session{
		SrcPath:    resolvedPath,
		FromBubble: fromBubble,
		SessionID:  strings.TrimSpace(sessionID),
		OnAttach:   onAttach,
		SrcImg:     img,
		SrcBmp:     bmp,
		Doc:        eng.NewDocument(b.Dx(), b.Dy()),
	}
	a.CloseImageLightbox()
	a.RT.Dispatch(func() {})
}

func commitInsertToComposer(a *state.App, h *Host, m locales.Messages) error {
	sess := Active(h)
	if sess == nil {
		return nil
	}
	raw, err := eng.ExportPNG(sess.SrcImg, sess.Doc)
	if err != nil {
		a.PushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	if sess.OnAttach != nil {
		sess.OnAttach(raw)
		Close(h)
		return nil
	}
	outName := m.AnnotateOutputName()
	if strings.TrimSpace(outName) == "" {
		outName = "标注图.png"
	}
	if err := attachAnnotatedPNGToTarget(a, h, sess.SessionID, outName, raw); err != nil {
		a.PushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	Close(h)
	a.PushToast(ui.Toast{Title: m.AnnotateInsertedToast(), Type: "success"})
	return nil
}

func commitSaveOriginal(a *state.App, h *Host, m locales.Messages) error {
	sess := Active(h)
	if sess == nil {
		return nil
	}
	raw, err := eng.ExportPNG(sess.SrcImg, sess.Doc)
	if err != nil {
		a.PushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	if sess.OnAttach != nil {
		sess.OnAttach(raw)
		Close(h)
		return nil
	}
	dst := sess.SrcPath
	if !filepath.IsAbs(dst) {
		return commitSaveAs(a, h, m)
	}
	if err := media.WriteFileAtomic(dst, raw, 0o644); err != nil {
		a.PushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	Close(h)
	a.PushToast(ui.Toast{Title: m.AnnotateSavedToast(filepath.Base(dst)), Type: "success"})
	return nil
}

func commitSaveAs(a *state.App, h *Host, m locales.Messages) error {
	sess := Active(h)
	if sess == nil {
		return nil
	}
	raw, err := eng.ExportPNG(sess.SrcImg, sess.Doc)
	if err != nil {
		a.PushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	if sess.OnAttach != nil {
		sess.OnAttach(raw)
		Close(h)
		return nil
	}
	saveDlg := a.Host.SaveFileDialog
	if saveDlg == nil {
		saveDlg = mygo.Dialog.Save
	}
	defName := m.AnnotateOutputName()
	if sess.SrcPath != "" && filepath.IsAbs(sess.SrcPath) {
		base := strings.TrimSuffix(filepath.Base(sess.SrcPath), filepath.Ext(sess.SrcPath))
		if base != "" {
			defName = base + "-annotated.png"
		}
	}
	rt := a.RT
	go func() {
		dst, dlgErr := saveDlg(mygo.SaveDialogOptions{
			Title:       m.AnnotateSaveAs(),
			DefaultPath: defName,
		})
		if dlgErr != nil || strings.TrimSpace(dst) == "" {
			return
		}
		if wErr := media.WriteFileAtomic(dst, raw, 0o644); wErr != nil {
			errMsg := m.AnnotateFailedToast(wErr.Error())
			rt.PostUI(func() {
				a.PushToast(ui.Toast{Title: errMsg, Type: "error"})
			})
			return
		}
		savedMsg := m.AnnotateSavedToast(filepath.Base(dst))
		rt.PostUI(func() {
			if Active(h) == sess {
				Close(h)
			}
			a.PushToast(ui.Toast{Title: savedMsg, Type: "success"})
		})
	}()
	return nil
}

func buildOverlay(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	sess := Active(h)
	if sess == nil {
		return
	}
	m := locales.In(c.Locale())
	labels := eng.ToolbarLabels{
		Pen:     m.AnnotateToolPen(),
		Arrow:   m.AnnotateToolArrow(),
		Line:    m.AnnotateToolLine(),
		Rect:    m.AnnotateToolRect(),
		Ellipse: m.AnnotateToolEllipse(),
		Step:    m.AnnotateToolStep(),
		Text:    m.AnnotateToolText(),
		Mosaic:  m.AnnotateToolMosaic(),
		Undo:    m.AnnotateUndo(),
		Clear:   m.AnnotateClear(),
	}

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("annotate-backdrop")).Absolute().Fill().
			Background(ui.RGBA(12, 12, 14, 0.86)).Modal().
			Role(ui.RoleDialog).Label(m.AnnotateTitle())
		p.Motion(backdrop, theme.DialogBackdropTransition(p.Reduced))

		if backdrop.OverlayShortcut(0, ui.KeyEscape) {
			Close(h)
			return
		}
		textInputFocused := sess.Canvas.EditingTextID != 0 && sess.Canvas.TextHandle.Focused(c)
		if !textInputFocused && backdrop.OverlayShortcut(ui.Cmd, ui.KeyZ) {
			sess.Doc.Undo()
		}
		if !textInputFocused && (backdrop.OverlayShortcut(0, ui.KeyDelete) || backdrop.OverlayShortcut(0, ui.KeyBackspace)) {
			if sess.Doc.DeleteSelected() && sess.Doc.FindItem(sess.Canvas.EditingTextID) == nil {
				sess.Canvas.EditingTextID = 0
			}
		}

		ui.Column(c.Key("annotate-shell")).Absolute().Fill().Padding(16, 20).Gap(12).Children(func() {
			// 顶栏：标题 + 8 工具条 + 关闭按钮
			ui.Row(c.Key("annotate-header")).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Text(c, m.AnnotateTitle()).FontSize(theme.FontH3).FontWeight(theme.WeightSemibold).
					TextColor(ui.RGB(255, 255, 255)).SingleLine().Shrink(0)
				ui.Spacer(c)
				eng.BuildToolbar(c, "annotate-toolbar", sess.Doc, p, labels)
				ui.Spacer(c)
				closeBtn := ui.ButtonBase(c.Key("annotate-close")).Size(30, 30).Radius(15).Center().
					Cursor(ui.CursorPointer).Label(m.AnnotateCancel()).Tooltip(m.AnnotateCancel())
				p.Hover(closeBtn)
				if closeBtn.Hovered() {
					closeBtn.Background(ui.RGBA(255, 255, 255, 0.14))
				}
				closeBtn.Children(func() {
					ui.Icon(c, icons.Close).Size(15, 15).TextColor(ui.RGB(255, 255, 255))
				})
				closeBtn.OnClick(func() { Close(h) })
			})

			// 主画布区
			ui.Box(c.Key("annotate-canvas-wrap")).Grow(1).MinHeight(0).FillWidth().
				Radius(p.RCard).Background(ui.RGBA(20, 20, 24, 0.9)).Border(1, ui.RGBA(255, 255, 255, 0.10)).Clip().Children(func() {
				eng.BuildCanvas(c, "annotate-canvas", sess.SrcBmp, sess.Doc, &sess.Canvas, p, m.AnnotateTextPlaceholder())
			})

			// 底栏导出操作
			ui.Row(c.Key("annotate-footer")).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(8).Children(func() {
				action.Button(c, p, action.ButtonSpec{
					Key:     "annotate-btn-cancel",
					Label:   m.AnnotateCancel(),
					Tone:    action.ToneOutline,
					Size:    action.SizeSM,
					OnClick: func() { Close(h) },
				})
				if sess.FromBubble || sess.OnAttach != nil {
					action.Button(c, p, action.ButtonSpec{
						Key:     "annotate-btn-insert",
						Label:   m.AnnotateDoneInsert(),
						Tone:    action.ToneAccent,
						Size:    action.SizeSM,
						OnClick: func() { _ = commitInsertToComposer(a, h, m) },
					})
				} else {
					if filepath.IsAbs(sess.SrcPath) {
						action.Button(c, p, action.ButtonSpec{
							Key:     "annotate-btn-save-orig",
							Label:   m.AnnotateSaveOriginal(),
							Tone:    action.ToneOutline,
							Size:    action.SizeSM,
							OnClick: func() { _ = commitSaveOriginal(a, h, m) },
						})
					}
					action.Button(c, p, action.ButtonSpec{
						Key:     "annotate-btn-save-as",
						Label:   m.AnnotateSaveAs(),
						Tone:    action.ToneAccent,
						Size:    action.SizeSM,
						OnClick: func() { _ = commitSaveAs(a, h, m) },
					})
				}
			})
		})
	})
}

func readSourceImage(a *state.App, srcPath string) ([]byte, string, error) {
	s := strings.TrimSpace(srcPath)
	if strings.HasPrefix(s, "data:") {
		idx := strings.IndexByte(s, ',')
		if idx < 0 {
			return nil, "", os.ErrInvalid
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s[idx+1:]))
		return raw, "", err
	}
	if filepath.IsAbs(s) {
		raw, err := os.ReadFile(s)
		return raw, s, err
	}
	full := filepath.Join(media.MediaDir(a), filepath.Base(s))
	raw, err := os.ReadFile(full)
	return raw, full, err
}

func attachAnnotatedPNGToTarget(a *state.App, h *Host, sessionID, outName string, raw []byte) error {
	if a == nil {
		return nil
	}
	host := h.orEmpty()
	if host.ApplyComposerDraft != nil {
		tmpDir, err := os.MkdirTemp("", "plume-annotate-*")
		if err == nil {
			defer func() { _ = os.RemoveAll(tmpDir) }()
			tmpPath := filepath.Join(tmpDir, filepath.Base(outName))
			if wErr := os.WriteFile(tmpPath, raw, 0o600); wErr == nil {
				host.ApplyComposerDraft(sessionID, "", true, []string{tmpPath})
				return nil
			}
		}
	}
	att, err := media.SaveImageAttachment(a, outName, raw, "image/png")
	if err != nil {
		return err
	}
	attachToTargetSession(a, sessionID, att)
	return nil
}

func attachToTargetSession(a *state.App, sessionID string, att state.PendingAttachment) {
	if a == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid != "" {
		for _, vp := range a.VisiblePanes() {
			if vp != nil && strings.TrimSpace(vp.SessionID) == sid && !a.IsLegacyPrimaryPane(vp) {
				vp.Composer.Attachments = append(vp.Composer.Attachments, att)
				vp.Composer.PendingFocus = true
				return
			}
		}
		if sid != a.CurrentID {
			if a.Drafts == nil {
				a.Drafts = map[string]state.SessionDraft{}
			}
			d := a.Drafts[sid]
			d.Attachments = append(d.Attachments, att)
			a.Drafts[sid] = d
			return
		}
	}
	a.Composer.Attachments = append(a.Composer.Attachments, att)
	a.Composer.PendingFocus = true
}
