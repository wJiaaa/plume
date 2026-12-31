package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/app/state/kit/browserdata"
)

func TestSettingsStoreSavesNormalizedValues(t *testing.T) {
	dataDir := t.TempDir()
	store := NewBrowserSettingsStore(dataDir)
	var notified []browserdata.BrowserSettings
	store.SetOnChange(func(st browserdata.BrowserSettings) { notified = append(notified, st) })

	if _, err := store.Update(func(st *browserdata.BrowserSettings) { st.DefaultZoom = 9 }); err != nil {
		t.Fatal(err)
	}
	if got := NewBrowserSettingsStore(dataDir).Get().DefaultZoom; got != 2 || len(notified) != 1 || notified[0].DefaultZoom != 2 {
		t.Fatalf("应按上限落盘并通知一次，got %v 通知 %d 次", got, len(notified))
	}

	refuse := errors.New("refuse")
	if _, err := store.UpdateChecked(func(st *browserdata.BrowserSettings) error { st.DefaultZoom = 1; return refuse }); !errors.Is(err, refuse) {
		t.Fatalf("校验不通过应报错，got %v", err)
	}
	if store.Get().DefaultZoom != 2 || NewBrowserSettingsStore(dataDir).Get().DefaultZoom != 2 || len(notified) != 1 {
		t.Fatal("校验不通过时内存、磁盘和通知都不应变")
	}
}

func TestSettingsStoreSetsAsideBrokenFile(t *testing.T) {
	dataDir := t.TempDir()
	path := BrowserSettingsFilePath(dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewBrowserSettingsStore(dataDir)
	if store.LoadErr() == nil || store.ConsumeLoadErrNotice() == nil || store.ConsumeLoadErrNotice() != nil {
		t.Fatal("读坏应记下来，并且只提示一次")
	}
	if kept, _ := filepath.Glob(path + ".corrupt-*.bak"); len(kept) != 1 {
		t.Fatalf("坏文件应留底，got %v", kept)
	}
	if _, err := store.Update(nil); err != nil || store.LoadErr() != nil {
		t.Fatalf("保存成功后应清掉错误，got %v %v", err, store.LoadErr())
	}
}

func TestStartPageAssetsStayInTheirFolder(t *testing.T) {
	store := NewBrowserSettingsStore(t.TempDir())
	png := []byte("\x89PNG\r\n\x1a\n0000")
	name, err := store.SaveStartPageAsset("bg", ".png", png)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.ReadStartPageAsset("bg", name); err != nil || string(got) != string(png) {
		t.Fatalf("刚存的图片应能读回，got %q %v", got, err)
	}
	for _, bad := range []string{"../browser.json", "/etc/hosts", ""} {
		if _, err := store.ReadStartPageAsset("bg", bad); err == nil {
			t.Errorf("%q 跑到目录外，应拒绝", bad)
		}
	}
}
