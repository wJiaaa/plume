package syntax

import "testing"

func TestSentenceEnds(t *testing.T) {
	for _, c := range []struct {
		src  string
		want int
	}{
		{"Pi is 3.14 today. Next", len("Pi is 3.14 today. ")},
		{`He said "go." Then`, len(`He said "go." `)},
		{"Really? Yes", len("Really? ")},
		{"一句话。下一句", len("一句话。")},
		{"- an item\n- next", len("- an item\n")},
		{"Not done yet", -1},
		{"Ends here.", -1}, // the space after it has not come
	} {
		if got := unitEnd(c.src, 0, len(c.src), BySentence); got != c.want {
			t.Errorf("%q: sentence ends at %d, want %d", c.src, got, c.want)
		}
	}
}

func TestSnapByWordCJK(t *testing.T) {
	src := "Go语言 is 今日は。"
	for _, c := range []struct{ i, want int }{
		{0, 2},  // "Go", up to 语
		{1, 2},  // in "Go"
		{2, 5},  // 语
		{3, 5},  // inside 语
		{5, 9},  // 言 and the space after it
		{9, 12}, // "is "
		{12, 15},
		{15, 18},
		{18, 21},
		{21, 24}, // 。
	} {
		if got := snap(src, c.i, len(src), ByWord); got != c.want {
			t.Errorf("snap(%d) = %d, want %d", c.i, got, c.want)
		}
	}
}
