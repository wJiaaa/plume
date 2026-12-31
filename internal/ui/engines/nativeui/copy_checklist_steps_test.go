// copy_checklist_steps_test.go 覆盖清单、步骤、区间条与带单位数值复制成 Markdown 的结果。
package nativeui

import (
	"testing"

	"plume/internal/ui/engines/nativeui/dsl"
)

func TestCopyChecklistStepsRangeAndUnits(t *testing.T) {
	st := NewBlockState()
	st.SetValue("done", []any{"b"})
	src := `<Card title="上线">
<State done={[]}/>
<Check name="done" value="a">测试通过</Check>
<Check name="done" value="b">已备份</Check>
<Stat label="总计" value={1200} unit="人"/>
<Progress label="伦敦" from={9} value={18} max={24}/>
<Steps><Step title="焯水" time="10 分钟">冷水下锅</Step><Step title="收汁">大火<Text>注意糊锅</Text></Step></Steps>
</Card>`
	want := "### 上线\n\n- [ ] 测试通过\n- [x] 已备份\n\n总计: " + dsl.FormatUnitValue("1200", "人") + "\n\n伦敦: 9 – 18\n\n" +
		"1. 10 分钟 焯水\n   冷水下锅\n2. 收汁\n   大火\n   注意糊锅"
	if got := RenderBlockForCopy(src, st); got != want {
		t.Fatalf("复制结果不符：\n得到 %q\n期望 %q", got, want)
	}
}

func TestCopyUsesSelectedChartPoint(t *testing.T) {
	st := NewBlockState()
	src := `<Card><Chart name="p" kind="line" x="d" y="n" data={[{d:"一",n:4},{d:"二",n:9}]}/><Text>选中 {p.label}</Text></Card>`
	st.SelectedPoints = map[string]int{}
	before := RenderBlockForCopy(src, st)
	for k := range map[string]bool{"p": true} {
		st.SelectedPoints[k] = 0
	}
	after := RenderBlockForCopy(src, st)
	if before == after {
		t.Fatalf("改选第一个点后复制内容应随之变化，两次都是 %q", after)
	}
}
