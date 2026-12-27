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
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"plume/internal/app/desktop/media"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/atomicfile"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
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
	OnAttach      func(rawPNG []byte)
	SrcImg        image.Image
	SrcNRGBA      *image.NRGBA
	SrcBmp        *ui.Bitmap
	Doc           *eng.Document
	Canvas        eng.CanvasState
	SeamlessEnter bool // 从已开启的暗房灯箱直接交接进入时为 true，跳过从透明起步的入场淡入以消除亮闪
}

// Open 读取目标图片并打开看图器标注模态浮层。
func Open(h *Host, srcPath string, fromBubble bool, sessionID string) {
	openAnnotateSession(h, srcPath, fromBubble, sessionID, nil)
}

// OpenWithCallback 读取目标图片并打开标注模态浮层，完成时把合成 PNG 直接交回 onAttach 而非回填对话输入框。
func OpenWithCallback(h *Host, srcPath, sessionID string, onAttach func(rawPNG []byte)) {
	openAnnotateSession(h, srcPath, false, sessionID, onAttach)
}

func openAnnotateSession(h *Host, srcPath string, fromBubble bool, sessionID string, onAttach func(rawPNG []byte)) {
	if h == nil || strings.TrimSpace(srcPath) == "" {
		return
	}
	raw, resolvedPath, err := readSourceImage(h, srcPath)
	if err != nil {
		h.pushToast(ui.Toast{Title: locales.AnnotateFailedToast(err.Error()), Type: "error"})
		return
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		h.pushToast(ui.Toast{Title: locales.AnnotateFailedToast(err.Error()), Type: "error"})
		return
	}
	nrgba := toNRGBAImage(img)
	bmp := ui.NewBitmap(nrgba)
	b := nrgba.Bounds()
	sess := &Session{
		SrcPath:    resolvedPath,
		FromBubble: fromBubble,
		SessionID:  strings.TrimSpace(sessionID),
		OnAttach:   onAttach,
		SrcImg:     img,
		SrcNRGBA:   nrgba,
		SrcBmp:     bmp,
		Doc:        eng.NewDocument(b.Dx(), b.Dy()),
	}
	if h.CloseLightbox != nil {
		// 先写入 session 指针再关闭灯箱，确保灯箱关闭监听读取 HasOpen(h) 时能立即识别同舞台交接并跳过 260ms 退场。
		h.session = sess
		sess.SeamlessEnter = h.CloseLightbox()
	}
	h.setSession(sess)
	h.postUI(func() {})
}

