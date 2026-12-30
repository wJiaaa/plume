// delta.go 实现主会话 12,000 字增量水位提取、净文件改动采集、无锁文件变更追踪器
// （不可变快照 + CAS）以及面向 peer.FormatRecord 的记录快照转换。
package sidechat

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent/delivery/peer"
	"plume/internal/core/session"
)

type changeState struct {
	MaxSeq int
	Paths  []string
	Sig    string
}

type changeSnap struct {
	BySide     map[string]changeState
	ForceAlert bool
	ForcePaths []string
	Rev        uint64
	HasPending bool
	PendRev    uint64
	PendBySide map[string]changeState
}

type changeSlot struct {
	snap atomic.Pointer[changeSnap]
}

type changeTracker struct {
	parents sync.Map
}

func (t *changeTracker) mutate(parentID string, create bool, fn func(cur, next *changeSnap) bool) {
	pid := strings.TrimSpace(parentID)
	if t == nil || pid == "" {
		return
	}
	raw, ok := t.parents.Load(pid)
	if !ok {
		if !create {
			return
		}
		fresh := &changeSlot{}
		fresh.snap.Store(&changeSnap{})
		raw, _ = t.parents.LoadOrStore(pid, fresh)
	}
	slot := raw.(*changeSlot)
	for {
		old := slot.snap.Load()
		next := &changeSnap{
			BySide:     cloneChangeMap(old.BySide),
			ForceAlert: old.ForceAlert,
			ForcePaths: slices.Clone(old.ForcePaths),
			Rev:        old.Rev,
			HasPending: old.HasPending,
			PendRev:    old.PendRev,
			PendBySide: cloneChangeMap(old.PendBySide),
		}
		if !fn(old, next) || slot.snap.CompareAndSwap(old, next) {
			return
		}
	}
}

func (t *changeTracker) onSideTruncated(parentID, sideID string) {
	sid := strings.TrimSpace(sideID)
	t.mutate(parentID, false, func(old, next *changeSnap) bool {
		prev, ok := old.BySide[sid]
		if sid == "" || !ok || len(prev.Paths) == 0 {
			return false
		}
		next.ForceAlert = true
		next.ForcePaths = mergeUniqueStrings(next.ForcePaths, prev.Paths)
		next.Rev++
		return true
	})
}

func (t *changeTracker) forgetSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	t.parents.Delete(sid)
	t.parents.Range(func(k, _ any) bool {
		t.mutate(k.(string), false, func(old, next *changeSnap) bool {
			if _, has := old.BySide[sid]; !has {
				return false
			}
			delete(next.BySide, sid)
			return true
		})
		return true
	})
}

func (t *changeTracker) stageNotice(parentID string, current map[string]changeState) string {
	var notice string
	t.mutate(parentID, true, func(old, next *changeSnap) bool {
		newPaths, revPaths, rewound := diffFileChanges(old, current)
		next.HasPending = true
		next.PendRev = old.Rev
		next.PendBySide = cloneChangeMap(current)
		notice = ""
		if len(newPaths) > 0 || rewound {
			notice = formatChangesBlock(newPaths, revPaths, rewound)
		}
		return true
	})
	return notice
}

func (t *changeTracker) commitPending(parentID string) {
	t.mutate(parentID, false, func(old, next *changeSnap) bool {
		if !old.HasPending {
			return false
		}
		next.BySide = cloneChangeMap(old.PendBySide)
		next.HasPending = false
		next.PendBySide = nil
		if next.Rev == old.PendRev {
			next.ForceAlert = false
			next.ForcePaths = nil
		}
		return true
	})
}

func (t *changeTracker) discardPending(parentID string) {
	t.mutate(parentID, false, func(old, next *changeSnap) bool {
		if !old.HasPending {
			return false
		}
		next.HasPending = false
		next.PendBySide = nil
		return true
	})
}

