// market_sources.go 管理多源插件市场配置（sources.json）的规范化解析、GitHub 简写候选展开与原子持久化。
package market

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"plume/internal/infra/storage/atomicfile"
)

const (
	// OfficialSourceID 是内置官方插件市场源的固定唯一标识，不可删除但可禁用或配置镜像地址。
	OfficialSourceID = "official"
	// OfficialSourceDefaultName 是内置官方插件市场源的默认显示名称。
	OfficialSourceDefaultName = "Plume 官方市场"

	sourcesSchemaVersion = 1
	maxCustomSources     = 32
)

var (
	githubOwnerRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	githubRepoRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	githubRefRe   = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,128}$`)
)

// SourceConfig 描述单个插件市场目录源的配置与最近一次同步诊断状态。
type SourceConfig struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Enabled    bool   `json:"enabled"`
	Builtin    bool   `json:"builtin,omitempty"`
	AddedAt    int64  `json:"addedAt,omitempty"`
	LastSyncAt int64  `json:"lastSyncAt,omitempty"`
	LastError  string `json:"lastError,omitempty"`
}

type sourcesIndexFile struct {
	Version             int            `json:"version"`
	OfficialEnabled     *bool          `json:"officialEnabled,omitempty"`
	OfficialURLOverride string         `json:"officialUrlOverride,omitempty"`
	OfficialSyncAt      int64          `json:"officialSyncAt,omitempty"`
	OfficialLastError   string         `json:"officialLastError,omitempty"`
	Sources             []SourceConfig `json:"sources,omitempty"`
}

// NormalizeSourceCandidates 将用户输入（完整 HTTPS/回环 URL、GitHub 仓库 URL 或 owner/repo[@ref] 简写）
// 归一化为按优先级排列的合法 registry-v2.json 候选地址与建议展示名。
func NormalizeSourceCandidates(raw string) (candidates []string, suggestedName string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, "", errors.New("请输入市场源地址或 GitHub 仓库（如 owner/repo）")
	}
	if strings.ContainsAny(trimmed, "\r\n\t\x00\\") {
		return nil, "", errors.New("市场源地址包含非法控制字符")
	}
	if strings.Contains(trimmed, "#") {
		return nil, "", errors.New("市场源地址不允许包含 # 片段")
	}

	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return normalizeHTTPURLSource(trimmed)
	}
	if strings.HasPrefix(lower, "github:") {
		return normalizeGitHubShorthand(strings.TrimSpace(trimmed[len("github:"):]))
	}
	if strings.Contains(trimmed, "://") {
		return nil, "", errors.New("仅支持 https://、本机回环 http:// 或 GitHub owner/repo 简写")
	}
	return normalizeGitHubShorthand(trimmed)
}

func normalizeHTTPURLSource(raw string) ([]string, string, error) {
	u, err := AllowedURL(raw)
	if err != nil {
		return nil, "", err
	}
	host := strings.ToLower(u.Hostname())
	if (host == "github.com" || host == "www.github.com") && u.RawQuery == "" {
		segs := splitCleanPathSegments(u.Path)
		if len(segs) == 2 {
			owner := segs[0]
			repo := strings.TrimSuffix(segs[1], ".git")
			if isValidGitHubRepo(owner, repo) {
				return githubCandidates(owner, repo, "")
			}
		}
	}
	return []string{u.String()}, suggestNameFromURL(u), nil
}

func normalizeGitHubShorthand(raw string) ([]string, string, error) {
	spec := strings.Trim(strings.TrimSpace(raw), "/")
	if spec == "" {
		return nil, "", errors.New("GitHub 仓库简写不能为空，格式应为 owner/repo")
	}
	repoPart := spec
	ref := ""
	if at := strings.IndexByte(spec, '@'); at >= 0 {
		repoPart = spec[:at]
		ref = strings.TrimSpace(spec[at+1:])
		if ref == "" || !isValidGitHubRef(ref) {
			return nil, "", fmt.Errorf("无效的 GitHub 分支或标签：%q", ref)
		}
	}
	parts := strings.Split(repoPart, "/")
	if len(parts) != 2 {
		return nil, "", errors.New("格式无效：请输入完整的 https://.../registry-v2.json 或 GitHub owner/repo[@ref]")
	}
	owner := strings.TrimSpace(parts[0])
	repo := strings.TrimSuffix(strings.TrimSpace(parts[1]), ".git")
	if !isValidGitHubRepo(owner, repo) {
		return nil, "", fmt.Errorf("无效的 GitHub 仓库标识：%s/%s", owner, repo)
	}
	return githubCandidates(owner, repo, ref)
}

func githubCandidates(owner, repo, ref string) ([]string, string, error) {
	branch := ref
	if branch == "" {
		branch = "HEAD"
	}
	rawURL := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/registry-v2.json", owner, repo, branch)
	if _, err := AllowedURL(rawURL); err != nil {
		return nil, "", err
	}
	out := []string{rawURL}
	if ref == "" {
		pagesURL := fmt.Sprintf("https://%s.github.io/%s/registry-v2.json", strings.ToLower(owner), repo)
		if _, err := AllowedURL(pagesURL); err == nil {
			out = append(out, pagesURL)
		}
	}
	return out, owner + "/" + repo, nil
}

func isValidGitHubRepo(owner, repo string) bool {
	if !githubOwnerRe.MatchString(owner) || !githubRepoRe.MatchString(repo) {
		return false
	}
	return repo != "." && repo != ".."
}

func isValidGitHubRef(ref string) bool {
	if !githubRefRe.MatchString(ref) {
		return false
	}
	if strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.Contains(ref, "..") || strings.Contains(ref, "//") {
		return false
	}
	return true
}

func splitCleanPathSegments(p string) []string {
	var out []string
	for _, seg := range strings.Split(p, "/") {
		if trimmed := strings.TrimSpace(seg); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func suggestNameFromURL(u *url.URL) string {
	if u == nil {
		return "自定义源"
	}
	host := strings.ToLower(u.Hostname())
	segs := splitCleanPathSegments(u.Path)
	if host == "raw.githubusercontent.com" && len(segs) >= 2 {
		return segs[0] + "/" + segs[1]
	}
	if strings.HasSuffix(host, ".github.io") && len(segs) >= 1 {
		owner := strings.TrimSuffix(host, ".github.io")
		if owner != "" {
			return owner + "/" + segs[0]
		}
	}
	if u.Host != "" {
		return u.Host
	}
	return "自定义源"
}

// DeriveSourceID 根据显示名或 URL 生成唯一、安全的自定义源 ID（避开内置保留 ID "official"）。
func DeriveSourceID(name, rawURL string, existing []SourceConfig) string {
	base := slugSourceID(name)
	if base == "" {
		if u, err := url.Parse(rawURL); err == nil {
			base = slugSourceID(suggestNameFromURL(u))
		}
	}
	if base == "" || base == OfficialSourceID {
		base = "source"
	}
	used := make(map[string]bool, len(existing)+1)
	used[OfficialSourceID] = true
	for _, src := range existing {
		used[src.ID] = true
	}
	if !used[base] {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !used[cand] {
			return cand
		}
	}
}

func slugSourceID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 48 {
		out = strings.TrimRight(out[:48], "-")
	}
	return out
}

func (s *Store) sourcesPath() string {
	return filepath.Join(s.rootDir, "sources.json")
}

// ListSources 返回当前全部市场源配置（内置官方源恒置顶，其后按用户添加顺序排列）。
func (s *Store) ListSources() []SourceConfig {
	if s == nil || s.rootDir == "" {
		return []SourceConfig{buildOfficialSourceConfig(sourcesIndexFile{})}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.readSourcesLocked()
	return buildSourceListFromDoc(doc)
}

// OfficialURLOverride 返回用户持久化保存的官方源自定义镜像地址（不包含 PLUME_MARKET_URL 环境变量）。
func (s *Store) OfficialURLOverride() string {
	if s == nil || s.rootDir == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSpace(s.readSourcesLocked().OfficialURLOverride)
}

// SaveCustomSource 校验并持久化新增一个自定义市场源（禁止重复 URL 或占用 official 保留 ID）。
func (s *Store) SaveCustomSource(cfg SourceConfig) (SourceConfig, error) {
	if s == nil || s.rootDir == "" {
		return SourceConfig{}, errors.New("market: storage unavailable")
	}
	u, err := AllowedURL(strings.TrimSpace(cfg.URL))
	if err != nil {
		return SourceConfig{}, err
	}
	cleanURL := u.String()
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		name = suggestNameFromURL(u)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.readSourcesLocked()
	if len(doc.Sources) >= maxCustomSources {
		return SourceConfig{}, fmt.Errorf("自定义市场源数量已达上限（%d）", maxCustomSources)
	}
	all := buildSourceListFromDoc(doc)
	for _, existing := range all {
		if strings.EqualFold(strings.TrimSpace(existing.URL), cleanURL) {
			return SourceConfig{}, fmt.Errorf("该市场源已存在：%s", existing.Name)
		}
	}
	id := strings.TrimSpace(cfg.ID)
	if id == "" || id == OfficialSourceID || !validEntryID(id) {
		id = DeriveSourceID(name, cleanURL, all)
	} else {
		for _, existing := range all {
			if existing.ID == id {
				id = DeriveSourceID(name, cleanURL, all)
				break
			}
		}
	}
	addedAt := cfg.AddedAt
	if addedAt <= 0 {
		addedAt = time.Now().UnixMilli()
	}
	saved := SourceConfig{
		ID:         id,
		Name:       name,
		URL:        cleanURL,
		Enabled:    true,
		Builtin:    false,
		AddedAt:    addedAt,
		LastSyncAt: cfg.LastSyncAt,
		LastError:  strings.TrimSpace(cfg.LastError),
	}
	doc.Sources = append(doc.Sources, saved)
	if err := s.writeSourcesLocked(doc); err != nil {
		return SourceConfig{}, err
	}
	return saved, nil
}

// RemoveSource 删除指定的自定义市场源配置；内置官方源不可删除，且绝不级联删除已安装的扩展。
func (s *Store) RemoveSource(id string) error {
	if s == nil || s.rootDir == "" {
		return errors.New("market: storage unavailable")
	}
	target := strings.TrimSpace(id)
	if target == "" || target == OfficialSourceID {
		return errors.New("内置官方市场源不可删除，可选择停用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.readSourcesLocked()
	next := make([]SourceConfig, 0, len(doc.Sources))
	removed := false
	for _, src := range doc.Sources {
		if src.ID == target {
			removed = true
			continue
		}
		next = append(next, src)
	}
	if !removed {
		return os.ErrNotExist
	}
	doc.Sources = next
	return s.writeSourcesLocked(doc)
}

// SetSourceEnabled 切换指定市场源（含内置官方源）的启用状态并原子落盘。
func (s *Store) SetSourceEnabled(id string, enabled bool) error {
	if s == nil || s.rootDir == "" {
		return errors.New("market: storage unavailable")
	}
	target := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.readSourcesLocked()
	if target == OfficialSourceID {
		v := enabled
		doc.OfficialEnabled = &v
		return s.writeSourcesLocked(doc)
	}
	for i := range doc.Sources {
		if doc.Sources[i].ID == target {
			doc.Sources[i].Enabled = enabled
			return s.writeSourcesLocked(doc)
		}
	}
	return os.ErrNotExist
}

// SetOfficialURL 设置或清除内置官方源的自定义镜像/域名地址（空串恢复 DefaultCatalogURL）。
func (s *Store) SetOfficialURL(rawURL string) error {
	if s == nil || s.rootDir == "" {
		return errors.New("market: storage unavailable")
	}
	trimmed := strings.TrimSpace(rawURL)
	cleanURL := ""
	if trimmed != "" {
		u, err := AllowedURL(trimmed)
		if err != nil {
			return err
		}
		cleanURL = u.String()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.readSourcesLocked()
	doc.OfficialURLOverride = cleanURL
	doc.OfficialLastError = ""
	return s.writeSourcesLocked(doc)
}

// UpdateSourceSyncMeta 持久化单个市场源最近一次同步时间与错误信息，用于启动或源管理弹窗展示诊断。
func (s *Store) UpdateSourceSyncMeta(id string, syncAt int64, errMsg string) error {
	if s == nil || s.rootDir == "" {
		return nil
	}
	target := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.readSourcesLocked()
	if target == OfficialSourceID {
		if syncAt > 0 {
			doc.OfficialSyncAt = syncAt
		}
		doc.OfficialLastError = strings.TrimSpace(errMsg)
		return s.writeSourcesLocked(doc)
	}
	for i := range doc.Sources {
		if doc.Sources[i].ID == target {
			if syncAt > 0 {
				doc.Sources[i].LastSyncAt = syncAt
			}
			doc.Sources[i].LastError = strings.TrimSpace(errMsg)
			return s.writeSourcesLocked(doc)
		}
	}
	return nil
}

func buildOfficialSourceConfig(doc sourcesIndexFile) SourceConfig {
	enabled := true
	if doc.OfficialEnabled != nil {
		enabled = *doc.OfficialEnabled
	}
	resolvedURL := DefaultCatalogURL
	if override := strings.TrimSpace(doc.OfficialURLOverride); override != "" {
		resolvedURL = override
	}
	if env := strings.TrimSpace(os.Getenv("PLUME_MARKET_URL")); env != "" {
		resolvedURL = env
	}
	return SourceConfig{
		ID:         OfficialSourceID,
		Name:       OfficialSourceDefaultName,
		URL:        resolvedURL,
		Enabled:    enabled,
		Builtin:    true,
		LastSyncAt: doc.OfficialSyncAt,
		LastError:  strings.TrimSpace(doc.OfficialLastError),
	}
}

func buildSourceListFromDoc(doc sourcesIndexFile) []SourceConfig {
	out := make([]SourceConfig, 0, len(doc.Sources)+1)
	out = append(out, buildOfficialSourceConfig(doc))
	seen := map[string]bool{OfficialSourceID: true}
	for _, src := range doc.Sources {
		id := strings.TrimSpace(src.ID)
		u := strings.TrimSpace(src.URL)
		if id == "" || seen[id] || u == "" {
			continue
		}
		seen[id] = true
		name := strings.TrimSpace(src.Name)
		if name == "" {
			name = id
		}
		out = append(out, SourceConfig{
			ID:         id,
			Name:       name,
			URL:        u,
			Enabled:    src.Enabled,
			Builtin:    false,
			AddedAt:    src.AddedAt,
			LastSyncAt: src.LastSyncAt,
			LastError:  strings.TrimSpace(src.LastError),
		})
	}
	return out
}

func (s *Store) readSourcesLocked() sourcesIndexFile {
	raw, err := os.ReadFile(s.sourcesPath())
	if err != nil {
		return sourcesIndexFile{Version: sourcesSchemaVersion}
	}
	var doc sourcesIndexFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return sourcesIndexFile{Version: sourcesSchemaVersion}
	}
	if doc.Version == 0 {
		doc.Version = sourcesSchemaVersion
	}
	return doc
}

func (s *Store) writeSourcesLocked(doc sourcesIndexFile) error {
	if err := os.MkdirAll(s.rootDir, 0o700); err != nil {
		return err
	}
	doc.Version = sourcesSchemaVersion
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return atomicfile.WritePrivate(s.sourcesPath(), raw)
}
