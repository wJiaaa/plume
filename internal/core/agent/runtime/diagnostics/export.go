// export.go 负责将诊断库观测事件聚合为按轮次分组的调用轨迹 Entry（合并挂靠钩子轨迹）及脱敏 JSON/Markdown 导出。
package diagnostics

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"plume/internal/infra/redact"
)

// BuildEntries 将会话观测列表聚合为调用轨迹条目：
// - 自动推进轮次编号 Turn（每次遇到 SourceUser 递增）；
// - 将挂有 CallID 或 RequestID 的 SourceHook 合并回对应工具调用或模型请求条目（tool.execute 排在 tool.approve 前）；
// - 无归属的独立钩子（如 prompt.submit）保留为独立 SourceHook 条目。
func BuildEntries(obsList []Observation) []Entry {
	hooksByCall := map[string][]HookTraceEntry{}
	hooksByReq := map[string][]HookTraceEntry{}

	for _, obs := range obsList {
		if obs.Source != SourceHook || obs.HookTrace == nil {
			continue
		}
		if obs.CallID != "" {
			hooksByCall[obs.CallID] = append(hooksByCall[obs.CallID], *obs.HookTrace)
		} else if obs.RequestID != "" {
			hooksByReq[obs.RequestID] = append(hooksByReq[obs.RequestID], *obs.HookTrace)
		}
	}

	var entries []Entry
	turn := 0
	for _, obs := range obsList {
		if obs.Source == SourceHook && obs.HookTrace != nil && (obs.CallID != "" || obs.RequestID != "") {
			continue
		}
		if obs.Source == SourceUser {
			turn++
		}
		curTurn := obs.Turn
		if curTurn <= 0 {
			curTurn = max(turn, 1)
		}
		ent := Entry{
			ID:         fmt.Sprintf("diag-%d", obs.Seq),
			Seq:        obs.Seq,
			Turn:       curTurn,
			TS:         obs.At,
			Source:     obs.Source,
			Summary:    obs.Summary,
			Detail:     obs.Detail,
			Input:      obs.Input,
			Output:     obs.Output,
			ToolName:   obs.ToolName,
			CallID:     obs.CallID,
			RequestID:  obs.RequestID,
			Status:     obs.Status,
			StartedAt:  obs.StartedAt,
			FinishedAt: obs.FinishedAt,
			DurationMs: obs.DurationMs,
			Provider:   obs.Provider,
			Model:      obs.Model,
			Usage:      obs.Usage,
		}
		if obs.Source == SourceToolCall && obs.CallID != "" {
			if hs := hooksByCall[obs.CallID]; len(hs) > 0 {
				ent.Hooks = sortHookTraces(hs)
			}
		} else if obs.Source == SourceRequest && obs.RequestID != "" {
			if hs := hooksByReq[obs.RequestID]; len(hs) > 0 {
				ent.Hooks = sortHookTraces(hs)
			}
		} else if obs.Source == SourceHook && obs.HookTrace != nil {
			ent.Hooks = []HookTraceEntry{*obs.HookTrace}
		}
		entries = append(entries, ent)
	}
	return entries
}

func sortHookTraces(in []HookTraceEntry) []HookTraceEntry {
	out := append([]HookTraceEntry(nil), in...)
	rank := func(hook string) int {
		switch hook {
		case "tool.execute":
			return 0
		case "tool.approve":
			return 1
		case "model.context":
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return rank(out[i].Hook) < rank(out[j].Hook)
	})
	return out
}

// ExportJSON 导出全量轨迹条目为格式化 JSON（不含按需加载的原始请求体与工具表，且二次脱敏）。
func ExportJSON(entries []Entry) ([]byte, error) {
	if entries == nil {
		entries = []Entry{}
	}
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return nil, err
	}
	return []byte(redact.Text(string(raw))), nil
}

// ExportMarkdown 按 Electron 基线格式导出轨迹 Markdown（不含原始请求体与工具表，且二次脱敏）。
func ExportMarkdown(title string, entries []Entry) string {
	var b strings.Builder
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Call Trajectory"
	}
	fmt.Fprintf(&b, "# %s\n\n", redact.Text(t))
	for _, e := range entries {
		fmt.Fprintf(&b, "## #%d %s · %s\n\n", e.Seq, string(e.Source), redact.Text(e.Summary))
		if e.TS > 0 {
			b.WriteString(time.UnixMilli(e.TS).UTC().Format(time.RFC3339))
			b.WriteString("\n\n")
		}
		var blocks []string
		if d := strings.TrimSpace(e.Detail); d != "" {
			blocks = append(blocks, redact.Text(d))
		}
		if in := strings.TrimSpace(e.Input); in != "" {
			blocks = append(blocks, redact.Text(in))
		}
		if out := strings.TrimSpace(e.Output); out != "" {
			blocks = append(blocks, redact.Text(out))
		}
		if len(blocks) > 0 {
			b.WriteString(strings.Join(blocks, "\n\n"))
			b.WriteString("\n\n")
		}
	}
	return b.String()
}
