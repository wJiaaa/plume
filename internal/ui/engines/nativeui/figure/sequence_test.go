// sequence_test.go 校验时序图的识别、去序号与排版，以及图表坐标轴和刻度的取舍。
package figure

import (
	"math"
	"testing"
)

func handshake(n int, steps bool, labels ...string) Diagram {
	d := Diagram{Steps: steps}
	for i := range n {
		d.Blocks = append(d.Blocks, Block{ID: string(rune('a' + i)), Label: string(rune('A' + i))})
	}
	for i, l := range labels {
		d.Links = append(d.Links, Link{From: i % 2, To: 1 - i%2, Label: l})
	}
	return d
}

func TestExchangeIsRecognised(t *testing.T) {
	if !handshake(2, false, "1. 请求", "2. 应答", "3. 确认", "4. 数据").exchange() {
		t.Error("两方按编号往来应识别为时序图")
	}
	if !handshake(3, true, "请求", "应答", "确认").exchange() {
		t.Error("带步骤的反复往来应识别为时序图")
	}
	if handshake(2, false, "请求", "应答", "推送", "订阅").exchange() {
		t.Error("没有先后编号的双向关系仍是架构图")
	}
	pipeline := handshake(4, true)
	pipeline.Links = []Link{{From: 0, To: 1}, {From: 1, To: 2}, {From: 2, To: 3}, {From: 3, To: 2}, {From: 0, To: 2}}
	if pipeline.Settle(true).Sequence {
		t.Error("一路往前的流程写成 sequence 时仍应画成流程图")
	}
	if !handshake(2, true, "SYN", "SYN+ACK", "ACK").Settle(true).Sequence {
		t.Error("三次握手应画成时序图")
	}
	oneWay := Diagram{Steps: true, Blocks: []Block{{ID: "a"}, {ID: "b"}, {ID: "c"}}, Links: []Link{{From: 0, To: 1}, {From: 1, To: 2}}}
	if oneWay.exchange() {
		t.Error("单向流程不是时序图")
	}
}

func TestTrimStep(t *testing.T) {
	for in, want := range map[string]string{
		"1. 发送密码": "发送密码", "②返回令牌": "返回令牌", "步骤3：校验": "校验", "10) done": "done",
		"3.5 倍": "3.5 倍", "2. 302 重定向": "302 重定向", "7.": "7.", "200 OK": "200 OK", "SYN": "SYN", "2": "2",
	} {
		if got, _ := trimStep(in); got != want {
			t.Errorf("trimStep(%q) = %q，应为 %q", in, got, want)
		}
	}
}

func TestPiTicksOnlyWhenMeant(t *testing.T) {
	for _, c := range []struct {
		r    Range
		want bool
	}{
		{Range{Min: -2 * math.Pi, Max: 2 * math.Pi}, true},
		{Range{Min: -6.28, Max: 6.28}, true},
		{Range{Min: 0, Max: 11}, false},
		{Range{Min: 0, Max: 22}, false},
		{Range{Min: -5, Max: 5}, false},
	} {
		if got := usesPi(c.r); got != c.want {
			t.Errorf("usesPi(%v) = %v", c.r, got)
		}
	}
}

func TestLongNamesTurnBarsSideways(t *testing.T) {
	long := []string{"人工智能与机器学习平台", "云计算基础设施服务部", "企业级数据分析产品线", "移动应用开发工具链组", "网络安全与合规事业部", "用户增长与运营中心组"}
	c := &Chart{Kind: ChartBars, Labels: long, Series: []Series{{Name: "收入", Values: make([]float64, len(long))}}}
	if !c.UseFlat() {
		t.Error("名称放不下时应改为横向柱")
	}
	c.Series = append(c.Series, Series{Name: "占比", Line: true})
	if c.UseFlat() {
		t.Error("带折线时不能横过来")
	}
	short := &Chart{Kind: ChartBars, Labels: []string{"1月", "2月", "3月"}, Series: []Series{{}}}
	if short.UseFlat() {
		t.Error("短名称应保持竖向")
	}
}

func TestGroupedDraftIsNotDrawnAsSequence(t *testing.T) {
	d := handshake(2, true, "请求", "响应")
	if !d.Unfold(true).Sequence {
		t.Fatal("声明为时序图时应边写边画")
	}
	d.Blocks[0].Group, d.Blocks[1].Group = "接入层", "数据层"
	if d.Unfold(true).Sequence {
		t.Fatal("模块分了层的图途中不应画成时序图")
	}
	if !d.Settle(true).Sequence {
		t.Fatal("写完后有来有回的仍是时序图")
	}
}
