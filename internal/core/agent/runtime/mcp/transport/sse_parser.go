// sse_parser.go 实现标准 Server-Sent Events（SSE）流式事件帧解析器，兼容 LF 与 CRLF 换行。
package transport

import (
	"bufio"
	"io"
	"strings"
)

// SSEEvent 表示从 text/event-stream 解析出的单个完整事件帧。
type SSEEvent struct {
	Event string
	Data  string
	ID    string
	Retry string
}

// ParseSSEStream 持续读取 SSE 字节流，每完成一个事件帧即回调 onEvent；读至 EOF 返回 nil。
func ParseSSEStream(r io.Reader, onEvent func(SSEEvent) error) error {
	reader := bufio.NewReaderSize(r, 64*1024)
	var eventName string
	var eventID string
	var retry string
	var dataLines []string

	flush := func() error {
		if len(dataLines) == 0 && eventName == "" && eventID == "" && retry == "" {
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
		if ev.Data == "" && ev.Event == "" {
			return nil
		}
		return onEvent(ev)
	}

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if ferr := flush(); ferr != nil {
					return ferr
				}
			} else if !strings.HasPrefix(line, ":") {
				field := line
				val := ""
				if idx := strings.IndexByte(line, ':'); idx >= 0 {
					field = line[:idx]
					val = line[idx+1:]
					if strings.HasPrefix(val, " ") {
						val = val[1:]
					}
				}
				switch field {
				case "event":
					eventName = val
				case "data":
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
