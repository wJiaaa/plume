// registry_terminal.go 按 (pluginID, instanceGen) 精准投递通用流式终端下行事件（terminal.stream_event）。
package pluginhost

import (
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// SendTerminalStreamEventToGeneration 按 (pluginID, instanceGen) 精准投递流式终端事件（覆盖 activeInst 与 ep.retired）。
func (h *Host) SendTerminalStreamEventToGeneration(pluginID string, instanceGen uint64, ev pluginapi.TerminalStreamEvent) error {
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return err
	}
	ep.mu.Lock()
	var inst *runningInstance
	if instanceGen == 0 {
		if ep.state == StateReady && ep.activeInst != nil && ep.activeInst.transport != nil {
			inst = ep.activeInst
		}
	} else if ep.activeInst != nil && ep.activeInst.instanceGen == instanceGen && ep.activeInst.transport != nil {
		inst = ep.activeInst
	} else {
		for _, ri := range ep.retired {
			if ri.instanceGen == instanceGen && ri.transport != nil {
				inst = ri
				break
			}
		}
	}
	ep.mu.Unlock()
	if inst == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance is not running")
	}
	return inst.transport.SendTerminalStreamEvent(ev)
}

// SendAudioIOEventToGeneration 按 (pluginID, instanceGen) 精准投递通用音频流事件（覆盖 activeInst 与 ep.retired）。
func (h *Host) SendAudioIOEventToGeneration(pluginID string, instanceGen uint64, ev pluginapi.AudioIOEvent) error {
	ep, err := h.lookupExternal(pluginID)
	if err != nil {
		return err
	}
	ep.mu.Lock()
	var inst *runningInstance
	if instanceGen == 0 {
		if ep.state == StateReady && ep.activeInst != nil && ep.activeInst.transport != nil {
			inst = ep.activeInst
		}
	} else if ep.activeInst != nil && ep.activeInst.instanceGen == instanceGen && ep.activeInst.transport != nil {
		inst = ep.activeInst
	} else {
		for _, ri := range ep.retired {
			if ri.instanceGen == instanceGen && ri.transport != nil {
				inst = ri
				break
			}
		}
	}
	ep.mu.Unlock()
	if inst == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin instance is not running")
	}
	return inst.transport.SendAudioIOEvent(ev)
}
