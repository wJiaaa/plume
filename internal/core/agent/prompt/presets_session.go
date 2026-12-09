// presets_session.go 实现会话首句身份锁定、子/分叉沿用、孤儿清理以及预设目录扫描与原子落盘辅助。
package prompt

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/infra/locales"
)

// ForRequest 返回会话当前应使用的身份与准则：优先内存/磁盘锁定副本，其次沿用来源会话，最后取默认预设；persist=true 时落盘锁定。
func (s *PresetStore) ForRequest(sessionID, parentID string, persist bool) Persona {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, _ := s.resolveForRequestLocked(sessionID, parentID, persist)
	return p
}

func (s *PresetStore) resolveForRequestLocked(sessionID, parentID string, persist bool) (Persona, bool) {
	if sessionID != "" {
		if h, ok := s.held[sessionID]; ok {
			return h.persona, h.custom
		}
		if IsSafePresetID(sessionID) {
			if h, ok := s.readSessionPersonaLocked(sessionID); ok {
				s.held[sessionID] = h
				return h.persona, h.custom
			}
		}
	}

	var chosen Persona
	var presetID string
	var custom bool
	inherited := false
	if parentID != "" {
		if h, ok := s.held[parentID]; ok {
			chosen = h.persona
			presetID = cmp.Or(h.presetID, "inherited")
			custom = h.custom
			inherited = true
		} else if IsSafePresetID(parentID) {
			if h, ok := s.readSessionPersonaLocked(parentID); ok {
				chosen = h.persona
				presetID = cmp.Or(h.presetID, "inherited")
				custom = h.custom
				inherited = true
			}
		}
	}
	if !inherited {
		v := s.viewLocked()
		presetID = v.Selected
		for _, it := range v.Presets {
			if it.ID == v.Selected {
				chosen = Persona{Identity: it.Identity, Guidelines: it.Guidelines}
				custom = !it.Builtin || it.Modified
				break
			}
		}
		if chosen.Identity == "" {
			chosen, _ = BuiltinPersona("general")
			presetID = "general"
			custom = false
		}
	}

	if persist && sessionID != "" && IsSafePresetID(sessionID) {
		s.held[sessionID] = heldPersona{persona: chosen, presetID: presetID, custom: custom}
		if err := writeJSONAtomic(s.sessionPath(sessionID), sessionPersonaFile{
			PresetID:   presetID,
			Identity:   chosen.Identity,
			Guidelines: chosen.Guidelines,
		}); err != nil {
			log.Printf("plume: persist session persona %q failed: %v", sessionID, err)
		}
	}
	return chosen, custom
}

// Forget 在删除会话或撤回首条消息时清理对应的首句冻结身份文件与内存缓存。
func (s *PresetStore) Forget(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.held, sessionID)
	if IsSafePresetID(sessionID) {
		if err := os.Remove(s.sessionPath(sessionID)); err != nil && !os.IsNotExist(err) {
			log.Printf("plume: remove session persona %q failed: %v", sessionID, err)
		}
	}
}

// KeepOnly 在应用启动加载完会话列表后清理不再存在的孤儿会话身份文件（保留内存已持有项）。
func (s *PresetStore) KeepOnly(alive map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Join(s.root, "personas")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		sid := strings.TrimSuffix(e.Name(), ".json")
		if alive[sid] {
			continue
		}
		if _, inMem := s.held[sid]; inMem {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !os.IsNotExist(err) {
			log.Printf("plume: prune orphan persona %q failed: %v", sid, err)
		}
	}
}

func (s *PresetStore) viewLocked() PresetsView {
	items := make([]PresetItem, 0, len(BuiltinIDs)+4)
	brokenOverrides := map[string]bool{}
	for _, id := range BuiltinIDs {
		it, broken := s.builtinItemLocked(id)
		items = append(items, it)
		if broken {
			brokenOverrides[id] = true
		}
	}
	customs := s.listCustomLocked()
	items = append(items, customs...)

	rawSel, selBroken := s.readSelectedLocked()
	if selBroken {
		return PresetsView{
			Selected: "general",
			Presets:  items,
			Problem:  &PresetProblem{ID: "selected.json", Reason: "invalid"},
		}
	}
	if rawSel == "" {
		rawSel = "general"
	}
	if _, ok := BuiltinPersona(rawSel); ok {
		var prob *PresetProblem
		if brokenOverrides[rawSel] {
			prob = &PresetProblem{ID: rawSel, Reason: "invalid"}
		}
		return PresetsView{Selected: rawSel, Presets: items, Problem: prob}
	}
	for _, c := range customs {
		if c.ID == rawSel {
			return PresetsView{Selected: rawSel, Presets: items}
		}
	}
	reason := "missing"
	if IsSafePresetID(rawSel) {
		if _, err := os.Stat(s.customPath(rawSel)); err == nil {
			reason = "invalid"
		}
	} else {
		reason = "invalid"
	}
	return PresetsView{
		Selected: "general",
		Presets:  items,
		Problem:  &PresetProblem{ID: rawSel, Reason: reason},
	}
}

