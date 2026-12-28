// spawnbar_test.go 验证主输入框上方另开会话回退槽位的 0px 空态、未注入委托渲染器退让、会话严格隔离、
// 排他显隐与超时消失及响应式零违规。
package spawnbar

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/ui/tokens/theme"
)

func testPalette() theme.Palette {
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestSpawnBarEmptyAndSessionIsolation(t *testing.T) {
	palSig := ui.NewSignal(testPalette())
	stubCard := func(m OfferMount) { ui.Text("CARD:" + m.Offer.Title) }

	// 1. 无挂起 Offer 或未注入 BuildOfferCard 时保持 0px 零占位。
	var barWrap ui.Element
	ttEmpty := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Key("bar-wrap").Style(s.Width(s.Fill)).Ref(&barWrap).Children(func() {
			Build(Spec{ComposerAboveReq: stateplugins.ComposerAboveReq{SessionID: "sess-a"}}, Host{BuildOfferCard: stubCard})
		})
	}, 640, 200)
	ttEmpty.SetLocale("en")
	ttEmpty.Frame()
	if barWrap.Bounds().H > 0.5 {
		t.Fatalf("expected 0px height with no pending offer, got H=%v", barWrap.Bounds().H)
	}
	assertCleanReactive(t, ttEmpty)

	// 2. BuildOfferCard 为 nil 时不渲染任何降级副本。
	selfOffer := collabdata.OfferView{
		OfferID:   "offer-a",
		SessionID: "sess-a",
		Title:     "No delegate offer",
		Status:    collabdata.ProposalPending,
	}
	var nilWrap ui.Element
	ttNil := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill)).Ref(&nilWrap).Children(func() {
			Build(Spec{
				ComposerAboveReq: stateplugins.ComposerAboveReq{SessionID: "sess-a"},
				InitialOffer:     &selfOffer,
			}, Host{})
		})
	}, 640, 200)
	ttNil.SetLocale("en")
	ttNil.Frame()
	if nilWrap.Bounds().H > 0.5 || ttNil.HasText("No delegate offer") {
		t.Fatalf("expected 0px when BuildOfferCard is nil, got H=%v", nilWrap.Bounds().H)
	}
	assertCleanReactive(t, ttNil)

	// 3. 跨会话 Offer 必须被严格隔离，不得泄漏到 sess-a。
	otherOffer := collabdata.OfferView{
		OfferID:   "offer-b",
		SessionID: "sess-b",
		Title:     "Other session offer",
		Status:    collabdata.ProposalPending,
	}
	ttIso := ui.NewTester(func() {
		theme.Bind(palSig)
		Build(Spec{
			ComposerAboveReq: stateplugins.ComposerAboveReq{SessionID: "sess-a"},
			InitialOffer:     &otherOffer,
		}, Host{BuildOfferCard: stubCard})
	}, 640, 200)
	ttIso.SetLocale("en")
	ttIso.Frame()
	if ttIso.HasText("CARD:Other session offer") {
		t.Fatal("cross-session offer leaked into sess-a composer bar")
	}
	assertCleanReactive(t, ttIso)

	// 4. 模块热停用或子会话模式下隐藏。
	ttDis := ui.NewTester(func() {
		theme.Bind(palSig)
		Build(Spec{
			ComposerAboveReq: stateplugins.ComposerAboveReq{SessionID: "sess-a"},
			InitialOffer:     &selfOffer,
		}, Host{Enabled: func() bool { return false }, BuildOfferCard: stubCard})
	}, 640, 200)
	ttDis.SetLocale("en")
	ttDis.Frame()
	if ttDis.HasText("CARD:No delegate offer") {
		t.Fatal("disabled module must hide spawnbar")
	}
	assertCleanReactive(t, ttDis)
}

func TestSpawnBarDelegatedRendererAndExpiry(t *testing.T) {
	palSig := ui.NewSignal(testPalette())
	var delegatedID string
	var markedExpired bool

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		exp := ui.Current().Now().Add(2 * time.Second).UnixMilli()
		offer := collabdata.OfferView{
			OfferID:   "offer-del",
			SessionID: "sess-del",
			Title:     "Delegated offer",
			ExpiresAt: exp,
			Status:    collabdata.ProposalPending,
		}
		Build(Spec{
			ComposerAboveReq: stateplugins.ComposerAboveReq{SessionID: "sess-del"},
			InitialOffer:     &offer,
		}, Host{
			BuildOfferCard: func(m OfferMount) {
				delegatedID = m.Offer.ID()
				ui.Text("DELEGATED:" + m.Offer.Title)
			},
			MarkSettled: func(_, oid string) {
				if oid == "offer-del" {
					markedExpired = true
				}
			},
		})
	}, 640, 200)
	tt.SetLocale("en")
	tt.Frame()
	if delegatedID != "offer-del" || !tt.HasText("DELEGATED:Delegated offer") {
		t.Fatalf("expected delegated offer renderer invoked, id=%q", delegatedID)
	}

	tt.Advance(3 * time.Second)
	tt.Frame()
	if !markedExpired || tt.HasText("DELEGATED:Delegated offer") {
		t.Fatalf("expected offer hidden and marked settled after expiry: marked=%v", markedExpired)
	}
	assertCleanReactive(t, tt)
}
