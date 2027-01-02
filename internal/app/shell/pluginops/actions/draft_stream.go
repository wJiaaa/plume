// draft_stream.go 管理 ui.host_action(draft_in_session) 的流式浅灰预览令牌签发、归属核验与插件停用回收。
package actions

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state"
)

const (
	maxDraftStreamsPerPlugin = 4
	draftStreamTTL           = 15 * time.Minute
)

type activeDraftStream struct {
	token     string
	pluginID  string
	sessionID string
	target    state.DraftTarget
	createdAt time.Time
}

func (h *Host) handleStreamingDraftOnUI(
	pluginID, explicitSID, mode string,
	act uischema.HostAction,
	res map[string]any,
) error {
	if h.deps.App == nil {
		return errors.New("host app unavailable")
	}
	if h.deps.ApplyStreamingDraft == nil {
		return errors.New("streaming composer draft target unavailable")
	}
	rawText, _ := act.Payload["text"].(string)
	switch mode {
	case "preview_begin":
		targetSID := cmp.Or(strings.TrimSpace(explicitSID), h.activeSessionIDOnUI())
		target := h.deps.App.DraftTarget(targetSID)
		h.prunePluginDraftStreamsLockedFree(pluginID, maxDraftStreamsPerPlugin-1)
		tok, err := newDraftStreamToken()
		if err != nil {
			return err
		}
		h.deps.ApplyStreamingDraft(target, mode, rawText)
		h.draftStreams.Store(tok, activeDraftStream{
			token:     tok,
			pluginID:  pluginID,
			sessionID: targetSID,
			target:    target,
			createdAt: time.Now(),
		})
		res["sessionId"] = targetSID
		res["streamToken"] = tok
		return nil

	case "preview_update":
		stream, err := h.lookupOwnedDraftStream(pluginID, act.Payload, false)
		if err != nil {
			return err
		}
		h.deps.ApplyStreamingDraft(stream.target, mode, rawText)
		res["sessionId"] = stream.sessionID
		return nil

	case "preview_commit", "preview_cancel":
		stream, err := h.lookupOwnedDraftStream(pluginID, act.Payload, true)
		if err != nil {
			return err
		}
		h.deps.ApplyStreamingDraft(stream.target, mode, rawText)
		res["sessionId"] = stream.sessionID
		return nil

	default:
		return fmt.Errorf("unsupported streaming draft mode %q", mode)
	}
}

func (h *Host) lookupOwnedDraftStream(pluginID string, payload map[string]any, consume bool) (activeDraftStream, error) {
	tok, _ := payload["streamToken"].(string)
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return activeDraftStream{}, errors.New("streaming draft requires streamToken")
	}
	raw, ok := h.draftStreams.Load(tok)
	if !ok {
		return activeDraftStream{}, errors.New("streaming draft streamToken not found or expired")
	}
	stream, ok := raw.(activeDraftStream)
	if !ok || stream.pluginID != pluginID {
		return activeDraftStream{}, errors.New("streaming draft streamToken does not belong to caller plugin")
	}
	if time.Since(stream.createdAt) > draftStreamTTL {
		h.draftStreams.Delete(tok)
		return activeDraftStream{}, errors.New("streaming draft streamToken expired")
	}
	if consume {
		h.draftStreams.Delete(tok)
	}
	return stream, nil
}

// ClosePluginDraftStreams 在插件停用或卸载时回收其全部活跃流式草稿令牌并取消残余浅灰预览。
// 可在任意线程调用。
func (h *Host) ClosePluginDraftStreams(pluginID string) {
	if h == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	var targets []state.DraftTarget
	h.draftStreams.Range(func(k, v any) bool {
		stream, ok := v.(activeDraftStream)
		if !ok || stream.pluginID != pid {
			return true
		}
		h.draftStreams.Delete(k)
		targets = append(targets, stream.target)
		return true
	})
	if len(targets) == 0 || h.deps.ApplyStreamingDraft == nil || h.rt == nil || !h.rt.AcceptsDispatch() {
		return
	}
	h.rt.Dispatch(func() {
		if h.closed.Load() {
			return
		}
		for _, target := range targets {
			h.deps.ApplyStreamingDraft(target, "preview_cancel", "")
		}
	})
}

func (h *Host) clearAllDraftStreams() {
	h.draftStreams.Range(func(k, _ any) bool {
		h.draftStreams.Delete(k)
		return true
	})
}

func (h *Host) prunePluginDraftStreamsLockedFree(pluginID string, keep int) {
	now := time.Now()
	var owned []activeDraftStream
	h.draftStreams.Range(func(k, v any) bool {
		stream, ok := v.(activeDraftStream)
		if !ok {
			h.draftStreams.Delete(k)
			return true
		}
		if now.Sub(stream.createdAt) > draftStreamTTL {
			h.draftStreams.Delete(k)
			return true
		}
		if stream.pluginID == pluginID {
			owned = append(owned, stream)
		}
		return true
	})
	for len(owned) > keep {
		oldestIdx := 0
		for i := 1; i < len(owned); i++ {
			if owned[i].createdAt.Before(owned[oldestIdx].createdAt) {
				oldestIdx = i
			}
		}
		h.draftStreams.Delete(owned[oldestIdx].token)
		owned = append(owned[:oldestIdx], owned[oldestIdx+1:]...)
	}
}

func newDraftStreamToken() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate draft streamToken: %w", err)
	}
	return "ds_" + hex.EncodeToString(buf[:]), nil
}
