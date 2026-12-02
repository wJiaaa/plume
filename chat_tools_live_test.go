package main

import (
	"bytes"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 工具已返回但模型还没接着写时，仍在跑的末尾汇总应继续扫光；出现正文或回合结束时才停。
func TestTranscriptSummaryGlidesBetweenCalls(t *testing.T) {
	h := newHarness(t)
	msg := &chatMessage{id: 1, done: true}
	for i, name := range []string{"grep", "grep", "grep", "grep", "read", "read", "read", "read", "read", "read", "read", "read"} {
		msg.toolCalls = append(msg.toolCalls, &toolCallEntry{id: fmt.Sprint(i), name: name, done: true})
	}
	v := &sessionView{messages: []*chatMessage{msg}, cancel: func() {}}
	p := plumePalette(false, ui.Hex("#339cff"), 0)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(p.shell).Children(func() { h.app.buildTranscript(c, v, p) })
	}, 720, 300)
	const label = "搜索 4 次，查看 8 个文件"
	ink := func(phase float64) []byte {
		t.Helper()
		delta := phase*plumeGlidePeriodMs - math.Mod(float64(tt.Now().UnixMilli()), plumeGlidePeriodMs)
		if delta <= 0 {
			delta += plumeGlidePeriodMs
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
	v.messages = append(v.messages, &chatMessage{id: 2, text: "正文开始了", done: true})
	tt.Frame()
	tt.Advance(time.Second)
	if moving() {
		t.Error("正文出现后旧工具组仍在扫光")
	}
	v.messages = v.messages[:1]
	v.cancel = nil
	tt.Frame()
	tt.Advance(time.Second)
	if moving() {
		t.Error("历史工具组不应保持流光")
	}
}
