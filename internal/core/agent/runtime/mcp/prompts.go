// prompts.go 实现 /mcp:<srv>:<prompt> 斜杠命令列举、参数解析绑定与 prompts/get 展开。
package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/transport"
)

// ExpandedPrompt 表示 /mcp:<srv>:<prompt> 展开后的最终发送文本与展示命令串。
type ExpandedPrompt struct {
	CommandName string
	Text        string
	DisplayText string
}

// ListPromptCommands 按服务配置顺序返回所有已连接服务的唯一 /mcp:<srv>:<prompt> 命令清单。
func (m *Manager) ListPromptCommands() []PromptCommand {
	m.mu.RLock()
	order := append([]string(nil), m.order...)
	slotsCopy := make([]*slot, 0, len(order))
	for _, id := range order {
		if sl, ok := m.slots[id]; ok {
			slotsCopy = append(slotsCopy, sl)
		}
	}
	m.mu.RUnlock()

	var groups []content.ServerPrompts
	for _, sl := range slotsCopy {
		sl.mu.Lock()
		connected := sl.state == StateConnected
		srvID := sl.server.ID
		srvName := sl.server.Name
		prompts := append([]content.PromptTemplate(nil), sl.prompts...)
		sl.mu.Unlock()
		if !connected || len(prompts) == 0 {
			continue
		}
		groups = append(groups, content.ServerPrompts{
			ServerID:   srvID,
			ServerName: srvName,
			Prompts:    prompts,
		})
	}
	return content.BuildPromptCommands(groups)
}

// ExpandPromptCommand 按命令名（如 "mcp:github:review"）与参数文本绑定参数并调用对应服务的 prompts/get。
func (m *Manager) ExpandPromptCommand(ctx context.Context, commandName, rest string) (ExpandedPrompt, error) {
	cleanName := strings.TrimPrefix(strings.TrimSpace(commandName), "/")
	cmds := m.ListPromptCommands()
	var found *PromptCommand
	for i := range cmds {
		if cmds[i].CommandName == cleanName {
			found = &cmds[i]
			break
		}
	}
	if found == nil {
		return ExpandedPrompt{}, fmt.Errorf("MCP prompt command %q is not available", cleanName)
	}
	args, missing := content.BindPromptArguments(found.Template.Arguments, rest)
	if len(missing) > 0 {
		return ExpandedPrompt{}, fmt.Errorf("missing required prompt arguments for /%s: %s", cleanName, strings.Join(missing, ", "))
	}

	text, err := m.GetPrompt(ctx, found.ServerID, found.Template.Prompt, args)
	if err != nil {
		return ExpandedPrompt{}, err
	}
	display := "/" + cleanName
	if trimmedRest := strings.TrimSpace(rest); trimmedRest != "" {
		display += " " + trimmedRest
	}
	return ExpandedPrompt{
		CommandName: cleanName,
		Text:        text,
		DisplayText: display,
	}, nil
}

// ExpandSlashInput 解析完整用户输入（形如 "/mcp:<srv>:<prompt> args..."）并展开提示词正文。
func (m *Manager) ExpandSlashInput(ctx context.Context, rawInput string) (ExpandedPrompt, bool, error) {
	cmdName, rest, ok := content.ParseSlashCommand(rawInput)
	if !ok {
		return ExpandedPrompt{}, false, nil
	}
	res, err := m.ExpandPromptCommand(ctx, cmdName, rest)
	return res, true, err
}

// GetPrompt 向指定已连接服务发送 prompts/get 请求并将返回消息数组展开为纯文本。
func (m *Manager) GetPrompt(ctx context.Context, serverID, promptName string, args map[string]string) (string, error) {
	m.mu.RLock()
	sl := m.slots[serverID]
	m.mu.RUnlock()
	if sl == nil {
		return "", errors.New("mcp server is not connected")
	}
	sl.mu.Lock()
	st := sl.state
	client := sl.client
	sl.mu.Unlock()
	if st != StateConnected || client == nil {
		return "", errors.New("mcp server is not connected")
	}
	msgs, err := client.GetPrompt(ctx, promptName, args, m.callTimeout)
	if err != nil {
		return "", fmt.Errorf("%s", sanitizeSlotText(sl, err.Error()))
	}
	raw := make([]map[string]any, len(msgs))
	for i, msg := range msgs {
		raw[i] = map[string]any{
			"role":    msg.Role,
			"content": msg.Content,
		}
	}
	return content.FormatPromptMessages(raw), nil
}

func (m *Manager) fetchPrompts(ctx context.Context, client *transport.Client) ([]content.PromptTemplate, error) {
	rawList, err := client.ListPrompts(ctx, m.connectTimeout)
	if err != nil {
		return nil, err
	}
	out := make([]content.PromptTemplate, 0, len(rawList))
	for _, p := range rawList {
		desc := p.Description
		if desc == "" {
			desc = p.Title
		}
		if desc == "" {
			desc = p.Name
		}
		args := make([]content.PromptArg, 0, len(p.Arguments))
		for _, a := range p.Arguments {
			args = append(args, content.PromptArg{
				Name:        a.Name,
				Description: a.Description,
				Required:    a.Required,
			})
		}
		out = append(out, content.PromptTemplate{
			Prompt:      p.Name,
			Description: desc,
			Arguments:   args,
		})
	}
	return out, nil
}
