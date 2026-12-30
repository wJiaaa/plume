// html_common.go 提供 Word 与 PPT 静态安全 HTML 渲染共用的 OOXML 关系解析、内嵌图片白名单编码、CSP 文档壳层与 XML 辅助。
package ooxml

import (
	"bytes"
	"context"
	"encoding/xml"
	"html"
	"path"
	"strings"
)

// Rel 表示 OOXML 关系表中的单条目标映射与是否外链标记。
type Rel struct {
	Target   string
	External bool
}

// InlineImageResult 描述一次受限内嵌图片解析结果（成功 URI 或显式省略原因）。
type InlineImageResult struct {
	URI           string
	OmittedReason string
}

// HTMLRenderState 承载单次 Word / PPT 静态安全 HTML 渲染的共享归档、图片预算与输出缓冲。
type HTMLRenderState struct {
	Ctx         context.Context
	Archive     *ZipArchive
	BaseDir     string
	Rels        map[string]Rel
	ImgBytes    int
	ImgCache    map[string]string
	OutputLimit int
	out         strings.Builder
}

// Write 向受限 HTML 缓冲追加片段，超过 OutputLimit 立即返回 ErrOutputTooLarge。
func (s *HTMLRenderState) Write(str string) error {
	if s.out.Len()+len(str) > s.OutputLimit {
		return ErrOutputTooLarge
	}
	s.out.WriteString(str)
	return nil
}

// OutputLen 返回当前已写入 HTML 缓冲的字节长度。
func (s *HTMLRenderState) OutputLen() int {
	return s.out.Len()
}

// OutputString 返回当前累积的 HTML 正文片段。
func (s *HTMLRenderState) OutputString() string {
	return s.out.String()
}

// ParseRels 解析指定 .rels 条目中的全部关系映射。
func ParseRels(za *ZipArchive, relPath string) map[string]Rel {
	out := map[string]Rel{}
	if za == nil {
		return out
	}
	data, err := za.ReadEntry(relPath, 2*1024*1024)
	if err != nil {
		return out
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		var id, target, mode string
		for _, a := range se.Attr {
			switch a.Name.Local {
			case "Id":
				id = a.Value
			case "Target":
				target = a.Value
			case "TargetMode":
				mode = a.Value
			}
		}
		if id != "" && target != "" {
			out[id] = Rel{
				Target:   target,
				External: strings.EqualFold(mode, "External"),
			}
		}
	}
	return out
}

// ResolveEmbeddedImage 从当前默认基目录与关系表解析安全内嵌图片 DataURI。
func ResolveEmbeddedImage(st *HTMLRenderState, relID string) string {
	return ResolveEmbeddedImageDetailed(st, st.BaseDir, st.Rels, relID).URI
}

// ResolveEmbeddedImageFrom 从指定基目录与关系表解析安全内嵌图片 DataURI。
func ResolveEmbeddedImageFrom(st *HTMLRenderState, baseDir string, rels map[string]Rel, relID string) string {
	return ResolveEmbeddedImageDetailed(st, baseDir, rels, relID).URI
}