func diffFileChanges(old *changeSnap, current map[string]changeState) (newPaths, revPaths []string, rewound bool) {
	rewound = old.ForceAlert
	revPaths = mergeUniqueStrings(revPaths, old.ForcePaths)
	for sideID, cur := range current {
		prev, existed := old.BySide[sideID]
		if !existed {
			newPaths = mergeUniqueStrings(newPaths, cur.Paths)
			continue
		}
		if cur.Sig == prev.Sig {
			continue
		}
		missingPrev := slices.ContainsFunc(prev.Paths, func(p string) bool {
			return !slices.Contains(cur.Paths, p)
		})
		if cur.MaxSeq < prev.MaxSeq || missingPrev {
			rewound = true
			revPaths = mergeUniqueStrings(revPaths, prev.Paths)
		}
		newPaths = mergeUniqueStrings(newPaths, cur.Paths)
	}
	for sideID, prev := range old.BySide {
		if _, alive := current[sideID]; !alive && len(prev.Paths) > 0 {
			rewound = true
			revPaths = mergeUniqueStrings(revPaths, prev.Paths)
		}
	}
	return newPaths, revPaths, rewound
}

func cloneChangeMap(src map[string]changeState) map[string]changeState {
	out := make(map[string]changeState, len(src))
	for k, v := range src {
		v.Paths = slices.Clone(v.Paths)
		out[k] = v
	}
	return out
}

func formatChangesBlock(newPaths, revertedPaths []string, rewound bool) string {
	var b strings.Builder
	b.WriteString("<side-chat-changes>\n")
	if rewound {
		b.WriteString(
			"A side-chat conversation whose file edits were previously reported has been reverted or truncated. " +
				"Re-read affected files from disk before assuming their current state.\n",
		)
		for _, p := range revertedPaths {
			b.WriteString("- " + p + "\n")
		}
	}
	if len(newPaths) > 0 {
		b.WriteString("A side-chat conversation modified these workspace files. Re-read them before making further edits:\n")
		for _, p := range newPaths {
			b.WriteString("- " + p + "\n")
		}
	}
	b.WriteString("</side-chat-changes>")
	return b.String()
}

func recordEffectiveSeq(idx int, rec session.Record) int {
	// SQLite records.seq 从 0 起始；仅在 Seq<0 或非首条 Seq==0（未编号夹具）时退回 idx，避免 seq=0 与 seq=1 碰撞。
	if rec.Seq > 0 || (idx == 0 && rec.Seq == 0) {
		return rec.Seq
	}
	return idx
}

