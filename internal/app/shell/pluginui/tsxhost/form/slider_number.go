// slider_number.go 实现 PlumeSlider 滑块与 PlumeNumberField 数值输入步进器组件。
package form

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	uiform "plume/internal/ui/molecules/form"
)

type plumeSliderProps struct {
	Key      string  `json:"key,omitempty"`
	Label    string  `json:"label,omitempty"`
	Value    float64 `json:"value,omitempty"`
	Min      float64 `json:"min,omitempty"`
	Max      float64 `json:"max,omitempty"`
	Step     float64 `json:"step,omitempty"`
	Width    float64 `json:"width,omitempty"`
	Height   float64 `json:"height,omitempty"`
	Disabled bool    `json:"disabled,omitempty"`
}

type plumeNumberFieldProps struct {
	Key          string  `json:"key,omitempty"`
	Label        string  `json:"label,omitempty"`
	Value        float64 `json:"value,omitempty"`
	Min          float64 `json:"min,omitempty"`
	Max          float64 `json:"max,omitempty"`
	Step         float64 `json:"step,omitempty"`
	Width        float64 `json:"width,omitempty"`
	Height       float64 `json:"height,omitempty"`
	Unit         string  `json:"unit,omitempty"`
	HideSteppers bool    `json:"hideSteppers,omitempty"`
	Disabled     bool    `json:"disabled,omitempty"`
}

type sliderRenderState struct {
	label    string
	disabled bool
	minVal   float64
	maxVal   float64
	step     float64
}

func mountPlumeSlider(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-slider")
	}
	minFn := p.FloatFunc("min", 0)
	maxFn := p.FloatFunc("max", 100)
	stepFn := p.FloatFunc("step", 0)
	width := float32(p.Float("width", 0))
	height := float32(p.Float("height", 0))
	val := p.FloatSignal("value", ui.Untrack(minFn))
	labelFn := p.StringFunc("label")
	disabledFn := p.BoolFunc("disabled", false)

	onChange := p.Callback("onChange")
	onPreview := p.Callback("onPreview")
	onCommit := p.Callback("onCommit")
	onDragState := p.Callback("onDragState")

	var previewCb func(float64)
	if onPreview != nil {
		previewCb = func(v float64) {
			h.markTrustedInput()
			onPreview(v)
		}
	} else if onChange != nil {
		previewCb = func(v float64) {
			h.markTrustedInput()
			onChange(v)
		}
	}
	var commitCb func(float64)
	if onCommit != nil {
		commitCb = func(v float64) {
			h.markTrustedInput()
			onCommit(v)
		}
	}
	var dragCb func(bool)
	if onDragState != nil {
		dragCb = func(dragging bool) {
			onDragState(dragging)
		}
	}

	ui.DynamicOn(func() sliderRenderState {
		return sliderRenderState{
			label:    labelFn(),
			disabled: disabledFn(),
			minVal:   minFn(),
			maxVal:   maxFn(),
			step:     stepFn(),
		}
	}, func(st sliderRenderState) {
		el := uiform.Slider(uiform.SliderSpec{
			Key:         key,
			Label:       st.label,
			Value:       val,
			Min:         st.minVal,
			Max:         st.maxVal,
			Step:        st.step,
			Width:       width,
			Height:      height,
			Disabled:    st.disabled,
			OnPreview:   previewCb,
			OnCommit:    commitCb,
			OnDragState: dragCb,
		})
		p.ApplyStyle(el)
	})
}

type numberFieldRenderState struct {
	label    string
	unit     string
	disabled bool
	minVal   float64
	maxVal   float64
	step     float64
}

func mountPlumeNumberField(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-num")
	}
	minFn := p.FloatFunc("min", 0)
	maxFn := p.FloatFunc("max", 100)
	stepFn := p.FloatFunc("step", 1)
	width := float32(p.Float("width", 0))
	height := float32(p.Float("height", 0))
	hideSteppers := p.Bool("hideSteppers", false)
	valSig := p.FloatSignal("value", ui.Untrack(minFn))
	labelFn := p.StringFunc("label")
	unitFn := p.StringFunc("unit")
	disabledFn := p.BoolFunc("disabled", false)
	onChange := p.Callback("onChange")

	ui.DynamicOn(func() numberFieldRenderState {
		return numberFieldRenderState{
			label:    labelFn(),
			unit:     unitFn(),
			disabled: disabledFn(),
			minVal:   minFn(),
			maxVal:   maxFn(),
			step:     stepFn(),
		}
	}, func(st numberFieldRenderState) {
		el := uiform.NumberField(uiform.NumberFieldSpec{
			Key:          key,
			Label:        func() string { return st.label },
			Value:        valSig,
			Min:          st.minVal,
			Max:          st.maxVal,
			Step:         st.step,
			Width:        width,
			Height:       height,
			Unit:         st.unit,
			HideSteppers: hideSteppers,
			Disabled:     st.disabled,
			OnChange: func(next float64) {
				h.markTrustedInput()
				if onChange != nil {
					onChange(next)
				}
			},
		})
		p.ApplyStyle(el)
	})
}
