// diagram_pace_test.go 验证流程图从起点往后依次出现：先有模块再有它的连线，线到时下一个模块才出现。
package figure

import (
	"testing"
	"time"
)

func paceDiagram(t *testing.T, ids []string, links [][2]string) Diagram {
	t.Helper()
	blocks, raw := make([]Block, len(ids)), make([]RawLink, len(links))
	for i, id := range ids {
		blocks[i] = Block{ID: id, Label: id}
	}
	for i, l := range links {
		raw[i] = RawLink{From: l[0], To: l[1]}
	}
	d, problems := NewDiagram(blocks, raw)
	if len(problems) > 0 {
		t.Fatalf("示例应没有问题：%v", problems)
	}
	return d.Settle(false)
}

func TestPaceFollowsArrows(t *testing.T) {
	d := paceDiagram(t, []string{"home", "start", "check", "err"}, [][2]string{{"start", "check"}, {"check", "home"}, {"check", "err"}, {"err", "start"}})
	p := newPace(d)
	at := func(id string) time.Duration { return p.layer(p.layers[d.Find(id)]) }
	if at("start") != 0 || at("check") <= 0 || at("home") <= at("check") || at("home") != at("err") {
		t.Fatalf("应按连线先后出现，与书写次序无关：%v", p.layers)
	}
	for _, l := range d.Links {
		after, span := p.link(l)
		if after <= p.layer(p.layers[l.From]) {
			t.Fatalf("连线 %d>%d 应在起点模块出现之后才画", l.From, l.To)
		}
		if next := p.layer(p.layers[l.To]); p.layers[l.To] > p.layers[l.From] && (after >= next || after+span < next) {
			t.Fatalf("连线 %d>%d 应正好画到下一个模块：%v 起画 %v，模块 %v 出现", l.From, l.To, after, span, next)
		}
	}
}

func TestLongDiagramAppearsWithoutDragging(t *testing.T) {
	ids, links := []string{}, [][2]string{}
	for i := range 30 {
		ids = append(ids, string(rune('A'+i)))
		if i > 0 {
			links = append(links, [2]string{ids[i-1], ids[i]})
		}
	}
	if total := newPace(paceDiagram(t, ids, links)).total(); total > paceLimit+paceBlock {
		t.Fatalf("层数再多也应在 %v 内画完，实际 %v", paceLimit+paceBlock, total)
	}
}

func TestCueKeepsOrderAndNeverRedraws(t *testing.T) {
	live := true
	f := NewFlow(func() bool { return live })
	f.now = time.Unix(100, 0)
	if f.Cue("a", 0, 0, time.Second) != 0 || f.Cue("b", 0, time.Second, time.Second) != 0 {
		t.Fatal("首次绘制时都应从头开始")
	}
	f.now = f.now.Add(time.Second)
	if a, b := f.Cue("a", 0, 0, time.Second), f.Cue("b", 0, time.Second, time.Second); a != 1 || b != 0 {
		t.Fatalf("一秒后第一个应画完、第二个刚开始：%.2f %.2f", a, b)
	}
	live, f.now = false, f.now.Add(500*time.Millisecond)
	if b := f.Cue("b", 0, time.Second, time.Second); b <= 0 || b >= 1 {
		t.Fatalf("内容写完后已经开始的绘制应继续，不能一下跳到成品：%.2f", b)
	}
	if f.Cue("late", 0, time.Second, time.Second) != 1 || (*Flow)(nil).Cue("a", 0, 0, time.Second) != 1 {
		t.Fatal("写完之后才出现的和历史内容应直接是成品")
	}
}
