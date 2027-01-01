// offer_answer.go 定义「要不要另开会话」这类询问的答复投递：正文抬头、界面条目与从会话记录里认出已送达的答复。
// 核心入口：OfferAnswerKind、OfferAnswerLead、RecordOfferAnswers。
package delivery

import (
	"encoding/json"
	"slices"
	"strings"

	"plume/internal/core/session"
)

const (
	// OfferAnswerKind 标识一条询问答复的投递种类。
	OfferAnswerKind = "offer_answer"
	// OfferAnswerLead 是询问答复写进会话时的抬头，说明这是对模型先前提问的回应，不是用户输入的新消息。
	OfferAnswerLead = "[Update on your question about starting a separate session.]"
)

// OfferAnswerReportID 返回询问答复的投递标识；同一次询问只有一条答复。
func OfferAnswerReportID(offerID string) string { return "offer:" + strings.TrimSpace(offerID) }

func (b Batch) fromPerson() bool {
	return slices.ContainsFunc(b.Items, func(it ReadyItem) bool {
		return it.Kind == ReadyOther && it.Report != nil && it.Report.ByPerson
	})
}

func offerAnswerEntries(answers []ReportItem) []map[string]any {
	out := make([]map[string]any, 0, len(answers))
	for _, r := range answers {
		out = append(out, map[string]any{
			"offerId":  strings.TrimPrefix(r.ID, "offer:"),
			"reportId": r.ID,
			"title":    r.Title,
			"status":   r.Status,
		})
	}
	return out
}

func offerAnswerDeliveryMeta(items []ReadyItem, answers []ReportItem) *session.RecordDeliveryMeta {
	payload := map[string]any{}
	addSecondaryEntries(payload, items, answers)
	details, _ := json.Marshal(payload)
	return &session.RecordDeliveryMeta{
		Kind:    OfferAnswerKind,
		Status:  answers[0].Status,
		Summary: answers[0].Title,
		Details: details,
	}
}

// RecordOfferAnswers 返回一条会话记录里已经送达的询问答复（询问 ID 到结果状态），没有时返回 nil。
func RecordOfferAnswers(rec session.Record) map[string]string {
	if rec.Delivery == nil || len(rec.Delivery.Details) == 0 {
		return nil
	}
	var det struct {
		Answers []struct {
			OfferID string `json:"offerId"`
			Status  string `json:"status"`
		} `json:"answers"`
	}
	if json.Unmarshal(rec.Delivery.Details, &det) != nil || len(det.Answers) == 0 {
		return nil
	}
	out := make(map[string]string, len(det.Answers))
	for _, a := range det.Answers {
		if id := strings.TrimSpace(a.OfferID); id != "" {
			out[id] = strings.TrimSpace(a.Status)
		}
	}
	return out
}
