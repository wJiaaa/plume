// window_origin_test.go 验证启动位置的读取，以及只纠正系统推移、不干涉用户摆放。
package shell

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestParseSavedWindowOrigin(t *testing.T) {
	raw := []byte(`{"main":{"x":115,"y":114,"width":1240,"height":760},"max":{"x":0,"y":33,"width":1470,"height":923,"maximized":true},"bad":{"x":5,"y":5}}`)
	if got, ok := parseSavedWindowOrigin(raw, "main"); !ok || got != (mygo.Point{X: 115, Y: 114}) {
		t.Fatalf("读取保存位置 = %v %v", got, ok)
	}
	for _, key := range []string{"max", "bad", "none"} {
		if got, ok := parseSavedWindowOrigin(raw, key); ok {
			t.Fatalf("%s 不应给出位置，得到 %v", key, got)
		}
	}
	if _, ok := parseSavedWindowOrigin([]byte("{"), "main"); ok {
		t.Fatal("损坏的状态文件不应给出位置")
	}
}

func TestPushedAsideOnlyMatchesHorizontalShift(t *testing.T) {
	want := mygo.Point{X: 115, Y: 114}
	for _, c := range []struct {
		cur  mygo.Point
		want bool
	}{
		{mygo.Point{X: 209, Y: 114}, true},
		{want, false},
		{mygo.Point{X: 40, Y: 114}, false},
		{mygo.Point{X: 209, Y: 200}, false},
	} {
		if got := pushedAside(c.cur, want); got != c.want {
			t.Fatalf("%v 判定为 %v", c.cur, got)
		}
	}
}
