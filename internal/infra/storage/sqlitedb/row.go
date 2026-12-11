// row.go 提供兼容 mygo/plugins/sqlite 行切片的强类型、零反射开销扫描原语，
// 供上层业务存储统一读取标量与可空列，消除各包重复手写的类型断言辅助函数。
package sqlitedb

import "math"

// Row 封装单行查询结果（[]any），提供越界与空值安全的强类型列访问器。
// 任意越界下标或 NULL 列均安全返回对应 Go 零值，永不 panic。
type Row []any

// RowOf 将原始结果行切片包装为强类型 Row。
func RowOf(values []any) Row {
	return Row(values)
}

// Len 返回当前行包含的列数。
func (r Row) Len() int {
	return len(r)
}

// Raw 返回第 col 列的原始值；越界时返回 nil。
func (r Row) Raw(col int) any {
	if col < 0 || col >= len(r) {
		return nil
	}
	return r[col]
}

// IsNull 报告第 col 列是否越界或为 SQL NULL。
func (r Row) IsNull(col int) bool {
	return r.Raw(col) == nil
}

// Int 读取第 col 列的整数值（兼容 int64/int/int32/float64）；越界或类型不兼容返回 0。
func (r Row) Int(col int) int {
	return AsInt(r.Raw(col))
}

// Int64 读取第 col 列的 64 位整数值；越界或类型不兼容返回 0。
func (r Row) Int64(col int) int64 {
	return AsInt64(r.Raw(col))
}

// Float64 读取第 col 列的浮点值（兼容 float64/float32/int64/int）；越界或类型不兼容返回 0。
func (r Row) Float64(col int) float64 {
	return AsFloat64(r.Raw(col))
}

// String 读取第 col 列的字符串值（兼容 string 与 []byte）；越界或 NULL 返回空串。
func (r Row) String(col int) string {
	return AsString(r.Raw(col))
}

// Bool 读取第 col 列的布尔值（兼容 bool、非零整数与非零有限浮点）；越界或 NULL 返回 false。
func (r Row) Bool(col int) bool {
	return AsBool(r.Raw(col))
}

// Bytes 读取第 col 列的字节切片副本（兼容 []byte 与 string）；越界或 NULL 返回 nil。
func (r Row) Bytes(col int) []byte {
	return AsBytes(r.Raw(col))
}

// IntPtr 读取可空 int 列；当列越界或为 NULL 时返回 nil。
func (r Row) IntPtr(col int) *int {
	if r.IsNull(col) {
		return nil
	}
	v := r.Int(col)
	return &v
}

// Int64Ptr 读取可空 int64 列；当列越界或为 NULL 时返回 nil。
func (r Row) Int64Ptr(col int) *int64 {
	if r.IsNull(col) {
		return nil
	}
	v := r.Int64(col)
	return &v
}

// Float64Ptr 读取可空 float64 列；当列越界或为 NULL 时返回 nil。
func (r Row) Float64Ptr(col int) *float64 {
	if r.IsNull(col) {
		return nil
	}
	v := r.Float64(col)
	return &v
}

// StringPtr 读取可空 string 列；当列越界或为 NULL 时返回 nil。
func (r Row) StringPtr(col int) *string {
	if r.IsNull(col) {
		return nil
	}
	v := r.String(col)
	return &v
}

// AsInt 将单列 SQLite 结果值无反射转换为 int；不兼容类型或非有限浮点返回 0。
func AsInt(v any) int {
	return int(AsInt64(v))
}

// AsInt64 将单列 SQLite 结果值无反射转换为 int64；不兼容类型或非有限浮点返回 0。
func AsInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case uint32:
		return int64(n)
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0
		}
		return int64(n)
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0
		}
		return int64(f)
	case bool:
		if n {
			return 1
		}
		return 0
	default:
		return 0
	}
}

// AsFloat64 将单列 SQLite 结果值无反射转换为 float64；不兼容类型返回 0。
func AsFloat64(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case int32:
		return float64(n)
	case uint32:
		return float64(n)
	case bool:
		if n {
			return 1
		}
		return 0
	default:
		return 0
	}
}

// AsString 将单列 SQLite 结果值无反射转换为 string；兼容 string 与 []byte，其余返回空串。
func AsString(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	default:
		return ""
	}
}

// AsBool 将单列 SQLite 结果值无反射转换为 bool；非零整数与非零有限浮点视为 true。
func AsBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case int64:
		return b != 0
	case int:
		return b != 0
	case int32:
		return b != 0
	case float64:
		return !math.IsNaN(b) && b != 0
	case float32:
		return !math.IsNaN(float64(b)) && b != 0
	default:
		return false
	}
}

// AsBytes 将单列 SQLite 结果值无反射转换为独立字节切片副本；兼容 []byte 与 string。
func AsBytes(v any) []byte {
	switch b := v.(type) {
	case []byte:
		if b == nil {
			return nil
		}
		cp := make([]byte, len(b))
		copy(cp, b)
		return cp
	case string:
		return []byte(b)
	default:
		return nil
	}
}
