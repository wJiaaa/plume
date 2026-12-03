package anim

import (
	"testing"
	"time"
)

func TestStreamPaceMonotonicAndArrivalWindow(t *testing.T) {
	t0 := time.Now()
	var pace *StreamPace
	n1, _ := AdvanceReplyPrefix(&pace, "hello world", false, t0, false)
	n2, _ := AdvanceReplyPrefix(&pace, "hello world!", false, t0.Add(50*time.Millisecond), false)
	if n2 < n1 {
		t.Fatalf("AdvanceReplyPrefix 不可倒退：%d -> %d", n1, n2)
	}
	arr := AppendTextArrival(nil, t0, 10)
	arr = AppendTextArrival(arr, t0.Add(10*time.Second), 20)
	if len(arr) != 1 || arr[0].chars != 20 {
		t.Fatalf("过期流式到达记录应被裁剪：got=%+v", arr)
	}
}