// ResolveEmbeddedImageDetailed 解析安全内嵌图片并返回 DataURI 或显式省略原因（外链图片仍静默拦截）。
func ResolveEmbeddedImageDetailed(st *HTMLRenderState, baseDir string, rels map[string]Rel, relID string) InlineImageResult {
	if st == nil || relID == "" {
		return InlineImageResult{}
	}
	rel, ok := rels[relID]
	if !ok || rel.External {
		// 严禁加载任何外链媒体资源，也不向输出泄露外链内容。
		return InlineImageResult{}
	}
	entryPath := ResolveOOXMLTarget(baseDir, rel.Target)
	if entryPath == "" {
		return InlineImageResult{}
	}
	if reason := unsupportedInlineImageExtReason(entryPath); reason != "" {
		return InlineImageResult{OmittedReason: reason}
	}
	if st.ImgBytes >= MaxTotalInlineImgBytes {
		return InlineImageResult{OmittedReason: "图片超出预览体积预算已省略，请用默认应用查看"}
	}
	uri, cached := st.ImgCache[entryPath]
	if !cached {
		raw, err := st.Archive.ReadEntry(entryPath, MaxInlineImageReadBytes)
		if err != nil {
			return InlineImageResult{OmittedReason: "图片体积超限或读取失败已省略，请用默认应用查看"}
		}
		var valid bool
		uri, valid = InlineImageDataURI(entryPath, raw)
		if !valid {
			return InlineImageResult{OmittedReason: "图片格式不受支持或体积超限已省略，请用默认应用查看"}
		}
		if st.ImgCache == nil {
			st.ImgCache = make(map[string]string, 16)
		}
		st.ImgCache[entryPath] = uri
	}
	// 即使命中编码缓存，仍按实际写入 HTML 的 data URI 长度扣减全局图片预算，防超限膨胀。
	if st.ImgBytes+len(uri) > MaxTotalInlineImgBytes {
		return InlineImageResult{OmittedReason: "图片超出预览体积预算已省略，请用默认应用查看"}
	}
	st.ImgBytes += len(uri)
	return InlineImageResult{URI: uri}
}

func unsupportedInlineImageExtReason(entryPath string) string {
	ext := strings.ToLower(path.Ext(entryPath))
	switch ext {
	case ".emf", ".wmf", ".svg", ".eps", ".tif", ".tiff", ".heic", ".heif":
		return "暂不支持预览内嵌图片格式（" + strings.ToUpper(strings.TrimPrefix(ext, ".")) + "），请用默认应用查看"
	default:
		return ""
	}
}

// CollectMatchingEntries 收集归档内匹配前缀与后缀的条目并按自然序号排序。
func CollectMatchingEntries(za *ZipArchive, prefix, suffix string) []string {
	var list []string
	for _, k := range za.EntryNames() {
		if strings.HasPrefix(k, prefix) && strings.HasSuffix(k, suffix) {
			list = append(list, k)
		}
	}
	SortNatural(list)
	return list
}

// RelPathForEntry 返回给定 OOXML 条目对应的伴随 _rels/*.rels 路径。
func RelPathForEntry(entry string) string {
	idx := strings.LastIndex(entry, "/")
	if idx < 0 {
		return "_rels/" + entry + ".rels"
	}
	return entry[:idx+1] + "_rels/" + entry[idx+1:] + ".rels"
}

// WrapSafeDocumentHTML 用严格无脚本 CSP 壳层包装静态只读 Word / PPT HTML 文档。
func WrapSafeDocumentHTML(title, css, body string) string {
	return `<!doctype html><html><head><meta charset="utf-8">` +
		`<meta http-equiv="Content-Security-Policy" content="` + StrictHTMLCSP + `">` +
		`<title>` + html.EscapeString(title) + `</title>` +
		`<style>` + css + `</style></head><body>` + body + `</body></html>`
}

// AttrVal 按本地属性名查找 XML 属性值。
func AttrVal(attrs []xml.Attr, local string) string {
	for _, a := range attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// IsOff 判断 OOXML 布尔属性是否显式设为关闭（0 或 false）。
func IsOff(attrs []xml.Attr) bool {
	v := AttrVal(attrs, "val")
	return v == "0" || strings.EqualFold(v, "false")
}

// IsNone 判断 OOXML 属性值是否为 none。
func IsNone(attrs []xml.Attr) bool {
	return strings.EqualFold(AttrVal(attrs, "val"), "none")
}

// SkipXMLElement 跳过当前已打开的同名 XML 元素及其全部嵌套子树。
func SkipXMLElement(dec *xml.Decoder, localName string) error {
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == localName {
				depth++
			}
		case xml.EndElement:
			if t.Name.Local == localName {
				depth--
			}
		}
	}
	return nil
}
