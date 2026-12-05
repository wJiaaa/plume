// market_codec.go 负责 marketplace.json 严格解码、目标平台包选择以及零外部进程依赖的安全 tar.gz 解包。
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
	"sort"
	"strings"
)

type rawCatalog struct {
	Plugins []rawCatalogEntry `json:"plugins"`
}

type rawBuild struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type rawCatalogEntry struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	DisplayName   string              `json:"displayName"`
	Description   string              `json:"description"`
	Kind          string              `json:"kind"`
	Version       string              `json:"version"`
	Author        string              `json:"author"`
	Category      string              `json:"category"`
	Keywords      []string            `json:"keywords"`
	Homepage      string              `json:"homepage"`
	License       string              `json:"license"`
	Prompts       []string            `json:"prompts"`
	DefaultPrompt []string            `json:"defaultPrompt"`
	Skills        int                 `json:"skills"`
	Icon          string              `json:"icon"`
	Readme        string              `json:"readme"`
	Builds        map[string]rawBuild `json:"builds"`
}

func parseCatalogJSON(raw []byte, base *url.URL, target string) ([]Entry, error) {
	var doc rawCatalog
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("market: parse catalog json: %w", err)
	}
	out := make([]Entry, 0, len(doc.Plugins))
	seen := make(map[string]bool, len(doc.Plugins))
	for _, r := range doc.Plugins {
		id := strings.TrimSpace(r.Name)
		if id == "" {
			id = strings.TrimSpace(r.ID)
		}
		if id == "" || seen[id] || strings.TrimSpace(r.Version) == "" {
			continue
		}
		kind := NormalizeKind(r.Kind)
		build, ok := pickBuild(r.Builds, target, kind)
		if !ok {
			continue
		}
		buildURL, err := resolveRelativeURL(base, build.Path)
		if err != nil {
			continue
		}
		display := strings.TrimSpace(r.DisplayName)
		if display == "" {
			display = id
		}
		prompts := r.Prompts
		if len(prompts) == 0 {
			prompts = r.DefaultPrompt
		}
		entry := Entry{
			ID:          id,
			Kind:        kind,
			Name:        display,
			Description: strings.TrimSpace(r.Description),
			Version:     strings.TrimSpace(r.Version),
			Author:      strings.TrimSpace(r.Author),
			Category:    strings.TrimSpace(r.Category),
			Keywords:    append([]string(nil), r.Keywords...),
			Homepage:    strings.TrimSpace(r.Homepage),
			License:     strings.TrimSpace(r.License),
			Prompts:     append([]string(nil), prompts...),
			SkillsCount: r.Skills,
			BuildURL:    buildURL,
			BuildSHA256: strings.ToLower(strings.TrimSpace(build.SHA256)),
			BuildSize:   build.Size,
		}
		if iconU, err := resolveRelativeURL(base, r.Icon); err == nil {
			entry.IconURL = iconU
		}
		if readmeU, err := resolveRelativeURL(base, r.Readme); err == nil {
			entry.ReadmeURL = readmeU
		}
		seen[id] = true
		out = append(out, entry)
	}
	return out, nil
}

func pickBuild(builds map[string]rawBuild, target string, kind Kind) (rawBuild, bool) {
	if len(builds) == 0 {
		return rawBuild{}, false
	}
	valid := func(b rawBuild) bool {
		return strings.TrimSpace(b.Path) != "" &&
			sha256HexRe.MatchString(strings.ToLower(strings.TrimSpace(b.SHA256))) &&
			b.Size > 0
	}
	if b, ok := builds[target]; ok && valid(b) {
		return b, true
	}
	// 纯声明式技能合集与连接器（无平台二进制）若当前平台键缺省，回退选取字典序首个有效构建包。
	if kind == KindSkill || kind == KindConnector {
		keys := make([]string, 0, len(builds))
		for k := range builds {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if valid(builds[k]) {
				return builds[k], true
			}
		}
	}
	return rawBuild{}, false
}

func resolveRelativeURL(base *url.URL, rel string) (string, error) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return "", errors.New("empty relative path")
	}
	ref, err := url.Parse(trimmed)
	if err != nil {
		return "", err
	}
	resolved := base.ResolveReference(ref)
	allowLoopback := base != nil && isLoopbackHost(base.Hostname())
	if _, err := AllowedURLForBase(resolved.String(), allowLoopback); err != nil {
		return "", err
	}
	return resolved.String(), nil
}

func extractTarGzSafe(archive []byte, destRoot string) error {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return err
	}
	defer gz.Close()

	// 限制 gzip 总解压字节流，防范恶意高压缩比 PAX 扩展头引发 OOM。
	limited := io.LimitReader(gz, maxUnpackTotalBytes+4*1024*1024)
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
		if entries > maxUnpackEntries {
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
			if hdr.Size < 0 || hdr.Size > maxUnpackFileBytes {
				return fmt.Errorf("file %q exceeds size limit", hdr.Name)
			}
			totalBytes += hdr.Size
			if totalBytes > maxUnpackTotalBytes {
				return errors.New("archive exceeds total unpacked size limit")
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(f, io.LimitReader(tr, maxUnpackFileBytes+1))
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			if n > maxUnpackFileBytes {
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
