package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestAll22ComponentsHeadlessRenderAndInteractiveLifecycle(t *testing.T) {
	// 覆盖全部 22 类原生组件：Card, Stack, Row, Grid, Tabs, Tab, Each, Divider,
	// Text, Heading, Stat, Badge, Callout, Progress, Table, Chart, Input, Select, Choice, Toggle, Slider, Button。
	src := `
<Card title="发布控制面板" subtitle="22 类原生组件全量回归">
  <Stack gap="8">
    <Heading level="2">关键指标</Heading>
    <Grid cols="2">
      <Stat label="成功率" value="99.8" unit="%" delta="+0.4%" />
      <Stat label="延迟" value="42" unit="ms" delta="-5ms" />
    </Grid>
    <Row gap="6">
      <Badge label="稳定" tone="success" dot="true" />
      <Text tone="muted">所有节点健康</Text>
    </Row>
    <Callout title="提示" tone="info">提交后将触发灰度发布。</Callout>
    <Progress label="构建进度" value="75" max="100" tone="accent" />
    <Divider label="数据视图" />
    <Tabs id="main-tabs" default="overview">
      <Tab id="overview" label="总览">
        <Table title="节点列表" columns='["节点","延迟"]' rows='[["us-east",32],["ap-east",48]]' />
        <Chart kind="bar" title="请求量" x="day" y="reqs" unit="k" data='[{"day":"Mon","reqs":12},{"day":"Tue","reqs":18}]' />
        <Chart kind="line" x="day" y='["a","b"]' data='[{"day":"Mon","a":3,"b":5},{"day":"Tue","a":7,"b":4}]' />
        <Chart kind="area" x="day" y="v" data='[{"day":"Mon","v":2},{"day":"Tue","v":6}]' />
        <Chart kind="pie" x="name" y="val" data='[{"name":"Go","val":70},{"name":"TS","val":30}]' />
      </Tab>
      <Tab id="list" label="清单">
        <Each items='["Alpha","Beta"]' as="it">
          <Text>项目 {it}</Text>
        </Each>
      </Tab>
    </Tabs>
    <Divider label="表单配置" />
    <Input name="env" label="环境" default="staging" />
    <Select name="region" label="区域" options='["ap-east","us-west"]' default="ap-east" />
    <Choice name="mode" label="模式" options='["canary","full"]' default="canary" />
    <Toggle name="dryrun" label="演练模式" default="true" />
    <Slider name="ratio" label="灰度比例" min="0" max="100" step="10" default="20" unit="%" />
    <Button id="deploy-btn" send="部署到 {env} ({region}) 比例 {ratio}%" primary="true">立即部署</Button>
  </Stack>
</Card>`

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	st := NewBlockState()
	var sentDisplay, sentModel string
	var persisted []json.RawMessage
	interactive := true

	tt := ui.NewTester(func(c *ui.Context) {
		diag, err := Render(c, p, src, st, RenderOptions{
			Key:         "test-all-22",
			Interactive: interactive,
			OnStateChange: func(raw json.RawMessage) {
				persisted = append(persisted, raw)
			},
			OnSend: func(disp, model string) bool {
				sentDisplay, sentModel = disp, model
				return true
			},
		})
		if err != nil || diag != nil {
			t.Fatalf("unexpected render error: err=%v diag=%+v", err, diag)
		}
	}, 900, 2600)
	tt.Frame()

	// 1. 仅渲染绝不自动触发 Button send
	if sentDisplay != "" || sentModel != "" {
		t.Fatalf("Button send must never fire without explicit user click")
	}
	if !tt.HasText("发布控制面板") || !tt.HasText("立即部署") {
		t.Fatalf("expected card and button text in %q", tt.Texts())
	}

	// 2. 点击「立即部署」按钮 -> 触发 OnSend（干净 displayText + <interface-values> modelText），按钮变为「已发送」并锁定
	clickByText(t, tt, "立即部署")
	tt.Frame()
	if sentDisplay != "部署到 staging (ap-east) 比例 20%" {
		t.Fatalf("unexpected displayText: %q", sentDisplay)
	}
	if !strings.Contains(sentModel, "<interface-values>") || !strings.Contains(sentModel, `"env":"staging"`) {
		t.Fatalf("modelText missing <interface-values>: %q", sentModel)
	}
	if clean, ok := StripInterfaceValues(sentModel); !ok || clean != sentDisplay {
		t.Fatalf("StripInterfaceValues failed: ok=%v clean=%q want=%q", ok, clean, sentDisplay)
	}
	if !tt.HasText("已发送") {
		t.Fatalf("button should display '已发送' after send, got %q", tt.Texts())
	}

	// 3. 再次点击已发送按钮不得重复发送；修改表单值（点击 Choice 选项 "full"）后按钮自动解锁恢复「立即部署」
	prevSent := sentDisplay
	sentDisplay = ""
	clickByText(t, tt, "已发送")
	tt.Frame()
	if sentDisplay != "" {
		t.Fatalf("sent button must stay locked until form values change")
	}
	clickByText(t, tt, "full")
	tt.Frame()
	if !tt.HasText("立即部署") {
		t.Fatalf("changing form value must unlock sent button, got %q", tt.Texts())
	}
	_ = prevSent

	// 4. 序列化/反序列化完整保留表单值与已发送指纹
	if len(persisted) == 0 {
		t.Fatal("expected state persistence callbacks")
	}
	restored := UnmarshalState(persisted[len(persisted)-1])
	if restored.Values["mode"] != "full" {
		t.Fatalf("restored state lost mode=full: %+v", restored.Values)
	}

	// 5. 非顶层/中断态 Interactive=false 时点击 Choice 与 Button 全部禁用
	interactive = false
	tt.Frame()
	clickByText(t, tt, "canary")
	clickByText(t, tt, "立即部署")
	tt.Frame()
	if st.Values["mode"] != "full" || sentDisplay != "" {
		t.Fatalf("non-interactive block must reject interaction: mode=%v sent=%q", st.Values["mode"], sentDisplay)
	}
}

