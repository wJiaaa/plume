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

	type customBool bool
	readNamedTrue, staticNamedTrue, namedTrueStatic := BoolValueReader(customBool(true))
	if !namedTrueStatic || !staticNamedTrue || !readNamedTrue() {
		t.Fatalf("named customBool(true) mismatch: read=%v staticVal=%v isStatic=%v", readNamedTrue(), staticNamedTrue, namedTrueStatic)
	}
	readNamedFalse, staticNamedFalse, namedFalseStatic := BoolValueReader(customBool(false))
	if !namedFalseStatic || staticNamedFalse || readNamedFalse() {
		t.Fatalf("named customBool(false) mismatch: read=%v staticVal=%v isStatic=%v", readNamedFalse(), staticNamedFalse, namedFalseStatic)
	}

	var (
		asyncBoolRead   func() bool
		asyncBoolStatic bool
		asyncBoolSrc    *ui.AsyncSource[bool]
	)
	tt := ui.NewTester(func() {
		a, src := ui.NewAsyncSource[bool]()
		src.Resolve(true)
		asyncBoolSrc = src
		asyncBoolRead, _, asyncBoolStatic = BoolValueReader(a)
	}, 60, 40)
	defer tt.Close()
	tt.Frame()
	if asyncBoolStatic || !asyncBoolRead() {
		t.Fatalf("live async bool mismatch: read=%v isStatic=%v", asyncBoolRead(), asyncBoolStatic)
	}
	asyncBoolSrc.Resolve(false)
	if asyncBoolRead() {
		t.Fatalf("live async bool updated expected false")
	}
}

func TestStringValueReader(t *testing.T) {
	read, staticVal, isStatic := StringValueReader("hello")
	if !isStatic || staticVal != "hello" || read() != "hello" {
		t.Fatalf("static string mismatch: read=%q staticVal=%q isStatic=%v", read(), staticVal, isStatic)
	}

	read, staticVal, isStatic = StringValueReader("")
	if !isStatic || staticVal != "" || read() != "" {
		t.Fatalf("static empty string mismatch: read=%q staticVal=%q isStatic=%v", read(), staticVal, isStatic)
	}

	type customText string
	readNamed, staticNamed, namedStatic := StringValueReader(customText("alpha"))
	if !namedStatic || staticNamed != "alpha" || readNamed() != "alpha" {
		t.Fatalf("named customText mismatch: read=%q staticVal=%q isStatic=%v", readNamed(), staticNamed, namedStatic)
	}
	readNamedEmpty, staticNamedEmpty, namedEmptyStatic := StringValueReader(customText(""))
	if !namedEmptyStatic || staticNamedEmpty != "" || readNamedEmpty() != "" {
		t.Fatalf("named empty customText mismatch: read=%q staticVal=%q isStatic=%v", readNamedEmpty(), staticNamedEmpty, namedEmptyStatic)
	}

	var nilFn func() string
	read, staticVal, isStatic = StringValueReader(nilFn)
	if !isStatic || staticVal != "" || read() != "" {
		t.Fatalf("nil func mismatch: read=%q staticVal=%q isStatic=%v", read(), staticVal, isStatic)
	}

	var nilSig *ui.Signal[string]
	read, staticVal, isStatic = StringValueReader(nilSig)
	if !isStatic || staticVal != "" || read() != "" {
		t.Fatalf("nil signal mismatch: read=%q staticVal=%q isStatic=%v", read(), staticVal, isStatic)
	}

	var nilMemo *ui.Memo[string]
	read, staticVal, isStatic = StringValueReader(nilMemo)
	if !isStatic || staticVal != "" || read() != "" {
		t.Fatalf("nil memo mismatch: read=%q staticVal=%q isStatic=%v", read(), staticVal, isStatic)
	}

	var nilAsync *ui.Async[string]
	read, staticVal, isStatic = StringValueReader(nilAsync)
	if !isStatic || staticVal != "" || read() != "" {
		t.Fatalf("nil async mismatch: read=%q staticVal=%q isStatic=%v", read(), staticVal, isStatic)
	}

	cur := "first"
	read, staticVal, isStatic = StringValueReader(func() string { return cur })
	if isStatic || staticVal != "" || read() != "first" {
		t.Fatalf("func initial mismatch: read=%q staticVal=%q isStatic=%v", read(), staticVal, isStatic)
	}
	cur = "second"
	if read() != "second" {
		t.Fatalf("func updated expected second, got %q", read())
	}

	sig := ui.NewSignal("one")
	memo := ui.NewMemo(func() string { return sig.Get() + "!" })
	readSig, _, sigStatic := StringValueReader(sig)
	readMemo, _, memoStatic := StringValueReader(memo)
	if sigStatic || memoStatic || readSig() != "one" || readMemo() != "one!" {
		t.Fatalf("signal/memo initial mismatch: sig=%q memo=%q", readSig(), readMemo())
	}
	sig.Set("two")
	if readSig() != "two" || readMemo() != "two!" {
		t.Fatalf("signal/memo updated mismatch: sig=%q memo=%q", readSig(), readMemo())
	}

	var (
		asyncStrRead   func() string
		asyncStrStatic bool
		asyncStrSrc    *ui.AsyncSource[string]
	)
	tt := ui.NewTester(func() {
		a, src := ui.NewAsyncSource[string]()
		src.Resolve("ready")
		asyncStrSrc = src
		asyncStrRead, _, asyncStrStatic = StringValueReader(a)
	}, 60, 40)
	defer tt.Close()
	tt.Frame()
	if asyncStrStatic || asyncStrRead() != "ready" {
		t.Fatalf("live async string mismatch: read=%q isStatic=%v", asyncStrRead(), asyncStrStatic)
	}
	asyncStrSrc.Resolve("updated")
	if asyncStrRead() != "updated" {
		t.Fatalf("live async string updated expected updated, got %q", asyncStrRead())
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
