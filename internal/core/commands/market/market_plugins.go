// market_plugins.go 实现 v2 插件市场完整安装与本地发现能力：
// v2 插件原子替换（含 Windows 改名重试）、本地上传插件目录（<DataDir>/local-plugins）、
// 优先级合并（内置 > PLUME_PLUGIN_PATHS > 本地 > 官方市场 > 第三方源）、卸载本地自动恢复市场版本、
// dist/build.json SDK 版本分级提示（绝不因版本差异拒绝加载）以及 README 相对图片 5MiB 安全读取。
package market

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"plume/internal/infra/storage/atomicfile"
)

// PluginOrigin 标识已发现插件的来源优先级层级。
type PluginOrigin string

const (
	OriginBuiltin   PluginOrigin = "builtin"
	OriginEnvPath   PluginOrigin = "env"
	OriginLocal     PluginOrigin = "local"
	OriginMarket    PluginOrigin = "market"
	OriginCommunity PluginOrigin = "community"
)

// ResolvedPluginSource 描述按优先级去重后的单一有效插件目录来源。
type ResolvedPluginSource struct {
	ID         string        `json:"id"`
	Origin     PluginOrigin  `json:"origin"`
	Dir        string        `json:"dir"`
	Shadows    []string      `json:"shadows,omitempty"`
	SDKCompat  SDKCompatInfo `json:"sdkCompat"`
	HasIconPNG bool          `json:"hasIconPng"`
}

func (s *Store) dataDir() string {
	if s == nil || s.rootDir == "" {
		return ""
	}
	return filepath.Dir(s.rootDir)
}

func (s *Store) pluginsDir() string {
	return filepath.Join(s.dataDir(), "plugins")
}

func (s *Store) communityPluginsDir() string {
	return filepath.Join(s.dataDir(), "community-plugins")
}

func (s *Store) localPluginsDir() string {
	return filepath.Join(s.dataDir(), "local-plugins")
}

func (s *Store) commitPluginInstall(entry Entry, staging string) (InstallResult, error) {
	isOfficial := entry.IsOfficial()
	// 强核验插件目录含合法且与 entry.ID 匹配的 v2 manifest.json 清单；第三方源严禁占用 plume.* 保留命名空间。
	if err := validateStagedPluginDir(staging, entry.ID, isOfficial); err != nil {
		return InstallResult{}, err
	}
	destRoot := s.pluginsDir()
	if !isOfficial {
		destRoot = s.communityPluginsDir()
	}
	dest := filepath.Join(destRoot, entry.ID)
	s.mu.Lock()
	if err := atomicSwapDirWithRetry(staging, dest); err != nil {
		s.mu.Unlock()
		return InstallResult{}, fmt.Errorf("原子替换插件目录失败：%w", err)
	}
	s.mu.Unlock()
	item := InstalledItem{
		ID:          entry.ID,
		Kind:        KindPlugin,
		Name:        entry.Name,
		Description: entry.Description,
		Version:     entry.Version,
		Author:      entry.Author,
		Category:    entry.Category,
		SourceID:    entry.EffectiveSourceID(),
		SourceName:  effectiveEntrySourceName(entry),
		Dir:         dest,
		InstalledAt: time.Now().UnixMilli(),
	}
	if err := s.saveInstalledItem(item); err != nil {
		return InstallResult{}, err
	}
	return InstallResult{Item: item}, nil
}

