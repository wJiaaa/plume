// Package strictjson 提供纯 Go 标准库的 RFC 8259 严格 JSON AST 模型、词法语法解析与语义比较。
// 严格拒绝重复键、非法 UTF-8、未配对 UTF-16 代理对、前导零数值、尾随数据与超深嵌套。
//
// node.go 定义 AST 节点模型、类型提取、对象字段校验与顺序字段读取器。
package strictjson

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Kind 表示严格 JSON AST 节点的值类型。
type Kind uint8

// KindNull 至 KindObject 定义严格 JSON AST 节点支持的值类型枚举。
const (
	KindNull Kind = iota
	KindBool
	KindNumber
	KindString
	KindArray
	KindObject
)

// Field 表示 JSON 对象中的单个键值对（按源文档出现顺序保存）。
type Field struct {
	Key   string
	Value *Node
}

// Node 表示经严格解析得到的只读 JSON AST 节点。
type Node struct {
	Kind    Kind
	BoolVal bool
	StrVal  string
	NumRaw  string
	IsInt   bool
	Elems   []*Node
	Fields  []Field
	Raw     []byte
	// Depth 记录该节点在文档中的容器嵌套深度（顶层标量为 0，顶层对象/数组为 1，依次递增）。
	Depth int
	index map[string]int
}

// Get 在对象节点中按精确键名查找子节点；非对象或缺失时返回 nil。
func (n *Node) Get(key string) *Node {
	if n == nil || n.Kind != KindObject {
		return nil
	}
	if n.index != nil {
		i, ok := n.index[key]
		if !ok {
			return nil
		}
		return n.Fields[i].Value
	}
	for _, f := range n.Fields {
		if f.Key == key {
			return f.Value
		}
	}
	return nil
}

// CloneRaw 返回节点原始 JSON 字节片段的独立拷贝，避免与源缓冲共享底层数组。
func (n *Node) CloneRaw() []byte {
	if n == nil || n.Raw == nil {
		return nil
	}
	out := make([]byte, len(n.Raw))
	copy(out, n.Raw)
	return out
}

// AsString 将节点提取为字符串值。
func (n *Node) AsString() (string, error) {
	if n == nil || n.Kind != KindString {
		return "", fmt.Errorf("expected string")
	}
	return n.StrVal, nil
}

// AsBool 将节点提取为布尔值。
func (n *Node) AsBool() (bool, error) {
	if n == nil || n.Kind != KindBool {
		return false, fmt.Errorf("expected boolean")
	}
	return n.BoolVal, nil
}

// AsInt64 将节点提取为无小数/指数形式的精确十进制 int64 整数。
func (n *Node) AsInt64() (int64, error) {
	if n == nil || n.Kind != KindNumber || !n.IsInt {
		return 0, fmt.Errorf("expected exact decimal integer")
	}
	v, err := strconv.ParseInt(n.NumRaw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("integer out of range")
	}
	return v, nil
}

// AsUint16 将节点提取为 0..65535 范围内的精确十进制 uint16 整数。
func (n *Node) AsUint16() (uint16, error) {
	v, err := n.AsInt64()
	if err != nil || v < 0 || v > math.MaxUint16 {
		return 0, fmt.Errorf("expected uint16 integer")
	}
	return uint16(v), nil
}

// AsUint64 将节点提取为无负号、无小数/指数形式的精确十进制 uint64 整数。
func (n *Node) AsUint64() (uint64, error) {
	if n == nil || n.Kind != KindNumber || !n.IsInt || strings.HasPrefix(n.NumRaw, "-") {
		return 0, fmt.Errorf("expected non-negative exact integer")
	}
	v, err := strconv.ParseUint(n.NumRaw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("uint64 out of range")
	}
	return v, nil
}

// AsFloat64 将节点提取为有限 float64 数值（拒绝 NaN 与 ±Inf）。
func (n *Node) AsFloat64() (float64, error) {
	if n == nil || n.Kind != KindNumber {
		return 0, fmt.Errorf("expected number")
	}
	v, err := strconv.ParseFloat(n.NumRaw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("number out of finite float64 range")
	}
	return v, nil
}

// AsStringSlice 将数组节点的所有元素严格提取为字符串切片。
func (n *Node) AsStringSlice() ([]string, error) {
	if n == nil || n.Kind != KindArray {
		return nil, fmt.Errorf("expected string array")
	}
	out := make([]string, len(n.Elems))
	for i, elem := range n.Elems {
		s, err := elem.AsString()
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out[i] = s
	}
	return out, nil
}

