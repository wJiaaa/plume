// result.go 实现 MCP 工具结果的多模态分级、嵌入文档限量落盘（≤16 份/≤64MiB、禁外链下载）、
// 结构化结果去重与超长文本中间截断 + scratch spill 落盘。
package content

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"plume/internal/core/workspace/scratch"
)

var allowedModelImageTypes = map[string]string{
	"image/png":  "png",
	"image/jpeg": "jpeg",
	"image/webp": "webp",
	"image/gif":  "gif",
}

// ResultInput 封装服务端返回的工具结果原始块。
type ResultInput struct {
	Content           []map[string]any
	StructuredContent any
	ToolResult        any
}

// ResultDeps 提供结果处理阶段可选的会话落盘与命名依赖。
type ResultDeps struct {
	SessionID   string
	Scratch     *scratch.Manager
	Documents   *DocumentStore
	ReaderTool  string
	SpillTextFn func(tool, content string) (*SpillRef, error)
}

// ProcessToolResult 将 MCP 原始结果转换为交付模型与界面的规范化结构。
func ProcessToolResult(in ResultInput, deps ResultDeps) ProcessedResult {
	blocks := in.Content
	if len(blocks) == 0 && in.ToolResult != nil {
		if raw, err := json.Marshal(in.ToolResult); err == nil {
			blocks = []map[string]any{{"type": "text", "text": string(raw)}}
		}
	}

	var parts []string
	var res ProcessedResult
	docTotalBytes := 0

	for _, block := range blocks {
		if block == nil {
			continue
		}
		typ, _ := block["type"].(string)
		switch typ {
		case "text":
			if text, ok := block["text"].(string); ok {
				parts = append(parts, text)
			}
		case "image":
			if data, ok := block["data"].(string); ok {
				mime, _ := block["mimeType"].(string)
				if mime == "" {
					mime = "image/png"
				}
				handleImageBlock(data, mime, deps, &res, &parts)
			}
		case "audio":
			mime, _ := block["mimeType"].(string)
			if mime == "" {
				mime = "audio"
			}
			parts = append(parts, fmt.Sprintf("[audio (%s, %s) omitted: Plume does not pass audio to the model]", mime, formatB64Size(block["data"])))
		case "resource":
			resMap, _ := block["resource"].(map[string]any)
			handleEmbeddedResource(resMap, deps, &res, &parts, &docTotalBytes)
		case "resource_link":
			// 严禁自动下载外链 URL，仅输出文本链接描述。
			if _, ok := block["uri"].(string); ok {
				parts = append(parts, formatResourceLink(block))
			}
		default:
			parts = append(parts, fmt.Sprintf("[content of type %q omitted: Plume does not understand it]", typ))
		}
	}

	if in.StructuredContent != nil {
		wanted := stableJSON(in.StructuredContent)
		present := false
		for _, p := range parts {
			var parsed any
			if json.Unmarshal([]byte(p), &parsed) == nil && stableJSON(parsed) == wanted {
				present = true
				break
			}
		}
		if !present {
			if raw, err := json.Marshal(in.StructuredContent); err == nil {
				parts = append(parts, "structuredContent: "+string(raw))
			}
		}
	}

	joined := strings.Join(parts, "\n\n")
	if joined == "" && len(res.Images) == 0 {
		joined = "(the server returned no content)"
	}
	boundedText, spillRef := boundResultText(joined, deps)
	res.Output = boundedText
	res.Spill = spillRef
	return res
}