// InstallLocalPlugin 将用户选择的本地插件目录安全复制安装到 <DataDir>/local-plugins/<id>（拒绝符号链接），
// 覆盖同名市场插件但保留原市场副本，卸载本地版时可无损恢复市场版本。
func (s *Store) InstallLocalPlugin(srcDir string) (ResolvedPluginSource, error) {
	if s == nil || s.rootDir == "" {
		return ResolvedPluginSource{}, errors.New("market: storage unavailable")
	}
	cleanSrc := filepath.Clean(strings.TrimSpace(srcDir))
	info, err := os.Lstat(cleanSrc)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ResolvedPluginSource{}, errors.New("所选本地插件路径无效或不是真实目录")
	}
	if err := validateStagedPluginDir(cleanSrc, "", false); err != nil {
		return ResolvedPluginSource{}, err
	}
	pluginID := detectPluginDirID(cleanSrc)
	if !validEntryID(pluginID) {
		return ResolvedPluginSource{}, fmt.Errorf("本地插件标识非法：%q", pluginID)
	}

	localRoot := s.localPluginsDir()
	if err := os.MkdirAll(localRoot, 0o700); err != nil {
		return ResolvedPluginSource{}, err
	}
	staging, err := os.MkdirTemp(localRoot, ".stage-"+pluginID+"-*")
	if err != nil {
		return ResolvedPluginSource{}, err
	}
	defer os.RemoveAll(staging)

	if err := copyDirNoSymlinks(cleanSrc, staging); err != nil {
		return ResolvedPluginSource{}, fmt.Errorf("复制本地插件目录失败：%w", err)
	}
	if err := validateStagedPluginDir(staging, pluginID, false); err != nil {
		return ResolvedPluginSource{}, err
	}
	dest := filepath.Join(localRoot, pluginID)
	s.mu.Lock()
	if err := atomicSwapDirWithRetry(staging, dest); err != nil {
		s.mu.Unlock()
		return ResolvedPluginSource{}, err
	}
	s.mu.Unlock()
	_, iconErr := os.Stat(filepath.Join(dest, "icon.png"))
	return ResolvedPluginSource{
		ID:         pluginID,
		Origin:     OriginLocal,
		Dir:        dest,
		SDKCompat:  CheckSDKCompat(dest, DefaultHostSDKVersion),
		HasIconPNG: iconErr == nil,
	}, nil
}

// UninstallLocalPlugin 删除 <DataDir>/local-plugins/<id>；若同 ID 存在市场副本则 restoredMarket 返回 true。
func (s *Store) UninstallLocalPlugin(id string) (restoredMarket bool, err error) {
	if s == nil || s.rootDir == "" {
		return false, errors.New("market: storage unavailable")
	}
	if !validEntryID(id) {
		return false, fmt.Errorf("market: unsafe plugin id %q", id)
	}
	target := filepath.Join(s.localPluginsDir(), id)
	if _, statErr := os.Lstat(target); statErr != nil {
		return false, statErr
	}
	if err := os.RemoveAll(target); err != nil {
		return false, err
	}
	for _, dir := range []string{filepath.Join(s.pluginsDir(), id), filepath.Join(s.communityPluginsDir(), id)} {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return true, nil
		}
	}
	return false, nil
}

