// iui_live_tree_test.go 验证活节点树跳过按钮作用域深比较后的响应耗时、零重建行为以及诊断切片不重复增长。
package nativeui

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestIUILiveTreeButtonScopeAndRebuild(t *testing.T) {
	buildSrc := func(maxIdx, calcCount int) string {
		var b strings.Builder
		b.WriteString(`<State a0={[0,0]}`)
		for i := 1; i <= maxIdx; i++ {
			fmt.Fprintf(&b, " a%d={[a%d,a%d]}", i, i-1, i-1)
		}
		b.WriteString(" /><Calc")
		for i := 0; i < calcCount; i++ {
			fmt.Fprintf(&b, " c%d={a%d}", i, maxIdx)
		}
		b.WriteString(` /><Each items={range(0,199)}>`)
		for i := 0; i < 10; i++ {
			fmt.Fprintf(&b, `<Button label="B%d" />`, i)
		}
		b.WriteString(`</Each>`)
		return b.String()
	}

	t.Run("heavy_40_calc_a13", func(t *testing.T) {
		src := buildSrc(13, 40)
		st := NewBlockState()
		lt := newLiveTree(src, false, st)
		counts := map[string]int{}
		nodeBuildHook = func(kind, path string) { counts[kind+":"+path]++ }
		defer func() { nodeBuildHook = nil }()

		start := time.Now()
		lt.apply(src+" ", false, true)
		dur := time.Since(start)
		t.Logf("heavy_40_calc_a13 second apply: %v", dur)
		if dur > budgetMatrixMaxDuration {
			t.Fatalf("second apply took %v > %v", dur, budgetMatrixMaxDuration)
		}
		for k, n := range counts {
			if strings.HasPrefix(k, "button:") && n > 0 {
				t.Fatalf("button rebuilt %d times (%s)", n, k)
			}
		}
	})

	t.Run("bounded_6_calc_a12_no_error", func(t *testing.T) {
		src := buildSrc(12, 6)
		st := NewBlockState()
		lt := newLiveTree(src, false, st)
		counts := map[string]int{}
		nodeBuildHook = func(kind, path string) { counts[kind+":"+path]++ }
		defer func() { nodeBuildHook = nil }()

		// 确认首次解析未超步数，全部节点 Error 为空且第二次 apply 零重建按钮。
		for p, sig := range lt.nodes {
			if rn := sig.Peek(); rn != nil && rn.Error != "" {
				t.Fatalf("node %s unexpected error before second apply: %s", p, rn.Error)
			}
		}
		start := time.Now()
		lt.apply(src+" ", false, true)
		dur := time.Since(start)
		t.Logf("bounded_6_calc_a12 second apply: %v", dur)
		if dur > budgetMatrixMaxDuration {
			t.Fatalf("second apply took %v > %v", dur, budgetMatrixMaxDuration)
		}
		for p, sig := range lt.nodes {
			if rn := sig.Peek(); rn != nil && rn.Error != "" {
				t.Fatalf("node %s unexpected error after second apply: %s", p, rn.Error)
			}
		}
		for k, n := range counts {
			if strings.HasPrefix(k, "button:") && n > 0 {
				t.Fatalf("button rebuilt %d times (%s)", n, k)
			}
		}
	})
}

func TestIUILiveTreeDiagsDoNotGrow(t *testing.T) {
	src := `<Card title="诊断" subtitle={1+}><State n={1} /><Text>{n}</Text></Card>`
	st := NewBlockState()
	lt := newLiveTree(src, false, st)
	initial := len(lt.diags)
	if initial == 0 {
		t.Fatal("expected initial eval diagnostic")
	}
	for i := 0; i < 20; i++ {
		st.SetValue("n", float64(i+2))
		lt.apply(src, false, true)
	}
	if len(lt.diags) != initial {
		t.Fatalf("lt.diags grew from %d to %d across state updates", initial, len(lt.diags))
	}
}