func clickByText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("text %q not found in %q", text, tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
}

func TestHardLimitsFallbackWithoutTruncation(t *testing.T) {
	// 1. Each > 200
	items201 := make([]string, MaxEachItems+1)
	for i := range items201 {
		items201[i] = fmt.Sprintf(`"i%d"`, i)
	}
	eachSrc := fmt.Sprintf(`<Stack><Each items='[%s]' as="x"><Text>{x}</Text></Each></Stack>`, strings.Join(items201, ","))
	if _, diag, err := ResolveAndValidate(eachSrc, nil); err == nil || diag == nil {
		t.Fatal("expected Each > 200 to fail hard limit")
	}

	// 2. TotalNodes > 4000（用两层嵌套 Each 50*100 = 5000 节点）
	items50 := make([]string, 50)
	for i := range items50 {
		items50[i] = fmt.Sprintf(`%d`, i)
	}
	items100 := make([]string, 100)
	for i := range items100 {
		items100[i] = fmt.Sprintf(`%d`, i)
	}
	nodesSrc := fmt.Sprintf(`<Stack><Each items='[%s]' as="a"><Each items='[%s]' as="b"><Text>{a}-{b}</Text></Each></Each></Stack>`,
		strings.Join(items50, ","), strings.Join(items100, ","))
	if _, diag, err := ResolveAndValidate(nodesSrc, nil); err == nil || diag == nil {
		t.Fatal("expected > 4000 nodes to fail hard limit")
	}

	// 3. Table > 500 rows & > 30 cols
	rows501 := make([]string, MaxTableRows+1)
	for i := range rows501 {
		rows501[i] = fmt.Sprintf(`{"a":%d}`, i)
	}
	tblRowsSrc := fmt.Sprintf(`<Table columns='["a"]' rows='[%s]' />`, strings.Join(rows501, ","))
	if _, _, err := ResolveAndValidate(tblRowsSrc, nil); err == nil {
		t.Fatal("expected Table > 500 rows to fail")
	}
	cols31 := make([]string, MaxTableCols+1)
	for i := range cols31 {
		cols31[i] = fmt.Sprintf(`"c%d"`, i)
	}
	tblColsSrc := fmt.Sprintf(`<Table columns='[%s]' rows='[]' />`, strings.Join(cols31, ","))
	if _, _, err := ResolveAndValidate(tblColsSrc, nil); err == nil {
		t.Fatal("expected Table > 30 cols to fail")
	}

	// 4. Chart > 500 points & > 6 series
	pts501 := make([]string, MaxChartPoints+1)
	for i := range pts501 {
		pts501[i] = fmt.Sprintf(`{"x":"p%d","y":%d}`, i, i)
	}
	chartPtsSrc := fmt.Sprintf(`<Chart kind="line" x="x" y="y" data='[%s]' />`, strings.Join(pts501, ","))
	if _, _, err := ResolveAndValidate(chartPtsSrc, nil); err == nil {
		t.Fatal("expected Chart > 500 points to fail")
	}
	chartSerSrc := `<Chart kind="line" x="x" y='["s1","s2","s3","s4","s5","s6","s7"]' data='[{"x":"1","s1":1}]' />`
	if _, _, err := ResolveAndValidate(chartSerSrc, nil); err == nil {
		t.Fatal("expected Chart > 6 series to fail")
	}
}