func handleImageBlock(data, mime string, deps ResultDeps, res *ProcessedResult, parts *[]string) {
	estBytes := EstimateB64Bytes(data)
	if estBytes > MaxImageBytes {
		*parts = append(*parts, fmt.Sprintf("[image (%s, %s) omitted: over the 5 MB limit]", mime, FormatSize(estBytes)))
		return
	}
	ext, ok := allowedModelImageTypes[mime]
	if !ok {
		*parts = append(*parts, fmt.Sprintf("[image (%s, %s) omitted: Plume passes only PNG, JPEG, GIF and WebP images to the model]", mime, FormatSize(estBytes)))
		return
	}
	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(decoded) == 0 {
		*parts = append(*parts, fmt.Sprintf("[image (%s) omitted: invalid base64 image data]", mime))
		return
	}
	byteLen := len(decoded)
	if byteLen > MaxImageBytes {
		*parts = append(*parts, fmt.Sprintf("[image (%s, %s) omitted: over the 5 MB limit]", mime, FormatSize(byteLen)))
		return
	}
	if byteLen <= InlineImageBytes {
		res.Images = append(res.Images, ImageBlock{Data: data, MimeType: mime})
		return
	}

	savedPath := ""
	if deps.Scratch != nil && deps.SessionID != "" {
		if p, serr := deps.Scratch.SaveMCPImage(deps.SessionID, ext, decoded); serr == nil {
			savedPath = p
		}
	}
	shownData := data
	if savedPath != "" {
		// 中图已落盘至 mcp-images/，清空内存与序列化载荷中的重复大段 Base64。
		shownData = ""
	}
	res.ShownImages = append(res.ShownImages, ImageBlock{Data: shownData, MimeType: mime, Path: savedPath})
	if savedPath != "" {
		action := "open that file"
		if deps.ReaderTool != "" {
			action = fmt.Sprintf("`%s` that path", deps.ReaderTool)
		}
		*parts = append(*parts, fmt.Sprintf("[image (%s, %s) not attached inline to save context; it is shown to the user and saved at %s — %s if you need to look at it]", mime, FormatSize(byteLen), savedPath, action))
		return
	}
	*parts = append(*parts, fmt.Sprintf("[image (%s, %s) not attached inline to save context; it is shown to the user]", mime, FormatSize(byteLen)))
}

func handleEmbeddedResource(resource map[string]any, deps ResultDeps, res *ProcessedResult, parts *[]string, docTotalBytes *int) {
	if resource == nil {
		*parts = append(*parts, "[resource]")
		return
	}
	uri, _ := resource["uri"].(string)
	mime, _ := resource["mimeType"].(string)
	if text, ok := resource["text"].(string); ok {
		mimeNote := ""
		if mime != "" {
			mimeNote = fmt.Sprintf(" (%s)", mime)
		}
		*parts = append(*parts, fmt.Sprintf("[resource %s%s]\n%s", uri, mimeNote, text))
		return
	}
	if blob, ok := resource["blob"].(string); ok {
		if strings.HasPrefix(mime, "image/") {
			handleImageBlock(blob, mime, deps, res, parts)
			return
		}
		byteLen := EstimateB64Bytes(blob)
		var saved *DocumentRef
		if deps.Documents != nil && deps.SessionID != "" &&
			len(res.Documents) < MaxDocuments &&
			*docTotalBytes+byteLen <= MaxDocumentBytes {
			if ref, err := deps.Documents.Save(deps.SessionID, uri, mime, blob); err == nil && ref != nil {
				saved = ref
				*docTotalBytes += ref.Bytes
			}
		}
		labelMime := mime
		if labelMime == "" {
			labelMime = "binary"
		}
		if saved != nil {
			res.Documents = append(res.Documents, *saved)
			*parts = append(*parts, fmt.Sprintf("[resource %s (%s, %s) is available in the user's document preview]", uri, labelMime, FormatSize(saved.Bytes)))
			return
		}
		*parts = append(*parts, fmt.Sprintf("[resource %s (%s, %s) is binary and not shown]", uri, labelMime, formatB64Size(blob)))
		return
	}
	*parts = append(*parts, fmt.Sprintf("[resource %s]", uri))
}

