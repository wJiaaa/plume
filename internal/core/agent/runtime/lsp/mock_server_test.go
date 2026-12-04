package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/lsp/transport"
)

// TestHelperMockLSPServer 以真实子进程运行标准 JSON-RPC 2.0 Mock LSP Server（仅在 GO_WANT_MOCK_LSP=1 时激活）。
func TestHelperMockLSPServer(t *testing.T) {
	if os.Getenv("GO_WANT_MOCK_LSP") != "1" {
		return
	}
	runMockLSPProcess()
	os.Exit(0)
}

type mockRPCMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func runMockLSPProcess() {
	br := bufio.NewReader(os.Stdin)
	var wmu sync.Mutex
	send := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		wmu.Lock()
		_ = transport.WriteMessage(os.Stdout, b)
		wmu.Unlock()
	}
	sendResult := func(id json.RawMessage, res any) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": res})
	}
	sendNotify := func(method string, params any) {
		send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	}

	initGateAddr := os.Getenv("MOCK_LSP_INIT_GATE")
	ignoreShutdown := os.Getenv("MOCK_LSP_IGNORE_SHUTDOWN") == "1"
	silentDiag := os.Getenv("MOCK_LSP_SILENT_DIAG") == "1"
	rootDir := os.Getenv("MOCK_LSP_ROOT")

	// 输出一条带密钥样式的 stderr 验证脱敏链路不泄漏原始密钥。
	fmt.Fprintln(os.Stderr, "mock-lsp boot token=sk-ant-api03-secretvalue1234567890")

	docs := make(map[string]string)
	for {
		payload, err := transport.ReadMessage(br)
		if err != nil {
			if ignoreShutdown {
				// 模拟拒不退出的僵死服务器，等待宿主按进程组强杀。
				select {}
			}
			return
		}
		var msg mockRPCMsg
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			if initGateAddr != "" {
				// 通过父测试进程的环回 TCP 门控同步器确定性阻塞，零 time.Sleep！
				if conn, derr := net.Dial("tcp", initGateAddr); derr == nil {
					_, _ = conn.Write([]byte("init\n"))
					buf := make([]byte, 16)
					_, _ = conn.Read(buf)
					_ = conn.Close()
				}
			}
			sendResult(msg.ID, map[string]any{
				"capabilities": map[string]any{
					"textDocumentSync":        1,
					"definitionProvider":      true,
					"referencesProvider":      true,
					"hoverProvider":           true,
					"documentSymbolProvider":  true,
					"workspaceSymbolProvider": true,
					"implementationProvider":  true,
					"callHierarchyProvider":   true,
					"renameProvider":          true,
					"completionProvider":      map[string]any{"triggerCharacters": []string{"."}},
				},
			})

		case "initialized":
			// 主动发一条服务端反向请求，验证客户端不会卡死。
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      7001,
				"method":  "workspace/configuration",
				"params":  map[string]any{"items": []any{map[string]any{"section": "ts"}}},
			})

		case "textDocument/didOpen":
			var p struct {
				TextDocument TextDocumentItem `json:"textDocument"`
			}
			if json.Unmarshal(msg.Params, &p) == nil {
				docs[p.TextDocument.URI] = p.TextDocument.Text
			}

		case "textDocument/didChange":
			var p struct {
				TextDocument   VersionedTextDocumentIdentifier `json:"textDocument"`
				ContentChanges []struct {
					Text string `json:"text"`
				} `json:"contentChanges"`
			}
			if json.Unmarshal(msg.Params, &p) == nil && len(p.ContentChanges) > 0 {
				docs[p.TextDocument.URI] = p.ContentChanges[len(p.ContentChanges)-1].Text
			}

		case "textDocument/didSave":
			if silentDiag {
				continue
			}
			var p struct {
				TextDocument TextDocumentIdentifier `json:"textDocument"`
				Text         string                 `json:"text"`
			}
			if json.Unmarshal(msg.Params, &p) == nil {
				text := p.Text
				if text == "" {
					text = docs[p.TextDocument.URI]
				}
				docs[p.TextDocument.URI] = text
				sendNotify("textDocument/publishDiagnostics", PublishDiagnosticsParams{
					URI:         p.TextDocument.URI,
					Diagnostics: buildMockDiagnostics(text),
				})
			}

		case "textDocument/definition":
			coreURI := FileURI(filepath.Join(rootDir, "src", "core.ts"))
			sendResult(msg.ID, []LocationLink{{
				TargetURI:            coreURI,
				TargetRange:          Range{Start: Position{Line: 0, Character: 16}, End: Position{Line: 0, Character: 27}},
				TargetSelectionRange: Range{Start: Position{Line: 0, Character: 16}, End: Position{Line: 0, Character: 27}},
			}})

		case "textDocument/implementation":
			implURI := FileURI(filepath.Join(rootDir, "src", "core.ts"))
			sendResult(msg.ID, []Location{{
				URI:   implURI,
				Range: Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 2, Character: 1}},
			}})

		case "textDocument/references":
			coreURI := FileURI(filepath.Join(rootDir, "src", "core.ts"))
			aliasURI := FileURI(filepath.Join(rootDir, "src", "aliased.ts"))
			sendResult(msg.ID, []Location{
				{URI: coreURI, Range: Range{Start: Position{Line: 0, Character: 16}, End: Position{Line: 0, Character: 27}}},
				{URI: aliasURI, Range: Range{Start: Position{Line: 0, Character: 9}, End: Position{Line: 0, Character: 20}}},
				{URI: aliasURI, Range: Range{Start: Position{Line: 3, Character: 8}, End: Position{Line: 3, Character: 10}}},
			})

		case "textDocument/hover":
			sendResult(msg.ID, Hover{
				Contents: json.RawMessage(`{"kind":"markdown","value":"function parseConfig(text: string): object"}`),
				Range:    &Range{Start: Position{Line: 0, Character: 16}, End: Position{Line: 0, Character: 27}},
			})

		case "textDocument/documentSymbol":
			sendResult(msg.ID, []DocumentSymbol{{
				Name:           "parseConfig",
				Kind:           12,
				Range:          Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 2, Character: 1}},
				SelectionRange: Range{Start: Position{Line: 0, Character: 16}, End: Position{Line: 0, Character: 27}},
			}})

		case "workspace/symbol":
			coreURI := FileURI(filepath.Join(rootDir, "src", "core.ts"))
			sendResult(msg.ID, []SymbolInformation{{
				Name:          "parseConfig",
				Kind:          12,
				ContainerName: "core",
				Location:      Location{URI: coreURI, Range: Range{Start: Position{Line: 0, Character: 16}, End: Position{Line: 0, Character: 27}}},
			}})

		case "textDocument/prepareCallHierarchy":
			coreURI := FileURI(filepath.Join(rootDir, "src", "core.ts"))
			sendResult(msg.ID, []CallHierarchyItem{{
				Name:           "parseConfig",
				Kind:           12,
				URI:            coreURI,
				Range:          Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 2, Character: 1}},
				SelectionRange: Range{Start: Position{Line: 0, Character: 16}, End: Position{Line: 0, Character: 27}},
			}})

		case "callHierarchy/incomingCalls":
			aliasURI := FileURI(filepath.Join(rootDir, "src", "aliased.ts"))
			sendResult(msg.ID, []CallHierarchyIncomingCall{{
				From: CallHierarchyItem{
					Name:           "load",
					Kind:           12,
					URI:            aliasURI,
					SelectionRange: Range{Start: Position{Line: 2, Character: 16}, End: Position{Line: 2, Character: 20}},
				},
			}})

		case "callHierarchy/outgoingCalls":
			coreURI := FileURI(filepath.Join(rootDir, "src", "core.ts"))
			sendResult(msg.ID, []CallHierarchyOutgoingCall{{
				To: CallHierarchyItem{
					Name:           "JSON.parse",
					Kind:           6,
					URI:            coreURI,
					SelectionRange: Range{Start: Position{Line: 1, Character: 8}, End: Position{Line: 1, Character: 18}},
				},
			}})

		case "textDocument/rename":
			var p RenameParams
			_ = json.Unmarshal(msg.Params, &p)
			coreURI := FileURI(filepath.Join(rootDir, "src", "core.ts"))
			aliasURI := FileURI(filepath.Join(rootDir, "src", "aliased.ts"))
			sendResult(msg.ID, WorkspaceEdit{
				Changes: map[string][]TextEdit{
					coreURI: {{
						Range:   Range{Start: Position{Line: 0, Character: 16}, End: Position{Line: 0, Character: 27}},
						NewText: p.NewName,
					}},
					aliasURI: {{
						Range:   Range{Start: Position{Line: 0, Character: 9}, End: Position{Line: 0, Character: 20}},
						NewText: p.NewName,
					}},
				},
			})

		case "textDocument/completion":
			sendResult(msg.ID, CompletionList{
				Items: []CompletionItem{
					{
						Label:            "parseConfig",
						Kind:             3,
						Detail:           "(text: string) => object",
						InsertText:       "parseConfig(${1:text})",
						InsertTextFormat: 2,
						Documentation:    json.RawMessage(`"解析配置文件 JSON"`),
					},
					{
						Label:      "PORT",
						Kind:       21,
						Detail:     "number",
						InsertText: "PORT",
					},
				},
			})

		case "shutdown":
			if ignoreShutdown {
				continue
			}
			sendResult(msg.ID, nil)

		case "exit":
			if ignoreShutdown {
				continue
			}
			return
		}
	}
}

