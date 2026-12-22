// title_refresh.go 定义会话动态标题更新建议的元数据模型与单事务状态落盘原语。
package session

import (
	"context"
	"strings"
)

// TitleOffer 描述一次尚未处理的会话标题更新提议。
type TitleOffer struct {
	Ordinal       int    `json:"ordinal"`
	ProposedTitle string `json:"proposedTitle"`
	TitleAtOffer  string `json:"titleAtOffer"`
	At            int64  `json:"at"`
}

// TitleRefreshState 记录单个会话的过期标题检测进度、挂起提议与单会话静音标记。
type TitleRefreshState struct {
	CheckCount     int         `json:"checkCount,omitempty"`
	LastCheckTurn  int         `json:"lastCheckTurn,omitempty"`
	LastCheckAt    int64       `json:"lastCheckAt,omitempty"`
	TitleTurn      int         `json:"titleTurn,omitempty"`
	SuggestionsOff bool        `json:"suggestionsOff,omitempty"`
	PendingOffer   *TitleOffer `json:"pendingOffer,omitempty"`
}

// Clone 返回 TitleRefreshState 的深拷贝，避免并发或跨快照共享可变指针。
func (st *TitleRefreshState) Clone() *TitleRefreshState {
	if st == nil {
		return nil
	}
	cp := *st
	if st.PendingOffer != nil {
		offer := *st.PendingOffer
		cp.PendingOffer = &offer
	}
	return &cp
}

// PendingTitleOffer 返回当前有效挂起的标题建议副本（静音或内容为空时返回 nil）。
func (s Summary) PendingTitleOffer() *TitleOffer {
	if s.TitleRefresh == nil || s.TitleRefresh.SuggestionsOff || s.TitleRefresh.PendingOffer == nil {
		return nil
	}
	offer := *s.TitleRefresh.PendingOffer
	if offer.Ordinal <= 0 || strings.TrimSpace(offer.ProposedTitle) == "" {
		return nil
	}
	return &offer
}

func ensureTitleRefresh(summary *Summary) *TitleRefreshState {
	if summary.TitleRefresh == nil {
		summary.TitleRefresh = &TitleRefreshState{}
	}
	return summary.TitleRefresh
}

func clearPendingTitleOffer(summary *Summary) {
	if summary == nil || summary.TitleRefresh == nil {
		return
	}
	summary.TitleRefresh.PendingOffer = nil
}

// RecordTitleRefreshCheck 在发起过期标题检测前记录检查序号、已完成轮数与时间戳，防止并发重复检测。
// 仅推进进度且不修改 UpdatedAt，避免打乱侧栏会话排序。
func (s *Store) RecordTitleRefreshCheck(ctx context.Context, sessionID string, ordinal, completedTurns int, nowMs int64) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(cur *Summary) {
		st := ensureTitleRefresh(cur)
		if ordinal > st.CheckCount {
			st.CheckCount = ordinal
		}
		if completedTurns >= 0 {
			st.LastCheckTurn = completedTurns
		}
		if nowMs > 0 {
			st.LastCheckAt = nowMs
		}
	})
}

// OfferSessionTitle 在单事务内核对当前标题、手工改名标记与静音态后写入新的标题更新建议。
// 若期间会话被归档、改名或静音则拒绝写入并返回 ok=false，不修改 UpdatedAt。
func (s *Store) OfferSessionTitle(ctx context.Context, sessionID, expectedTitle string, offer TitleOffer) (Summary, bool, error) {
	proposed := strings.TrimSpace(offer.ProposedTitle)
	if proposed == "" || offer.Ordinal <= 0 {
		return Summary{}, false, nil
	}
	offer.ProposedTitle = proposed
	offer.TitleAtOffer = strings.TrimSpace(offer.TitleAtOffer)
	applied := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		if cur.Archived || cur.TitleEdited || strings.TrimSpace(cur.Steward) != "" {
			return
		}
		if strings.TrimSpace(cur.Title) != strings.TrimSpace(expectedTitle) {
			return
		}
		st := ensureTitleRefresh(cur)
		if st.SuggestionsOff {
			return
		}
		cp := offer
		st.PendingOffer = &cp
		applied = true
	})
	return summary, applied, err
}

// AcceptTitleOffer 采纳指定序号的挂起标题建议：更新会话标题、同步基准轮次并清空挂起提议。
// 不置位 TitleEdited，便于后续话题再次明显偏移时仍按上限进行第二次检测；不修改 UpdatedAt。
func (s *Store) AcceptTitleOffer(ctx context.Context, sessionID string, ordinal, completedTurns int) (Summary, bool, error) {
	applied := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		if cur.TitleRefresh == nil || cur.TitleRefresh.PendingOffer == nil {
			return
		}
		offer := cur.TitleRefresh.PendingOffer
		if offer.Ordinal != ordinal {
			return
		}
		proposed := strings.TrimSpace(offer.ProposedTitle)
		if proposed == "" {
			cur.TitleRefresh.PendingOffer = nil
			return
		}
		cur.Title = proposed
		if completedTurns >= 0 {
			cur.TitleRefresh.TitleTurn = completedTurns
		}
		cur.TitleRefresh.PendingOffer = nil
		applied = true
	})
	return summary, applied, err
}

// DismissTitleOffer 忽略当前挂起标题建议；suppress 为 true 时同时永久静音该会话的后续标题提议。
func (s *Store) DismissTitleOffer(ctx context.Context, sessionID string, ordinal int, suppress bool) (Summary, bool, error) {
	changed := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		st := cur.TitleRefresh
		if st == nil {
			if !suppress {
				return
			}
			st = ensureTitleRefresh(cur)
		}
		if st.PendingOffer != nil && (ordinal <= 0 || st.PendingOffer.Ordinal == ordinal) {
			st.PendingOffer = nil
			changed = true
		}
		if suppress && !st.SuggestionsOff {
			st.SuggestionsOff = true
			st.PendingOffer = nil
			changed = true
		}
	})
	return summary, changed, err
}
