// market_codec.go 负责 registry-v2.json 严格解码、目标平台/跨平台包选择以及零外部进程依赖的安全 tar.gz 解包。
package market

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/infra/netguard"
)

type rawCatalog struct {
	RegistryVersion int               `json:"registryVersion"`
	Entries         []rawCatalogEntry `json:"entries"`
}

type rawBuild struct {
	Path   string `json:"path"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

func (b rawBuild) ref() string {
	if p := strings.TrimSpace(b.Path); p != "" {
		return p
	}
	return strings.TrimSpace(b.URL)
}

type rawCatalogEntry struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	DisplayName     string              `json:"displayName"`
	Description     string              `json:"description"`
	Kind            string              `json:"kind"`
	Version         string              `json:"version"`
	Author          string              `json:"author"`
	Category        string              `json:"category"`
	Keywords        []string            `json:"keywords"`
	Homepage        string              `json:"homepage"`
	License         string              `json:"license"`
	Prompts         []string            `json:"prompts"`
	SkillsCount     int                 `json:"skillsCount"`
	Skills          int                 `json:"skills"`
	Runtime         string              `json:"runtime"`
	ProtocolVersion int                 `json:"protocolVersion"`
	Permissions     []string            `json:"permissions"`
	Icon            string              `json:"icon"`
	IconURL         string              `json:"iconUrl"`
	Readme          string              `json:"readme"`
	ReadmeURL       string              `json:"readmeUrl"`
	Builds          map[string]rawBuild `json:"builds"`
}

func parseCatalogJSON(raw []byte, base *url.URL, target string) ([]Entry, error) {
	if base == nil {
		return nil, errors.New("market: nil base url")
	}
	var doc rawCatalog
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("market: parse catalog json: %w", err)
	}
	if doc.RegistryVersion != RegistryVersionV2 {
		return nil, fmt.Errorf("market: unsupported registryVersion %d (want %d)", doc.RegistryVersion, RegistryVersionV2)
	}
	if doc.Entries == nil {
		return nil, errors.New("market: registry v2 missing entries array")
	}

	out := make([]Entry, 0, len(doc.Entries))
	seen := make(map[string]bool, len(doc.Entries))
	for _, r := range doc.Entries {
		id := strings.TrimSpace(r.ID)
		if !validEntryID(id) || seen[id] || strings.TrimSpace(r.Version) == "" {
			continue
		}
		kind, ok := parseEntryKind(r.Kind)
		if !ok {
			continue
		}
		var rt string
		var protoVer int
		if kind == KindPlugin {
			rt = strings.ToLower(strings.TrimSpace(r.Runtime))
			if !isValidPluginRuntime(rt) || r.ProtocolVersion != ProtocolVersionV2 {
				continue
			}
			protoVer = r.ProtocolVersion
		}
		build, ok := pickBuild(kind, r.Builds, target)
		if !ok {
			continue
		}
		buildURL, err := resolveRelativeURL(base, build.ref())
		if err != nil {
			continue
		}
		display := strings.TrimSpace(r.Name)
		if display == "" {
			display = strings.TrimSpace(r.DisplayName)
		}
		if display == "" {
			display = id
		}
		skillsCount := r.SkillsCount
		if skillsCount == 0 {
			skillsCount = r.Skills
		}
		if skillsCount < 0 {
			skillsCount = 0
		}
		entry := Entry{
			ID:              id,
			Kind:            kind,
			Name:            display,
			Description:     strings.TrimSpace(r.Description),
			Version:         strings.TrimSpace(r.Version),
			Author:          strings.TrimSpace(r.Author),
			Category:        strings.TrimSpace(r.Category),
			Keywords:        sanitizeStringSlice(r.Keywords),
			Homepage:        sanitizeHomepageURL(r.Homepage),
			License:         strings.TrimSpace(r.License),
			Prompts:         sanitizeStringSlice(r.Prompts),
			SkillsCount:     skillsCount,
			Runtime:         rt,
			ProtocolVersion: protoVer,
			Permissions:     sanitizeStringSlice(r.Permissions),
			BuildURL:        buildURL,
			BuildSHA256:     strings.ToLower(strings.TrimSpace(build.SHA256)),
			BuildSize:       build.Size,
		}
		iconRef := strings.TrimSpace(r.Icon)
		if iconRef == "" {
			iconRef = strings.TrimSpace(r.IconURL)
		}
		if iconU, err := resolveRelativeURL(base, iconRef); err == nil {
			entry.IconURL = iconU
		}
		readmeRef := strings.TrimSpace(r.Readme)
		if readmeRef == "" {
			readmeRef = strings.TrimSpace(r.ReadmeURL)
		}
		if readmeU, err := resolveRelativeURL(base, readmeRef); err == nil {
			entry.ReadmeURL = readmeU
		}
		seen[id] = true
		out = append(out, entry)
	}
	return out, nil
}

func parseEntryKind(raw string) (Kind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(KindPlugin):
		return KindPlugin, true
	case string(KindSkill):
		return KindSkill, true
	case string(KindConnector):
		return KindConnector, true
	default:
		return "", false
	}
}

func isValidRawBuild(b rawBuild) bool {
	return b.ref() != "" &&
		sha256HexRe.MatchString(strings.ToLower(strings.TrimSpace(b.SHA256))) &&
		b.Size > 0 && b.Size <= maxPackageBytes
}

func pickBuild(kind Kind, builds map[string]rawBuild, target string) (rawBuild, bool) {
	if len(builds) == 0 {
		return rawBuild{}, false
	}
	if t := strings.TrimSpace(target); t != "" {
		if b, ok := builds[t]; ok {
			return b, isValidRawBuild(b)
		}
	}
	// 原生二进制插件严格按目标平台键分发，不回退 builds["any"]；仅技能合集与连接器允许跨平台 "any"。
	if kind == KindPlugin {
		return rawBuild{}, false
	}
	if b, ok := builds[BuildTargetAny]; ok {
		return b, isValidRawBuild(b)
	}
	return rawBuild{}, false
}

func resolveRelativeURL(base *url.URL, rel string) (string, error) {
	if base == nil {
		return "", errors.New("market: nil base url")
	}
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return "", errors.New("empty relative path")
	}
	if strings.ContainsAny(trimmed, "\\\x00") {
		return "", fmt.Errorf("market: unsafe asset path %q", rel)
	}
	ref, err := url.Parse(trimmed)
	if err != nil {
		return "", err
	}
	if ref.User != nil {
		return "", fmt.Errorf("market: url userinfo disallowed %q", rel)
	}
	if strings.ContainsAny(ref.Path, "\\\x00") || hasTraversalSegment(ref.Path) || hasTraversalSegment(ref.RawPath) {
		return "", fmt.Errorf("market: path traversal disallowed %q", rel)
	}
	if !ref.IsAbs() {
		if ref.Host != "" || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") {
			return "", fmt.Errorf("market: root-relative or scheme-relative path disallowed %q", rel)
		}
	}
	resolved := base.ResolveReference(ref)
	if hasTraversalSegment(resolved.Path) {
		return "", fmt.Errorf("market: resolved path traversal disallowed %q", rel)
	}
	allowLoopback := netguard.IsLoopbackHost(base.Hostname())
	if _, err := AllowedURLForBase(resolved.String(), allowLoopback); err != nil {
		return "", err
	}
	return resolved.String(), nil
}

func hasTraversalSegment(p string) bool {
	if p == "" {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func sanitizeStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, item := range in {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeHomepageURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return ""
	}
	return u.String()
}

func extractTarGzSafe(archive []byte, destRoot string, limits unpackLimits) error {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	defer gz.Close()

	// 限制 gzip 总解压字节流，防范恶意高压缩比 PAX 扩展头引发 OOM。
	limited := io.LimitReader(gz, limits.totalBytes+4*1024*1024)
	tr := tar.NewReader(limited)
	cleanRoot := filepath.Clean(destRoot)
	var totalBytes int64
	entries := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		entries++
		if entries > limits.entries {
			return errors.New("archive exceeds max entry limit")
		}
		name := filepath.ToSlash(strings.TrimSpace(hdr.Name))
		if name == "" || name == "." || name == "./" {
			continue
		}
		if strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
			return fmt.Errorf("disallowed absolute archive path %q", hdr.Name)
		}
		cleaned := filepath.Clean(filepath.FromSlash(name))
		if cleaned == "." {
			continue
		}
		if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || filepath.IsAbs(cleaned) {
			return fmt.Errorf("path traversal blocked: %q", hdr.Name)
		}
		target := filepath.Join(cleanRoot, cleaned)
		rel, err := filepath.Rel(cleanRoot, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("path escapes root: %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size < 0 {
				return fmt.Errorf("file %q has negative size", hdr.Name)
			}
			totalBytes += hdr.Size
			if err := limits.checkFile(name, hdr.Size, totalBytes); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			mode := os.FileMode(0o600)
			if hdr.Mode&0o111 != 0 {
				mode = 0o700
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(f, io.LimitReader(tr, limits.fileBytes+1))
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			if n > limits.fileBytes {
				return fmt.Errorf("file %q exceeded declared size", hdr.Name)
			}
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("links are not allowed in marketplace archive: %q", hdr.Name)
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		default:
			return fmt.Errorf("unsupported archive entry type %d for %q", hdr.Typeflag, hdr.Name)
		}
	}
}
