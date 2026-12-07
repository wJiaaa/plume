package spawnsession

import (
	"encoding/json"
	"testing"
	"time"

	"plume/internal/core/session"
)

func TestExtractStreamedTitle(t *testing.T) {
	cases := []struct {
		name    string
		input   json.RawMessage
		partial string
		want    string
	}{
		{
			name:  "complete json input",
			input: json.RawMessage(`{"initiation":"own_initiative","title":"清理旧缓存"}`),
			want:  "清理旧缓存",
		},
		{
			name:    "partial unclosed title",
			partial: `{"initiation":"own_initiative","title":"独立会话演示：统计`,
			want:    "独立会话演示：统计",
		},
		{
			name:    "partial trailing incomplete unicode escape",
			partial: `{"title":"修复转义\u4e`,
			want:    "修复转义",
		},
		{
			name:    "partial trailing backslash",
			partial: `{"title":"包含\"引号\"与斜杠\`,
			want:    `包含"引号"与斜杠`,
		},
		{
			name:    "ignore escaped title key inside prompt value",
			partial: `{"prompt":"mentions \"title\": \"wrong\"","title":"正确标题`,
			want:    "正确标题",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractStreamedTitle(tc.input, tc.partial); got != tc.want {
				t.Fatalf("ExtractStreamedTitle(%s, %q) = %q, want %q", string(tc.input), tc.partial, got, tc.want)
			}
		})
	}
}

func TestResolveProposalStateOfferAndWithdrawnDistinction(t *testing.T) {
	origin := session.Summary{ID: "sess-origin", CreatedAt: 1000}
	now := time.UnixMilli(2000)
	dismissed := NewDismissedStore([]string{"call-dismissed", "call-withdrawn"}, nil)

	accDet, _ := json.Marshal(SpawnToolDetails{
		ProposalID: "call-offer-acc", Initiation: InitiationOffer, Title: "拆分迁移脚本",
		OriginSessionID: origin.ID, CreatedAt: 1500, Status: "accepted",
	})
	accProp := ResolveProposalState(origin, "call-offer-acc", nil, accDet, nil, dismissed, now)
	if accProp.Status != ProposalOfferAccepted || accProp.CanStart() {
		t.Fatalf("accepted offer must resolve to ProposalOfferAccepted (non-startable), got %+v", accProp)
	}

	decDet, _ := json.Marshal(SpawnToolDetails{
		ProposalID: "call-offer-dec", Initiation: InitiationOffer, Title: "拆分迁移脚本",
		OriginSessionID: origin.ID, CreatedAt: 1500, Status: "declined",
	})
	decProp := ResolveProposalState(origin, "call-offer-dec", nil, decDet, nil, dismissed, now)
	if decProp.Status != ProposalOfferDeclined || decProp.CanStart() {
		t.Fatalf("declined offer must resolve to ProposalOfferDeclined, got %+v", decProp)
	}

	wDet, _ := json.Marshal(SpawnToolDetails{
		ProposalID: "call-withdrawn", Initiation: InitiationOwnInitiative, Title: "模型撤回项",
		OriginSessionID: origin.ID, CreatedAt: 1500, Status: string(ProposalPending),
	})
	wProp := ResolveProposalStateWithWithdrawn(origin, "call-withdrawn", nil, wDet, nil, map[string]bool{"call-withdrawn": true}, dismissed, now)
	if wProp.Status != ProposalWithdrawn {
		t.Fatalf("withdrawn proposal must take precedence over dismissed, got %+v", wProp)
	}

	dDet, _ := json.Marshal(SpawnToolDetails{
		ProposalID: "call-dismissed", Initiation: InitiationOwnInitiative, Title: "用户收起项",
		OriginSessionID: origin.ID, CreatedAt: 1500, Status: string(ProposalPending),
	})
	dProp := ResolveProposalStateWithWithdrawn(origin, "call-dismissed", nil, dDet, nil, nil, dismissed, now)
	if dProp.Status != ProposalDismissed {
		t.Fatalf("user dismissed proposal must resolve to ProposalDismissed, got %+v", dProp)
	}
}