// ToAny 将 AST 递归转换为标准 Go 值（nil、bool、string、float64、[]any、map[string]any）。
func (n *Node) ToAny() (any, error) {
	if n == nil {
		return nil, nil
	}
	switch n.Kind {
	case KindNull:
		return nil, nil
	case KindBool:
		return n.BoolVal, nil
	case KindString:
		return n.StrVal, nil
	case KindNumber:
		return n.AsFloat64()
	case KindArray:
		out := make([]any, len(n.Elems))
		for i, elem := range n.Elems {
			v, err := elem.ToAny()
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case KindObject:
		out := make(map[string]any, len(n.Fields))
		for _, f := range n.Fields {
			v, err := f.Value.ToAny()
			if err != nil {
				return nil, err
			}
			out[f.Key] = v
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported JSON node kind")
	}
}

// CheckObjectFields 核验对象仅含允许字段、禁止 null 系统字段且所有必填字段均已出现。
func (n *Node) CheckObjectFields(required, optional []string) error {
	if n == nil || n.Kind != KindObject {
		return fmt.Errorf("must be a JSON object")
	}
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, k := range required {
		allowed[k] = false
	}
	for _, k := range optional {
		allowed[k] = false
	}
	for _, f := range n.Fields {
		if _, ok := allowed[f.Key]; !ok {
			return fmt.Errorf("unknown field %q", f.Key)
		}
		if f.Value.Kind == KindNull {
			return fmt.Errorf("field %q must not be null", f.Key)
		}
		allowed[f.Key] = true
	}
	for _, k := range required {
		if !allowed[k] {
			return fmt.Errorf("missing required field %q", k)
		}
	}
	return nil
}

// ReqString 读取对象中必需的字符串字段。
func (n *Node) ReqString(key string) (string, error) {
	s, err := n.Get(key).AsString()
	if err != nil {
		return "", fmt.Errorf("%s must be a string", key)
	}
	return s, nil
}

// OptString 读取对象中可选的字符串字段；缺失时返回空字符串。
func (n *Node) OptString(key string) (string, error) {
	if c := n.Get(key); c != nil {
		s, err := c.AsString()
		if err != nil {
			return "", fmt.Errorf("%s must be a string", key)
		}
		return s, nil
	}
	return "", nil
}

// OptBool 读取对象中可选的布尔字段；缺失时返回 false。
func (n *Node) OptBool(key string) (bool, error) {
	if c := n.Get(key); c != nil {
		b, err := c.AsBool()
		if err != nil {
			return false, fmt.Errorf("%s must be a boolean", key)
		}
		return b, nil
	}
	return false, nil
}

// OptInt64 读取对象中可选的精确 int64 整数字段，并返回该键是否存在。
func (n *Node) OptInt64(key string) (int64, bool, error) {
	if c := n.Get(key); c != nil {
		v, err := c.AsInt64()
		if err != nil {
			return 0, false, fmt.Errorf("%s: %w", key, err)
		}
		return v, true, nil
	}
	return 0, false, nil
}

// OptStringSlice 读取对象中可选的字符串数组字段；缺失时返回 nil。
func (n *Node) OptStringSlice(key string) ([]string, error) {
	if c := n.Get(key); c != nil {
		out, err := c.AsStringSlice()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		return out, nil
	}
	return nil, nil
}

// FieldReader 在单次对象解码中按顺序读取字段并锁存首个类型错误，消除重复样板。
type FieldReader struct {
	Node *Node
	Err  error
}

// ReqStr 读取必填字符串字段，首个错误会被锁存到 Err。
func (r *FieldReader) ReqStr(k string) string {
	if r.Err != nil {
		return ""
	}
	v, err := r.Node.ReqString(k)
	r.Err = err
	return v
}

// OptStr 读取可选字符串字段，首个错误会被锁存到 Err。
func (r *FieldReader) OptStr(k string) string {
	if r.Err != nil {
		return ""
	}
	v, err := r.Node.OptString(k)
	r.Err = err
	return v
}

// OptBool 读取可选布尔字段，首个错误会被锁存到 Err。
func (r *FieldReader) OptBool(k string) bool {
	if r.Err != nil {
		return false
	}
	v, err := r.Node.OptBool(k)
	r.Err = err
	return v
}

// OptStrs 读取可选字符串数组字段，首个错误会被锁存到 Err。
func (r *FieldReader) OptStrs(k string) []string {
	if r.Err != nil {
		return nil
	}
	v, err := r.Node.OptStringSlice(k)
	r.Err = err
	return v
}

// RawMax 读取受长度和类型约束的原始 JSON 字段并返回独立字节拷贝。
func (r *FieldReader) RawMax(k string, req, objOnly bool, maxBytes int) json.RawMessage {
	if r.Err != nil {
		return nil
	}
	n := r.Node.Get(k)
	if n == nil {
		if req {
			r.Err = fmt.Errorf("missing required field %q", k)
		}
		return nil
	}
	if objOnly && n.Kind != KindObject {
		r.Err = fmt.Errorf("%s must be a JSON object", k)
		return nil
	}
	if len(n.Raw) > maxBytes {
		r.Err = fmt.Errorf("%s exceeds %d byte limit", k, maxBytes)
		return nil
	}
	return n.CloneRaw()
}

// DecodeArrayField 将对象中可选的数组字段逐元素解码为目标切片。
func DecodeArrayField[T any](root *Node, key string, fn func(*Node) (T, error)) ([]T, error) {
	n := root.Get(key)
	if n == nil {
		return nil, nil
	}
	if n.Kind != KindArray {
		return nil, fmt.Errorf("%s must be an array", key)
	}
	out := make([]T, len(n.Elems))
	for i, elem := range n.Elems {
		v, err := fn(elem)
		if err != nil {
			return nil, fmt.Errorf("%s[%d]: %w", key, i, err)
		}
		out[i] = v
	}
	return out, nil
}
