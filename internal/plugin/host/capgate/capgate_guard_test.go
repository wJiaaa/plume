// capgate_guard_test.go 覆盖 capgate.ContextError 与 capgate.RejectSymlinkNode 的契约测试。
package capgate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestContextErrorContract(t *testing.T) {
	if err := ContextError(nil); err != nil {
		t.Fatalf("ContextError(nil) = %v, want nil", err)
	}
	if err := ContextError(context.Background()); err != nil {
		t.Fatalf("ContextError(Background) = %v, want nil", err)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	pe := assertPluginCode(t, ContextError(cancelCtx), pluginapi.CodeCancelled)
	if pe.Message != "capability call cancelled" {
		t.Fatalf("cancelled message = %q, want %q", pe.Message, "capability call cancelled")
	}

	causeCtx, cancelCause := context.WithCancelCause(context.Background())
	cancelCause(errors.New("custom abort"))
	pe = assertPluginCode(t, ContextError(causeCtx), pluginapi.CodeCancelled)
	if pe.Message != "capability call cancelled" {
		t.Fatalf("cancel-cause message = %q, want %q", pe.Message, "capability call cancelled")
	}

	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	pe = assertPluginCode(t, ContextError(deadlineCtx), pluginapi.CodeDeadlineExceeded)
	if pe.Message != "capability call deadline exceeded" {
		t.Fatalf("deadline message = %q, want %q", pe.Message, "capability call deadline exceeded")
	}

	deadlineCauseCtx, cancelDeadlineCause := context.WithDeadlineCause(
		context.Background(),
		time.Now().Add(-time.Second),
		errors.New("custom timeout"),
	)
	defer cancelDeadlineCause()
	pe = assertPluginCode(t, ContextError(deadlineCauseCtx), pluginapi.CodeDeadlineExceeded)
	if pe.Message != "capability call deadline exceeded" {
		t.Fatalf("deadline-cause message = %q, want %q", pe.Message, "capability call deadline exceeded")
	}
}

func TestRejectSymlinkNodeContract(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "dir")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	regFile := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(regFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 不存在的节点、普通文件与普通目录均放行。
	for _, p := range []string{filepath.Join(tmp, "not-exist.txt"), regFile, dir} {
		if err := RejectSymlinkNode(p); err != nil {
			t.Fatalf("RejectSymlinkNode(%q) = %v, want nil", p, err)
		}
	}

	// 文件软链、目录软链与断裂软链均返回 CodePermissionDenied。
	fileLink := filepath.Join(tmp, "file.lnk")
	dirLink := filepath.Join(tmp, "dir.lnk")
	danglingLink := filepath.Join(tmp, "dangling.lnk")
	if err := os.Symlink(regFile, fileLink); err != nil {
		t.Skip("symlink unavailable")
	}
	if err := os.Symlink(dir, dirLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(tmp, "missing-target"), danglingLink); err != nil {
		t.Fatal(err)
	}

	for _, lnk := range []string{fileLink, dirLink, danglingLink} {
		pe := assertPluginCode(t, RejectSymlinkNode(lnk), pluginapi.CodePermissionDenied)
		if pe.Message != "refusing symlink target" {
			t.Fatalf("RejectSymlinkNode(%q) msg = %q, want %q", lnk, pe.Message, "refusing symlink target")
		}
	}

	// 契约核对：RejectSymlinkNode 仅检验单节点本身、不遍历祖先目录。
	if err := RejectSymlinkNode(filepath.Join(dirLink, "plain.txt")); err != nil {
		t.Fatalf("RejectSymlinkNode on regular file beneath symlink dir = %v, want nil", err)
	}

	// 非 ErrNotExist 的 Lstat 错误（以普通文件作为父目录触发 ENOTDIR 或非法 NUL 字节）映射为 CodeHandlerError。
	invalidStatPath := filepath.Join(tmp, "bad\x00name")
	pe := assertPluginCode(t, RejectSymlinkNode(invalidStatPath), pluginapi.CodeHandlerError)
	if !strings.HasPrefix(pe.Message, "stat path failed: ") {
		t.Fatalf("RejectSymlinkNode(%q) msg = %q, want prefix %q", invalidStatPath, pe.Message, "stat path failed: ")
	}
}