func (s *PresetStore) builtinItemLocked(id string) (PresetItem, bool) {
	base, _ := BuiltinPersona(id)
	name := locales.PromptPresetGeneral()
	if id == "coding" {
		name = locales.PromptPresetCoding()
	}
	item := PresetItem{
		ID:         id,
		Name:       name,
		Builtin:    true,
		Identity:   base.Identity,
		Guidelines: base.Guidelines,
	}
	raw, err := os.ReadFile(s.overridePath(id))
	if err != nil {
		if os.IsNotExist(err) {
			return item, false
		}
		return item, true
	}
	var ov overrideFile
	if err := json.Unmarshal(raw, &ov); err != nil {
		return item, true
	}
	ovID := strings.TrimSpace(ov.Identity)
	ovG := strings.TrimSpace(ov.Guidelines)
	if ovID == "" || len(ovID) > LimitIdentityBytes || len(ovG) > LimitGuidelinesBytes {
		return item, true
	}
	item.Identity = ovID
	item.Guidelines = ovG
	item.Modified = ovID != strings.TrimSpace(base.Identity) || ovG != strings.TrimSpace(base.Guidelines)
	return item, false
}

func (s *PresetStore) listCustomLocked() []PresetItem {
	dir := filepath.Join(s.root, "presets")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []PresetItem
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !IsSafePresetID(id) {
			continue
		}
		if _, isBuiltin := BuiltinPersona(id); isBuiltin {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var cf customPresetFile
		if err := json.Unmarshal(raw, &cf); err != nil {
			continue
		}
		name := strings.TrimSpace(cf.Name)
		identity := strings.TrimSpace(cf.Identity)
		guidelines := strings.TrimSpace(cf.Guidelines)
		if name == "" || utf8.RuneCountInString(name) > LimitNameRunes || identity == "" || len(identity) > LimitIdentityBytes || len(guidelines) > LimitGuidelinesBytes {
			continue
		}
		out = append(out, PresetItem{ID: id, Name: name, Identity: identity, Guidelines: guidelines})
	}
	slices.SortFunc(out, func(a, b PresetItem) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (s *PresetStore) isNameTakenLocked(name, exceptID string) bool {
	norm := strings.ToLower(strings.TrimSpace(name))
	reserved := []string{"通用", "general", "编程", "coding"}
	for _, r := range reserved {
		if norm == r {
			return true
		}
	}
	for _, c := range s.listCustomLocked() {
		if c.ID == exceptID {
			continue
		}
		if strings.ToLower(strings.TrimSpace(c.Name)) == norm {
			return true
		}
	}
	return false
}

func (s *PresetStore) readSelectedLocked() (string, bool) {
	raw, err := os.ReadFile(s.selectedPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", false
		}
		return "", true
	}
	var sf selectedFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		return "", true
	}
	return strings.TrimSpace(sf.ID), false
}

func (s *PresetStore) readSessionPersonaLocked(sid string) (heldPersona, bool) {
	raw, err := os.ReadFile(s.sessionPath(sid))
	if err != nil {
		return heldPersona{}, false
	}
	var sp sessionPersonaFile
	if err := json.Unmarshal(raw, &sp); err != nil {
		return heldPersona{}, false
	}
	id := strings.TrimSpace(sp.Identity)
	if id == "" {
		return heldPersona{}, false
	}
	p := Persona{Identity: id, Guidelines: strings.TrimSpace(sp.Guidelines)}
	pid := strings.TrimSpace(sp.PresetID)
	return heldPersona{
		persona:  p,
		presetID: pid,
		custom:   isCustomOrOverriddenPersona(pid, p),
	}, true
}

func newCustomPresetID() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return "custom-" + hex.EncodeToString(buf[:])
}

func writeJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	var suffix [6]byte
	_, _ = rand.Read(suffix[:])
	tmp := path + "." + hex.EncodeToString(suffix[:]) + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(body); err != nil {
		// 写失败回滚：尽力关闭并清理临时文件，主错误直接向上返回。
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		// 刷盘失败回滚：尽力关闭并清理临时文件，主错误直接向上返回。
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp) // 尽力清理失败临时文件。
		return err
	}
	var renameErr error
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	for i := 0; i < attempts; i++ {
		renameErr = os.Rename(tmp, path)
		if renameErr == nil {
			return nil
		}
		if i+1 < attempts {
			// Windows 杀软/索引器短时占用时做短暂退避重试，末次失败不再空等。
			time.Sleep(time.Duration(i+1) * 15 * time.Millisecond)
		}
	}
	_ = os.Remove(tmp) // 替换失败尽力删除临时文件。
	return renameErr
}
