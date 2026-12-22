// file_look_test.go 覆盖文件名/复合后缀/测试文件/扩展名匹配与连续 DarkMix 插值规则。
package icons

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestFileLookForPriorityAndCategories(t *testing.T) {
	// 1. 目录打开/闭合态
	dirClosed := FileLookFor("src", true, false)
	dirOpen := FileLookFor("src", true, true)
	if dirClosed.Icon != Folder || dirOpen.Icon != FolderOpen {
		t.Fatalf("目录图标不符预期：closed=%v open=%v", dirClosed.Icon == Folder, dirOpen.Icon == FolderOpen)
	}

	// 2. 完整文件名与前缀规则优先于扩展名
	pkgJSON := FileLookFor("/repo/package.json", false, false)
	plainJSON := FileLookFor("/repo/data.json", false, false)
	if pkgJSON.Icon != Braces || plainJSON.Icon != FileJson {
		t.Fatalf("package.json 应优先命中 Braces 而非普通 FileJson")
	}
	for _, name := range []string{"Dockerfile", "Dockerfile.prod", "docker-compose.yml", "compose.yaml", ".dockerignore"} {
		if FileLookFor(name, false, false).Icon != FileDocker {
			t.Fatalf("%s 应命中 FileDocker", name)
		}
	}
	if FileLookFor(".gitignore", false, false).Icon != GitBranch {
		t.Fatal(".gitignore 应命中 GitBranch")
	}
	for _, name := range []string{".env", ".env.local", "go.sum", "Cargo.lock"} {
		if FileLookFor(name, false, false).Icon != FileLock {
			t.Fatalf("%s 应命中 FileLock", name)
		}
	}
	if FileLookFor("go.mod", false, false).Icon != FileGo {
		t.Fatal("go.mod 应命中 FileGo")
	}
	if FileLookFor("Cargo.toml", false, false).Icon != FileRust {
		t.Fatal("Cargo.toml 应命中 FileRust")
	}
	if FileLookFor("README.md", false, false).Icon != BookOpen {
		t.Fatal("README.md 应命中 BookOpen")
	}

	// 3. 高频语言与专业文件专属图标
	dts := FileLookFor("types.d.ts", false, false)
	ts := FileLookFor("app.ts", false, false)
	if dts.Icon != FileTypeScript || ts.Icon != FileTypeScript || dts.Light == ts.Light {
		t.Fatalf(".d.ts 与 .ts 均应使用 FileTypeScript 且配色区分，dts=%+v ts=%+v", dts.Light, ts.Light)
	}
	tsx := FileLookFor("TodoPanel.tsx", false, false)
	jsx := FileLookFor("TodoPanel.jsx", false, false)
	if tsx.Icon != FileReact || jsx.Icon != FileReact || tsx.Light == jsx.Light {
		t.Fatalf(".tsx 与 .jsx 应使用 FileReact 且颜色区分，tsx=%+v jsx=%+v", tsx.Light, jsx.Light)
	}
	if FileLookFor("index.js", false, false).Icon != FileJavaScript {
		t.Fatal(".js 应命中 FileJavaScript")
	}
	if FileLookFor("main.go", false, false).Icon != FileGo {
		t.Fatal(".go 应命中 FileGo")
	}
	if FileLookFor("app.py", false, false).Icon != FilePython {
		t.Fatal(".py 应命中 FilePython")
	}
	if FileLookFor("lib.rs", false, false).Icon != FileRust {
		t.Fatal(".rs 应命中 FileRust")
	}
	if FileLookFor("App.vue", false, false).Icon != FileVue {
		t.Fatal(".vue 应命中 FileVue")
	}
	if FileLookFor("notes.md", false, false).Icon != FileMarkdown {
		t.Fatal(".md 应命中 FileMarkdown")
	}
	if FileLookFor("schema.sql", false, false).Icon != Database {
		t.Fatal(".sql 应命中 Database")
	}
	if FileLookFor("config.yaml", false, false).Icon != Settings2 {
		t.Fatal(".yaml 应命中 Settings2")
	}
	if FileLookFor("index.html", false, false).Icon != Code2 {
		t.Fatal(".html 应命中 Code2")
	}
	if FileLookFor("release.tar.gz", false, false).Icon != FileArchive {
		t.Fatal(".tar.gz 应命中归档图标")
	}

	// 4. 媒体与扩展名匹配（含图片绿、SVG 琥珀、PDF 红）
	jpg := FileLookFor("Mac笔记本壁纸.JPG", false, false)
	svgLook := FileLookFor("logo.svg", false, false)
	if jpg.Icon != FileImage || jpg.Light != s.Hex("#2f9268") || jpg.Dark != s.Hex("#6fce9f") {
		t.Fatalf("jpg 应使用绿色 FileImage，got=%+v", jpg)
	}
	if svgLook.Icon != FileImage || svgLook.Light == jpg.Light {
		t.Fatalf("svg 应使用独立琥珀色 FileImage，got=%+v", svgLook)
	}
	if FileLookFor("doc.pdf", false, false).Icon != FileType {
		t.Fatal("pdf 应命中 FileType")
	}

	// 5. 未知扩展名与无扩展名回落中性图标
	unknown := FileLookFor("README_CUSTOM", false, false)
	if unknown.Icon != FileText || unknown.Light != fileLookNeutral.Light {
		t.Fatalf("未知文件应回落中性 FileText，got=%+v", unknown)
	}
}

func TestFileLookForTestFilesAndFalsePositives(t *testing.T) {
	testCases := []string{
		"filterTodos.test.ts",
		"TodoPanel.spec.tsx",
		"utils.test.js",
		"view.spec.jsx",
		"chat_markdown_test.go",
		"test_router.py",
		"router_test.py",
		"parser_test.rs",
		"user_spec.rb",
		"OrderServiceTest.java",
		"AuthTests.swift",
	}
	for _, name := range testCases {
		got := FileLookFor(name, false, false)
		if got.Icon != FlaskConical || got.Light != fileLookTest.Light {
			t.Fatalf("%s 应命中测试烧瓶图标，got=%+v", name, got)
		}
	}

	// 非源码测试夹具与含 test 子串的普通文件名不得误判为测试文件。
	if FileLookFor("test_data.json", false, false).Icon != FileJson {
		t.Fatal("test_data.json 应保持 FileJson 而非测试图标")
	}
	if FileLookFor("test_notes.md", false, false).Icon != FileMarkdown {
		t.Fatal("test_notes.md 应保持 FileMarkdown 而非测试图标")
	}
	if FileLookFor("contest.ts", false, false).Icon != FileTypeScript {
		t.Fatal("contest.ts 不应误判为测试文件")
	}
	if FileLookFor("latest.java", false, false).Icon != FileCode {
		t.Fatal("latest.java 不应误判为测试文件")
	}
}

func TestFileLookColorContinuousDarkMix(t *testing.T) {
	jpg := FileLookFor("photo.png", false, false)
	if got := jpg.Color(0); got != jpg.Light {
		t.Fatalf("darkMix=0 应返回 Light 色：got=%v want=%v", got, jpg.Light)
	}
	if got := jpg.Color(1); got != jpg.Dark {
		t.Fatalf("darkMix=1 应返回 Dark 色：got=%v want=%v", got, jpg.Dark)
	}
	mid := jpg.Color(0.5)
	if mid == jpg.Light || mid == jpg.Dark {
		t.Fatalf("darkMix=0.5 应返回平滑插值色而非硬切端点：mid=%v", mid)
	}
}
