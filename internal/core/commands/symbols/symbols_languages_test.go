package symbols

import (
	"testing"
)

func TestAllTwentyLanguagesExtraction(t *testing.T) {
	if got := len(SupportedLanguages()); got < 16 {
		t.Fatalf("expected at least 16 supported languages, got %d (%v)", got, SupportedLanguages())
	}

	cases := []struct {
		file      string
		lang      string
		src       string
		wantNames []struct {
			name      string
			kind      SymbolKind
			line      int
			container string
		}
	}{
		{
			file: "main.go",
			lang: "go",
			src: `package app
// func FakeInComment() {}
type Config struct { Name string }
type Runner interface { Run() }
const MaxRetry = 3
func parseConfig(p string) Config { return Config{} }
func (c *Config) Validate() error { return nil }
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"Config", KindStruct, 3, ""},
				{"Runner", KindInterface, 4, ""},
				{"MaxRetry", KindConst, 5, ""},
				{"parseConfig", KindFunc, 6, ""},
				{"Validate", KindMethod, 7, "Config"},
			},
		},
		{
			file: "app.tsx",
			lang: "typescript",
			src: `export interface SessionInfo { id: string }
export type Mode = "fast" | "safe";
export enum Status { Ready, Busy }
export class AgentLoop {
  async runTurn(id: string) {}
}
export const formatTitle = (s: string) => s.trim();
export function renderApp() {}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"SessionInfo", KindInterface, 1, ""},
				{"Mode", KindType, 2, ""},
				{"Status", KindEnum, 3, ""},
				{"AgentLoop", KindClass, 4, ""},
				{"runTurn", KindMethod, 5, ""},
				{"formatTitle", KindFunc, 7, ""},
				{"renderApp", KindFunc, 8, ""},
			},
		},
		{
			file: "util.jsx",
			lang: "javascript",
			src: `const DEFAULT_TIMEOUT = 5000;
export class Client {}
export async function fetchPage(url) {}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"DEFAULT_TIMEOUT", KindConst, 1, ""},
				{"Client", KindClass, 2, ""},
				{"fetchPage", KindFunc, 3, ""},
			},
		},
		{
			file: "worker.py",
			lang: "python",
			src: `MAX_BATCH = 64
class IndexWorker:
    async def process(self, item):
        pass

def top_helper():
    return True
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"MAX_BATCH", KindConst, 1, ""},
				{"IndexWorker", KindClass, 2, ""},
				{"process", KindMethod, 3, "IndexWorker"},
				{"top_helper", KindFunc, 6, ""},
			},
		},
		{
			file: "lib.rs",
			lang: "rust",
			src: `pub mod parser;
pub struct Token { kind: u8 }
pub enum LexError { Eof }
pub trait Tokenizer { fn next(&mut self); }
pub const MAX_LEN: usize = 1024;
pub async fn tokenize(src: &str) -> Vec<Token> { vec![] }
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"parser", KindModule, 1, ""},
				{"Token", KindStruct, 2, ""},
				{"LexError", KindEnum, 3, ""},
				{"Tokenizer", KindTrait, 4, ""},
				{"MAX_LEN", KindConst, 5, ""},
				{"tokenize", KindFunc, 6, ""},
			},
		},
		{
			file: "Service.java",
			lang: "java",
			src: `public interface Store {}
public class UserService {
    public static final int MAX_USERS = 10;
    public String findUser(long id) { return ""; }
}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"Store", KindInterface, 1, ""},
				{"UserService", KindClass, 2, ""},
				{"MAX_USERS", KindConst, 3, ""},
				{"findUser", KindMethod, 4, ""},
			},
		},
		{
			file: "Repo.kt",
			lang: "kotlin",
			src: `const val API_VERSION = 2
data class Item(val id: String)
interface ItemRepo
suspend fun loadItems(): List<Item> = emptyList()
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"API_VERSION", KindConst, 1, ""},
				{"Item", KindClass, 2, ""},
				{"ItemRepo", KindInterface, 3, ""},
				{"loadItems", KindFunc, 4, ""},
			},
		},
		{
			file: "buf.c",
			lang: "c",
			src: `#define BUF_CAP 4096
struct RingBuf { int len; };
typedef unsigned long size_u64;
static int ring_push(struct RingBuf *b, int v) {
    return v;
}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"BUF_CAP", KindConst, 1, ""},
				{"RingBuf", KindStruct, 2, ""},
				{"size_u64", KindType, 3, ""},
				{"ring_push", KindFunc, 4, ""},
			},
		},
		{
			file: "engine.cpp",
			lang: "cpp",
			src: `namespace plume {
class Renderer {};
using FrameId = uint64_t;
void Renderer::drawFrame(int w) {}
}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"plume", KindModule, 1, ""},
				{"Renderer", KindClass, 2, ""},
				{"FrameId", KindType, 3, ""},
				{"drawFrame", KindMethod, 4, "Renderer"},
			},
		},
		{
			file: "Order.cs",
			lang: "csharp",
			src: `namespace Billing {
public interface IOrderRepo {}
public class OrderService {
    public async Task SubmitOrder(int id) {}
}
}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"Billing", KindModule, 1, ""},
				{"IOrderRepo", KindInterface, 2, ""},
				{"OrderService", KindClass, 3, ""},
				{"SubmitOrder", KindMethod, 4, ""},
			},
		},
		{
			file: "View.swift",
			lang: "swift",
			src: `public protocol Renderable {}
public struct ThemePalette {}
public final class WindowController {
    public func refreshLayout() {}
}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"Renderable", KindInterface, 1, ""},
				{"ThemePalette", KindStruct, 2, ""},
				{"WindowController", KindClass, 3, ""},
				{"refreshLayout", KindFunc, 4, ""},
			},
		},
		{
			file: "app.rb",
			lang: "ruby",
			src: `module Plume
  DEFAULT_PORT = 8080
  class Server
    def start_server
    end
  end
end
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"Plume", KindModule, 1, ""},
				{"DEFAULT_PORT", KindConst, 2, ""},
				{"Server", KindClass, 3, ""},
				{"start_server", KindFunc, 4, ""},
			},
		},
		{
			file: "Auth.php",
			lang: "php",
			src: `<?php
interface Authenticatable {}
class TokenGuard {
    public const TTL = 3600;
    public function verifyToken($tok) {}
}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"Authenticatable", KindInterface, 2, ""},
				{"TokenGuard", KindClass, 3, ""},
				{"TTL", KindConst, 4, ""},
				{"verifyToken", KindFunc, 5, ""},
			},
		},
		{
			file: "Job.scala",
			lang: "scala",
			src: `sealed trait Command
case class RunTask(id: String)
object Scheduler {
  def scheduleJob(id: String): Unit = ()
}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"Command", KindTrait, 1, ""},
				{"RunTask", KindClass, 2, ""},
				{"Scheduler", KindClass, 3, ""},
				{"scheduleJob", KindFunc, 4, ""},
			},
		},
		{
			file: "widget.dart",
			lang: "dart",
			src: `typedef EventCallback = void Function();
class ChatPanel {}
Future<void> loadMessages() async {}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"EventCallback", KindType, 1, ""},
				{"ChatPanel", KindClass, 2, ""},
				{"loadMessages", KindFunc, 3, ""},
			},
		},
		{
			file: "init.lua",
			lang: "lua",
			src: `local function setup_env() end
function Router:dispatch(req) end
Utils.trim = function(s) return s end
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"setup_env", KindFunc, 1, ""},
				{"dispatch", KindMethod, 2, "Router"},
				{"trim", KindMethod, 3, "Utils"},
			},
		},
		{
			file: "deploy.sh",
			lang: "shell",
			src: `readonly BUILD_TAG="v1"
function run_checks() {
  echo ok
}
build_release() {
  echo build
}
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"BUILD_TAG", KindConst, 1, ""},
				{"run_checks", KindFunc, 2, ""},
				{"build_release", KindFunc, 5, ""},
			},
		},
		{
			file: "schema.sql",
			lang: "sql",
			src: `CREATE TABLE IF NOT EXISTS user_sessions (id TEXT);
CREATE OR REPLACE FUNCTION calc_spend() RETURNS INT AS $$ SELECT 1; $$ LANGUAGE SQL;
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"user_sessions", KindTable, 1, ""},
				{"calc_spend", KindFunc, 2, ""},
			},
		},
		{
			file: "Card.vue",
			lang: "vue",
			src: `<template>
  <div>function notCode() {}</div>
</template>
<script setup lang="ts">
export interface CardProps { title: string }
function onCardClick() {}
</script>
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"CardProps", KindInterface, 5, ""},
				{"onCardClick", KindFunc, 6, ""},
			},
		},
		{
			file: "Badge.svelte",
			lang: "svelte",
			src: `<script lang="ts">
export function formatBadge(n: number) { return String(n); }
</script>
<span>hello</span>
`,
			wantNames: []struct {
				name      string
				kind      SymbolKind
				line      int
				container string
			}{
				{"formatBadge", KindFunc, 2, ""},
			},
		},
	}

	seenLangs := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			seenLangs[tc.lang] = true
			if gotLang := LanguageForFile(tc.file); gotLang != tc.lang {
				t.Fatalf("LanguageForFile(%s) = %q, want %q", tc.file, gotLang, tc.lang)
			}
			syms, hitCap := ExtractFileSymbols(tc.file, []byte(tc.src), 100)
			if hitCap {
				t.Fatalf("unexpected hitCap for %s", tc.file)
			}
			for _, w := range tc.wantNames {
				found := false
				for _, s := range syms {
					if s.Name == w.name && s.Kind == w.kind && s.Line == w.line && s.Container == w.container && s.Language == tc.lang {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("%s: missing expected symbol %+v; extracted=%+v", tc.file, w, syms)
				}
			}
		})
	}
	if len(seenLangs) < 20 {
		t.Fatalf("expected 20 tested languages, got %d", len(seenLangs))
	}
}
