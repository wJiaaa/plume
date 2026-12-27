// fox_intro_settle.go 负责开场透明层最后 0.40s 由像素狐狸组件演完「落地到坐下」逐格动作，
// 并在淡出期间与底层真首页狐狸逐像素重合绘制。
package onboarding

import (
	"image"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/mascot/pixelfox"
)

type overlaySettleFox struct {
	ctrl    *pixelfox.Controller
	originX float32
	originY float32
	started bool
}

func (f *overlaySettleFox) start(seat FoxIntroSeatSnapshot, scale float64, targetLocal image.Rectangle) {
	if f == nil || f.started || !seat.Valid {
		return
	}
	if scale <= 0 {
		scale = 2.0
	}
	layout := pixelfox.Layout{
		CompX:               0,
		CompY:               seat.SeatYPt,
		CompW:               seat.SeatXPt + pixelfox.DefaultSeatOffsetFromRight,
		CompH:               86,
		SeatOffsetFromRight: pixelfox.DefaultSeatOffsetFromRight,
		CellSize:            pixelfox.DefaultCellSize,
		Scale:               scale,
	}
	ctrl := pixelfox.NewController(pixelfox.WithLayout(layout))
	ctrl.StartIntroSettle()
	f.ctrl = ctrl
	f.originX = float32(targetLocal.Min.X) + float32(seat.SeatXPt)
	f.originY = float32(targetLocal.Min.Y) + float32(seat.SeatYPt)
	f.started = true
}

func (f *overlaySettleFox) step(dtSec float64) {
	if f == nil || !f.started || f.ctrl == nil || dtSec <= 0 {
		return
	}
	f.ctrl.Step(dtSec)
}

func (f *overlaySettleFox) draw(p *ui.Painter, dark bool) {
	if f == nil || !f.started || f.ctrl == nil || p == nil {
		return
	}
	pixelfox.Draw(p, f.ctrl, f.originX, f.originY, float32(pixelfox.DefaultCellSize), p.Scale(), dark)
}
