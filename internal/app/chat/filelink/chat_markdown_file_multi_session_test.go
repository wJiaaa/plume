package filelink

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
)

func waitResolveFileRefFor(t *testing.T, a *state.App, cwd, sessionID, raw string) state.WorkspaceFileRef {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(3 * time.Second)
	for {
		ref := ResolveWorkspaceFileRefFor(a, cwd, sessionID, raw, ui.Services{})
		if ref.Ok {
			return ref
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("等待工作区索引命中超时：cwd=%q session=%q raw=%q", cwd, sessionID, raw)
		}
	}
}

func TestMultiSessionFileRefResolutionZeroCacheEviction(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	extraB := t.TempDir()

	fileA := filepath.Join(dirA, "shared.go")
	fileB := filepath.Join(dirB, "shared.go")
	extraFileB := filepath.Join(extraB, "extra_b.go")
	for path, content := range map[string]string{
		fileA:      "package a\n",
		fileB:      "package b\n",
		extraFileB: "package extrab\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	app := &state.App{
		CurrentID: "sess-A",
		Projects: []project.Project{
			{ID: "proj-A", Name: "A", Path: dirA},
			{ID: "proj-B", Name: "B", Path: dirB, Folders: []string{dirB, extraB}},
		},
		Sessions: []session.Summary{
			{ID: "sess-A", ProjectID: "proj-A", CWD: dirA},
			{ID: "sess-B", ProjectID: "proj-B", CWD: dirB},
		},
		Views: map[string]*state.SessionView{
			"sess-A": {
				Id:           "sess-A",
				TouchedFiles: map[string]bool{fileA: true},
			},
			"sess-B": {
				Id:           "sess-B",
				TouchedFiles: map[string]bool{fileB: true, filepath.Join(dirB, "second.go"): true},
			},
		},
	}

	refA := waitResolveFileRefFor(t, app, dirA, "sess-A", "shared.go:10")
	refB := waitResolveFileRefFor(t, app, dirB, "sess-B", "shared.go:20")
	if refA.AbsPath != fileA || refA.Line != 10 {
		t.Fatalf("sess-A 解析结果异常：%+v", refA)
	}
	if refB.AbsPath != fileB || refB.Line != 20 {
		t.Fatalf("sess-B 解析结果异常：%+v", refB)
	}

	// 同帧交替查询两会话 50 轮，缓存槽位必须稳定为 2 且零驱逐。
	for i := 0; i < 50; i++ {
		aHit := ResolveWorkspaceFileRefFor(app, dirA, "sess-A", "shared.go:10", ui.Services{})
		bHit := ResolveWorkspaceFileRefFor(app, dirB, "sess-B", "shared.go:20", ui.Services{})
		if !aHit.Ok || aHit.AbsPath != fileA || aHit.Line != 10 {
			t.Fatalf("第 %d 轮 sess-A 命中串位：%+v", i, aHit)
		}
		if !bHit.Ok || bHit.AbsPath != fileB || bHit.Line != 20 {
			t.Fatalf("第 %d 轮 sess-B 命中串位：%+v", i, bHit)
		}
	}
	if app.Composer.FileRefCache.SlotCount() != 2 {
		t.Fatalf("双会话应各自保有独立槽位，got=%d", app.Composer.FileRefCache.SlotCount())
	}
	if app.Composer.FileRefCache.SlotEvictions() != 0 {
		t.Fatalf("双会话交替解析不应产生缓存驱逐，evictions=%d", app.Composer.FileRefCache.SlotEvictions())
	}

	// 两会话 TouchedFiles 数量不同时，修订号必须区分。
	revA := WorkspaceResolveRevisionFor(app, "sess-A")
	revB := WorkspaceResolveRevisionFor(app, "sess-B")
	if revA == revB {
		t.Fatalf("不同会话 TouchedFiles 数量对应的修订号应不同：revA=%d revB=%d", revA, revB)
	}

	// ParseWorkspaceFileRefForSession 应按目标会话所属项目识别额外源目录（即便 CurrentID 停在 sess-A）。
	parsedB := ParseWorkspaceFileRefForSession(app, nil, dirB, "sess-B", "file://"+EscapeFileURLPath(extraFileB), false)
	if !parsedB.Ok || parsedB.External || parsedB.AbsPath != extraFileB {
		t.Fatalf("sess-B 应识别项目 B 额外源目录内的 file:// 链接：%+v", parsedB)
	}
	parsedA := ParseWorkspaceFileRefForSession(app, nil, dirA, "sess-A", "file://"+EscapeFileURLPath(extraFileB), false)
	if parsedA.Ok {
		t.Fatalf("sess-A 不应越界访问项目 B 额外源目录内的 file:// 链接：%+v", parsedA)
	}

	// 仅失效 dirA 槽位不应驱逐 dirB 槽位。
	InvalidateFileExistCacheForCWD(app, nil, dirA)
	if got := app.Composer.FileRefCache.SlotEntries(dirA, "sess-A"); got != 0 {
		t.Fatalf("dirA 槽位应被清空，got=%d", got)
	}
	if got := app.Composer.FileRefCache.SlotEntries(dirB, "sess-B"); got == 0 {
		t.Fatal("失效 dirA 不应清空 dirB 槽位")
	}
}
