package background

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func makeTinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetNRGBA(x, y, color.NRGBA{R: 120, G: 150, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode tiny png: %v", err)
	}
	return buf.Bytes()
}

func TestIsValidFileName(t *testing.T) {
	valid := []string{
		"chat-1700000000.png",
		"chat-1700000000-1.jpg",
		"chat-1-2-3.jpeg",
		"chat-42.gif",
		"chat-99-0.webp",
	}
	for _, name := range valid {
		if !IsValidFileName(name) {
			t.Errorf("expected valid filename %q", name)
		}
	}
	invalid := []string{
		"",
		"../chat-1.png",
		"sub/chat-1.png",
		"chat-1.svg",
		"chat-.png",
		"other-1.png",
		"chat-1.PNG",
	}
	for _, name := range invalid {
		if IsValidFileName(name) {
			t.Errorf("expected invalid filename %q", name)
		}
	}
}

func TestSaveGlobalImageLimitsAndPruneOrphans(t *testing.T) {
	dir := t.TempDir()
	pngBytes := makeTinyPNG(t)

	// 超出 20 MiB 上限必须拒绝
	oversize := make([]byte, MaxGlobalFileBytes+1)
	copy(oversize, pngBytes)
	if _, err := SaveGlobalImage(dir, oversize); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got %v", err)
	}

	// 非图片内容必须拒绝
	if _, err := SaveGlobalImage(dir, []byte("plain text not image")); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat, got %v", err)
	}

	first, err := SaveGlobalImage(dir, pngBytes)
	if err != nil {
		t.Fatalf("save first failed: %v", err)
	}
	second, err := SaveGlobalImage(dir, pngBytes)
	if err != nil {
		t.Fatalf("save second failed: %v", err)
	}
	if first == second || !IsValidFileName(first) || !IsValidFileName(second) {
		t.Fatalf("unexpected names: %q, %q", first, second)
	}
	// 非背景格式文件不应被误删
	stray := filepath.Join(Dir(dir), "README.txt")
	if err := os.WriteFile(stray, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write stray: %v", err)
	}

	removed, err := PruneOrphans(dir, second)
	if err != nil {
		t.Fatalf("prune orphans failed: %v", err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 orphan removed, got %d", removed)
	}
	if _, err := os.Stat(filepath.Join(Dir(dir), first)); !os.IsNotExist(err) {
		t.Fatalf("expected orphan %s removed", first)
	}
	if _, err := os.Stat(filepath.Join(Dir(dir), second)); err != nil {
		t.Fatalf("expected kept file %s to remain: %v", second, err)
	}
	if _, err := os.Stat(stray); err != nil {
		t.Fatalf("expected non-matching stray file untouched: %v", err)
	}
}

func TestSkinBackgroundValidationAndPriority(t *testing.T) {
	pngBytes := makeTinyPNG(t)
	validURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	// 合法皮肤背景槽应归一化默认强度 0.24 与默认 cover/none
	bg, err := ValidateSkinBackground(&SkinBackground{DataURL: validURL})
	if err != nil {
		t.Fatalf("validate skin bg failed: %v", err)
	}
	if bg.Fit != FitCover || bg.Effect != EffectNone || bg.Strength != DefaultStrength {
		t.Fatalf("unexpected defaults: %+v", bg)
	}

	// 超出 5 MiB DataURL 必须拒绝
	tooBig := make([]byte, MaxSkinImageBytes+16)
	copy(tooBig, pngBytes)
	bigURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(tooBig)
	if _, err := ValidateSkinBackground(&SkinBackground{DataURL: bigURL}); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge for >5MiB skin dataUrl, got %v", err)
	}

	// 非法强度越界必须拒绝
	if _, err := ValidateSkinBackground(&SkinBackground{DataURL: validURL, Strength: 0.9}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for strength 0.9, got %v", err)
	}

	// 优先级测试：皮肤背景优先于全局背景，且互不覆盖
	dir := t.TempDir()
	globalName, err := SaveGlobalImage(dir, pngBytes)
	if err != nil {
		t.Fatalf("save global: %v", err)
	}
	globalCfg := &GlobalConfig{
		File:      globalName,
		Fit:       FitTile,
		Strength:  0.38,
		Effect:    EffectGrid,
		OnNewChat: true,
		InChat:    true,
	}
	off := false
	skinSlot := &SkinBackground{
		DataURL:   validURL,
		Fit:       FitCover,
		Strength:  0.16,
		Effect:    EffectHaze,
		OnNewChat: nil, // 默认开启
		InChat:    &off,
	}

	// 新对话：皮肤优先
	effNew, ok := ResolveEffective(dir, "custom-1", skinSlot, globalCfg, ScopeNewChat)
	if !ok || !effNew.FromSkin || effNew.Effect != EffectHaze || effNew.Strength != 0.16 {
		t.Fatalf("expected skin bg on new_chat, got ok=%v eff=%+v", ok, effNew)
	}
	// 对话中：皮肤显式关闭 inChat，不应回退覆盖（独立槽位优先，皮肤接管背景槽）
	if _, ok := ResolveEffective(dir, "custom-1", skinSlot, globalCfg, ScopeInChat); ok {
		t.Fatal("expected skin slot inChat=false to suppress background rather than leaking global slot")
	}
	// 撤下皮肤后，全局槽位原样恢复
	effGlobal, ok := ResolveEffective(dir, "", nil, globalCfg, ScopeInChat)
	if !ok || effGlobal.FromSkin || effGlobal.Effect != EffectGrid || effGlobal.Fit != FitTile {
		t.Fatalf("expected global bg restored after removing skin, got ok=%v eff=%+v", ok, effGlobal)
	}
}
