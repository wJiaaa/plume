// Package content 实现 MCP 工具名称确定性哈希截短、JSON Schema 规范化、结果文本截断与 spill 落盘、
// 多模态图片 200KiB/5MB 分级、嵌入文档（≤16 份/≤64MiB、禁外链）快照存储与 DocumentPreviewOpener 回调接口、
// /mcp:<srv>:<prompt> 参数解析以及 Elicitation 表单 Schema 校验。
package content

import "context"

const (
	// ResultChars 为交付模型的单次 MCP 工具文本结果最大字符数，超出截断中间并全文落盘 spill/。
	ResultChars = 32_000
	// InlineImageBytes 为直接内联传给模型的图片大小上限（200 KiB）。
	InlineImageBytes = 200 * 1024
	// MaxImageBytes 为允许落盘至 mcp-images/ 的单张图片大小上限（5 MB）。
	MaxImageBytes = 5 * 1024 * 1024
	// MaxDocuments 为单次工具结果允许落盘的嵌入文档最大份数。
	MaxDocuments = 16
	// MaxDocumentBytes 为单次工具结果嵌入文档累计最大字节数（64 MiB）。
	MaxDocumentBytes = 64 * 1024 * 1024
)

// ImageBlock 表示内联交付模型或仅向界面展示的图片块。
type ImageBlock struct {
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType"`
	Path     string `json:"path,omitempty"`
}

// SpillRef 记录超长工具文本结果落盘 spill/ 后的 artifact:// 引用。
type SpillRef struct {
	Address    string `json:"address"`
	Path       string `json:"path"`
	Characters int    `json:"characters"`
}

// DocumentRef 描述落盘至隔离文档目录的单份嵌入文档只读引用（不含二进制正文）。
type DocumentRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Bytes int    `json:"bytes"`
}

// ProcessedResult 是经多模态分级、嵌入文档落盘与超长截断后的规范化 MCP 工具调用结果。
type ProcessedResult struct {
	Output      string        `json:"output"`
	Images      []ImageBlock  `json:"images,omitempty"`
	ShownImages []ImageBlock  `json:"shownImages,omitempty"`
	Documents   []DocumentRef `json:"documents,omitempty"`
	Spill       *SpillRef     `json:"spill,omitempty"`
}

// DocumentPreviewRequest 封装点击嵌入文档预览卡时传给 Phase 8 统一只读文档预览面板的安全上下文。
type DocumentPreviewRequest struct {
	SessionID string
	Document  DocumentRef
	Identity  string
	// ReadBytes 按需以内容寻址校验方式读取文档完整只读字节，严禁绕过 DocumentStore 访问任意路径。
	ReadBytes func(ctx context.Context) ([]byte, error)
}

// DocumentPreviewOpener 为 Phase 8 统一只读文档预览功能预留的回调挂接接口。
type DocumentPreviewOpener interface {
	OpenDocumentPreview(ctx context.Context, req DocumentPreviewRequest) error
}

// DocumentPreviewOpenerFunc 允许以普通函数实现 DocumentPreviewOpener。
type DocumentPreviewOpenerFunc func(ctx context.Context, req DocumentPreviewRequest) error

// OpenDocumentPreview 调用底层函数。
func (f DocumentPreviewOpenerFunc) OpenDocumentPreview(ctx context.Context, req DocumentPreviewRequest) error {
	return f(ctx, req)
}