func TestSecurityBlocksArbitraryScriptAndHTML(t *testing.T) {
	badInputs := []string{
		`<script>alert(1)</script>`,
		`<div onclick="evil()">hi</div>`,
		`<Button onClick="evil()" send="ok">go</Button>`,
		`<Text>{eval("1+1")}</Text>`,
	}
	for _, src := range badInputs {
		if _, _, err := ResolveAndValidate(src, nil); err == nil {
			t.Fatalf("expected unsafe DSL %q to fail", src)
		}
	}
}

func TestRenderBlockForCopyAndMarkdownTableConversion(t *testing.T) {
	src := `<Card title="季度报表">
  <Table columns='["产品","销量"]' rows='[["Plume",120],["MyGo",95]]' />
  <Chart kind="bar" x="month" y="rev" unit="万" data='[{"month":"1月","rev":45},{"month":"2月","rev":60}]' />
</Card>`
	got := RenderBlockForCopy(src, nil)
	if !strings.Contains(got, "### 季度报表") {
		t.Fatalf("missing card title in copy output:\n%s", got)
	}
	if !strings.Contains(got, "| 产品 | 销量 |\n| --- | --- |\n| Plume | 120 |\n| MyGo | 95 |") {
		t.Fatalf("Table not converted to standard Markdown table:\n%s", got)
	}
	if !strings.Contains(got, "| month | rev (万) |\n| --- | --- |\n| 1月 | 45 |\n| 2月 | 60 |") {
		t.Fatalf("Chart not converted to standard Markdown table:\n%s", got)
	}

	// 坏块原样保留源码
	broken := `<UnknownTag />`
	badCopy := RenderBlockForCopy(broken, nil)
	if !strings.Contains(badCopy, "```ui\n<UnknownTag />\n```") {
		t.Fatalf("broken block should preserve original source, got:\n%s", badCopy)
	}

	// 整篇 Markdown 转换仅转换 ```ui，保留其他代码块
	fullMD := "前面正文\n\n```ui\n" + src + "\n```\n\n```go\nfmt.Println(1)\n```"
	converted := RenderMarkdownForCopy(fullMD, nil)
	if strings.Contains(converted, "```ui") || !strings.Contains(converted, "```go\nfmt.Println(1)\n```") {
		t.Fatalf("RenderMarkdownForCopy unexpected output:\n%s", converted)
	}
}

func TestFollowupExtractAndHide(t *testing.T) {
	raw := "这是主要回答。\n\n:followup[帮我运行全量测试并总结差异]\n"
	stripped, sug, ok := ExtractFollowup(raw)
	if !ok || sug != "帮我运行全量测试并总结差异" || stripped != "这是主要回答。" {
		t.Fatalf("ExtractFollowup mismatch: ok=%v sug=%q stripped=%q", ok, sug, stripped)
	}

	// 位于未闭合代码块内的 :followup[...] 不得误判
	inCode := "示例：\n```md\n:followup[不应被吞掉]\n"
	if _, _, ok := ExtractFollowup(inCode); ok {
		t.Fatal("followup inside unclosed code fence must not match")
	}

	// 流式尚未写完 :followup[ 时提前隐藏不闪现源码
	streaming := "回答结束。\n\n:followup[正在输出"
	if got := StripStreamingFollowup(streaming); got != "回答结束。" {
		t.Fatalf("StripStreamingFollowup = %q, want %q", got, "回答结束。")
	}
}
