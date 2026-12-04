// skills_diff.go 提供同名冲突技能文件之间的逐行文本差异对比（供设置页虚线框遮蔽对比展示）。
package skills

import (
	"fmt"
	"os"
	"strings"
)

// DiffLine 描述两份同名冲突技能文件对比中的单行差异。
type DiffLine struct {
	Op   byte // ' ' 相同，'-' 仅在胜出方，'+' 仅在被遮蔽方
	Text string
}

// DiffSkillFiles 对两份已知技能文件做逐行差异对比（供设置页虚线框对比使用）。
func DiffSkillFiles(winnerPath, loserPath string) ([]DiffLine, error) {
	wRaw, err := os.ReadFile(winnerPath)
	if err != nil {
		return nil, fmt.Errorf("read winner skill: %w", err)
	}
	lRaw, err := os.ReadFile(loserPath)
	if err != nil {
		return nil, fmt.Errorf("read shadowed skill: %w", err)
	}
	a := splitNormalizedLines(string(wRaw))
	b := splitNormalizedLines(string(lRaw))
	return computeLineDiff(a, b), nil
}

func splitNormalizedLines(raw string) []string {
	norm := strings.ReplaceAll(strings.TrimPrefix(raw, "\uFEFF"), "\r\n", "\n")
	if norm == "" {
		return nil
	}
	return strings.Split(norm, "\n")
}

// computeLineDiff 使用轻量 LCS 算法计算两份 SKILL.md 文本的逐行差异。
func computeLineDiff(a, b []string) []DiffLine {
	m, n := len(a), len(b)
	// 超大文本直接退化为分段输出，避免 O(m*n) 内存膨胀。
	if m*n > 250_000 {
		out := make([]DiffLine, 0, m+n)
		for _, line := range a {
			out = append(out, DiffLine{Op: '-', Text: line})
		}
		for _, line := range b {
			out = append(out, DiffLine{Op: '+', Text: line})
		}
		return out
	}

	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var out []DiffLine
	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			out = append(out, DiffLine{Op: ' ', Text: a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			out = append(out, DiffLine{Op: '-', Text: a[i]})
			i++
		} else {
			out = append(out, DiffLine{Op: '+', Text: b[j]})
			j++
		}
	}
	for ; i < m; i++ {
		out = append(out, DiffLine{Op: '-', Text: a[i]})
	}
	for ; j < n; j++ {
		out = append(out, DiffLine{Op: '+', Text: b[j]})
	}
	return out
}
