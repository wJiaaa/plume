// flight_widget.go 将 L2 通用共享元素图片飞行组件（lightbox.ImageFlight）注册为强类型 JSX 标签 PlumeImageFlight，
// 供任意外部 TSX 插件以零每帧 JS 开销驱动两处矩形之间的原生 GPU 共享元素图片过渡。
package tsxhost

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay/lightbox"
)

type plumeImageFlightProps struct {
	Key          string       `json:"key,omitempty"`
	Phase        string       `json:"phase,omitempty"`
	FlightKey    string       `json:"flightKey,omitempty"`
	ImageRef     string       `json:"imageRef,omitempty"`
	MediaRef     string       `json:"mediaRef,omitempty"`
	FallbackRef  string       `json:"fallbackRef,omitempty"`
	From         string       `json:"from,omitempty"`
	To           string       `json:"to,omitempty"`
	ClipViewport string       `json:"clipViewport,omitempty"`
	FromRadius   float64      `json:"fromRadius,omitempty"`
	ToRadius     float64      `json:"toRadius,omitempty"`
	Overlay      bool         `json:"overlay,omitempty"`
	ZIndex       int          `json:"zIndex,omitempty"`
	OnSettled    func(string) `json:"onSettled,omitempty"`
}

func registerPlumeFlightWidget(app *tsx.App, host *Host, rec *surfaceRecord) {
	tsx.TypedComponent[plumeImageFlightProps](app, "PlumeImageFlight", func(p tsx.Props) {
		mountPlumeImageFlight(p, host, rec)
	})
}

func mountPlumeImageFlight(p tsx.Props, host *Host, rec *surfaceRecord) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-flight-%d", widgetKeySeq.Add(1))
	}
	phaseFn := p.StringFunc("phase")
	flightKeyFn := p.StringFunc("flightKey")
	imageRefFn := p.StringFunc("imageRef")
	mediaRefFn := p.StringFunc("mediaRef")
	fallbackRefFn := p.StringFunc("fallbackRef")
	fromFn := p.StringFunc("from")
	toFn := p.StringFunc("to")
	clipFn := p.StringFunc("clipViewport")
	fromRadiusFn := p.FloatFunc("fromRadius", 0)
	toRadiusFn := p.FloatFunc("toRadius", 0)
	staticFrom, staticFromR := parseAnyFlightRect(p, "from")
	staticTo, staticToR := parseAnyFlightRect(p, "to")
	staticClip, _ := parseAnyFlightRect(p, "clipViewport")
	overlay := p.Bool("overlay", true)
	zIndex := p.Int("zIndex", 2)
	onSettled := p.Callback("onSettled")

	pluginID := ""
	if rec != nil {
		pluginID = rec.spec.PluginID
	}

	resolveFrom := func() (ui.Rect, float32) {
		if rect, rad, ok := parseFlightRectString(fromFn()); ok {
			return rect, rad
		}
		return staticFrom, staticFromR
	}
	resolveTo := func() (ui.Rect, float32) {
		if rect, rad, ok := parseFlightRectString(toFn()); ok {
			return rect, rad
		}
		return staticTo, staticToR
	}
	resolveClip := func() ui.Rect {
		if rect, _, ok := parseFlightRectString(clipFn()); ok {
			return rect
		}
		return staticClip
	}

	lightbox.ImageFlight(lightbox.ImageFlightSpec{
		Key:       key,
		Phase:     phaseFn,
		FlightKey: flightKeyFn,
		Source: func() ui.ImageSource {
			if host != nil && host.ImageReadyRev != nil {
				_ = host.ImageReadyRev()
			}
			primary := strings.TrimSpace(mediaRefFn())
			if primary == "" {
				primary = strings.TrimSpace(imageRefFn())
			}
			fallback := strings.TrimSpace(fallbackRefFn())
			if host == nil || host.ResolveImageRef == nil {
				return nil
			}
			if primary != "" {
				if bmp, ready := host.ResolveImageRef(pluginID, primary); ready && bmp != nil {
					return bmp
				}
			}
			if fallback != "" && fallback != primary {
				if bmp, ready := host.ResolveImageRef(pluginID, fallback); ready && bmp != nil {
					return bmp
				}
			}
			return nil
		},
		From: func() ui.Rect {
			rect, _ := resolveFrom()
			return rect
		},
		To: func() ui.Rect {
			rect, _ := resolveTo()
			return rect
		},
		ClipViewport: resolveClip,
		FromRadius: func() float32 {
			if r := float32(fromRadiusFn()); r > 0 {
				return r
			}
			_, rad := resolveFrom()
			return rad
		},
		ToRadius: func() float32 {
			if r := float32(toRadiusFn()); r > 0 {
				return r
			}
			_, rad := resolveTo()
			return rad
		},
		Overlay: overlay,
		ZIndex:  zIndex,
		OnSettled: func(phase string) {
			if onSettled != nil {
				onSettled(phase)
			}
		},
	})
}

type flightRectPayload struct {
	X      float64  `json:"x"`
	Y      float64  `json:"y"`
	Width  *float64 `json:"width"`
	Height *float64 `json:"height"`
	W      *float64 `json:"w"`
	H      *float64 `json:"h"`
	Radius float64  `json:"radius"`
}

func parseFlightRectString(raw string) (ui.Rect, float32, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[object Object]" {
		return ui.Rect{}, 0, false
	}
	if strings.HasPrefix(trimmed, "{") {
		var payload flightRectPayload
		if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
			return ui.Rect{}, 0, false
		}
		w := pickFloatPtr(payload.Width, payload.W)
		h := pickFloatPtr(payload.Height, payload.H)
		return ui.Rect{X: float32(payload.X), Y: float32(payload.Y), W: float32(w), H: float32(h)}, float32(payload.Radius), true
	}
	parts := strings.Split(trimmed, ",")
	if len(parts) < 4 || len(parts) > 5 {
		return ui.Rect{}, 0, false
	}
	vals := make([]float64, len(parts))
	for i, part := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil {
			return ui.Rect{}, 0, false
		}
		vals[i] = v
	}
	var radius float32
	if len(vals) == 5 {
		radius = float32(vals[4])
	}
	return ui.Rect{X: float32(vals[0]), Y: float32(vals[1]), W: float32(vals[2]), H: float32(vals[3])}, radius, true
}

func parseAnyFlightRect(p tsx.Props, key string) (ui.Rect, float32) {
	raw, ok := p.Any(key)
	if !ok {
		return ui.Rect{}, 0
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return ui.Rect{}, 0
	}
	x := anyToFloat64(m["x"])
	y := anyToFloat64(m["y"])
	w := anyToFloat64(m["width"])
	if w == 0 {
		w = anyToFloat64(m["w"])
	}
	h := anyToFloat64(m["height"])
	if h == 0 {
		h = anyToFloat64(m["h"])
	}
	r := anyToFloat64(m["radius"])
	return ui.Rect{X: float32(x), Y: float32(y), W: float32(w), H: float32(h)}, float32(r)
}

func pickFloatPtr(primary, fallback *float64) float64 {
	if primary != nil {
		return *primary
	}
	if fallback != nil {
		return *fallback
	}
	return 0
}

func anyToFloat64(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return 0
	}
}
