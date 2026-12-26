package transcript_test

import (
	"bytes"
	"fmt"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/primitive"
)

// 工具已返回但模型还没接着写时，仍在跑的末尾汇总应继续扫光；出现正文或回合结束时才停。
func TestTranscriptSummaryGlidesBetweenCalls(t *testing.T) {
	a := &state.App{}
	msg := &state.ChatMessage{Id: 1, Done: true}
	for i, name := range []string{"grep", "grep", "grep", "grep", "read", "read", "read", "read", "read", "read", "read", "read"} {
		msg.ToolCalls = append(msg.ToolCalls, &state.ToolCallEntry{Id: fmt.Sprint(i), Name: name, Done: true})
	}
	v := &state.SessionView{Messages: []*state.ChatMessage{msg}, Cancel: func() {}}
	p := kit.PlumePalette(false, s.Hex("#339cff"), 0)
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			chattranscript.BuildTranscript(a, &chattranscript.Host{}, v)
		})
	}, 720, 300)
	const label = "搜索 4 次，查看 8 个文件"
	ink := func(phase float64) []byte {
		t.Helper()
		delta := phase*primitive.GlidePeriodMs - math.Mod(float64(c.Now().UnixMilli()), primitive.GlidePeriodMs)
		if delta <= 0 {
			delta += primitive.GlidePeriodMs
		}
		tt.Advance(time.Duration(math.Round(delta)) * time.Millisecond)
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("未找到工具汇总：%q", tt.Texts())
		}
		img := tt.Image()
		var pixels []byte
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			pixels = append(pixels, img.Pix[img.PixOffset(int(r.X), y):img.PixOffset(int(r.X+r.W), y)]...)
		}
		return pixels
	}
	moving := func() bool { return !bytes.Equal(ink(.25), ink(.5)) }
	tt.Advance(time.Second)
	if !moving() {
		t.Error("等待模型的末尾工具汇总失去了流光")
	}
	v.Messages = append(v.Messages, &state.ChatMessage{Id: 2, Text: "正文开始了", Done: true})
	a.ViewSignal(v.Id, v).BumpMessages()
	tt.Frame()
	tt.Advance(time.Second)
	if moving() {
		t.Error("正文出现后旧工具组仍在扫光")
	}
	v.Messages = v.Messages[:1]
	v.Cancel = nil
	a.ViewSignal(v.Id, v).BumpMessages()
	a.ViewSignal(v.Id, v).BumpRunning()
	tt.Frame()
	tt.Advance(time.Second)
	if moving() {
		t.Error("历史工具组不应保持流光")
	}
	assertCleanReactiveExt(t, tt)
}
