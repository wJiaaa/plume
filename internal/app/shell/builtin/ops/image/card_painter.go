// card_painter.go 实现对话流生图卡片的双层 9×9px 流动点阵绘制、指数进度估算、
// 5 阶段文案映射、框外 4px 单次闪烁轮廓绘制及卡片元数据解析纯函数。
package image

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/theme"
)

const (
	cardCanvasHeight    float32 = 240
	cardEstimateCeiling float64 = 0.96
	cardFlashDelayMs    float64 = 180
	cardFlashDurMs      float64 = 1600
	cardRevealDurMs     float64 = 650
	cardFadeDurMs       float64 = 300
)

type runningProgressInfo struct {
	Ratio     float32
	Count     int
	Model     string
	Quality   string
	Edit      bool
	Retrying  bool
	StartedAt time.Time
}

func baseEstimateMs(modelID string) float64 {
	id := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case strings.Contains(id, "gpt-image"), strings.Contains(id, "chatgpt-image"), strings.Contains(id, "dall-e"):
		return 45_000
	case strings.Contains(id, "pro-image"), strings.Contains(id, "imagen-4.0-ultra"), strings.Contains(id, "seedream"):
		return 35_000
	default:
		return 22_000
	}
}

// estimateExpectedMs 对齐旧版 Electron progress.ts 的生图预期耗时估算。
func estimateExpectedMs(modelID, quality string, count int, edit bool) float64 {
	detail := 1.0
	switch strings.ToLower(strings.TrimSpace(quality)) {
	case "max":
		detail = 2.6
	case "high":
		detail = 1.5
	case "low":
		detail = 0.8
	}
	if count < 1 {
		count = 1
	}
	editFactor := 1.0
	if edit {
		editFactor = 1.15
	}
	return baseEstimateMs(modelID) * detail * (1 + 0.12*float64(count-1)) * editFactor
}

// estimateProgressAt 按指数曲线估算当前生图进度，上限 0.96 永不伪造 100%。
func estimateProgressAt(elapsedMs, expectedMs float64) float64 {
	if elapsedMs <= 0 || expectedMs <= 0 {
		return 0
	}
	return cardEstimateCeiling * (1 - math.Exp((-elapsedMs*2)/expectedMs))
}

func stageLabelForProgress(m locales.Messages, progress float64) string {
	switch {
	case progress < 0.12:
		return m.ImgGenStageBrief()
	case progress < 0.38:
		return m.ImgGenStageDraft()
	case progress < 0.66:
		return m.ImgGenStageScene()
	case progress < 0.88:
		return m.ImgGenStageDetail()
	default:
		return m.ImgGenStageFinish()
	}
}

// formatRetrySpan 按 45s / 12m / 1h 53m 格式输出额度恢复等待时长。
func formatRetrySpan(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 60_000 {
		secs := int64(math.Round(float64(ms) / 1000.0))
		if secs < 1 {
			secs = 1
		}
		return fmt.Sprintf("%ds", secs)
	}
	minutes := int64(math.Round(float64(ms) / 60_000.0))
	if minutes < 60 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
}

// revealEaseOut 返回 [0, 1] 的显影/淡入进度与是否仍在动画中（cubic ease-out）。
func revealEaseOut(elapsedMs, durMs float64, reduced bool) (progress float32, active bool) {
	if reduced || durMs <= 0 || elapsedMs >= durMs {
		return 1, false
	}
	if elapsedMs <= 0 {
		return 0, true
	}
	t := elapsedMs / durMs
	inv := 1.0 - t
	return float32(1.0 - inv*inv*inv), true
}

func formatCompletedCaption(m locales.Messages, det domain.ToolOutputDetails) string {
	var parts []string
	model := strings.TrimSpace(det.ModelName)
	if model == "" {
		model = strings.TrimSpace(det.Model)
	}
	if model != "" {
		parts = append(parts, model)
	}
	if len(det.Records) == 1 && det.Records[0].Width > 0 && det.Records[0].Height > 0 {
		parts = append(parts, fmt.Sprintf("%d×%d", det.Records[0].Width, det.Records[0].Height))
	}
	if missing := det.RequestedCount - len(det.Records); missing > 0 {
		parts = append(parts, m.ImgGenPartial(missing))
	}
	return strings.Join(parts, " · ")
}