func computeRecordsDigest(recs []session.Record, upToSeq int) string {
	if upToSeq < 0 {
		return ""
	}
	h := sha256.New()
	matched := 0
	for i, rec := range recs {
		seq := recordEffectiveSeq(i, rec)
		if seq > upToSeq {
			break
		}
		matched++
		text := cmp.Or(strings.TrimSpace(rec.Message.DisplayText), rec.Message.Text())
		_, _ = fmt.Fprintf(h, "%d|%s|%t|%s", seq, rec.Message.Role, rec.Message.Synthetic, text)
		for _, p := range rec.Message.Content {
			if p.Type == "tool_use" || p.Type == "tool_result" {
				_, _ = fmt.Fprintf(h, "|%s:%s:%s", p.Type, cmp.Or(p.ID, p.ToolUseID), p.Name)
			}
		}
		_, _ = h.Write([]byte{'\n'})
	}
	if matched == 0 {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// ExtractMainDeltaRecords 提取父会话自上次确认水位以来的新增对话片段，严格控制在 budget（默认 12,000 字）以内。
func ExtractMainDeltaRecords(recs []session.Record, mark ReadMark, budget int) DeltaResult {
	if budget <= 0 {
		budget = MaxDeltaChars
	}
	maxSeq := -1
	for i, rec := range recs {
		maxSeq = max(maxSeq, recordEffectiveSeq(i, rec))
	}
	nextMark := ReadMark{
		ParentID:   mark.ParentID,
		LastSeq:    maxSeq,
		LastCount:  len(recs),
		LastDigest: computeRecordsDigest(recs, maxSeq),
	}
	effectiveLastSeq := mark.LastSeq
	rewound := false
	if mark.LastSeq >= 0 && (maxSeq < mark.LastSeq || (mark.LastDigest != "" && computeRecordsDigest(recs, mark.LastSeq) != mark.LastDigest)) {
		rewound = true
		effectiveLastSeq = -1
	}
	var entries []string
	for i, rec := range recs {
		seq := recordEffectiveSeq(i, rec)
		if seq <= effectiveLastSeq {
			continue
		}
		if item, ok := peer.FormatRecord(collab.RecordToPeerSnapshot(rec)); ok && strings.TrimSpace(item.Text) != "" {
			entries = append(entries, fmt.Sprintf("[#%d %s] %s", seq, item.Role, item.Text))
		}
	}
	if len(entries) == 0 && !rewound {
		return DeltaResult{NextMark: nextMark}
	}
	header := ""
	if rewound {
		header = "[Main chat history was reverted or edited; showing latest timeline]\n"
	}
	avail := budget - utf8.RuneCountInString(header)
	if avail < 64 {
		avail = budget
		header = ""
	}
	kept, omitted, truncated := packWindowFromTail(entries, avail)
	var out strings.Builder
	out.WriteString(header)
	if truncated {
		fmt.Fprintf(
			&out,
			"[... %d earlier main-chat entries omitted to fit %d-char budget; use read_main_chat to inspect older history ...]\n",
			omitted, budget,
		)
	}
	out.WriteString(strings.Join(kept, "\n\n"))
	body := truncateRunesTail(out.String(), budget)
	return DeltaResult{
		Text:         body,
		NextMark:     nextMark,
		HasDelta:     strings.TrimSpace(body) != "",
		Rewound:      rewound,
		Truncated:    truncated,
		OmittedCount: omitted,
	}
}

func packWindowFromTail(entries []string, avail int) (kept []string, omitted int, truncated bool) {
	kept = make([]string, 0, len(entries))
	used := 0
	for i := len(entries) - 1; i >= 0; i-- {
		sep := 0
		if len(kept) > 0 {
			sep = 2
		}
		need := utf8.RuneCountInString(entries[i]) + sep
		if used+need > avail {
			if len(kept) == 0 {
				kept = append(kept, truncateRunesTail(entries[i], avail))
				omitted = i
			} else {
				omitted = i + 1
			}
			truncated = true
			break
		}
		kept = append(kept, entries[i])
		used += need
	}
	slices.Reverse(kept)
	return kept, omitted, truncated
}

func collectFileChanges(recs []session.Record) changeState {
	maxSeq := -1
	pathSet := map[string]struct{}{}
	h := sha256.New()
	for i, rec := range recs {
		seq := recordEffectiveSeq(i, rec)
		maxSeq = max(maxSeq, seq)
		for _, p := range rec.Message.Content {
			if p.Type != "tool_result" || p.IsError || p.Status == "stopped" || p.Status == "denied" {
				continue
			}
			var found []string
			if p.Changes != nil {
				for _, raw := range p.Changes.Paths {
					if t := strings.TrimSpace(raw); t != "" {
						found = append(found, filepath.ToSlash(filepath.Clean(t)))
					}
				}
			}
			if t := strings.TrimSpace(p.DiffPath); t != "" {
				found = append(found, filepath.ToSlash(filepath.Clean(t)))
			}
			sort.Strings(found)
			for _, fp := range found {
				pathSet[fp] = struct{}{}
				_, _ = fmt.Fprintf(h, "%d|%s|%s\n", seq, p.ToolUseID, fp)
			}
		}
	}
	paths := make([]string, 0, len(pathSet))
	for fp := range pathSet {
		paths = append(paths, fp)
	}
	sort.Strings(paths)
	sig := ""
	if len(paths) > 0 {
		sig = hex.EncodeToString(h.Sum(nil))[:16]
	}
	return changeState{MaxSeq: maxSeq, Paths: paths, Sig: sig}
}
