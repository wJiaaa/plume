// slider.go 将流式对话设置页的调参滑块与三段粒度选择器桥接至 L2 连续丝滑控件（form.TuningSliderRow / form.TuningSegmentRow）。
package streaming

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/form"
)

type tuningSliderSpec struct {
	Key        string
	Label      func() string
	Min        float64
	Max        float64
	Step       float64
	DefaultVal float64
	ReadVal    func() float64
	ResetGen   ui.Reader[uint64]
	FormatVal  func(float64) string
	OnPreview  func(float64)
	OnCommit   func(float64)
}

func buildTuningSliderRow(spec tuningSliderSpec) {
	label := ""
	if spec.Label != nil {
		label = spec.Label()
	}
	form.TuningSliderRow(form.TuningSliderSpec{
		Key:          spec.Key,
		RowKey:       "stream-row-" + spec.Key,
		SliderKey:    "stream-slider-" + spec.Key,
		Label:        label,
		LabelWidth:   68,
		ValueWidth:   66,
		Min:          spec.Min,
		Max:          spec.Max,
		Step:         spec.Step,
		DefaultValue: spec.DefaultVal,
		ReadVal:      spec.ReadVal,
		ResetGen:     spec.ResetGen,
		FormatVal:    spec.FormatVal,
		OnPreview:    spec.OnPreview,
		OnCommit:     spec.OnCommit,
	})
}
