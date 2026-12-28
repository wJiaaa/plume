// csv.go 实现符合 RFC4180 且带表格公式注入防护（= + - @ \t \r）的使用统计 CSV 编码与原子写盘。
package usage

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"plume/internal/core/session"
	"plume/internal/infra/storage/atomicfile"
)

// sanitizeCSVCell 对可能被电子表格当作公式执行的单元格添加前导单引号，防止 CSV 公式注入。
func sanitizeCSVCell(raw string) string {
	if raw == "" {
		return ""
	}
	switch raw[0] {
	case '\t', '\r', '\n':
		return "'" + raw
	}
	trimmed := strings.TrimLeft(raw, " \t\r\n\v\f")
	if trimmed == "" {
		return raw
	}
	switch trimmed[0] {
	case '=', '+', '@':
		return "'" + raw
	case '-':
		// 纯十进制有限负数（无前导空白，如 -12.5）不是公式，其余一律加前导单引号防护。
		if raw == trimmed && isFiniteNegativeDecimal(raw) {
			return raw
		}
		return "'" + raw
	}
	return raw
}

func isFiniteNegativeDecimal(s string) bool {
	if len(s) < 2 || s[0] != '-' {
		return false
	}
	dotSeen, digitSeen := false, false
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digitSeen = true
			continue
		}
		if c == '.' && !dotSeen {
			dotSeen = true
			continue
		}
		return false
	}
	return digitSeen
}

// resolveExportFilename 规范化导出文件名，防止路径穿越并确保以 .csv 结尾。
func resolveExportFilename(raw string, now time.Time) string {
	clean := strings.TrimSpace(raw)
	if clean != "" {
		clean = strings.ReplaceAll(clean, `\`, "/")
		clean = path.Base(clean)
	}
	if clean == "" || clean == "." || clean == ".." || clean == "/" {
		return fmt.Sprintf("plume-usage-%s.csv", now.Format("20060102-150405"))
	}
	if !strings.HasSuffix(strings.ToLower(clean), ".csv") {
		clean += ".csv"
	}
	return clean
}

// WriteExportCSVFile 将 CSV 字节原子写入用户选定目录（0600 私有权限），并返回完整落盘路径。
func WriteExportCSVFile(dir, filename string, data []byte) (string, error) {
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" {
		return "", errors.New("export directory is required")
	}
	info, err := os.Stat(cleanDir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("export target is not a directory")
	}
	fullPath := filepath.Join(cleanDir, filename)
	if err := atomicfile.WritePrivate(fullPath, data); err != nil {
		return "", err
	}
	return fullPath, nil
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

	for _, r := range rows {
		if err := w.Write(formatSpendCSVRow(r, loc)); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func formatSpendCSVRow(r session.SpendRecord, loc *time.Location) []string {
	optInt := func(p *int) string {
		if p == nil {
			return ""
		}
		return strconv.Itoa(*p)
	}
	optInt64 := func(p *int64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatInt(*p, 10)
	}
	optFloat := func(p *float64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatFloat(safeCost(*p), 'f', 6, 64)
	}
	optCause := func(p *session.CacheMissCause) string {
		if p == nil {
			return ""
		}
		return sanitizeCSVCell(string(*p))
	}

	ts := time.UnixMilli(r.Timestamp).In(loc).Format(time.RFC3339)
	priced := "0"
	if r.Priced {
		priced = "1"
	}
	return []string{
		strconv.FormatInt(r.ID, 10),
		ts,
		sanitizeCSVCell(r.SessionID),
		sanitizeCSVCell(r.Provider),
		sanitizeCSVCell(r.Model),
		strconv.FormatInt(effectiveTokens(r), 10),
		strconv.Itoa(r.Input),
		strconv.Itoa(r.Output),
		strconv.Itoa(r.CacheRead),
		strconv.Itoa(r.CacheWrite),
		fmt.Sprintf("%.6f", safeCost(r.Cost)),
		priced,
		optInt64(r.DurationMS),
		optInt64(r.FirstTokenMS),
		optInt64(r.StreamMS),
		optInt64(r.ThinkingMS),
		optInt(r.Turns),
		optInt(r.Tools),
		optInt(r.ToolErrors),
		optInt64(r.ToolMS),
		optInt(r.MissTokens),
		optFloat(r.MissCost),
		optCause(r.MissCause),
	}
}
