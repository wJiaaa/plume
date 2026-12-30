// mermaid_tiles.go 把超大 Mermaid 图切成多片可独立绘制的 SVG，避开 MyGo 的单张绘制上限。
package diagram

import (
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// mermaidTileSide 是单片标准边长（DIP）。因为 MyGo 对宽或高超过 4096 设备像素的 SVG 直接不画也不报错，
// 所以取 1000：到 400% 显示缩放仍不超限，且任意整数百分比缩放下接缝都落在整像素上。
const mermaidTileSide = 1000.0

// MermaidTile 是整张图中的一片及其逻辑尺寸。
type MermaidTile struct {
	SVG    *ui.SVG
	Width  float32
	Height float32
}

// splitMermaidTiles 按行、列切分超出单片边长的图；未超出时返回 nil，由调用方直接画整张。
// 每片沿用完整图形内容，只用 viewBox 偏移取景，因此拼接后与整张直绘一致。
func splitMermaidTiles(raw string, w, h float64) ([][]MermaidTile, error) {
	cols, lines := mermaidTileSpans(w), mermaidTileSpans(h)
	if len(cols) <= 1 && len(lines) <= 1 {
		return nil, nil
	}
	_, body, ok := strings.Cut(raw, ">")
	if !ok {
		return nil, errors.New("split mermaid svg: missing root element")
	}
	rows := make([][]MermaidTile, 0, len(lines))
	for i, th := range lines {
		row := make([]MermaidTile, 0, len(cols))
		for j, tw := range cols {
			x, y := float64(j)*mermaidTileSide, float64(i)*mermaidTileSide
			head := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="%s %s %s %s">`,
				fmtF(tw), fmtF(th), fmtF(x), fmtF(y), fmtF(tw), fmtF(th))
			svg, err := ui.ParseSVG([]byte(head + body))
			if err != nil {
				return nil, fmt.Errorf("parse mermaid tile: %w", err)
			}
			row = append(row, MermaidTile{SVG: svg, Width: float32(tw), Height: float32(th)})
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// mermaidTileSpans 返回沿一条边切出的各片长度；不足 1 DIP 的零头并入最后一片，避免产出零尺寸 SVG。
func mermaidTileSpans(total float64) []float64 {
	var spans []float64
	for total >= mermaidTileSide+1 {
		spans = append(spans, mermaidTileSide)
		total -= mermaidTileSide
	}
	return append(spans, total)
}
