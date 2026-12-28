// path_whitelist.go 维护插件级 pickPaths/fileDrop 常规文件路径白名单（无锁写时复制）、
// 路径合法性校验以及 <PlumeVirtualList> 当前行渲染上下文栈。
package tsxhost

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/app/shell/pluginui/tsxhost/basic"
)

const (
	maxAuthorizedPathsPerPlugin = 512
	maxSelectedPathsPerResult   = 64
	maxSelectedPathBytes        = 4096
)

// ValidateSelectedPaths 校验由系统文件框或 OS 拖放传入的路径集合：
// 拒绝相对路径、过长/超量路径与符号链接，文件模式仅放行常规文件，目录模式仅放行目录。
func ValidateSelectedPaths(rawPaths []string, expectDir bool) ([]string, error) {
	if len(rawPaths) == 0 {
		return nil, errors.New("no paths selected")
	}
	if len(rawPaths) > maxSelectedPathsPerResult {
		return nil, errors.New("too many paths selected")
	}
	out := make([]string, 0, len(rawPaths))
	seen := make(map[string]struct{}, len(rawPaths))
	for _, raw := range rawPaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if len(p) > maxSelectedPathBytes {
			return nil, errors.New("path exceeds maximum length")
		}
		if strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
			return nil, errors.New("path must be a valid absolute path")
		}
		clean := filepath.Clean(p)
		info, err := os.Lstat(clean)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("symlink paths are not allowed")
		}
		if expectDir {
			if !info.IsDir() {
				return nil, errors.New("selected path is not a directory")
			}
		} else if !info.Mode().IsRegular() {
			return nil, errors.New("only regular files are allowed")
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil, errors.New("no valid paths selected")
	}
	return out, nil
}

// authorizePluginPaths 将经宿主 pickPaths（非目录）或 OS fileDrop 核验后的常规文件路径纳入目标插件白名单。
func (c *Controller) authorizePluginPaths(pluginID string, paths []string) {
	if c == nil || len(paths) == 0 {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	cleaned := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
			continue
		}
		cleaned = append(cleaned, filepath.Clean(p))
	}
	if len(cleaned) == 0 {
		return
	}
	for {
		oldPtr := c.authorizedPaths.Load()
		var oldMap map[string]map[string]struct{}
		if oldPtr != nil {
			oldMap = *oldPtr
		}
		existing := oldMap[pid]
		nextSet := make(map[string]struct{}, len(existing)+len(cleaned))
		maps.Copy(nextSet, existing)
		changed := false
		for _, p := range cleaned {
			if _, ok := nextSet[p]; ok {
				continue
			}
			if len(nextSet) >= maxAuthorizedPathsPerPlugin {
				break
			}
			nextSet[p] = struct{}{}
			changed = true
		}
		if !changed {
			return
		}
		nextMap := make(map[string]map[string]struct{}, len(oldMap)+1)
		maps.Copy(nextMap, oldMap)
		nextMap[pid] = nextSet
		if c.authorizedPaths.CompareAndSwap(oldPtr, &nextMap) {
			return
		}
	}
}

// filterAuthorizedPluginPaths 仅放行已存在于目标插件白名单且仍为常规非软链文件的绝对路径（fail-closed）。
func (c *Controller) filterAuthorizedPluginPaths(pluginID string, raw []string) []string {
	if c == nil || len(raw) == 0 {
		return nil
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return nil
	}
	snap := c.authorizedPaths.Load()
	if snap == nil {
		return nil
	}
	allowed := (*snap)[pid]
	if len(allowed) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		p := strings.TrimSpace(item)
		if p == "" || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
			continue
		}
		clean := filepath.Clean(p)
		if _, ok := allowed[clean]; !ok {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		// 二次核验 Lstat 常规非软链文件，防止授权后文件被替换为软链逃逸。
		info, err := os.Lstat(clean)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func (c *Controller) clearAuthorizedPluginPaths(pluginID string) {
	if c == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return
	}
	for {
		oldPtr := c.authorizedPaths.Load()
		if oldPtr == nil {
			return
		}
		oldMap := *oldPtr
		if _, exists := oldMap[pid]; !exists {
			return
		}
		nextMap := make(map[string]map[string]struct{}, max(0, len(oldMap)-1))
		for k, v := range oldMap {
			if k != pid {
				nextMap[k] = v
			}
		}
		if c.authorizedPaths.CompareAndSwap(oldPtr, &nextMap) {
			return
		}
	}
}

func (rec *surfaceRecord) pushVirtualRow(info basic.VirtualRowInfo, mount func()) {
	if rec == nil || mount == nil {
		return
	}
	rec.virtualRowStack = append(rec.virtualRowStack, info)
	defer func() {
		if n := len(rec.virtualRowStack); n > 0 {
			rec.virtualRowStack = rec.virtualRowStack[:n-1]
		}
	}()
	mount()
}

func (rec *surfaceRecord) currentVirtualRow() basic.VirtualRowInfo {
	if rec == nil || len(rec.virtualRowStack) == 0 {
		return basic.VirtualRowInfo{}
	}
	return rec.virtualRowStack[len(rec.virtualRowStack)-1]
}

// VirtualRow 返回当前正在挂载的 <PlumeVirtualList> 行身份（行键与下标），供行渲染函数局部订阅单行信号。
func (b *pluginHostBridge) VirtualRow() VirtualRowInfo {
	if b == nil || b.rec == nil {
		return VirtualRowInfo{}
	}
	return b.rec.currentVirtualRow()
}

// VirtualRowKey 返回当前正在挂载的 <PlumeVirtualList> 行键。
func (b *pluginHostBridge) VirtualRowKey() string {
	return b.VirtualRow().Key
}
