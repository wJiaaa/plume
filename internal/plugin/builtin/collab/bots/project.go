// project.go 让群绑定一个项目目录：成员会话在项目目录里启动，像私聊一样读写文件、跑命令；
// 拍档自己目录里的 PLUME.md 和技能这时不会被加载，身份、指令、记忆与启用的技能清单改由系统提示带上，变了就在下一轮输入里补最新的。
package bots

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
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

// homeAndBrief 重写拍档目录，并返回目录与绑了项目目录时放进系统提示的身份说明（见 projectBrief）。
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
	return home, p.projectBrief(b, memory, host.Locale()), nil
}

// currentBrief 读出拍档此刻的身份说明，用来判断成员会话手里的是否已经过时。
func (p *botsPlugin) currentBrief(ctx context.Context, host *pluginsdk.Host, b Bot) (string, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()
	memory, err := p.loadMemory(ctx, host, b.ID)
	if err != nil {
		return "", err
	}
	return p.projectBrief(b, memory, host.Locale()), nil
}

// projectBrief 是绑了项目目录的成员会话拿到的身份说明：renderBrief 之后附上拍档启用的技能清单。
// 核心只按工作目录发现技能，在项目里找不到拍档目录下的技能，只能列出路径让它用到时自己读；没绑项目时核心照常发现，不走这里。
// 调用方须持有 opMu，技能目录的读写都在这把锁下。
func (p *botsPlugin) projectBrief(b Bot, memory []string, locale string) string {
	return renderBrief(b, memory, locale) + skillIndex(p.homeRoot, b.ID, locale)
}

// skillIndex 列出拍档启用的技能：名字、描述与 SKILL.md 的绝对路径；没有启用的技能或读不到目录时返回空串。
func skillIndex(root, botID, locale string) string {
	res, err := listSkills(root, botID)
	if err != nil {
		return ""
	}
	en := pluginapi.NormalizeLocale(locale) == pluginapi.LocaleEn
	var sb strings.Builder
	for _, s := range res.Skills {
		if !s.Enabled {
			continue
		}
		path := filepath.Join(root, botID, skillsDir, s.Name, skillFileName)
		if en {
			fmt.Fprintf(&sb, "- %s: %s (%s)\n", s.Name, oneLine(s.Description), path)
		} else {
			fmt.Fprintf(&sb, "- %s：%s（%s）\n", s.Name, oneLine(s.Description), path)
		}
	}
	if sb.Len() == 0 {
		return ""
	}
	if en {
		return "\n## Your skills\n\nYou are working in the project directory, so your own skills are not loaded automatically. Read a skill's SKILL.md before using it:\n\n" + sb.String()
	}
	return "\n## 你的技能\n\n你在项目目录里干活，自己的技能不会自动加载。用到哪个，先读它的 SKILL.md：\n\n" + sb.String()
}

// briefSum 是身份与记忆内容的短指纹，存在成员记录里，比对时不必保存全文。
func briefSum(brief string) string {
	if brief == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(brief))
	return hex.EncodeToString(sum[:8])
}
