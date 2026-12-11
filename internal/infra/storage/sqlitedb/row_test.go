// row_test.go 验证 sqlitedb.Row 及 As* 类型转换在真实 SQLite 结果与边界输入下的行为。
package sqlitedb

import (
	"bytes"
	"context"
	"math"
	"testing"

	"github.com/egoist/mygo/plugins/sqlite"
)

func TestRowAccessorsAndBoundaries(t *testing.T) {
	blob := []byte{0x01, 0x02, 0x03}
	row := RowOf([]any{
		int64(42),
		float64(3.5),
		"hello",
		blob,
		int64(1),
		nil,
		math.NaN(),
		math.Inf(1),
	})

	if row.Len() != 8 {
		t.Fatalf("Len() = %d, want 8", row.Len())
	}
	if row.Int(0) != 42 || row.Int64(0) != 42 || row.Float64(0) != 42.0 {
		t.Fatalf("col 0 mismatch: int=%d int64=%d float=%v", row.Int(0), row.Int64(0), row.Float64(0))
	}
	if row.Float64(1) != 3.5 || row.Int(1) != 3 || !row.Bool(1) {
		t.Fatalf("col 1 mismatch: float=%v int=%d bool=%v", row.Float64(1), row.Int(1), row.Bool(1))
	}
	if row.String(2) != "hello" || !bytes.Equal(row.Bytes(2), []byte("hello")) {
		t.Fatalf("col 2 mismatch: str=%q bytes=%q", row.String(2), row.Bytes(2))
	}

	gotBlob := row.Bytes(3)
	if !bytes.Equal(gotBlob, []byte{0x01, 0x02, 0x03}) {
		t.Fatalf("col 3 bytes mismatch: %v", gotBlob)
	}
	gotBlob[0] = 0xff
	if blob[0] != 0x01 {
		t.Fatal("Bytes() 应返回独立副本，不得共享底层切片内存")
	}
	if row.String(3) != string([]byte{0x01, 0x02, 0x03}) {
		t.Fatalf("col 3 string conversion failed")
	}
	if !row.Bool(4) {
		t.Fatal("col 4 should be true")
	}

	if !row.IsNull(5) || row.IntPtr(5) != nil || row.Int64Ptr(5) != nil || row.Float64Ptr(5) != nil || row.StringPtr(5) != nil {
		t.Fatal("col 5 NULL 应返回 nil 指针")
	}
	if p := row.IntPtr(0); p == nil || *p != 42 {
		t.Fatalf("IntPtr(0) = %v, want 42", p)
	}
	if p := row.Int64Ptr(0); p == nil || *p != 42 {
		t.Fatalf("Int64Ptr(0) = %v, want 42", p)
	}
	if p := row.Float64Ptr(1); p == nil || *p != 3.5 {
		t.Fatalf("Float64Ptr(1) = %v, want 3.5", p)
	}
	if p := row.StringPtr(2); p == nil || *p != "hello" {
		t.Fatalf("StringPtr(2) = %v, want hello", p)
	}

	if row.Int(6) != 0 || row.Int64(6) != 0 || row.Bool(6) {
		t.Fatal("NaN 转换应安全回落零值")
	}
	if row.Int(7) != 0 || row.Int64(7) != 0 {
		t.Fatal("+Inf 转换应安全回落零值")
	}

	// 负下标与越界下标均不得 panic。
	for _, idx := range []int{-1, 8, 99} {
		if !row.IsNull(idx) || row.Int(idx) != 0 || row.Int64(idx) != 0 || row.Float64(idx) != 0 || row.String(idx) != "" || row.Bool(idx) || row.Bytes(idx) != nil {
			t.Fatalf("越界索引 %d 应全部返回零值", idx)
		}
	}
}

func TestRowWithLiveSQLiteQuery(t *testing.T) {
	ctx := context.Background()
	eng, err := Open(ctx, Config{
		Path: ":memory:",
		Schema: SchemaSpec{
			CurrentVersion: 1,
			BaselineDDL: []string{
				`CREATE TABLE samples (id INTEGER PRIMARY KEY, score REAL, label TEXT, raw BLOB, active INTEGER, opt TEXT)`,
			},
		},
	})
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer func() { _ = eng.Close() }()

	_, err = eng.Tx(ctx, []sqlite.Statement{{
		SQL:  `INSERT INTO samples(id, score, label, raw, active, opt) VALUES (?, ?, ?, ?, ?, ?)`,
		Args: []any{7, 9.25, "plume", []byte{9, 8, 7}, true, nil},
	}})
	if err != nil {
		t.Fatalf("insert sample: %v", err)
	}

	row, ok, err := eng.QueryRowRO(ctx, `SELECT id, score, label, raw, active, opt FROM samples WHERE id = ?`, 7)
	if err != nil || !ok {
		t.Fatalf("QueryRowRO failed: ok=%v err=%v", ok, err)
	}
	if row.Int(0) != 7 || row.Int64(0) != 7 {
		t.Fatalf("id = %d", row.Int(0))
	}
	if row.Float64(1) != 9.25 {
		t.Fatalf("score = %v", row.Float64(1))
	}
	if row.String(2) != "plume" {
		t.Fatalf("label = %q", row.String(2))
	}
	if !bytes.Equal(row.Bytes(3), []byte{9, 8, 7}) {
		t.Fatalf("raw = %v", row.Bytes(3))
	}
	if !row.Bool(4) {
		t.Fatalf("active = %v", row.Bool(4))
	}
	if !row.IsNull(5) || row.StringPtr(5) != nil {
		t.Fatalf("opt should be NULL")
	}

	_, ok, err = eng.QueryRowRO(ctx, `SELECT id FROM samples WHERE id = ?`, 999)
	if err != nil || ok {
		t.Fatalf("missing row expected (nil, false, nil), got ok=%v err=%v", ok, err)
	}
}
