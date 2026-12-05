// store_io.go 实现交互网页快照存储的 0600 原子写盘、启动恢复（含 plume.state 紧凑规范化）与深拷贝辅助。
package preview

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func (s *Store) sessionFilePath(sid string) string {
	if s.dir == "" || sid == "" {
		return ""
	}
	safe := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(sid)
	return filepath.Join(s.dir, safe+".json")
}

func (s *Store) persistSessionLocked(sid string) error {
	path := s.sessionFilePath(sid)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	ids := s.bySess[sid]
	payload := persistedSessionFile{
		SessionID: sid,
		Snapshots: make([]*Snapshot, 0, len(ids)),
	}
	for _, id := range ids {
		if snap := s.byID[id]; snap != nil {
			payload.Snapshots = append(payload.Snapshots, cloneSnapshot(snap))
		}
	}
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".preview-sess-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (s *Store) loadAllFromDisk() {
	if s.dir == "" {
		return
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.dir, ent.Name()))
		if err != nil {
			continue
		}
		var file persistedSessionFile
		if json.Unmarshal(raw, &file) != nil {
			continue
		}
		for _, snap := range file.Snapshots {
			if snap == nil || snap.ID == "" {
				continue
			}
			if norm, vErr := ValidateStateJSON(snap.State); vErr == nil {
				snap.State = norm
			}
			cp := cloneSnapshot(snap)
			s.byID[cp.ID] = cp
			s.bySess[cp.SessionID] = append(s.bySess[cp.SessionID], cp.ID)
		}
	}
}

func cloneSnapshot(src *Snapshot) *Snapshot {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.Files) > 0 {
		cp.Files = make(map[string]string, len(src.Files))
		for k, v := range src.Files {
			cp.Files[k] = v
		}
	}
	if len(src.AllowedRoots) > 0 {
		cp.AllowedRoots = append([]string(nil), src.AllowedRoots...)
	}
	if len(src.LastCheckErrors) > 0 {
		cp.LastCheckErrors = append([]string(nil), src.LastCheckErrors...)
	}
	if len(src.State) > 0 {
		cp.State = append(json.RawMessage(nil), src.State...)
	}
	if src.Tweak != nil {
		t := TweakSchema{Groups: make([]TweakGroup, len(src.Tweak.Groups))}
		for i, g := range src.Tweak.Groups {
			ng := g
			ng.Controls = make([]TweakControl, len(g.Controls))
			for j, c := range g.Controls {
				nc := c
				if len(c.Options) > 0 {
					nc.Options = append([]TweakOption(nil), c.Options...)
				}
				ng.Controls[j] = nc
			}
			t.Groups[i] = ng
		}
		cp.Tweak = &t
	}
	return &cp
}

func newSnapshotID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "prv-" + hex.EncodeToString(b[:])
}