func cardRowMaxWidth(reqWidth float32) float32 {
	if reqWidth > 0 {
		return max(float32(160), reqWidth)
	}
	return 560
}

func cardCanvasDims(ratio, maxW float32) (w, h float32) {
	if ratio <= 0 {
		ratio = 1.0
	}
	w = min(maxW, cardCanvasHeight*ratio)
	h = cardCanvasHeight
	if w < cardCanvasHeight*ratio {
		h = max(float32(120), w/ratio)
	}
	return w, h
}

func parseRunningProgress(req stateplugins.ToolCardReq, fallbackStart time.Time) runningProgressInfo {
	info := runningProgressInfo{
		Ratio:     1.0,
		Count:     1,
		StartedAt: fallbackStart,
	}
	if !req.StartedAt.IsZero() {
		info.StartedAt = req.StartedAt
	}
	ratioStr := ""
	if prog, ok := domain.LastProgressPayload(req.LiveOutput); ok {
		ratioStr = prog.AspectRatio
		if prog.Count > 0 {
			info.Count = min(4, max(1, prog.Count))
		}
		info.Model = prog.Model
		info.Quality = prog.Quality
		info.Edit = prog.Edit
		info.Retrying = prog.Retry != nil
		if prog.StartedAt > 0 {
			info.StartedAt = time.UnixMilli(prog.StartedAt)
		}
		if prog.ShapeHint > 0 && ratioStr == "" {
			info.Ratio = clampCardRatio(float32(prog.ShapeHint))
		}
	} else if prog, ok := domain.LastProgressPayload(req.Partial); ok {
		ratioStr = prog.AspectRatio
		if prog.Count > 0 {
			info.Count = min(4, max(1, prog.Count))
		}
	}
	if len(req.Input) > 0 {
		var args struct {
			AspectRatio string   `json:"aspect_ratio"`
			Count       int      `json:"count"`
			Quality     string   `json:"quality"`
			Model       string   `json:"model"`
			Images      []string `json:"images"`
		}
		if json.Unmarshal(req.Input, &args) == nil {
			if ratioStr == "" {
				ratioStr = args.AspectRatio
			}
			if info.Count == 1 && args.Count > 0 {
				info.Count = min(4, max(1, args.Count))
			}
			if info.Quality == "" {
				info.Quality = args.Quality
			}
			if info.Model == "" {
				info.Model = args.Model
			}
			if !info.Edit && len(args.Images) > 0 {
				info.Edit = true
			}
		}
	}
	if parsed, ok := parseAspectRatioText(ratioStr); ok {
		info.Ratio = clampCardRatio(parsed)
	}
	return info
}

func recordAspectRatio(rec domain.Record, fallback float32) float32 {
	if rec.Width > 0 && rec.Height > 0 {
		return clampCardRatio(float32(rec.Width) / float32(rec.Height))
	}
	if parsed, ok := parseAspectRatioText(rec.AspectRatio); ok {
		return clampCardRatio(parsed)
	}
	if fallback > 0 {
		return clampCardRatio(fallback)
	}
	return 1.0
}

func parseAspectRatioText(ratio string) (float32, bool) {
	parts := strings.Split(strings.TrimSpace(ratio), ":")
	if len(parts) != 2 {
		return 0, false
	}
	a, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	b, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil || a <= 0 || b <= 0 {
		return 0, false
	}
	return float32(a / b), true
}

func clampCardRatio(r float32) float32 {
	return min(float32(3.0), max(float32(0.35), r))
}

func easeInOutSine(t float64) float64 {
	return 0.5 - 0.5*math.Cos(math.Pi*t)
}

func lerpF64(a, b, t float64) float64 {
	return a + (b-a)*t
}

