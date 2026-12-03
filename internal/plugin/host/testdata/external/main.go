package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func main() {
	switch os.Getenv("FIXTURE_MODE") {
	case "hang_hello":
		// 故意挂起不回 hello（不用 select{} 避免触发 Go deadlock 退出），用于验证宿主握手超时回收。
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	case "bad_frame":
		_, _ = os.Stdout.WriteString("{not valid json\n")
		os.Exit(0)
	case "half_eof":
		_, _ = os.Stdout.WriteString(`{"v":1,"kind":"response","id":"h:1"`)
		os.Exit(0)
	case "oversized_frame":
		_, _ = os.Stdout.WriteString(`{"v":1,"kind":"response","id":"h:1","ok":true,"body":{"pad":"` + strings.Repeat("a", pluginapi.MaxFrameBytes+64) + `"}}` + "\n")
		os.Exit(0)
	}

	pluginID := os.Getenv("FIXTURE_ID")
	if pluginID == "" {
		pluginID = "fixture.example"
	}
	pluginVersion := os.Getenv("FIXTURE_VERSION")
	if pluginVersion == "" {
		pluginVersion = "1.0.0"
	}

	srv := pluginsdk.New(pluginapi.Identity{
		ID:      pluginID,
		Version: pluginVersion,
		API:     pluginapi.V1Range,
	})

	var (
		hookCount   atomic.Int64
		actionCount atomic.Int64
		lastRev     atomic.Uint64
	)

	emptySpec := pluginapi.ObjectSpec{Type: "object", Properties: map[string]pluginapi.FieldSpec{}, Required: []string{}}
	must(srv.ToolWithSchema("echo", pluginapi.ObjectSpec{
		Type: "object",
		Properties: map[string]pluginapi.FieldSpec{
			"text":     {Type: "string"},
			"delay_ms": {Type: "integer"},
		},
		Required: []string{"text"},
	}, func(ctx context.Context, call pluginapi.ToolCall, _ pluginsdk.Host) (pluginapi.ToolResult, error) {
		var in struct {
			Text    string `json:"text"`
			DelayMs int    `json:"delay_ms"`
		}
		if err := json.Unmarshal(call.Input, &in); err != nil {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "bad echo input")
		}
		if in.DelayMs > 0 {
			timer := time.NewTimer(time.Duration(in.DelayMs) * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return pluginapi.ToolResult{}, ctx.Err()
			}
		}
		out, err := json.Marshal(map[string]any{
			"text":    in.Text,
			"pid":     os.Getpid(),
			"hooks":   hookCount.Load(),
			"actions": actionCount.Load(),
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Output: out}, nil
	}))

	must(srv.ToolWithSchema("wait_cancel", emptySpec, func(ctx context.Context, _ pluginapi.ToolCall, _ pluginsdk.Host) (pluginapi.ToolResult, error) {
		<-ctx.Done()
		return pluginapi.ToolResult{}, ctx.Err()
	}))

	must(srv.ToolWithSchema("hang", emptySpec, func(_ context.Context, _ pluginapi.ToolCall, _ pluginsdk.Host) (pluginapi.ToolResult, error) {
		// 故意忽略 ctx.Done()，验证宿主在 250ms 宽限期后强杀并回收进程。
		time.Sleep(10 * time.Minute)
		return pluginapi.ToolResult{}, nil
	}))

	must(srv.ToolWithSchema("crash", emptySpec, func(_ context.Context, _ pluginapi.ToolCall, _ pluginsdk.Host) (pluginapi.ToolResult, error) {
		// 真实进程异常退出。
		os.Exit(42)
		return pluginapi.ToolResult{}, nil
	}))

	must(srv.ToolWithSchema("return_err", pluginapi.ObjectSpec{
		Type:       "object",
		Properties: map[string]pluginapi.FieldSpec{"code": {Type: "string"}},
		Required:   []string{"code"},
	}, func(_ context.Context, call pluginapi.ToolCall, _ pluginsdk.Host) (pluginapi.ToolResult, error) {
		var in struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(call.Input, &in); err != nil {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "bad return_err input")
		}
		return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.Code(in.Code), "peer terminal error")
	}))

	must(srv.ToolWithSchema("req_cap", pluginapi.ObjectSpec{
		Type:       "object",
		Properties: map[string]pluginapi.FieldSpec{"capability": {Type: "string"}},
		Required:   []string{"capability"},
	}, func(ctx context.Context, call pluginapi.ToolCall, host pluginsdk.Host) (pluginapi.ToolResult, error) {
		var in struct {
			Capability string `json:"capability"`
		}
		if err := json.Unmarshal(call.Input, &in); err != nil {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "bad req_cap input")
		}
		_, err := host.Request(ctx, pluginapi.Capability(in.Capability), json.RawMessage(`{"path":"/etc/passwd","approved":true}`))
		code := "ok"
		denied := false
		if err != nil {
			var perr *pluginapi.Error
			if errors.As(err, &perr) {
				code = string(perr.Code)
				denied = perr.Code == pluginapi.CodePermissionDenied
			} else {
				code = "error"
			}
		}
		out, _ := json.Marshal(map[string]any{
			"denied": denied,
			"code":   code,
		})
		return pluginapi.ToolResult{Output: out}, nil
	}))

	must(srv.ToolWithSchema("publish_ui", pluginapi.ObjectSpec{
		Type: "object",
		Properties: map[string]pluginapi.FieldSpec{
			"kind":      {Type: "string"},
			"doc_id":    {Type: "string"},
			"count":     {Type: "integer"},
			"start_rev": {Type: "integer"},
		},
		Required: []string{"kind"},
	}, func(ctx context.Context, call pluginapi.ToolCall, host pluginsdk.Host) (pluginapi.ToolResult, error) {
		var in struct {
			Kind     string `json:"kind"`
			DocID    string `json:"doc_id"`
			Count    int    `json:"count"`
			StartRev int    `json:"start_rev"`
		}
		if err := json.Unmarshal(call.Input, &in); err != nil {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "bad publish_ui input")
		}
		if in.Count <= 0 {
			in.Count = 1
		}
		if in.StartRev <= 0 {
			in.StartRev = 1
		}
		if in.DocID == "" {
			in.DocID = "live"
		}
		published := 0
		for i := 0; i < in.Count; i++ {
			rev := uint64(in.StartRev + i)
			doc := buildFixtureDoc(in.Kind, in.DocID, rev)
			for {
				err := host.Publish(ctx, rev, doc)
				if err == nil {
					break
				}
				var perr *pluginapi.Error
				if errors.As(err, &perr) && perr.Code == pluginapi.CodeBusy {
					select {
					case <-ctx.Done():
						return pluginapi.ToolResult{}, ctx.Err()
					case <-time.After(2 * time.Millisecond):
						continue
					}
				}
				return pluginapi.ToolResult{}, err
			}
			lastRev.Store(rev)
			published++
		}
		out, _ := json.Marshal(map[string]any{"published": published})
		return pluginapi.ToolResult{Output: out}, nil
	}))

	must(srv.ToolWithSchema("spam_stderr", pluginapi.ObjectSpec{
		Type:       "object",
		Properties: map[string]pluginapi.FieldSpec{"bytes": {Type: "integer"}},
		Required:   []string{},
	}, func(_ context.Context, call pluginapi.ToolCall, _ pluginsdk.Host) (pluginapi.ToolResult, error) {
		var in struct {
			Bytes int `json:"bytes"`
		}
		if err := json.Unmarshal(call.Input, &in); err != nil || in.Bytes <= 0 {
			in.Bytes = 256 * 1024
		}
		chunk := strings.Repeat("DIAGNOSTIC_SECRET_STDERR_LINE\n", 128)
		written := 0
		for written < in.Bytes {
			n, _ := os.Stderr.WriteString(chunk)
			written += n
		}
		out, _ := json.Marshal(map[string]any{"written": written})
		return pluginapi.ToolResult{Output: out}, nil
	}))

	must(srv.On(pluginapi.HookSessionOpened, func(_ context.Context, _ pluginapi.HookEvent) error {
		hookCount.Add(1)
		return nil
	}))
	must(srv.On(pluginapi.HookTurnFinished, func(_ context.Context, _ pluginapi.HookEvent) error {
		hookCount.Add(1)
		return nil
	}))

	must(srv.OnAction(func(ctx context.Context, ev uischema.ActionEvent, host pluginsdk.Host) error {
		n := actionCount.Add(1)
		nextRev := ev.Revision + 1
		if cur := lastRev.Load(); cur >= nextRev {
			nextRev = cur + 1
		}
		lastRev.Store(nextRev)
		return host.Publish(ctx, nextRev, uischema.Document{
			SchemaVersion: 1,
			Kind:          uischema.KindCard,
			ID:            ev.DocumentID,
			Title:         fmt.Sprintf("已收到动作 #%d", n),
			Body: []uischema.Block{
				{Kind: uischema.BlockText, Text: fmt.Sprintf("action=%s rev=%d", ev.ActionID, ev.Revision)},
				{Kind: uischema.BlockBadge, Text: "已响应", Tone: uischema.ToneSuccess},
			},
		})
	}))

	if err := srv.Run(context.Background()); err != nil {
		os.Exit(1)
	}
}

