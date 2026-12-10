package motion

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBoolValueReader(t *testing.T) {
	read, staticVal, isStatic := BoolValueReader(true)
	if !isStatic || !staticVal || !read() {
		t.Fatalf("static true mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	read, staticVal, isStatic = BoolValueReader(false)
	if !isStatic || staticVal || read() {
		t.Fatalf("static false mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilFn func() bool
	read, staticVal, isStatic = BoolValueReader(nilFn)
	if !isStatic || staticVal || read() {
		t.Fatalf("nil func mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilSig *ui.Signal[bool]
	read, staticVal, isStatic = BoolValueReader(nilSig)
	if !isStatic || staticVal || read() {
		t.Fatalf("nil signal mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilMemo *ui.Memo[bool]
	read, staticVal, isStatic = BoolValueReader(nilMemo)
	if !isStatic || staticVal || read() {
		t.Fatalf("nil memo mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilAsync *ui.Async[bool]
	read, staticVal, isStatic = BoolValueReader(nilAsync)
	if !isStatic || staticVal || read() {
		t.Fatalf("nil async mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	flag := false
	read, staticVal, isStatic = BoolValueReader(func() bool { return flag })
	if isStatic || staticVal || read() {
		t.Fatalf("func initial mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}
	flag = true
	if !read() {
		t.Fatalf("func updated value expected true")
	}

	sig := ui.NewSignal(false)
	memo := ui.NewMemo(func() bool { return sig.Get() })
	readSig, _, sigStatic := BoolValueReader(sig)
	readMemo, _, memoStatic := BoolValueReader(memo)
	if sigStatic || memoStatic || readSig() || readMemo() {
		t.Fatalf("signal/memo initial mismatch")
	}
	sig.Set(true)
	if !readSig() || !readMemo() {
		t.Fatalf("signal/memo updated expected true")
	}
}

func TestFloat32ValueReader(t *testing.T) {
	read, staticVal, isStatic := Float32ValueReader(float32(12.5))
	if !isStatic || staticVal != 12.5 || read() != 12.5 {
		t.Fatalf("static float32 mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilFn func() float32
	read, staticVal, isStatic = Float32ValueReader(nilFn)
	if !isStatic || staticVal != 0 || read() != 0 {
		t.Fatalf("nil func mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilSig *ui.Signal[float32]
	read, staticVal, isStatic = Float32ValueReader(nilSig)
	if !isStatic || staticVal != 0 || read() != 0 {
		t.Fatalf("nil signal mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilMemo *ui.Memo[float32]
	read, staticVal, isStatic = Float32ValueReader(nilMemo)
	if !isStatic || staticVal != 0 || read() != 0 {
		t.Fatalf("nil memo mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	val := float32(3.5)
	read, _, isStatic = Float32ValueReader(func() float32 { return val })
	if isStatic || read() != 3.5 {
		t.Fatalf("func initial mismatch")
	}
	val = 8.25
	if read() != 8.25 {
		t.Fatalf("func updated expected 8.25, got %v", read())
	}

	sig := ui.NewSignal(float32(1))
	memo := ui.NewMemo(func() float32 { return sig.Get() * 2 })
	readSig, _, sigStatic := Float32ValueReader(sig)
	readMemo, _, memoStatic := Float32ValueReader(memo)
	if sigStatic || memoStatic || readSig() != 1 || readMemo() != 2 {
		t.Fatalf("signal/memo initial mismatch")
	}
	sig.Set(4.5)
	if readSig() != 4.5 || readMemo() != 9 {
		t.Fatalf("signal/memo updated mismatch: sig=%v memo=%v", readSig(), readMemo())
	}
}

func TestIntValueReader(t *testing.T) {
	read, staticVal, isStatic := IntValueReader(7)
	if !isStatic || staticVal != 7 || read() != 7 {
		t.Fatalf("static int mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilFn func() int
	read, staticVal, isStatic = IntValueReader(nilFn)
	if !isStatic || staticVal != 0 || read() != 0 {
		t.Fatalf("nil func mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilSig *ui.Signal[int]
	read, staticVal, isStatic = IntValueReader(nilSig)
	if !isStatic || staticVal != 0 || read() != 0 {
		t.Fatalf("nil signal mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	var nilMemo *ui.Memo[int]
	read, staticVal, isStatic = IntValueReader(nilMemo)
	if !isStatic || staticVal != 0 || read() != 0 {
		t.Fatalf("nil memo mismatch: read=%v staticVal=%v isStatic=%v", read(), staticVal, isStatic)
	}

	val := 2
	read, _, isStatic = IntValueReader(func() int { return val })
	if isStatic || read() != 2 {
		t.Fatalf("func initial mismatch")
	}
	val = 11
	if read() != 11 {
		t.Fatalf("func updated expected 11, got %v", read())
	}

	sig := ui.NewSignal(3)
	memo := ui.NewMemo(func() int { return sig.Get() + 1 })
	readSig, _, sigStatic := IntValueReader(sig)
	readMemo, _, memoStatic := IntValueReader(memo)
	if sigStatic || memoStatic || readSig() != 3 || readMemo() != 4 {
		t.Fatalf("signal/memo initial mismatch")
	}
	sig.Set(9)
	if readSig() != 9 || readMemo() != 10 {
		t.Fatalf("signal/memo updated mismatch: sig=%v memo=%v", readSig(), readMemo())
	}
}