func buildMockDiagnostics(text string) []Diagnostic {
	if strings.Contains(text, "TRIGGER_MANY_ERRORS") {
		diags := make([]Diagnostic, 0, 18)
		for i := 0; i < 14; i++ {
			diags = append(diags, Diagnostic{
				Range:    Range{Start: Position{Line: i, Character: 2}, End: Position{Line: i, Character: 8}},
				Severity: SeverityError,
				Code:     float64(2300 + i),
				Source:   "ts",
				Message:  "type error #" + strconv.Itoa(i+1),
			})
		}
		diags = append(diags,
			Diagnostic{Range: Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 3}}, Severity: SeverityWarning, Source: "ts", Message: "unused variable warning"},
			Diagnostic{Range: Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 1, Character: 3}}, Severity: SeverityInfo, Source: "ts", Message: "info note"},
			Diagnostic{Range: Range{Start: Position{Line: 2, Character: 0}, End: Position{Line: 2, Character: 3}}, Severity: SeverityHint, Source: "ts", Message: "hint suggestion"},
		)
		return diags
	}
	if strings.Contains(text, "ONLY_WARNINGS") {
		return []Diagnostic{
			{Range: Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 4}}, Severity: SeverityWarning, Source: "ts", Message: "just a warning"},
			{Range: Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 4}}, Severity: SeverityInfo, Source: "ts", Message: "just info"},
		}
	}
	return nil
}

