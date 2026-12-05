package updater

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/state"
)

type fakeRelease struct {
	version string
	notes   string

	startedCh chan struct{}
	finishCh  chan struct{}
	attempts  atomic.Int32
}

func (f *fakeRelease) Version() string { return f.version }
func (f *fakeRelease) Notes() string   { return f.notes }
func (f *fakeRelease) Install(ctx context.Context, progress func(downloaded, total int64)) error {
	attempt := f.attempts.Add(1)
	progress(50, 100)
	if attempt == 1 {
		select {
		case f.startedCh <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	progress(100, 100)
	select {
	case f.finishCh <- struct{}{}:
	default:
	}
	return nil
}

func TestPauseAndResumePendingUpdatePreservesProgressWithoutError(t *testing.T) {
	var mu sync.Mutex
	app := &state.App{}
	app.Update = func(fn func()) {
		mu.Lock()
		defer mu.Unlock()
		fn()
	}
	rel := &fakeRelease{
		version:   "1.2.0",
		notes:     "## 中文\n- 修复问题\n\n## English\n- Fixed issues",
		startedCh: make(chan struct{}, 1),
		finishCh:  make(chan struct{}, 1),
	}
	app.Upd = state.UpdateState{
		Status:  state.UpdateAvailable,
		Version: rel.version,
		Notes:   rel.notes,
		Release: rel,
	}

	InstallPendingUpdate(app)
	select {
	case <-rel.startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("等待首次下载启动超时")
	}

	// 暂停下载：应保留 50/100 进度并切换至 UpdatePaused，且不记录错误。
	mu.Lock()
	PausePendingUpdate(app)
	mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		st, errTxt, dl, tot := app.Upd.Status, app.Upd.ErrText, app.Upd.Downloaded, app.Upd.Total
		hasInd := HasUpdateIndicator(app)
		cancelCleared := app.Upd.Cancel == nil
		mu.Unlock()
		if st == state.UpdatePaused && cancelCleared {
			if errTxt != "" || dl != 50 || tot != 100 || !hasInd {
				t.Fatalf("暂停态不符合预期：status=%v err=%q progress=%d/%d indicator=%v", st, errTxt, dl, tot, hasInd)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待暂停结算超时：status=%v cancelCleared=%v", st, cancelCleared)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 继续下载：应顺利完成并到达 UpdateReady。
	mu.Lock()
	ResumePendingUpdate(app)
	mu.Unlock()
	select {
	case <-rel.finishCh:
	case <-time.After(2 * time.Second):
		t.Fatal("等待继续下载完成超时")
	}

	deadline = time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		st, dl, tot := app.Upd.Status, app.Upd.Downloaded, app.Upd.Total
		mu.Unlock()
		if st == state.UpdateReady && dl == 100 && tot == 100 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 UpdateReady 超时：status=%v progress=%d/%d", st, dl, tot)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSelectLocalizedNotes(t *testing.T) {
	bilingual := "## 中文\n- 支持 OS 沙箱\n- 支持真实图标\n\n## English\n- Added OS sandbox\n- Added real icons\n"
	zh := SelectLocalizedNotes(bilingual, "zh-Hans")
	if !strings.Contains(zh, "支持 OS 沙箱") || strings.Contains(zh, "Added OS sandbox") {
		t.Fatalf("中文界面应仅截选中文更新日志：%q", zh)
	}
	en := SelectLocalizedNotes(bilingual, "en")
	if !strings.Contains(en, "Added OS sandbox") || strings.Contains(en, "支持 OS 沙箱") {
		t.Fatalf("英文界面应仅截选英文更新日志：%q", en)
	}
	plain := "- Single language release note"
	if got := SelectLocalizedNotes(plain, "zh-Hans"); got != plain {
		t.Fatalf("无多语分段时应原样回退全文：%q", got)
	}
}
