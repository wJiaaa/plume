// image_blob_test.go 验证图片 Diff 字节读取（增删改/4MiB 上限/软链拒绝）与 $HOME/dotfiles 风险仓检测。
package gitutil

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func makeSolidPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func runGitTestCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func TestIsDiffImagePath(t *testing.T) {
	for _, p := range []string{"a.png", "dir/B.JPG", "x.jpeg", "icon.WEBP", "anim.gif", "pic.bmp", "fav.ico"} {
		if !IsDiffImagePath(p) {
			t.Fatalf("expected %q to be image path", p)
		}
	}
	for _, p := range []string{"a.go", "doc.pdf", "vec.svg", "bin.dat", ""} {
		if IsDiffImagePath(p) {
			t.Fatalf("expected %q NOT to be raster image diff path", p)
		}
	}
}

func TestLoadChangeImageDiff_ModifyAddDeleteAndLimit(t *testing.T) {
	repo := t.TempDir()
	runGitTestCmd(t, repo, "init", "-b", "main")
	runGitTestCmd(t, repo, "config", "user.name", "Test")
	runGitTestCmd(t, repo, "config", "user.email", "test@example.com")

	redPNG := makeSolidPNG(t, color.RGBA{R: 220, A: 255})
	bluePNG := makeSolidPNG(t, color.RGBA{B: 220, A: 255})

	// 初始提交两张图：logo.png 和 del.png
	if err := os.WriteFile(filepath.Join(repo, "logo.png"), redPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "del.png"), redPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repo, "add", ".")
	runGitTestCmd(t, repo, "commit", "-m", "init images")

	// 1. 修改 logo.png（工作区），新增 new.png（未跟踪），删除 del.png
	if err := os.WriteFile(filepath.Join(repo, "logo.png"), bluePNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new.png"), bluePNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "del.png")); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	modDetail, err := LoadFileDiffDetail(ctx, repo, FileChange{Path: "logo.png", WorkTree: 'M', Unstaged: true}, false)
	if err != nil {
		t.Fatalf("LoadFileDiffDetail modified png failed: %v", err)
	}
	if !modDetail.IsImage || modDetail.ImageData == nil {
		t.Fatalf("expected IsImage=true, got %+v", modDetail)
	}
	if !bytes.Equal(modDetail.ImageData.OldBytes, redPNG) || !bytes.Equal(modDetail.ImageData.NewBytes, bluePNG) {
		t.Fatalf("modified png old/new bytes mismatch")
	}

	addDetail, err := LoadFileDiffDetail(ctx, repo, FileChange{Path: "new.png", Index: '?', WorkTree: '?', Untracked: true, Unstaged: true}, false)
	if err != nil {
		t.Fatalf("LoadFileDiffDetail untracked png failed: %v", err)
	}
	if !addDetail.IsImage || addDetail.ImageData == nil || addDetail.ImageData.OldExists || !bytes.Equal(addDetail.ImageData.NewBytes, bluePNG) {
		t.Fatalf("untracked png diff mismatch: %+v", addDetail.ImageData)
	}

	delDetail, err := LoadFileDiffDetail(ctx, repo, FileChange{Path: "del.png", WorkTree: 'D', Unstaged: true}, false)
	if err != nil {
		t.Fatalf("LoadFileDiffDetail deleted png failed: %v", err)
	}
	if !delDetail.IsImage || delDetail.ImageData == nil || delDetail.ImageData.NewExists || !bytes.Equal(delDetail.ImageData.OldBytes, redPNG) {
		t.Fatalf("deleted png diff mismatch: %+v", delDetail.ImageData)
	}

	// 2. 超过 4MiB 上限标记 NewTooLarge 且不把超限字节读入内存
	bigPath := filepath.Join(repo, "huge.png")
	if err := os.WriteFile(bigPath, make([]byte, MaxDiffImageBytes+16), 0o600); err != nil {
		t.Fatal(err)
	}
	bigImg, err := LoadChangeImageDiff(ctx, repo, FileChange{Path: "huge.png", Untracked: true, Unstaged: true}, false)
	if err != nil {
		t.Fatalf("LoadChangeImageDiff huge png failed: %v", err)
	}
	if !bigImg.NewTooLarge || len(bigImg.NewBytes) != 0 || bigImg.NewSize != MaxDiffImageBytes+16 {
		t.Fatalf("expected huge png capped cleanly, got %+v", bigImg)
	}

	// 3. 历史提交图片 Diff
	runGitTestCmd(t, repo, "add", "logo.png")
	runGitTestCmd(t, repo, "commit", "-m", "update logo")
	commits, err := Log(ctx, repo, 5)
	if err != nil || len(commits) == 0 {
		t.Fatalf("Log failed: %v", err)
	}
	cFiles, err := CommitFiles(ctx, repo, commits[0].SHA)
	if err != nil || len(cFiles) == 0 {
		t.Fatalf("CommitFiles failed: %v", err)
	}
	histDetail, err := CommitFileDiffDetail(ctx, repo, commits[0].SHA, cFiles[0])
	if err != nil {
		t.Fatalf("CommitFileDiffDetail failed: %v", err)
	}
	if !histDetail.IsImage || histDetail.ImageData == nil || !bytes.Equal(histDetail.ImageData.OldBytes, redPNG) || !bytes.Equal(histDetail.ImageData.NewBytes, bluePNG) {
		t.Fatalf("commit image diff mismatch: %+v", histDetail)
	}
}

func TestDetectRiskyRepoWithHome(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "homeuser")
	normal := filepath.Join(home, "work", "plume")
	dotfiles := filepath.Join(home, ".dotfiles")
	dotfiles2 := filepath.Join(home, "dotfiles")
	for _, dir := range []string{normal, dotfiles, dotfiles2} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if got := detectRiskyRepoWithHome(home, home); got != RiskyRepoHome {
		t.Fatalf("home itself should be RiskyRepoHome, got=%q", got)
	}
	if got := detectRiskyRepoWithHome(base, home); got != RiskyRepoHome {
		t.Fatalf("ancestor of home should be RiskyRepoHome, got=%q", got)
	}
	if got := detectRiskyRepoWithHome(dotfiles, home); got != RiskyRepoDotfiles {
		t.Fatalf("~/.dotfiles should be RiskyRepoDotfiles, got=%q", got)
	}
	if got := detectRiskyRepoWithHome(dotfiles2, home); got != RiskyRepoDotfiles {
		t.Fatalf("~/dotfiles should be RiskyRepoDotfiles, got=%q", got)
	}
	if got := detectRiskyRepoWithHome(normal, home); got != RiskyRepoNone {
		t.Fatalf("normal repo should be RiskyRepoNone, got=%q", got)
	}

	if runtime.GOOS != "windows" {
		linkHome := filepath.Join(base, "home-link")
		if err := os.Symlink(home, linkHome); err == nil {
			if got := detectRiskyRepoWithHome(linkHome, home); got != RiskyRepoHome {
				t.Fatalf("symlink to home should be RiskyRepoHome, got=%q", got)
			}
		}
	}
}