// CommitInsertToComposer 将当前标注合成导出 PNG，并以「标注图.png」回填至输入框附件。
func CommitInsertToComposer(h *Host, m locales.Messages) error {
	sess := Active(h)
	if sess == nil {
		return nil
	}
	raw, err := eng.ExportPNG(sess.SrcImg, sess.Doc)
	if err != nil {
		h.pushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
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
	if err := attachAnnotatedPNGToTarget(h, sess.SessionID, outName, raw); err != nil {
		h.pushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	Close(h)
	h.pushToast(ui.Toast{Title: m.AnnotateInsertedToast(), Type: "success"})
	return nil
}

// CommitSaveOriginal 将标注合成 PNG 原子覆盖保存回原文件路径（仅气泡外本地文件）。
func CommitSaveOriginal(h *Host, m locales.Messages) error {
	sess := Active(h)
	if sess == nil {
		return nil
	}
	raw, err := eng.ExportPNG(sess.SrcImg, sess.Doc)
	if err != nil {
		h.pushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	dst := sess.SrcPath
	if !filepath.IsAbs(dst) {
		return CommitSaveAs(h, m)
	}
	if err := media.WriteFileAtomic(dst, raw, 0o644); err != nil {
		h.pushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	Close(h)
	h.pushToast(ui.Toast{Title: m.AnnotateSavedToast(filepath.Base(dst)), Type: "success"})
	return nil
}

// CommitSaveAs 导出合成 PNG 并通过系统另存为对话框原子写盘。
func CommitSaveAs(h *Host, m locales.Messages) error {
	sess := Active(h)
	if sess == nil {
		return nil
	}
	raw, err := eng.ExportPNG(sess.SrcImg, sess.Doc)
	if err != nil {
		h.pushToast(ui.Toast{Title: m.AnnotateFailedToast(err.Error()), Type: "error"})
		return err
	}
	// 在主线程进入后台协程前预先捕获对话框与回主线程派发函数，避免后台协程读取可变的 Host 字段。
	saveDlg := h.orEmpty().SaveFileDialog
	if saveDlg == nil {
		saveDlg = mygo.Dialog.Save
	}
	postUI := h.orEmpty().PostUI
	defName := m.AnnotateOutputName()
	if sess.SrcPath != "" && filepath.IsAbs(sess.SrcPath) {
		base := strings.TrimSuffix(filepath.Base(sess.SrcPath), filepath.Ext(sess.SrcPath))
		if base != "" {
			defName = base + "-annotated.png"
		}
	}
	runSave := func(dispatch func(func())) {
		dst, dlgErr := saveDlg(mygo.SaveDialogOptions{
			Title:       m.AnnotateSaveAs(),
			DefaultPath: defName,
		})
		if dlgErr != nil || strings.TrimSpace(dst) == "" {
			return
		}
		if wErr := media.WriteFileAtomic(dst, raw, 0o644); wErr != nil {
			errMsg := m.AnnotateFailedToast(wErr.Error())
			dispatch(func() {
				h.pushToast(ui.Toast{Title: errMsg, Type: "error"})
			})
			return
		}
		savedMsg := m.AnnotateSavedToast(filepath.Base(dst))
		dispatch(func() {
			if Active(h) == sess {
				Close(h)
			}
			h.pushToast(ui.Toast{Title: savedMsg, Type: "success"})
		})
	}
	// 因为无头单测可能未接入 PostUI，所以 postUI == nil 时在当前调用线程同步执行保存与 UI 回调，严禁起后台协程回退直写 UI 信号。
	if postUI == nil {
		runSave(func(fn func()) { fn() })
		return nil
	}
	go func() {
		runSave(postUI)
	}()
	return nil
}

var (
	annotateGlassBtnBg          = s.RGBA(255, 255, 255, 0.08)
	annotateGlassBtnHoverBg     = s.RGBA(255, 255, 255, 0.16)
	annotateGlassBtnPressBg     = s.RGBA(255, 255, 255, 0.22)
	annotateGlassBtnBorder      = s.RGBA(255, 255, 255, 0.20)
	annotateGlassBtnHoverBorder = s.RGBA(255, 255, 255, 0.32)
	annotateGlassBtnPressBorder = s.RGBA(255, 255, 255, 0.38)
	annotateGlassBtnFg          = s.RGBA(255, 255, 255, 0.92)
	annotateGlassBtnActiveFg    = s.RGB(255, 255, 255)
)

// buildAnnotateGlassButton 渲染固定深色遮罩上的深色玻璃次操作按钮，
// 避免浅色主题下沿用窗口色板在暗幕上绘制黑字与刺眼浅灰描边。
func buildAnnotateGlassButton(key string, label func() string, onClick func()) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      label,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusSM,
		Height:     theme.HeightSM,
		Padding:    s.Padding(0, theme.Space8),
		Justify:    s.Center,
		PressScale: theme.PressScaleDown,
		ExtraStyle: []s.Attr{
			s.Background(annotateGlassBtnBg),
			s.BorderWidth(1),
			s.BorderColor(annotateGlassBtnBorder),
			s.TextColor(annotateGlassBtnFg),
			s.Hover(
				s.Background(annotateGlassBtnHoverBg),
				s.BorderColor(annotateGlassBtnHoverBorder),
				s.TextColor(annotateGlassBtnActiveFg),
			),
			s.Pressed(
				s.Background(annotateGlassBtnPressBg),
				s.BorderColor(annotateGlassBtnPressBorder),
				s.TextColor(annotateGlassBtnActiveFg),
			),
		},
		OnClick: onClick,
		Children: func(_ primitive.InteractiveState) {
			ui.Text(label).Style(
				s.FontSize(theme.FontLabel),
				s.FontWeight(theme.WeightRegular),
				s.SingleLine(true),
			)
		},
	})
}

// BuildOverlay 渲染全屏深色标注模态浮层（严禁同时检查 PressedOutside 与 backdrop.Pressed）。
func BuildOverlay(h *Host) {
	if h == nil {
		return
	}
	r := theme.Reader()
	sig := h.ensureSignal()
	ui.DynamicOn(sig.Get, func(sess *Session) {
		if sess == nil {
			return
		}
		c := ui.Current()
		curMessages := func() locales.Messages { return locales.In(ui.Untrack(c.Locale)) }

		backdropMotion := theme.LiveDialogBackdrop()
		if sess.SeamlessEnter {
			backdropMotion = theme.LiveDialogBackdropExitOnly()
		}

		// 将暗幕与整套标注界面收敛为单一根容器：关闭时画布、顶底栏与暗幕同步淡出，避免内容层先销毁造成空黑闪屏。
		ui.Overlay(func() {
			var canvasEl ui.Element
			ui.Column().Key("annotate-shell").Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Background(s.RGBA(12, 12, 14, 0.86)),
				s.Padding(16, 20), s.Gap(12),
				backdropMotion,
			).Modal().Role(ui.RoleDialog).Label(locales.AnnotateTitle).Children(func() {
				// 顶栏：仅保留右上角关闭按钮（不渲染左上角标题文字，避免与 macOS 交通灯重叠）。
				ui.Row().Key("annotate-header").Style(
					s.Width(s.Fill), s.Align(s.Center), s.Gap(12),
				).Children(func() {
					ui.Spacer()
					cancelTip := locales.AnnotateCancel
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:              "annotate-close",
						Label:            cancelTip,
						Tooltip:          cancelTip,
						TooltipPlacement: theme.TooltipBottom,
						Tone:             primitive.ToneBare,
						Width:            30,
						Height:           30,
						CustomRadius:     15,
						Justify:          s.Center,
						ExtraStyle: []s.Attr{
							s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
							theme.HoverOf(r),
						},
						OnClick: func() { Close(h) },
						Children: func(_ primitive.InteractiveState) {
							action.AnimatedIconGroup("annotate-close-ico", icons.Close, 15, s.RGB(255, 255, 255))
						},
					})
				})

				// 主画布区
				ui.Box().Key("annotate-canvas-wrap").Style(
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
					s.Radius(func() float32 { return r.Get().RCard }),
					s.Background(s.RGBA(20, 20, 24, 0.9)),
					s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.10)), s.Overflow(s.Clip),
				).Children(func() {
					canvasEl = eng.BuildCanvasWithOptions("annotate-canvas", sess.SrcBmp, sess.Doc, &sess.Canvas, locales.AnnotateTextPlaceholder, eng.CanvasOptions{
						SrcImg:     sess.SrcNRGBA,
						ShowMosaic: true,
					})
				})

				// 底栏：深色玻璃标注工具条（气泡朝上展开） + 导出动作
				ui.Row().Key("annotate-footer").Style(
					s.Width(s.Fill), s.Align(s.Center), s.Gap(12),
				).Children(func() {
					ui.Spacer()
					ui.DynamicOn(c.Locale, func(loc string) {
						eng.BuildFloatingToolbar("annotate-toolbar", sess.Doc, eng.ToolbarConfig{
							Labels:     buildToolbarLabels(locales.In(loc)),
							BubbleSide: func() eng.BubbleSide { return eng.BubbleAbove },
							OnSelectMutated: func() {
								sess.Canvas.SyncTextSelection(sess.Doc)
							},
						})
					})
					ui.Spacer()
					buildAnnotateGlassButton("annotate-btn-cancel", locales.AnnotateCancel, func() { Close(h) })
					if sess.FromBubble || sess.OnAttach != nil {
						action.Button(action.ButtonSpec{
							Key:   "annotate-btn-insert",
							Label: locales.AnnotateDoneInsert,
							Tone:  action.ToneAccent,
							Size:  action.SizeSM,
							OnClick: func() {
								sess.Canvas.FlushText(sess.Doc)
								_ = CommitInsertToComposer(h, curMessages())
							},
						})
					} else {
						if filepath.IsAbs(sess.SrcPath) {
							buildAnnotateGlassButton("annotate-btn-save-orig", locales.AnnotateSaveOriginal, func() {
								sess.Canvas.FlushText(sess.Doc)
								_ = CommitSaveOriginal(h, curMessages())
							})
						}
						action.Button(action.ButtonSpec{
							Key:   "annotate-btn-save-as",
							Label: locales.AnnotateSaveAs,
							Tone:  action.ToneAccent,
							Size:  action.SizeSM,
							OnClick: func() {
								sess.Canvas.FlushText(sess.Doc)
								_ = CommitSaveAs(h, curMessages())
							},
						})
					}
				})
			})

			registerModalShortcuts(h, sess, canvasEl)
		})
	})
}

func readSourceImage(h *Host, srcPath string) ([]byte, string, error) {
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
	mediaDir := ""
	if h != nil && h.MediaDir != nil {
		mediaDir = h.MediaDir()
	}
	full, _, err := llm.ResolveMediaBlobPath(mediaDir, s)
	if err != nil {
		return nil, "", err
	}
	raw, err := os.ReadFile(full)
	return raw, full, err
}

func attachAnnotatedPNGToTarget(h *Host, sessionID, outName string, raw []byte) error {
	host := h.orEmpty()
	if host.ApplyComposerDraft != nil {
		tmpDir, err := os.MkdirTemp("", "plume-annotate-*")
		if err == nil {
			defer func() { _ = os.RemoveAll(tmpDir) }()
			tmpPath := filepath.Join(tmpDir, filepath.Base(outName))
			if wErr := atomicfile.WritePrivate(tmpPath, raw); wErr == nil {
				host.ApplyComposerDraft(sessionID, "", true, []string{tmpPath})
				return nil
			}
		}
	}
	if host.AttachFallbackPNG != nil {
		return host.AttachFallbackPNG(sessionID, outName, raw)
	}
	return nil
}
