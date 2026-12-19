// project.go 让群绑定一个项目目录：成员会话在项目目录里启动，像私聊一样读写文件、跑命令；
// 拍档自己目录里的 PLUME.md 这时不会被加载，身份、指令与记忆改由系统提示带上，变了就在下一轮输入里补最新的。
package bots

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const errProjectDir = "project directory must be an existing absolute directory"

// memberWorkspace 是成员会话的启动位置：绑定了项目目录时在项目里，否则在拍档自己的目录里。
type memberWorkspace struct {
	dir, projectID string
}

func (g Group) workspace() memberWorkspace {
	return memberWorkspace{dir: g.ProjectDir, projectID: g.ProjectID}
}

// cleanProjectDir 校验并规整项目目录：空串表示不绑定，否则必须是已存在的绝对路径目录。
func cleanProjectDir(raw string) (string, error) {
	dir := strings.TrimSpace(raw)
	if dir == "" {
		return "", nil
	}
	if !filepath.IsAbs(dir) {
		return "", invalid(errProjectDir)
	}
	dir = filepath.Clean(dir)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", invalid(errProjectDir)
	}
	return dir, nil
}

// resolveWorkspace 按补丁算出群的新工作位置；目录没变时只更新项目 ID，不用重开成员会话。
func resolveWorkspace(cur memberWorkspace, dir, projectID *string) (memberWorkspace, error) {
	next := cur
	if dir != nil {
		clean, err := cleanProjectDir(*dir)
		if err != nil {
			return cur, err
		}
		next.dir = clean
	}
	if projectID != nil {
		next.projectID = strings.TrimSpace(*projectID)
	}
	if next.dir == "" {
		next.projectID = ""
	}
	return next, nil
}

// homeAndBrief 重写拍档目录，并返回目录与拍档的身份、指令和记忆（绑了项目目录的成员会话靠它认出自己）。
func (p *botsPlugin) homeAndBrief(ctx context.Context, host *pluginsdk.Host, b Bot) (string, string, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	memory, err := p.loadMemory(ctx, host, b.ID)
	if err != nil {
		return "", "", err
	}
	home, err := writeHome(p.homeRoot, b, memory, host.Locale())
	if err != nil {
		return "", "", err
	}
	return home, renderBrief(b, memory, host.Locale()), nil
}

// currentBrief 读出拍档此刻的身份、指令和记忆，用来判断成员会话手里的是否已经过时。
func (p *botsPlugin) currentBrief(ctx context.Context, host *pluginsdk.Host, b Bot) (string, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	memory, err := p.loadMemory(ctx, host, b.ID)
	if err != nil {
		return "", err
	}
	return renderBrief(b, memory, host.Locale()), nil
}

// briefSum 是身份与记忆内容的短指纹，存在成员记录里，比对时不必保存全文。
func briefSum(brief string) string {
	if brief == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(brief))
	return hex.EncodeToString(sum[:8])
}
