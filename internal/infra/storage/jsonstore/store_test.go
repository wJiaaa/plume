// store_test.go 覆盖 jsonstore.Store[T] 的默认回落、私有权限写入、边界单次升级自动回写、
// 幂等归一化、损坏文件留证隔离、高并发保序异步落盘及优雅排空关闭等核心不变量。
package jsonstore

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

type sampleConfig struct {
	Theme string         `json:"theme"`
	Limit int            `json:"limit"`
	Tags  []string       `json:"tags,omitempty"`
	Meta  map[string]int `json:"meta,omitempty"`
}

func defaultSampleConfig() sampleConfig {
	return sampleConfig{
		Theme: "light",
		Limit: 20,
		Tags:  []string{"default"},
	}
}

func normalizeSampleConfig(cfg *sampleConfig) {
	if strings.TrimSpace(cfg.Theme) == "" {
		cfg.Theme = "light"
	}
	if cfg.Limit < 1 {
		cfg.Limit = 1
	}
	if cfg.Limit > 100 {
		cfg.Limit = 100
	}
	if len(cfg.Tags) > 1 {
		slices.Sort(cfg.Tags)
		cfg.Tags = slices.Compact(cfg.Tags)
	}
}

func TestLoadMissingFallsBackToNormalizedDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "cfg.json")
	st := New(Options[sampleConfig]{
		Path: path,
		Default: func() sampleConfig {
			return sampleConfig{Theme: "", Limit: 999, Tags: []string{"b", "a", "b"}}
		},
		Normalize: normalizeSampleConfig,
	})

	res, err := st.LoadWithStatus()
	if err != nil {
		t.Fatalf("LoadWithStatus missing file err = %v", err)
	}
	if res.Existed || res.Upgraded || res.CorruptBackupPath != "" {
		t.Fatalf("unexpected status: %+v", res)
	}
	want := sampleConfig{Theme: "light", Limit: 100, Tags: []string{"a", "b"}}
	if !reflect.DeepEqual(res.Value, want) {
		t.Fatalf("Value = %+v, want %+v", res.Value, want)
	}
}

func TestSaveAndLoadPrivatePermissionsAndNormalize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-dir", "config.json")
	st := New(Options[sampleConfig]{
		Path:      path,
		Default:   defaultSampleConfig,
		Normalize: normalizeSampleConfig,
		Indent:    true,
	})

	err := st.Save(sampleConfig{
		Theme: "dark",
		Limit: 250,
		Tags:  []string{"z", "a", "z"},
	})
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("dir perm = %04o, want 0700", dirInfo.Mode().Perm())
		}
		fileInfo, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fileInfo.Mode().Perm() != 0o600 {
			t.Fatalf("file perm = %04o, want 0600", fileInfo.Mode().Perm())
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n  \"theme\": \"dark\"") || !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("Indent=true 输出格式不符合预期:\n%s", string(raw))
	}

	got, err := st.Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	want := sampleConfig{Theme: "dark", Limit: 100, Tags: []string{"a", "z"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load = %+v, want %+v", got, want)
	}
}

