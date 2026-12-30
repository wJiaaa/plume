// cards_test.go 校验卡片进度（标记、跳过已不存在的卡片、只重练不认识的），以及正面不泄露答案。
package quiz

import (
	"slices"
	"testing"
)

func TestDeckRoundsOnlyRepeatMissedCards(t *testing.T) {
	d, problems := NewDeck(" 单词 ", []Card{{Front: "a", Back: "1"}, {Front: "b", Back: "2"}, {Front: "c", Back: "3"}, {Back: "只有背面"}})
	if d.Title != "单词" || len(d.Cards) != 3 || !slices.Equal(problems, []string{ProblemCardFace}) {
		t.Fatalf("应丢弃没有正面的卡片并报告：%+v %v", d, problems)
	}
	var p DeckProgress
	for _, known := range []bool{true, false, false} {
		p = d.Mark(p.Flip(), known)
		if p.Flipped {
			t.Fatal("换到下一张时应回到正面")
		}
	}
	if _, _, _, ok := d.Current(p); ok || d.Known(p) != 1 || !slices.Equal(d.Unknown(p), []int{1, 2}) {
		t.Fatalf("过完一轮后的统计不对：%+v", p)
	}
	if same := d.Mark(p, true); d.Known(same) != 1 {
		t.Fatal("本轮已过完时再标记不应改变结果")
	}
	p = d.Again(p)
	if idx, pos, count, ok := d.Current(p); !ok || idx != 1 || pos != 0 || count != 2 {
		t.Fatalf("再练应从第一个不认识的开始：idx=%d pos=%d count=%d", idx, pos, count)
	}
	shorter := Deck{Cards: d.Cards[:2]}
	if _, _, count, _ := shorter.Current(p); count != 1 {
		t.Fatalf("卡片变少后应跳过不存在的下标：%d", count)
	}
}

func TestDeckFrontNeverShowsAnswer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want Card
	}{
		{"音标留在正面", Card{Front: "thrive", Sub: "/θraɪv/", Back: "茁壮成长"}, Card{Front: "thrive", Sub: "/θraɪv/", Back: "茁壮成长"}},
		{"拼音留在正面", Card{Front: "夏", Sub: "xia4", Back: "朝代"}, Card{Front: "夏", Sub: "xia4", Back: "朝代"}},
		{"假名留在正面", Card{Front: "食べる", Sub: "たべる", Back: "吃"}, Card{Front: "食べる", Sub: "たべる", Back: "吃"}},
		{"年代挪到背面", Card{Front: "秦", Sub: "前221 – 前207", Back: "二世而亡"}, Card{Front: "秦", Back: "前221 – 前207", Example: "二世而亡"}},
		{"只有数字也挪走", Card{Front: "唐", Sub: "618–907", Back: "李渊建立", Example: "贞观之治"}, Card{Front: "唐", Back: "618–907\n李渊建立", Example: "贞观之治"}},
		{"没有背面时补上", Card{Front: "NaCl", Sub: "食盐"}, Card{Front: "NaCl", Back: "食盐"}},
	} {
		if d, _ := NewDeck("", []Card{tc.in}); len(d.Cards) != 1 || d.Cards[0] != tc.want {
			t.Errorf("%s：得到 %+v，想要 %+v", tc.name, d.Cards, tc.want)
		}
	}
}
