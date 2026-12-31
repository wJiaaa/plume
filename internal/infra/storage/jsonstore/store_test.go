// store_test.go 覆盖 jsonstore.Store[T] 的默认回落、私有权限写入、幂等归一化、损坏文件留证隔离与并发同步读写等核心不变量。
package jsonstore

import (
	"errors"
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
	if res.Existed || res.CorruptBackupPath != "" {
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

func TestConcurrentSaveAndLoadRaceFree(t *testing.T) {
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
				if err := st.Save(sampleConfig{
					Theme: "dark",
					Limit: (id*10 + i) % 100,
					Tags:  []string{"race"},
				}); err != nil {
					t.Errorf("Save failed: %v", err)
					return
				}
				if i%3 == 0 {
					_, _ = st.Load()
				}
			}
		}(g)
	}
	wg.Wait()

	val, err := st.Load()
	if err != nil {
		t.Fatalf("final Load after concurrent writes failed: %v", err)
	}
	if val.Theme != "dark" {
		t.Fatalf("final value unexpected: %+v", val)
	}
}
