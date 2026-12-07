package prompt

import (
	"strings"
	"testing"
)

func TestBuildSectionsWorkspaceChatSandboxGuidance(t *testing.T) {
	findWS := func(in SystemPromptInput) string {
		for _, sec := range BuildSections(in) {
			if sec.ID == "workspace" {
				return sec.Text
			}
		}
		t.Fatal("missing workspace section")
		return ""
	}

	chatText := findWS(SystemPromptInput{
		CWD:           "/Users/demo/Plume/Workspaces/chat-abc123",
		ChatWorkspace: true,
		ScratchDir:    "/Users/demo/.plume-mygo/scratch/abc123",
	})
	if !strings.Contains(chatText, "Current working directory (session workspace): /Users/demo/Plume/Workspaces/chat-abc123") {
		t.Fatalf("聊天临时工作区提示词格式不符：%s", chatText)
	}
	if !strings.Contains(chatText, "isolated temporary workspace") || !strings.Contains(chatText, "Do not invent external directories") {
		t.Fatalf("聊天临时工作区提示词应明确禁止向外部乱建目录：%s", chatText)
	}

	projText := findWS(SystemPromptInput{
		CWD:           "/Users/demo/code/myproj",
		ChatWorkspace: false,
	})
	if !strings.Contains(projText, "Current working directory: /Users/demo/code/myproj") || strings.Contains(projText, "session workspace") {
		t.Fatalf("普通项目提示词不应混入 session workspace 描述：%s", projText)
	}
}