// tcpGate 为测试提供零 time.Sleep 的跨进程确定性同步闸门。
type tcpGate struct {
	ln      net.Listener
	arrived chan struct{}
	release chan struct{}
	once    sync.Once
	wg      sync.WaitGroup
}

func newTCPGate(t *testing.T) *tcpGate {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp gate: %v", err)
	}
	g := &tcpGate{
		ln:      ln,
		arrived: make(chan struct{}, 8),
		release: make(chan struct{}),
	}
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			g.wg.Add(1)
			go func(c net.Conn) {
				defer g.wg.Done()
				defer c.Close()
				buf := make([]byte, 16)
				_, _ = c.Read(buf)
				select {
				case g.arrived <- struct{}{}:
				default:
				}
				<-g.release
				_, _ = c.Write([]byte("go\n"))
			}(conn)
		}
	}()
	t.Cleanup(func() {
		g.Release()
		_ = ln.Close()
		g.wg.Wait()
	})
	return g
}

func (g *tcpGate) Addr() string { return g.ln.Addr().String() }

func (g *tcpGate) Release() {
	g.once.Do(func() { close(g.release) })
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock { return &fakeClock{now: start} }
func (c *fakeClock) Now() time.Time           { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) Advance(d time.Duration)  { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

func mockServerSpec(t *testing.T, lang Language, rootDir string, extraEnv ...string) ServerSpec {
	t.Helper()
	env := append(os.Environ(), "GO_WANT_MOCK_LSP=1", "MOCK_LSP_ROOT="+rootDir)
	env = append(env, extraEnv...)
	return ServerSpec{
		Language: lang,
		Name:     "mock-" + string(lang),
		Command:  os.Args[0],
		Args:     []string{"-test.run=^TestHelperMockLSPServer$"},
		Env:      env,
	}
}

func setupTSFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	files := map[string]string{
		"package.json":        `{"name":"probe","type":"module"}`,
		"src/core.ts":         "export function parseConfig(text: string): object {\n\treturn JSON.parse(text);\n}\n",
		"src/aliased.ts":      "import { parseConfig as pc } from \"./core.ts\";\n\nexport function load(text: string) {\n\treturn pc(text);\n}\n",
		"src/via-reexport.ts": "import { parseConfig } from \"./core.ts\";\nexport const cfg = parseConfig(\"{}\");\n",
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write fixture %s: %v", rel, err)
		}
	}
	return dir
}
