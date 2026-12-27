// art.go 收录三个节日的像素小图与运动参数；用色和像素小狐狸同一套，偏暖、偏淡，不与标题和输入框抢眼。
package festival

import "github.com/wJiaaa/plume/pkg/uischema"

func backdropFor(s season) *uischema.HomeBackdropSpec {
	switch s {
	case seasonWinter:
		return winterBackdrop()
	case seasonNewYear:
		return newYearBackdrop()
	case seasonSpring:
		return springBackdrop()
	default:
		return nil
	}
}

// winterBackdrop 是三层远近不同的雪：越近越大、越快，中间一层会在输入框上沿积起来。
func winterBackdrop() *uischema.HomeBackdropSpec {
	return &uischema.HomeBackdropSpec{
		Inks: []uischema.BackdropInk{
			{Key: "a", Light: "#A9B8D2", Dark: "#EAF0FB"},
			{Key: "b", Light: "#B4C2DB", Dark: "#CBD6EAD0"},
			{Key: "c", Light: "#C3CEE2", Dark: "#A7B4CCA0"},
			{Key: "d", Light: "#CFDAEC", Dark: "#DCE5F4"},
		},
		Sprites: []uischema.BackdropSprite{
			{ID: "crystal", Rows: []string{
				"..a..",
				"b.a.b",
				".bab.",
				"aaaaa",
				".bab.",
				"b.a.b",
				"..a..",
			}},
			{ID: "flake", Rows: []string{".b.", "bab", ".b."}},
			{ID: "puff", Rows: []string{"bb", "bb"}},
			{ID: "dot", Rows: []string{"c"}},
			{ID: "dash", Rows: []string{"c", "c"}},
		},
		Layers: []uischema.BackdropLayer{
			{Motion: uischema.BackdropFall, Sprites: []string{"dot", "dash"}, Count: 12, MinSpeed: 7, MaxSpeed: 10, Sway: 4},
			{Motion: uischema.BackdropFall, Sprites: []string{"flake", "puff"}, Count: 11, MinSpeed: 11, MaxSpeed: 15, Sway: 6, SettleInk: "d"},
			{Motion: uischema.BackdropFall, Sprites: []string{"crystal"}, Count: 5, MinSpeed: 14, MaxSpeed: 18, Sway: 8},
		},
	}
}

// newYearBackdrop 是标题两侧偶尔升起的小烟花，同一时刻最多两朵。
func newYearBackdrop() *uischema.HomeBackdropSpec {
	return &uischema.HomeBackdropSpec{
		Inks: []uischema.BackdropInk{
			{Key: "a", Light: "#F0902E", Dark: "#FFB765"},
			{Key: "b", Light: "#EBAA3C", Dark: "#FFDB94"},
			{Key: "c", Light: "#EC7F6E", Dark: "#F7ACA0"},
			{Key: "d", Light: "#9184D8", Dark: "#BCB2F0"},
		},
		Sprites: []uischema.BackdropSprite{
			{ID: "amber", Rows: []string{"aa", "aa"}},
			{ID: "gold", Rows: []string{"bb", "bb"}},
			{ID: "rose", Rows: []string{"cc", "cc"}},
			{ID: "violet", Rows: []string{"dd", "dd"}},
		},
		Layers: []uischema.BackdropLayer{
			{Motion: uischema.BackdropBurst, Sprites: []string{"amber", "gold", "rose", "violet"}, Count: 2, MinGapMs: 5000, MaxGapMs: 8000},
		},
	}
}

// springBackdrop 是标题两侧轻轻摇的灯笼，加上零星飘过的红纸屑。
func springBackdrop() *uischema.HomeBackdropSpec {
	return &uischema.HomeBackdropSpec{
		Inks: []uischema.BackdropInk{
			{Key: "r", Light: "#DE6A55", Dark: "#D9654F"},
			{Key: "l", Light: "#EE8D73", Dark: "#EC8A6E"},
			{Key: "s", Light: "#C2503F", Dark: "#B34636"},
			{Key: "g", Light: "#E9B25C", Dark: "#F0BE6C"},
			{Key: "y", Light: "#FAD98F", Dark: "#FFE3A3"},
			{Key: "w", Light: "#FFF0C9", Dark: "#FFF4D6"},
			{Key: "t", Light: "#D9A24FA0", Dark: "#E3B060A0"},
			{Key: "u", Light: "#D9A24F50", Dark: "#E3B06050"},
		},
		Sprites: []uischema.BackdropSprite{
			{ID: "lantern", Rows: []string{
				"..........u..........",
				"..........u..........",
				"..........t..........",
				"..........t..........",
				"........ggggg........",
				"......sgggggggs......",
				"....llrrrrrrrrrss....",
				"...lrrlrrryrrrsrrs...",
				"..lrrlrrryyyrrrsrrs..",
				".lrrrlrryywyyrrsrrrs.",
				".lrrlrrryywyyrrrsrrs.",
				".lrrlrryywwwyyrrsrrs.",
				".lrrlrryywwwyyrrsrrs.",
				".lrrlrrryywyyrrrsrrs.",
				".lrrrlrryywyyrrsrrrs.",
				"..lrrlrrryyyrrrsrrs..",
				"...lrrlrrryrrrsrrs...",
				"....llrrrrrrrrrss....",
				"......sgggggggs......",
				"........ggggg........",
				".........g.g.........",
				".........r.r.........",
				".........r.r.........",
				".........s.s.........",
			}},
			{ID: "scrap", Rows: []string{"ll", "rr"}},
			{ID: "glint", Rows: []string{"g", "r"}},
			{ID: "chip", Rows: []string{"rl"}},
		},
		Layers: []uischema.BackdropLayer{
			{Motion: uischema.BackdropFall, Sprites: []string{"scrap", "glint", "chip"}, Count: 4, MinSpeed: 9, MaxSpeed: 14, Sway: 10},
			{Motion: uischema.BackdropStill, Sprites: []string{"lantern"}, Sway: 2, Anchors: []uischema.BackdropAnchor{{X: -58, Y: 14}, {X: 58, Y: 14}}},
		},
	}
}
