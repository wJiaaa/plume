// answer_row.go 渲染用户对「要不要另开会话」的答复送达会话时的过程行（BuildAnswerRow）。
package spawncards

import (
	"strings"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// MatchAnswerRow 报告投递行是否为另开会话询问的答复。
func MatchAnswerRow(req stateplugins.DeliveryRowReq) bool {
	return strings.TrimSpace(req.DeliveryKind) == delivery.OfferAnswerKind
}

// BuildAnswerRow 以无框过程行写出答复结果和对应的事项。
func BuildAnswerRow(req stateplugins.DeliveryRowReq) {
	verb := locales.SpawnCardDismissed
	switch collabdata.NormalizeProposalStatus(req.Status) {
	case collabdata.ProposalOfferAccepted, collabdata.ProposalStarted, collabdata.ProposalPending:
		verb = locales.SpawnOfferChoiceNew
	case collabdata.ProposalOfferDeclined:
		verb = locales.SpawnOfferChoiceHere
	case collabdata.ProposalExpired:
		verb = locales.SpawnCardExpired
	}
	key := "spawn-answer-" + strings.TrimSpace(req.PaneID) + "-" + strings.TrimSpace(req.SessionID) + "-" + strings.TrimSpace(req.ToolCallID)
	buildFlowRow(theme.Reader(), spawnFlowRowSpec{key: key, verb: verb, summary: strings.TrimSpace(req.Summary)})
}
