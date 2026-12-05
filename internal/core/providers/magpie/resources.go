// resources.go 声明 Magpie 资源库目标路径（全局指令、技能目录、MCP 配置），并提供只读读取与刷新 Magpie 分发资源的辅助函数。
package magpie

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxInstructionBytes 限制从 Magpie 资源库读取全局指令时的最大字节数（100 KiB，与项目指令一致）。
const MaxInstructionBytes = 100 * 1024

var instructionCandidates = []string{
	instructionsFileName,
	"GLOBAL.md",
	"AGENTS.md",
	"CLAUDE.md",
	"PLUME.md",
}

// ResourceSnapshot 汇总当前数据目录下 Magpie 分发的全局指令、技能目录与 MCP 资源库快照。
type ResourceSnapshot struct {
	RootDir               string
	InstructionsPath      string
	Instructions          string
	InstructionsTruncated bool
	SkillsDir             string
	SkillNames            []string
	SkillPaths            []string
	MCPConfigPath         string
	MCPPresent            bool
	MCPServers            map[string]any
	UpdatedAt             time.Time
}

// InstructionsPath 返回登记给 Magpie 的 Plume 全局指令文件路径。
func InstructionsPath(dataDir string) string {
	return filepath.Join(Dir(dataDir), instructionsFileName)
}

// SkillsDir 返回登记给 Magpie 的 Plume 技能资源目录路径。
func SkillsDir(dataDir string) string {
	return filepath.Join(Dir(dataDir), skillsDirName)
}

// MCPConfigPath 返回登记给 Magpie 的 Plume MCP 连接器资源库文件路径。
func MCPConfigPath(dataDir string) string {
	return filepath.Join(Dir(dataDir), mcpConfigFileName)
}

// ReadResources 读取 Magpie 已分发到 <dataDir>/magpie 下的全局指令、技能目录与 MCP 连接器配置。
// 缺失文件按空处理不报错；仅当已有文件不可读或 mcp.json 非法 JSON 时返回错误。
func ReadResources(dataDir string) (ResourceSnapshot, error) {
	root := Dir(dataDir)
	snap := ResourceSnapshot{
		RootDir:       root,
		SkillsDir:     SkillsDir(dataDir),
		MCPConfigPath: MCPConfigPath(dataDir),
		UpdatedAt:     time.Now(),
	}

	instPath, instText, trunc, err := readFirstInstruction(root)
	if err != nil {
		return snap, err
	}
	snap.InstructionsPath = instPath
	snap.Instructions = instText
	snap.InstructionsTruncated = trunc

	names, paths, err := scanMagpieSkills(snap.SkillsDir)
	if err != nil {
		return snap, err
	}
	snap.SkillNames = names
	snap.SkillPaths = paths

	servers, present, err := readMagpieMCPServers(snap.MCPConfigPath)
	if err != nil {
		return snap, err
	}
	snap.MCPPresent = present
	snap.MCPServers = servers
	return snap, nil
}

// RefreshResources 重新确保 Magpie Agent 插件与资源库登记文件最新，并即时重读所有分发资源快照。
func RefreshResources(dataDir string) (ResourceSnapshot, error) {
	if err := Setup(dataDir); err != nil {
		return ResourceSnapshot{}, err
	}
	return ReadResources(dataDir)
}

func readFirstInstruction(root string) (path, content string, truncated bool, err error) {
	for _, name := range instructionCandidates {
		cand := filepath.Join(root, name)
		info, lerr := os.Lstat(cand)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				continue
			}
			return "", "", false, fmt.Errorf("magpie: stat instruction %s: %w", cand, lerr)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		f, oerr := os.Open(cand)
		if oerr != nil {
			return "", "", false, fmt.Errorf("magpie: open instruction %s: %w", cand, oerr)
		}
		raw, rerr := io.ReadAll(io.LimitReader(f, MaxInstructionBytes+1))
		_ = f.Close()
		if rerr != nil {
			return "", "", false, fmt.Errorf("magpie: read instruction %s: %w", cand, rerr)
		}
		hitCap := len(raw) > MaxInstructionBytes
		if hitCap {
			raw = trimValidUTF8Prefix(raw[:MaxInstructionBytes])
		}
		text := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
		if text == "" {
			continue
		}
		return cand, text, hitCap, nil
	}
	return "", "", false, nil
}

func trimValidUTF8Prefix(b []byte) []byte {
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return b
}

func scanMagpieSkills(skillsDir string) ([]string, []string, error) {
	info, err := os.Lstat(skillsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("magpie: stat skills dir %s: %w", skillsDir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, nil, nil
	}
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return nil, nil, fmt.Errorf("magpie: read skills dir %s: %w", skillsDir, err)
	}
	var names, paths []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillFile := filepath.Join(skillsDir, entry.Name(), "SKILL.md")
		fi, serr := os.Lstat(skillFile)
		if serr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		names = append(names, entry.Name())
		paths = append(paths, skillFile)
	}
	sort.Strings(names)
	sort.Strings(paths)
	return names, paths, nil
}

func readMagpieMCPServers(path string) (map[string]any, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("magpie: read mcp config %s: %w", path, err)
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
	if trimmed == "" {
		return map[string]any{}, true, nil
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return nil, true, fmt.Errorf("magpie: invalid mcp config json %s: %w", path, err)
	}
	if m, ok := doc["mcpServers"].(map[string]any); ok {
		return m, true, nil
	}
	if mcpBlock, ok := doc["mcp"].(map[string]any); ok {
		if m, ok := mcpBlock["servers"].(map[string]any); ok {
			return m, true, nil
		}
		if m, ok := mcpBlock["mcpServers"].(map[string]any); ok {
			return m, true, nil
		}
	}
	if m, ok := doc["connectors"].(map[string]any); ok {
		return m, true, nil
	}
	if m, ok := doc["servers"].(map[string]any); ok {
		return m, true, nil
	}
	return map[string]any{}, true, nil
}