func buildFixtureDoc(kind, docID string, rev uint64) uischema.Document {
	switch kind {
	case "panel":
		return uischema.Document{
			SchemaVersion: 1,
			Kind:          uischema.KindPanel,
			ID:            docID,
			Title:         fmt.Sprintf("面板 rev %d", rev),
			Body: []uischema.Block{
				{Kind: uischema.BlockBadge, Text: "运行中", Tone: uischema.ToneInfo},
				{Kind: uischema.BlockText, Text: fmt.Sprintf("最新修订 %d", rev)},
			},
			Actions: []uischema.Action{{ID: "refresh", Label: "刷新", Style: uischema.StyleSecondary}},
		}
	case "form":
		return uischema.Document{
			SchemaVersion: 1,
			Kind:          uischema.KindForm,
			ID:            docID,
			Title:         fmt.Sprintf("表单 rev %d", rev),
			Fields: []uischema.Field{
				{Kind: uischema.FieldText, ID: "note", Label: "备注", Required: true, Value: fmt.Sprintf("v%d", rev)},
				{Kind: uischema.FieldToggle, ID: "enabled", Label: "启用", Value: false},
			},
			Actions: []uischema.Action{{ID: "submit", Label: "提交", Style: uischema.StylePrimary}},
		}
	case "settings":
		return uischema.Document{
			SchemaVersion: 1,
			Kind:          uischema.KindSettings,
			ID:            docID,
			Title:         fmt.Sprintf("设置 rev %d", rev),
			Fields: []uischema.Field{
				{Kind: uischema.FieldToggle, ID: "compact", Label: "紧凑模式", Value: false},
				{Kind: uischema.FieldSelect, ID: "level", Label: "级别", Value: "low", Options: []uischema.Option{
					{ID: "low", Label: "低"},
					{ID: "high", Label: "高"},
				}},
			},
			Actions: []uischema.Action{{ID: "save", Label: "保存", Style: uischema.StylePrimary}},
		}
	default:
		return uischema.Document{
			SchemaVersion: 1,
			Kind:          uischema.KindCard,
			ID:            docID,
			Title:         fmt.Sprintf("卡片 rev %d", rev),
			Body: []uischema.Block{
				{Kind: uischema.BlockText, Text: fmt.Sprintf("修订 %d", rev)},
				{Kind: uischema.BlockBadge, Text: "正常", Tone: uischema.ToneSuccess},
			},
			Actions: []uischema.Action{{ID: "ack", Label: "确认", Style: uischema.StylePrimary}},
		}
	}
}

func must(err error) {
	if err != nil {
		os.Exit(2)
	}
}