// drawDotMatrixCanvas 绘制与旧版 Electron image.css 对齐的双层 9×9px 流动点阵画布：
// 底层淡点阵（42% ink，0.85px 半径）随两团柔边光斑 3.2s 交替漂移；
// 上层亮点阵（70% ink，1.15px 半径）随 135° 斜向光带 2.4s 从左上扫向右下；
// reduced 模式下停留在静态参考帧且零重绘。
func drawDotMatrixCanvas(painter *ui.Painter, r ui.Rect, pal theme.Palette, radius float32, reduced bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	painter.Fill(r, pal.Ink.Alpha(0.05), radius)

	var b1x, b1y, b2x, b2y float64
	sweepPos := -1.0
	if reduced {
		b1x, b1y = 1.0, 0.0
		b2x, b2y = 0.0, 0.75
	} else {
		nowMs := float64(painter.Now().UnixMilli())
		driftCycle := math.Mod(nowMs, 6400.0) / 3200.0
		if driftCycle > 1.0 {
			driftCycle = 2.0 - driftCycle
		}
		if driftCycle <= 0.5 {
			p := easeInOutSine(driftCycle * 2.0)
			b1x, b1y = lerpF64(1.0, 0.35, p), lerpF64(0.0, 1.0, p)
			b2x, b2y = lerpF64(0.0, 0.75, p), lerpF64(0.75, 0.15, p)
		} else {
			p := easeInOutSine((driftCycle - 0.5) * 2.0)
			b1x, b1y = lerpF64(0.35, 0.0, p), lerpF64(1.0, 0.15, p)
			b2x, b2y = lerpF64(0.75, 1.0, p), lerpF64(0.15, 1.0, p)
		}
		sweepT := easeInOutSine(math.Mod(nowMs, 2400.0) / 2400.0)
		sweepPos = lerpF64(-0.32, 1.32, sweepT)
	}

	const step float32 = 9.0
	invW := 1.0 / float64(r.W)
	invH := 1.0 / float64(r.H)
	startX := r.X + float32(math.Mod(float64(r.W), float64(step)))*0.5 + step*0.5
	startY := r.Y + float32(math.Mod(float64(r.H), float64(step)))*0.5 + step*0.5

	painter.Clip(r, radius, func() {
		for y := startY; y < r.Y+r.H; y += step {
			v := (float64(y) - float64(r.Y)) * invH
			dy1, dy2 := (v-b1y)/0.45, (v-b2y)/0.375
			dy1Sq, dy2Sq := dy1*dy1, dy2*dy2
			for x := startX; x < r.X+r.W; x += step {
				u := (float64(x) - float64(r.X)) * invW
				dx1, dx2 := (u-b1x)/0.45, (u-b2x)/0.375
				m1 := max(0.0, 1.0-math.Sqrt(dx1*dx1+dy1Sq))
				m2 := max(0.0, 1.0-math.Sqrt(dx2*dx2+dy2Sq))
				if baseMask := m1 + m2*(1.0-m1); baseMask > 0.03 {
					const rad float32 = 0.85
					painter.Fill(ui.Rect{X: x - rad, Y: y - rad, W: rad * 2, H: rad * 2}, pal.Ink.Alpha(float32(0.42*baseMask)), rad)
				}
				if !reduced {
					if dist := math.Abs((u+v)*0.5 - sweepPos); dist < 0.24 {
						if sweepMask := 0.5 * (1.0 + math.Cos(math.Pi*dist/0.24)); sweepMask > 0.04 {
							const rad float32 = 1.15
							painter.Fill(ui.Rect{X: x - rad, Y: y - rad, W: rad * 2, H: rad * 2}, pal.Ink.Alpha(float32(0.70*sweepMask)), rad)
						}
					}
				}
			}
		}
	})
	if !reduced {
		painter.AnimationFrameRate(30)
	}
}

// drawCardFlashOutline 在画布外缘绘制 4px 单次淡入淡出轮廓光圈，不改变任何布局尺寸避免抖动。
func drawCardFlashOutline(painter *ui.Painter, r ui.Rect, pal theme.Palette, radius float32, elapsedMs float64, reduced bool) {
	if reduced || elapsedMs < 0 || elapsedMs > cardFlashDelayMs+cardFlashDurMs {
		return
	}
	if elapsedMs < cardFlashDelayMs {
		painter.AnimationFrame()
		return
	}
	t := (elapsedMs - cardFlashDelayMs) / cardFlashDurMs
	var alpha float64
	if t <= 0.25 {
		alpha = 0.55 * (t / 0.25)
	} else {
		rem := 1.0 - (t-0.25)/0.75
		alpha = 0.55 * rem * rem
	}
	if alpha > 0.01 {
		outRect := ui.Rect{X: r.X - 2, Y: r.Y - 2, W: r.W + 4, H: r.H + 4}
		painter.Border(outRect, pal.Accent.Alpha(float32(alpha)), 4, radius+2)
	}
	painter.AnimationFrame()
}
