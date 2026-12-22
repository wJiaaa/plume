// transport_terminal.go 实现宿主向外部插件发送通用流式终端下行通知（terminal.stream_event）的编码与发送入口。
package transport

import (
	"encoding/json"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// SendTerminalStreamEvent 编码并经普通业务通道发送通用流式终端下行事件（terminal.stream_event）。
func (t *HostTransport) SendTerminalStreamEvent(ev pluginapi.TerminalStreamEvent) error {
	if ev.StreamID == "" || ev.Kind == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "streamId and kind are required")
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode terminal.stream_event")
	}
	if _, err := pluginapi.DecodeTerminalStreamEvent(raw); err != nil {
		return err
	}
	if len(raw) > pluginapi.MaxFrameBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "terminal.stream_event exceeds frame size limit")
	}
	return t.sendNotify(nil, pluginapi.OpTerminalStreamEvent, raw, false)
}
