package tools_test

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
)

// 已经画在屏幕上的汇总接到新工具，只有数字和扫光变化，不能重播整组入场。
func TestToolGroupAlreadyVisibleDoesNotFadeOnAppend(t *testing.T) {
	a, v := &state.App{}, &state.SessionView{}
	p := kit.PlumePalette(false, ui.Hex("#339cff"), 0)
	var members []state.ToolGroupMember
	for i, name := range []string{"read", "read", "read", "read", "read", "read", "read", "read", "read", "grep", "ls", "ls", "ls", "bash"} {
		members = append(members, state.ToolGroupMember{Call: &state.ToolCallEntry{Id: fmt.Sprint(i), Name: name, Done: true}})
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.RGB(255, 255, 255)).Padding(8).Children(func() { chattools.BuildToolGroup(a, &chattools.Host{}, c, v, "same", members, len(members) > 14, p) })
	}, 520, 44)
	ink := func() int {
		img := tt.Image()
		sum := 0
		for i := 0; i < len(img.Pix); i += 4 {
			sum += 255 - int(img.Pix[i])
		}
		return sum
	}
	before := ink()
	if before == 0 || !tt.HasText("查看 9 个文件") {
		t.Fatal("初始汇总未显示")
	}
	members = append(members, state.ToolGroupMember{Call: &state.ToolCallEntry{Id: "added", Name: "read"}})
	tt.Frame()
	for frame := 0; frame < 5; frame++ {
		if !tt.HasText("查看 10 个文件") || ink() < before/3 {
			t.Fatalf("追加调用第 %d 帧汇总变空或过淡", frame)
		}
		tt.Advance(17 * time.Millisecond)
	}
}

// 用真实字形测中间和左边：亮带到正中时只允许中间变色，两端仍是原字色。
func TestGlideLightsOnlyPartOfText(t *testing.T) {
	const label = "查看 9 个文件，搜索 1 次，浏览 3 个目录，运行 1 个命令"
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Background(ui.RGB(255, 255, 255)).Children(func() { anim.PlumeGlideText(c, label, 14, ui.Hex("#999999"), ui.Hex("#111111"), false) })
	}, 520, 32)
	r, ok := tt.Find(label)
	if !ok || r.W < 100 {
		t.Fatal("未找到汇总文字")
	}
	sample := func(phase float64) *image.RGBA {
		delta := phase*anim.PlumeGlidePeriodMs - math.Mod(float64(tt.Now().UnixMilli()), anim.PlumeGlidePeriodMs)
		if delta <= 0 {
			delta += anim.PlumeGlidePeriodMs
		}
		tt.Advance(time.Duration(math.Round(delta)) * time.Millisecond)
		return cloneRGBA(tt.Image())
	}
	quiet, peak := sample(0.25), sample(0)
	equal := func(from, to float32) bool {
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			start := peak.PixOffset(int(r.X+r.W*from), y)
			end := peak.PixOffset(int(r.X+r.W*to), y)
			if !bytes.Equal(quiet.Pix[start:end], peak.Pix[start:end]) {
				return false
			}
		}
		return true
	}
	if !equal(0, 0.14) || equal(0.43, 0.57) || !equal(0.86, 1) {
		t.Fatal("光带到正中时应只改变中段文字，两端不能同时闪烁")
	}
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}