func TestUpgradeRawAutoWritesCleanFormatOnce(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "prefs.json")

	legacyJSON := `{"oldTheme":"midnight","limit":500,"tags":["x","a","x"]}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	st := New(Options[sampleConfig]{
		Path:      path,
		Default:   defaultSampleConfig,
		Normalize: normalizeSampleConfig,
		Indent:    true,
		UpgradeRaw: func(raw []byte, out *sampleConfig) (bool, error) {
			var overlay struct {
				OldTheme string `json:"oldTheme"`
			}
			if err := json.Unmarshal(raw, &overlay); err != nil {
				return false, err
			}
			if overlay.OldTheme == "" {
				return false, nil
			}
			out.Theme = overlay.OldTheme
			return true, nil
		},
	})
	defer func() { _ = st.Close(ctx) }()

	res, err := st.LoadWithStatus()
	if err != nil {
		t.Fatalf("LoadWithStatus upgrade failed: %v", err)
	}
	if !res.Existed || !res.Upgraded {
		t.Fatalf("expected Existed=true Upgraded=true, got %+v", res)
	}
	want := sampleConfig{Theme: "midnight", Limit: 100, Tags: []string{"a", "x"}}
	if !reflect.DeepEqual(res.Value, want) {
		t.Fatalf("upgraded value = %+v, want %+v", res.Value, want)
	}

	// 排空后台原子回写队列，验证磁盘已转为纯净新格式且再次加载不再触发升级。
	if err := st.Flush(ctx); err != nil {
		t.Fatalf("Flush after upgrade failed: %v", err)
	}
	diskRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskRaw), "oldTheme") {
		t.Fatalf("回写后的磁盘 JSON 不应保留旧字段:\n%s", string(diskRaw))
	}

	res2, err := st.LoadWithStatus()
	if err != nil {
		t.Fatalf("second LoadWithStatus failed: %v", err)
	}
	if !res2.Existed || res2.Upgraded {
		t.Fatalf("二次加载不应再次触发升级，got %+v", res2)
	}
	if !reflect.DeepEqual(res2.Value, want) {
		t.Fatalf("second load value = %+v, want %+v", res2.Value, want)
	}
}

func TestUpgradeRawEphemeralStoreDoesNotSpawnBackgroundQueue(t *testing.T) {
	dir := t.TempDir()
	upgradeFn := func(raw []byte, out *sampleConfig) (bool, error) {
		var overlay struct {
			OldTheme string `json:"oldTheme"`
		}
		if err := json.Unmarshal(raw, &overlay); err != nil || overlay.OldTheme == "" {
			return false, err
		}
		out.Theme = overlay.OldTheme
		return true, nil
	}

	runtime.GC()
	baseGoroutines := runtime.NumGoroutine()

	for i := 0; i < 24; i++ {
		p := filepath.Join(dir, "ephemeral.json")
		if err := os.WriteFile(p, []byte(`{"oldTheme":"nord","limit":15}`), 0o600); err != nil {
			t.Fatal(err)
		}
		// 模拟一次性 New(...).Load() 且不调用 Close 的真实调用形态。
		st := New(Options[sampleConfig]{
			Path:       p,
			Default:    defaultSampleConfig,
			Normalize:  normalizeSampleConfig,
			UpgradeRaw: upgradeFn,
		})
		res, err := st.LoadWithStatus()
		if err != nil || !res.Upgraded || res.Value.Theme != "nord" {
			t.Fatalf("iter %d LoadWithStatus = (%+v, %v)", i, res, err)
		}
		st.queueMu.Lock()
		hasQueue := st.queue != nil
		st.queueMu.Unlock()
		if hasQueue {
			t.Fatalf("iter %d: 未启动异步队列时 UpgradeRaw 回写严禁懒启动后台 SerialQueue 协程", i)
		}
		diskRaw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(diskRaw), "oldTheme") || !strings.Contains(string(diskRaw), `"theme":"nord"`) {
			t.Fatalf("iter %d: LoadWithStatus 返回前应已完成同步原子回写, got %s", i, string(diskRaw))
		}
	}

	runtime.GC()
	if leaked := runtime.NumGoroutine() - baseGoroutines; leaked > 2 {
		t.Fatalf("24 次临时 Store 升级加载疑似泄漏后台协程: before=%d after=%d", baseGoroutines, runtime.NumGoroutine())
	}
}

func TestUpgradeRawHeterogeneousLegacyJSON(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hetero.json")
	if err := os.WriteFile(path, []byte(`["beta","alpha"]`), 0o600); err != nil {
		t.Fatal(err)
	}

	st := New(Options[sampleConfig]{
		Path:      path,
		Default:   defaultSampleConfig,
		Normalize: normalizeSampleConfig,
		UpgradeRaw: func(raw []byte, out *sampleConfig) (bool, error) {
			var legacyTags []string
			if err := json.Unmarshal(raw, &legacyTags); err != nil {
				return false, err
			}
			out.Tags = legacyTags
			return true, nil
		},
	})
	defer func() { _ = st.Close(ctx) }()

	res, err := st.LoadWithStatus()
	if err != nil {
		t.Fatalf("heterogeneous upgrade failed: %v", err)
	}
	if !res.Upgraded || !reflect.DeepEqual(res.Value.Tags, []string{"alpha", "beta"}) {
		t.Fatalf("unexpected result: %+v", res)
	}
	if err := st.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestBackupCorruptIsolatesBadFileAndReturnsNormalizedDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.json")
	brokenPayload := []byte(`{"theme": "dark", broken`)
	if err := os.WriteFile(path, brokenPayload, 0o600); err != nil {
		t.Fatal(err)
	}

	st := New(Options[sampleConfig]{
		Path:          path,
		Default:       defaultSampleConfig,
		Normalize:     normalizeSampleConfig,
		BackupCorrupt: true,
	})

	res, err := st.LoadWithStatus()
	if !errors.Is(err, ErrCorruptData) {
		t.Fatalf("err = %v, want ErrCorruptData", err)
	}
	if !reflect.DeepEqual(res.Value, defaultSampleConfig()) {
		t.Fatalf("corrupt fallback value = %+v, want default", res.Value)
	}
	if res.CorruptBackupPath == "" || !strings.HasPrefix(res.CorruptBackupPath, path+".corrupt-") || !strings.HasSuffix(res.CorruptBackupPath, ".bak") {
		t.Fatalf("unexpected CorruptBackupPath = %q", res.CorruptBackupPath)
	}

	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("原损坏文件应被隔离移走，stat err=%v", statErr)
	}
	bakRaw, err := os.ReadFile(res.CorruptBackupPath)
	if err != nil {
		t.Fatalf("read corrupt backup failed: %v", err)
	}
	if string(bakRaw) != string(brokenPayload) {
		t.Fatalf("corrupt backup payload mismatch: got %q", string(bakRaw))
	}

	// 空文件同样应视为损坏并隔离，而非悄悄忽略。
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	resEmpty, err := st.LoadWithStatus()
	if !errors.Is(err, ErrCorruptData) || resEmpty.CorruptBackupPath == "" {
		t.Fatalf("empty file expected ErrCorruptData with backup, got res=%+v err=%v", resEmpty, err)
	}
}

func TestSubmitSavePreservesOrderIsolatesMutationsAndFlushesOnClose(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ordered.json")

	var asyncErrs []error
	var errMu sync.Mutex

	st := New(Options[sampleConfig]{
		Path:      path,
		Default:   defaultSampleConfig,
		Normalize: normalizeSampleConfig,
		OnAsyncError: func(err error) {
			errMu.Lock()
			asyncErrs = append(asyncErrs, err)
			errMu.Unlock()
		},
	})

	// 连续提交 50 个版本，每次提交后立即原地篡改 slice/map，验证快照零竞态且最终磁盘恒为最后一次快照。
	const total = 50
	sharedTags := []string{"init"}
	sharedMeta := map[string]int{"ver": 0}
	for i := 1; i <= total; i++ {
		sharedTags[0] = "tag"
		sharedMeta["ver"] = i
		ok := st.SubmitSave(sampleConfig{
			Theme: "dark",
			Limit: i,
			Tags:  sharedTags,
			Meta:  sharedMeta,
		})
		if !ok {
			t.Fatalf("SubmitSave(%d) returned false", i)
		}
		sharedTags[0] = "mutated-after-submit"
		sharedMeta["ver"] = -1
	}

	if err := st.Flush(ctx); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	got, err := st.Load()
	if err != nil {
		t.Fatalf("Load after Flush failed: %v", err)
	}
	if got.Limit != total || got.Meta["ver"] != total || len(got.Tags) != 1 || got.Tags[0] != "tag" {
		t.Fatalf("磁盘最终快照失序或被调用方后续修改污染: %+v", got)
	}

	// 再提交一个终态并直接 Close，验证 Close 排空后落盘且拒绝后续提交。
	if !st.SubmitSave(sampleConfig{Theme: "final", Limit: 88, Tags: []string{"done"}}) {
		t.Fatal("final SubmitSave should succeed before Close")
	}
	if err := st.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := st.Close(ctx); err != nil {
		t.Fatalf("second Close should be idempotent: %v", err)
	}
	if st.SubmitSave(sampleConfig{Theme: "after-close", Limit: 1}) {
		t.Fatal("SubmitSave after Close must return false")
	}

	finalVal, err := st.Load()
	if err != nil {
		t.Fatalf("Load after Close failed: %v", err)
	}
	if finalVal.Theme != "final" || finalVal.Limit != 88 {
		t.Fatalf("Close 未排空最后一次提交: %+v", finalVal)
	}

	errMu.Lock()
	defer errMu.Unlock()
	if len(asyncErrs) > 0 {
		t.Fatalf("unexpected async errors: %v", asyncErrs)
	}
}

func TestConcurrentSubmitSaveAndLoadRaceFree(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "race.json")
	st := New(Options[sampleConfig]{
		Path:      path,
		Default:   defaultSampleConfig,
		Normalize: normalizeSampleConfig,
	})

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 1; i <= 15; i++ {
				st.SubmitSave(sampleConfig{
					Theme: "dark",
					Limit: (id*10 + i) % 100,
					Tags:  []string{"race"},
				})
				if i%3 == 0 {
					_, _ = st.Load()
				}
			}
		}(g)
	}
	wg.Wait()

	if err := st.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	val, err := st.Load()
	if err != nil {
		t.Fatalf("final Load after concurrent writes failed: %v", err)
	}
	if val.Theme != "dark" {
		t.Fatalf("final value unexpected: %+v", val)
	}
}

func TestAsyncErrorCallbackAndCanceledContext(t *testing.T) {
	type floatDoc struct {
		V float64 `json:"v"`
	}
	errCh := make(chan error, 1)
	st := New(Options[floatDoc]{
		Path: filepath.Join(t.TempDir(), "nan.json"),
		OnAsyncError: func(err error) {
			errCh <- err
		},
	})
	defer func() { _ = st.Close(context.Background()) }()

	if st.SubmitSave(floatDoc{V: math.NaN()}) {
		t.Fatal("encoding NaN should fail and return false")
	}
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected non-nil marshal error")
		}
	default:
		t.Fatal("OnAsyncError was not called for marshal failure")
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := st.Flush(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("Flush(canceled) = %v, want context.Canceled", err)
	}
}