func formatResourceLink(block map[string]any) string {
	uri, _ := block["uri"].(string)
	name, _ := block["title"].(string)
	if name == "" {
		name, _ = block["name"].(string)
	}
	if name == "" {
		name = uri
	}
	mimePart := ""
	if mime, ok := block["mimeType"].(string); ok && mime != "" {
		mimePart = fmt.Sprintf(" (%s)", mime)
	}
	descPart := ""
	if desc, ok := block["description"].(string); ok && desc != "" {
		descPart = " — " + desc
	}
	return fmt.Sprintf("[resource link] %s%s%s: %s", name, mimePart, descPart, uri)
}

func boundResultText(text string, deps ResultDeps) (string, *SpillRef) {
	runes := []rune(text)
	if len(runes) <= ResultChars {
		return text, nil
	}
	var spill *SpillRef
	if deps.SpillTextFn != nil {
		if ref, err := deps.SpillTextFn("mcp", text); err == nil && ref != nil {
			spill = ref
		}
	} else if deps.Scratch != nil && deps.SessionID != "" {
		if meta, err := deps.Scratch.Artifacts().Keep(deps.SessionID, "mcp", text); err == nil {
			p, _ := deps.Scratch.ResolveSafePath(deps.SessionID, "spill/"+meta.ID+".txt")
			spill = &SpillRef{
				Address:    "artifact://" + meta.ID,
				Path:       p,
				Characters: meta.Characters,
			}
		}
	}

	where := "ask the tool for less — a narrower query or a page — if you need the middle"
	if spill != nil {
		readAction := "read it"
		if deps.ReaderTool != "" {
			readAction = fmt.Sprintf("`%s` it with offset", deps.ReaderTool)
		}
		where = fmt.Sprintf("the full result is saved at %s — %s if you need the middle", spill.Address, readAction)
	}
	makeNote := func(omitted int) string {
		return fmt.Sprintf("\n\n… [%d of %d characters omitted by Plume (limit %d); %s.] …\n\n", omitted, len(runes), ResultChars, where)
	}
	keep := ResultChars - utf8.RuneCountInString(makeNote(len(runes)))
	if keep < 200 {
		keep = 200
	}
	head := int(math.Floor(float64(keep) * 0.8))
	tail := keep - head
	omitted := len(runes) - head - tail
	if omitted <= 0 {
		return text, spill
	}
	out := string(runes[:head]) + makeNote(omitted) + string(runes[len(runes)-tail:])
	return out, spill
}

func stableJSON(v any) string {
	switch cur := v.(type) {
	case []any:
		items := make([]string, len(cur))
		for i, x := range cur {
			items[i] = stableJSON(x)
		}
		return "[" + strings.Join(items, ",") + "]"
	case map[string]any:
		keys := make([]string, 0, len(cur))
		for k := range cur {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pairs := make([]string, len(keys))
		for i, k := range keys {
			kb, _ := json.Marshal(k)
			pairs[i] = string(kb) + ":" + stableJSON(cur[k])
		}
		return "{" + strings.Join(pairs, ",") + "}"
	default:
		b, _ := json.Marshal(cur)
		return string(b)
	}
}

// EstimateB64Bytes 在实际 Base64 解码前估算原始二进制字节上界，用于大载荷前置限流防 OOM。
func EstimateB64Bytes(data string) int {
	n := (len(data) * 3) / 4
	if strings.HasSuffix(data, "==") {
		n -= 2
	} else if strings.HasSuffix(data, "=") {
		n--
	}
	if n < 0 {
		return 0
	}
	return n
}

func formatB64Size(raw any) string {
	s, ok := raw.(string)
	if !ok {
		return "unknown size"
	}
	return FormatSize(EstimateB64Bytes(s))
}

// FormatSize 将字节数格式化为 KiB 或 MB 可读串。
func FormatSize(bytes int) string {
	if bytes >= 1024*1024 {
		return fmt.Sprintf("%.1f MB", float64(bytes)/1024.0/1024.0)
	}
	kib := int(math.Ceil(float64(bytes) / 1024.0))
	return fmt.Sprintf("%d KiB", kib)
}
