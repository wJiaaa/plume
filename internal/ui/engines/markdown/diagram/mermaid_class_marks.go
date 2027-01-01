// mermaid_class_marks.go 画类图与实体关系图连线两端的符号：继承的空心三角、组合与聚合的菱形、关联与依赖的箭头，以及鸦脚。
package diagram

import (
	"fmt"
	"strings"

	"plume/internal/ui/atoms/layout/graph"
)

// relMark 是关系一端的符号。
type relMark uint8

const (
	markNone     relMark = iota
	markArrow            // 关联、依赖：开口箭头
	markTriangle         // 继承、实现：空心三角
	markDiamond          // 组合：实心菱形
	markHollow           // 聚合：空心菱形
	markSocket           // 接口：小圆圈
	markOne              // 恰好一个：两道短线
	markZeroOne          // 零个或一个：圆圈加短线
	markOneMany          // 一个或多个：短线加鸦脚
	markZeroMany         // 零个或多个：圆圈加鸦脚
)

var classMarks = map[string]relMark{
	"<|": markTriangle, "|>": markTriangle, "*": markDiamond, "o": markHollow, "<": markArrow, ">": markArrow, "()": markSocket,
}

var erMarks = map[string]relMark{
	"||": markOne, "|o": markZeroOne, "o|": markZeroOne, "}|": markOneMany, "|{": markOneMany, "}o": markZeroMany, "o{": markZeroMany,
}

const (
	markAir     = 6 // 符号画完以后，线再直着走一小段才转弯
	relStroke   = "1.3"
	footSpread  = 7 // 鸦脚和短线往两侧伸出多少
	footLength  = 11
	ringRadius  = 4
	arrowSpread = 5
)

// length 返回符号沿连线方向占多长。
func (m relMark) length() float32 {
	switch m {
	case markNone:
		return 0
	case markArrow:
		return 9
	case markTriangle:
		return 12
	case markDiamond, markHollow:
		return 16
	case markSocket:
		return 2 * ringRadius
	case markOne:
		return footLength
	case markOneMany:
		return footLength + 4
	}
	return footLength + 2*ringRadius
}

// hollow 报告连线要不要停在符号外侧：里面空心的符号不能让线穿过去。
func (m relMark) hollow() bool {
	return m != markNone && m != markArrow && m != markOne && m != markOneMany
}

// writeRelation 画出一条关系的连线和两端的符号。
func writeRelation(sb *strings.Builder, plan graph.Plan, rt graph.Route, rel classRel, pal MermaidPalette) {
	if len(rt.Pts) < 2 {
		return
	}
	trim := func(m relMark) float32 {
		if m.hollow() {
			return m.length()
		}
		return 0
	}
	start, strokes := plan.Curve(rt, trim(rel.tail), trim(rel.head))
	fmt.Fprintf(sb, `<path d="M%s %s`, svgNum(start[0]), svgNum(start[1]))
	for _, st := range strokes {
		sb.WriteByte("LQC"[st.N-1])
		for i, pt := range st.Pts[:st.N] {
			if i > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteString(svgNum(pt[0]) + " " + svgNum(pt[1]))
		}
	}
	dash := ""
	if rel.dashed {
		dash = ` stroke-dasharray="5 3"`
	}
	fmt.Fprintf(sb, `" fill="none" stroke="%s" stroke-width="%s"%s/>`, pal.Edge, relStroke, dash)
	tail, head := plan.Heading(rt)
	writeMark(sb, rel.tail, rt.Pts[0], tail, pal)
	writeMark(sb, rel.head, rt.Pts[len(rt.Pts)-1], head, pal)
}

// writeMark 在 at 处画出符号，dir 朝着卡片。
func writeMark(sb *strings.Builder, m relMark, at, dir [2]float32, pal MermaidPalette) {
	// back 是离卡片多远，side 是往连线旁边偏多少。
	spot := func(back, side float32) string {
		return svgNum(at[0]-dir[0]*back-dir[1]*side) + " " + svgNum(at[1]-dir[1]*back+dir[0]*side)
	}
	long := m.length()
	path, fill := "", "none"
	switch m {
	case markArrow:
		path = "M" + spot(long, arrowSpread) + "L" + spot(0, 0) + "L" + spot(long, -arrowSpread)
	case markTriangle:
		path = "M" + spot(0, 0) + "L" + spot(long, 7) + "L" + spot(long, -7) + "Z"
	case markDiamond, markHollow:
		path = "M" + spot(0, 0) + "L" + spot(long/2, 5) + "L" + spot(long, 0) + "L" + spot(long/2, -5) + "Z"
		if m == markDiamond {
			fill = pal.Edge
		}
	case markOne:
		path = bar(spot, 6) + bar(spot, footLength)
	case markZeroOne:
		path = "M" + spot(0, 0) + "L" + spot(footLength, 0) + bar(spot, 6)
	case markOneMany:
		path = foot(spot) + bar(spot, long)
	case markZeroMany:
		path = foot(spot) + "M" + spot(0, 0) + "L" + spot(footLength, 0)
	}
	if path != "" {
		fmt.Fprintf(sb, `<path d="%s" fill="%s" stroke="%s" stroke-width="%s" stroke-linejoin="round"/>`, path, fill, pal.Edge, relStroke)
	}
	if m == markSocket || m == markZeroOne || m == markZeroMany {
		x, y, _ := strings.Cut(spot(long-ringRadius, 0), " ")
		fmt.Fprintf(sb, `<circle cx="%s" cy="%s" r="%d" fill="none" stroke="%s" stroke-width="%s"/>`, x, y, ringRadius, pal.Edge, relStroke)
	}
}

func bar(spot func(back, side float32) string, back float32) string {
	return "M" + spot(back, footSpread) + "L" + spot(back, -footSpread)
}

// foot 画出鸦脚的两根外趾，中间一根就是连线本身。
func foot(spot func(back, side float32) string) string {
	return "M" + spot(0, footSpread) + "L" + spot(footLength, 0) + "L" + spot(0, -footSpread)
}