// ResolvePluginSources 按固定优先级（内置 > PLUME_PLUGIN_PATHS > 本地上传 > 官方市场 > 第三方源）扫描并去重插件来源。
func ResolvePluginSources(dataDir string, envPaths string, builtinIDs []string, hostSDK string) []ResolvedPluginSource {
	if strings.TrimSpace(hostSDK) == "" {
		hostSDK = DefaultHostSDKVersion
	}
	byID := make(map[string]*ResolvedPluginSource)
	var order []string
	register := func(id string, origin PluginOrigin, dir string) {
		if !validEntryID(id) {
			return
		}
		if existing, exists := byID[id]; exists {
			existing.Shadows = append(existing.Shadows, string(origin)+":"+dir)
			return
		}
		hasIcon := false
		if dir != "" {
			if st, err := os.Stat(filepath.Join(dir, "icon.png")); err == nil && !st.IsDir() {
				hasIcon = true
			}
		}
		src := &ResolvedPluginSource{
			ID:         id,
			Origin:     origin,
			Dir:        dir,
			SDKCompat:  CheckSDKCompat(dir, hostSDK),
			HasIconPNG: hasIcon,
		}
		byID[id] = src
		order = append(order, id)
	}

	// 1. 内置最高优先级
	for _, id := range builtinIDs {
		register(strings.TrimSpace(id), OriginBuiltin, "")
	}
	// 2. PLUME_PLUGIN_PATHS 环境变量路径列表
	for _, rawPath := range filepath.SplitList(envPaths) {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			continue
		}
		clean := filepath.Clean(p)
		info, err := os.Stat(clean)
		if err != nil || !info.IsDir() {
			continue
		}
		if hasPluginDescriptor(clean) {
			if id := detectPluginDirID(clean); id != "" {
				register(id, OriginEnvPath, clean)
			}
			continue
		}
		scanOriginDir(clean, OriginEnvPath, register)
	}
	// 3. 本地上传（<DataDir>/local-plugins）
	if strings.TrimSpace(dataDir) != "" {
		scanOriginDir(filepath.Join(dataDir, "local-plugins"), OriginLocal, register)
		// 4. 官方市场安装（<DataDir>/plugins）
		scanOriginDir(filepath.Join(dataDir, "plugins"), OriginMarket, register)
		// 5. 第三方源安装（<DataDir>/community-plugins）
		scanOriginDir(filepath.Join(dataDir, "community-plugins"), OriginCommunity, register)
	}

	sort.Strings(order)
	out := make([]ResolvedPluginSource, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

func atomicSwapDirWithRetry(staging, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	// 备份目录必须以 '.' 开头，避免崩溃残留被 scanOriginDir / DiscoverPlugins 当作真实插件目录扫描。
	backup := filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+".bak-"+fmt.Sprintf("%d", time.Now().UnixNano()))
	hasOld := false
	if _, err := os.Stat(dest); err == nil {
		if err := atomicfile.RenameWithRetry(dest, backup); err != nil {
			return err
		}
		hasOld = true
	}
	if err := atomicfile.RenameWithRetry(staging, dest); err != nil {
		if hasOld {
			if rbErr := atomicfile.RenameWithRetry(backup, dest); rbErr != nil {
				log.Printf("plume: market rollback plugin dir %q failed: %v", dest, rbErr)
			}
		}
		return err
	}
	if hasOld {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func scanOriginDir(root string, origin PluginOrigin, register func(id string, origin PluginOrigin, dir string)) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, de := range entries {
		name := de.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(root, name)
		linfo, err := os.Lstat(full)
		if err != nil || !linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if id := detectPluginDirID(full); id != "" {
			register(id, origin, full)
		}
	}
}

func hasPluginDescriptor(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, "manifest.json"))
	return err == nil && st.Mode().IsRegular()
}

func detectPluginDirID(dir string) string {
	raw, err := readBoundedRegularNoSymlink(dir, "manifest.json", maxManifestBytes)
	if err != nil {
		return ""
	}
	var doc struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	if !validEntryID(doc.ID) {
		return ""
	}
	return doc.ID
}

func copyDirNoSymlinks(srcRoot, dstRoot string) error {
	var totalBytes int64
	count := 0
	return filepath.WalkDir(srcRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink not allowed in local plugin: %s", d.Name())
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		count++
		if count > maxUnpackEntries {
			return errors.New("local plugin exceeds max file count")
		}
		target := filepath.Join(dstRoot, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxUnpackFileBytes || totalBytes+info.Size() > maxUnpackTotalBytes {
			return errors.New("local plugin exceeds size budget")
		}
		totalBytes += info.Size()
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		openInfo, err := in.Stat()
		if err != nil || !openInfo.Mode().IsRegular() {
			return fmt.Errorf("local plugin entry is not a regular file: %s", rel)
		}
		mode := os.FileMode(0o600)
		if info.Mode()&0o111 != 0 {
			mode = 0o700
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(in, maxUnpackFileBytes+1))
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if written > maxUnpackFileBytes {
			return errors.New("local plugin file exceeds max size budget")
		}
		return nil
	})
}
