// file_look_test.go 覆盖文件名/复合后缀/扩展名匹配与连续 DarkMix 插值规则。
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

	// 2. 完整文件名优先于扩展名
	pkgJSON := FileLookFor("/repo/package.json", false, false)
	plainJSON := FileLookFor("/repo/data.json", false, false)
	if pkgJSON.Icon != Braces || plainJSON.Icon != FileJson {
		t.Fatalf("package.json 应优先命中 Braces 而非普通 FileJson")
	}
	if FileLookFor("Dockerfile", false, false).Icon != FileCode {
		t.Fatal("Dockerfile 应命中 FileCode")
	}
	if FileLookFor(".gitignore", false, false).Icon != GitBranch {
		t.Fatal(".gitignore 应命中 GitBranch")
	}
	if FileLookFor(".env", false, false).Icon != FileLock {
		t.Fatal(".env 应命中 FileLock")
	}

	// 3. 复合后缀匹配
	dts := FileLookFor("types.d.ts", false, false)
	ts := FileLookFor("app.ts", false, false)
	if dts.Icon != FileCode || dts.Light == ts.Light {
		t.Fatalf(".d.ts 应使用独立浅蓝配色，got=%+v ts=%+v", dts.Light, ts.Light)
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
