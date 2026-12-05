// csv.go 实现符合 RFC4180 且带表格公式注入防护（= + - @ \t \r）的使用统计 CSV 导出。
package usage

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"plume/internal/core/session"
)

// SanitizeCSVCell 对可能被电子表格当作公式执行的单元格前缀（= + - @ \t \r）添加前导单引号，防止 CSV 公式注入。
func SanitizeCSVCell(raw string) string {
	if raw == "" {
		return ""
	}
	// 纯数值（含负号数字，如 -12.34）不应误加引号；仅对潜在公式或非常规前导符号做防护。
	if raw[0] == '-' {
		if _, err := strconv.ParseFloat(raw, 64); err == nil {
			return raw
		}
	}
	switch raw[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + raw
	}
	trimmed := strings.TrimLeft(raw, " ")
	if trimmed != "" && (trimmed[0] == '=' || trimmed[0] == '@' || trimmed[0] == '+') {
		return "'" + raw
	}
	return raw
}

// ExportCSV 将当前筛选后的账本明细按 RFC4180 规范（CRLF 换行、双引号转义、UTF-8 BOM、防公式注入）编码为 CSV 字节。
func ExportCSV(rows []session.SpendRecord, loc *time.Location) ([]byte, error) {
	if loc == nil {
		loc = time.Local
	}
	var buf bytes.Buffer
	// 写入 UTF-8 BOM 便于 Excel 直接识别中文列名与模型名。
	buf.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(&buf)
	w.UseCRLF = true

	header := []string{
		"id", "timestamp", "session_id", "provider", "model",
		"tokens_effective", "input", "output", "cache_read", "cache_write",
		"cost_usd", "priced", "duration_ms", "first_token_ms", "stream_ms",
		"thinking_ms", "turns", "tools", "tool_errors", "tool_ms",
		"miss_tokens", "miss_cost_usd", "miss_cause",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	optIntStr := func(p *int) string {
		if p == nil {
			return ""
		}
		return strconv.Itoa(*p)
	}
	optInt64Str := func(p *int64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatInt(*p, 10)
	}
	optFloatStr := func(p *float64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatFloat(*p, 'f', 6, 64)
	}
	optCauseStr := func(p *session.CacheMissCause) string {
		if p == nil {
			return ""
		}
		return SanitizeCSVCell(string(*p))
	}

	for _, r := range rows {
		ts := time.UnixMilli(r.Timestamp).In(loc).Format(time.RFC3339)
		priced := "0"
		if r.Priced {
			priced = "1"
		}
		line := []string{
			strconv.FormatInt(r.ID, 10),
			ts,
			SanitizeCSVCell(r.SessionID),
			SanitizeCSVCell(r.Provider),
			SanitizeCSVCell(r.Model),
			strconv.FormatInt(EffectiveTokens(r), 10),
			strconv.Itoa(r.Input),
			strconv.Itoa(r.Output),
			strconv.Itoa(r.CacheRead),
			strconv.Itoa(r.CacheWrite),
			fmt.Sprintf("%.6f", r.Cost),
			priced,
			optInt64Str(r.DurationMS),
			optInt64Str(r.FirstTokenMS),
			optInt64Str(r.StreamMS),
			optInt64Str(r.ThinkingMS),
			optIntStr(r.Turns),
			optIntStr(r.Tools),
			optIntStr(r.ToolErrors),
			optInt64Str(r.ToolMS),
			optIntStr(r.MissTokens),
			optFloatStr(r.MissCost),
			optCauseStr(r.MissCause),
		}
		if err := w.Write(line); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
