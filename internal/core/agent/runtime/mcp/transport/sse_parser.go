// sse_parser.go 实现带单行与单帧字节上限防 OOM 的标准 Server-Sent Events（SSE）流式解析器，兼容 LF 与 CRLF 换行。
package transport

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

// ErrSSEFrameTooLarge 表示单行或单个 SSE 事件累计 data 字节数超过允许上限。
var ErrSSEFrameTooLarge = errors.New("mcp sse: event frame exceeds maximum size")

// SSEEvent 表示从 text/event-stream 解析出的单个完整事件帧。
type SSEEvent struct {
	Event string
	Data  string
	ID    string
	Retry string
}

// ParseSSEStream 持续读取 SSE 字节流（默认帧上限 MaxRPCFrameBytes），每完成一个事件帧即回调 onEvent；读至 EOF 返回 nil。
func ParseSSEStream(r io.Reader, onEvent func(SSEEvent) error) error {
	return ParseSSEStreamLimited(r, MaxRPCFrameBytes, onEvent)
}

// ParseSSEStreamLimited 使用指定单帧上限 maxBytes 解析 SSE 字节流；单行或单事件累计 data 超限立即报错中止流。
func ParseSSEStreamLimited(r io.Reader, maxBytes int, onEvent func(SSEEvent) error) error {
	if maxBytes <= 0 {
		maxBytes = MaxRPCFrameBytes
	}
	// 单行额外预留 64 字节容纳 "data: " 前缀与 CRLF，精确载荷大小仍受 frameBytes <= maxBytes 硬限制。
	lineMax := maxBytes + 64
	reader := bufio.NewReaderSize(r, 64*1024)

	var eventName string
	var eventID string
	var retry string
	var dataLines []string
	var frameBytes int

	flush := func() error {
		if len(dataLines) == 0 && !hasSSEMeta(eventName, eventID, retry) {
			return nil
		}
		ev := SSEEvent{
			Event: eventName,
			Data:  strings.Join(dataLines, "\n"),
			ID:    eventID,
			Retry: retry,
		}
		eventName = ""
		retry = ""
		dataLines = dataLines[:0]
		frameBytes = 0
		return onEvent(ev)
	}

	for {
		line, err := readSSELineBounded(reader, lineMax)
		if errors.Is(err, ErrSSEFrameTooLarge) {
			return err
		}
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if ferr := flush(); ferr != nil {
					return ferr
				}
			} else if !strings.HasPrefix(line, ":") {
				field, val := splitSSEField(line)
				switch field {
				case "event":
					eventName = val
				case "data":
					add := len(val)
					if len(dataLines) > 0 {
						add++ // 计入多行 data 拼接时的 '\n'
					}
					if frameBytes+add > maxBytes {
						return ErrSSEFrameTooLarge
					}
					frameBytes += add
					dataLines = append(dataLines, val)
				case "id":
					if !strings.ContainsRune(val, 0) {
						eventID = val
					}
				case "retry":
					retry = val
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return flush()
			}
			return err
		}
	}
}

func hasSSEMeta(eventName, eventID, retry string) bool {
	return eventName != "" || eventID != "" || retry != ""
}

func splitSSEField(line string) (string, string) {
	idx := strings.IndexByte(line, ':')
	if idx < 0 {
		return line, ""
	}
	val := line[idx+1:]
	return line[:idx], strings.TrimPrefix(val, " ")
}

func readSSELineBounded(r *bufio.Reader, maxBytes int) (string, error) {
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(out)+len(frag) > maxBytes {
			return "", ErrSSEFrameTooLarge
		}
		out = append(out, frag...)
		if err == nil {
			return string(out), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return string(out), err
	}
}
