// home.go 在 os.OpenRoot 目录边界内建立拍档目录、原子重写 .plume/config.json，
// 并渲染拍档角色职责、私人记忆与技能贡献文本。
package bots

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	configDirName  = ".plume"
	configFileName = "config.json"

	maxRoleDutyChunks = 9
	maxMemoryChunks   = 5
	maxSkillsChunks   = 2
)

func errHomeUnavailable() error {
	return pluginapi.NewError(pluginapi.CodeDependencyMissing, "bots home directory is not configured")
}

// writeHome 确保 <root>/<id>/.plume 存在并原子重写 .plume/config.json；
// 拍档角色职责与记忆统一经声明式 RoleDecl 与 model.context 注入，绝不写入工作目录 PLUME.md。
func writeHome(root string, b Bot) (string, error) {
	root = strings.TrimSpace(root)
	if root == "" || !filepath.IsAbs(root) {
		return "", errHomeUnavailable()
	}
	if !validBotID(b.ID) {
		return "", invalid("invalid bot id")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer r.Close()
	for _, dir := range []string{b.ID, b.ID + "/" + configDirName} {
		if err := r.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	cfg, err := renderConfig(b.Permission)
	if err != nil {
		return "", err
	}
	if err := writeAtomicInRoot(r, b.ID+"/"+configDirName, configFileName, cfg); err != nil {
		return "", err
	}
	return filepath.Join(root, b.ID), nil
}

// removeHome 尽力删除刚建好却未能完成创建的拍档目录（只用于新建失败的回滚）。
func removeHome(root, id string) {
	if strings.TrimSpace(root) == "" || !validBotID(id) {
		return
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer r.Close()
	_ = r.RemoveAll(id)
}

// renderRoleDuty 渲染拍档的身份行、可选描述与自定义指令正文。
func renderRoleDuty(b Bot, locale string) string {
	en := pluginapi.NormalizeLocale(locale) == pluginapi.LocaleEn
	var sb strings.Builder
	if en {
		fmt.Fprintf(&sb, "# %s\n\nYou are \"%s\", a partner the user created in Plume. Answer as %s.\n", b.Name, b.Name, b.Name)
	} else {
		fmt.Fprintf(&sb, "# %s\n\n你是「%s」，是用户在 Plume 里创建的拍档。请以「%s」的身份回答。\n", b.Name, b.Name, b.Name)
	}
	if b.Description != "" {
		fmt.Fprintf(&sb, "\n> %s\n", b.Description)
	}
	if b.Instructions != "" {
		sb.WriteString("\n")
		sb.WriteString(b.Instructions)
		sb.WriteString("\n")
	}
	return strings.TrimSpace(sb.String())
}

// renderMemoryContribution 渲染拍档私人长期记忆（或关闭提示）及 remember 工具规则；
// 由调用方经 splitContributionChunksUTF8 按 <= 8 KiB 多段分片注入，绝不静默裁切也不指向未授权的外部 URI。
func renderMemoryContribution(b Bot, memory []string, locale string) string {
	en := pluginapi.NormalizeLocale(locale) == pluginapi.LocaleEn
	var full strings.Builder
	writeMemorySection(&full, b.MemoryOff, memory, en)
	return strings.TrimSpace(full.String())
}

// renderSkillsContribution 渲染拍档技能使用说明；当会话位于工作项目目录时附带拍档已启用技能路径索引。
func renderSkillsContribution(root, botID string, inProject bool, locale string) string {
	en := pluginapi.NormalizeLocale(locale) == pluginapi.LocaleEn
	var sb strings.Builder
	if en {
		sb.WriteString("## Skills\n\nWhen you work out an approach you will need again, propose it as a skill draft with propose_skill. It takes effect only after the user confirms it.")
	} else {
		sb.WriteString("## 技能\n\n摸索出以后还会用到的做法时，用 propose_skill 提成技能草稿；用户确认后才会生效。")
	}
	if inProject {
		if idx := strings.TrimSpace(skillIndex(root, botID, locale)); idx != "" {
			sb.WriteString("\n\n")
			sb.WriteString(idx)
		}
	}
	return strings.TrimSpace(sb.String())
}

// splitContributionChunksUTF8 将长文本按 UTF-8 字符与换行边界拆分为若干 <= maxChunkBytes 的确定性分段贡献，
// 绝不静默丢弃用户显式配置正文；若仍超出 maxChunks 绝对上限，在末段附带显式可见截断提示。
func splitContributionChunksUTF8(baseKey, text string, maxChunkBytes, maxChunks int, en bool) []pluginapi.ContextContribution {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || maxChunkBytes <= 0 || maxChunks <= 0 {
		return nil
	}
	if len(trimmed) <= maxChunkBytes {
		return []pluginapi.ContextContribution{{
			Key:      baseKey,
			Lifetime: pluginapi.ContextLifetimeEpoch,
			Text:     trimmed,
		}}
	}
	out := make([]pluginapi.ContextContribution, 0, min(maxChunks, (len(trimmed)/maxChunkBytes)+1))
	rest := trimmed
	for i := 0; i < maxChunks && rest != ""; i++ {
		key := baseKey
		if i > 0 {
			key = fmt.Sprintf("%s.%d", baseKey, i+1)
		}
		if len(rest) <= maxChunkBytes {
			out = append(out, pluginapi.ContextContribution{
				Key:      key,
				Lifetime: pluginapi.ContextLifetimeEpoch,
				Text:     rest,
			})
			rest = ""
			break
		}
		if i == maxChunks-1 {
			notice := formatExplicitTruncationNotice(len(rest), en)
			bodyLimit := maxChunkBytes - len(notice)
			if bodyLimit < 0 {
				bodyLimit = 0
			}
			cut := chooseUTF8ChunkSplit(rest, bodyLimit)
			omitted := len(rest) - cut
			notice = formatExplicitTruncationNotice(omitted, en)
			for cut > 0 && cut+len(notice) > maxChunkBytes {
				cut = chooseUTF8ChunkSplit(rest, maxChunkBytes-len(notice))
				omitted = len(rest) - cut
				notice = formatExplicitTruncationNotice(omitted, en)
			}
			chunk := strings.TrimRight(rest[:cut], " \t\r\n") + notice
			out = append(out, pluginapi.ContextContribution{
				Key:      key,
				Lifetime: pluginapi.ContextLifetimeEpoch,
				Text:     chunk,
			})
			rest = ""
			break
		}
		cut := chooseUTF8ChunkSplit(rest, maxChunkBytes)
		if cut <= 0 {
			break
		}
		part := strings.TrimRight(rest[:cut], " \t\r\n")
		if part != "" {
			out = append(out, pluginapi.ContextContribution{
				Key:      key,
				Lifetime: pluginapi.ContextLifetimeEpoch,
				Text:     part,
			})
		}
		rest = strings.TrimLeft(rest[cut:], " \t\r\n")
	}
	return out
}

func chooseUTF8ChunkSplit(s string, limit int) int {
	if limit <= 0 {
		return 0
	}
	if len(s) <= limit {
		return len(s)
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if nl := strings.LastIndexByte(s[:cut], '\n'); nl > cut/2 {
		return nl + 1
	}
	return cut
}

func formatExplicitTruncationNotice(omittedBytes int, en bool) string {
	if en {
		return fmt.Sprintf("\n\n[Truncated: %d bytes omitted due to context chunk limit.]", omittedBytes)
	}
	return fmt.Sprintf("\n\n[已截断：超出上下文分段上限，省略 %d 字节。]", omittedBytes)
}

// writeMemorySection 写「记忆」一节：关掉时让它别记，开着时列出记得的事并说明怎么记。
func writeMemorySection(sb *strings.Builder, off bool, memory []string, en bool) {
	switch {
	case off && en:
		sb.WriteString("\n## Memory\n\nThe user turned off your memory. Do not try to remember things across chats, and do not use the learn or remember tools.\n")
		return
	case off:
		sb.WriteString("\n## 记忆\n\n用户关掉了你的记忆：不要试图跨对话记住事情，也不要用 learn 或 remember 工具。\n")
		return
	case en:
		sb.WriteString("\n## Memory\n\n")
		if len(memory) > 0 {
			sb.WriteString("What you remember from earlier chats. Use it when it helps:\n\n")
		}
	default:
		sb.WriteString("\n## 记忆\n\n")
		if len(memory) > 0 {
			sb.WriteString("这些是你在之前的对话里记下的事，用得上时就用：\n\n")
		}
	}
	for _, e := range memory {
		sb.WriteString("- ")
		sb.WriteString(e)
		sb.WriteString("\n")
	}
	if len(memory) > 0 {
		sb.WriteString("\n")
	}
	if en {
		sb.WriteString("Keep what is worth remembering long term (the user's preferences, agreements, facts about them, pitfalls) with the remember tool, one fact per entry. " +
			"Update or forget an entry that is wrong or outdated with its replace field. This memory belongs only to you; do not use the learn tool.\n")
		return
	}
	sb.WriteString("值得长期记住的事（用户的偏好、约定、关于用户的事实、踩过的坑）用 remember 工具记下来，一条一件事；" +
		"记错或过时的，用它的 replace 改掉或忘掉。这份记忆只属于你，不要用 learn 工具。\n")
}

// renderConfig 只写 permissionMode：跟随全局时写空对象，交给全局设置决定。
func renderConfig(permission string) (string, error) {
	cfg := map[string]string{}
	if permission != PermissionFollow {
		cfg["permissionMode"] = permission
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw) + "\n", nil
}

// writeAtomicInRoot 在目录边界内经同目录独占临时文件 + Sync + r.Rename 原子落盘，并拒绝覆盖符号链接。
func writeAtomicInRoot(r *os.Root, dirRel, fileName, content string) error {
	targetRel := dirRel + "/" + fileName
	if info, err := r.Lstat(targetRel); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return pluginapi.NewError(pluginapi.CodePermissionDenied, "target file must be a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return err
	}
	tmpRel := fmt.Sprintf("%s/.tmp-%s-%s", dirRel, fileName, hex.EncodeToString(buf[:]))
	f, err := r.OpenFile(tmpRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(content)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = r.Remove(tmpRel)
		return err
	}
	if err := r.Rename(tmpRel, targetRel); err != nil {
		_ = r.Remove(tmpRel)
		return err
	}
	return nil
}
