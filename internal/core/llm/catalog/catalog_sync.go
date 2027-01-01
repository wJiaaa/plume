// catalog_sync.go 负责模型目录的本地缓存读取与远程拉取（带 ETag 条件请求），失败时保持现有目录不动。
package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/atomicfile"
)

// CatalogSyncInterval 是自动同步间隔：目录变化以天计，一小时一次足够及时，没变时只是一个 304。
const CatalogSyncInterval = time.Hour

const (
	catalogFetchTimeout = 30 * time.Second
	maxCatalogBodyBytes = 32 << 20
)

// CatalogSyncStatus 是一次同步的结果类别。
type CatalogSyncStatus string

// CatalogUpdated、CatalogUnchanged 与 CatalogFailed 表示远端模型目录同步的结果状态。
const (
	CatalogUpdated   CatalogSyncStatus = "updated"
	CatalogUnchanged CatalogSyncStatus = "unchanged"
	CatalogFailed    CatalogSyncStatus = "failed"
)

// CatalogSyncResult 描述一次同步结果；Failed 时 Error 写着原因。
type CatalogSyncResult struct {
	Status CatalogSyncStatus
	Error  string
}

type cachedCatalog struct {
	ETag     string          `json:"etag,omitempty"`
	Document json.RawMessage `json:"document"`
}

// CatalogCachePath 返回数据目录下的目录缓存文件路径。
func CatalogCachePath(dataDir string) string {
	return filepath.Join(dataDir, "model-catalog.json")
}

func readCatalogCache(cacheFile string) (etag string, doc CatalogDocument, ok bool) {
	raw, err := os.ReadFile(cacheFile)
	if err != nil {
		return "", CatalogDocument{}, false
	}
	var cached cachedCatalog
	if json.Unmarshal(raw, &cached) != nil {
		return "", CatalogDocument{}, false
	}
	doc, err = ParseCatalog(cached.Document)
	if err != nil {
		return "", CatalogDocument{}, false
	}
	return cached.ETag, doc, true
}

// LoadCachedCatalog 在启动时换上上次缓存的目录；没有或坏了就当没有，返回是否换上了。
func LoadCachedCatalog(cacheFile string) bool {
	_, doc, ok := readCatalogCache(cacheFile)
	return ok && InstallCatalog(doc)
}

// SyncCatalog 拉一次 pi 目录：压缩、整份校验、比当前新才换上，并缓存到 cacheFile。不返回 error，失败写在结果里。
func SyncCatalog(ctx context.Context, cacheFile string, client *http.Client) CatalogSyncResult {
	client = llm.WrapProviderHTTPClient(client, catalogFetchTimeout)
	ctx, cancel := context.WithTimeout(ctx, catalogFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ModelCatalogURL, nil)
	if err != nil {
		return CatalogSyncResult{Status: CatalogFailed, Error: err.Error()}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Plume")
	// ETag 只在那份缓存正是当前生效的目录时才用：否则一个 304 会让缓存坏掉之后永远拉不到新的。
	if etag, cached, ok := readCatalogCache(cacheFile); ok && etag != "" && cached.Source.Revision == ActiveCatalog().Source.Revision {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return CatalogSyncResult{Status: CatalogFailed, Error: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return CatalogSyncResult{Status: CatalogUnchanged}
	}
	if resp.StatusCode != http.StatusOK {
		return CatalogSyncResult{Status: CatalogFailed, Error: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBodyBytes+1))
	if err != nil {
		return CatalogSyncResult{Status: CatalogFailed, Error: err.Error()}
	}
	if len(body) > maxCatalogBodyBytes {
		return CatalogSyncResult{Status: CatalogFailed, Error: fmt.Sprintf("catalog response exceeds %d bytes", maxCatalogBodyBytes)}
	}

	updatedAt := time.Now().UTC()
	if lm, err := http.ParseTime(resp.Header.Get("Last-Modified")); err == nil {
		updatedAt = lm.UTC()
	}
	revision := resp.Header.Get("X-Pi-Model-Catalog-Revision")
	if revision == "" {
		sum := sha256.Sum256(body)
		revision = "sha256-" + hex.EncodeToString(sum[:])
	}
	doc, err := CompactPiCatalog(body, CatalogSource{
		Name: "pi.dev", URL: ModelCatalogURL, Revision: revision, UpdatedAt: updatedAt.Format(time.RFC3339Nano),
	})
	if err != nil {
		return CatalogSyncResult{Status: CatalogFailed, Error: err.Error()}
	}
	updated := InstallCatalog(doc)
	// 缓存写不进去只是下次启动没有缓存，不影响这次同步的结果。
	if err := writeCatalogCache(cacheFile, resp.Header.Get("ETag"), ActiveCatalog()); err != nil {
		return CatalogSyncResult{Status: statusOf(updated), Error: err.Error()}
	}
	return CatalogSyncResult{Status: statusOf(updated)}
}

func statusOf(updated bool) CatalogSyncStatus {
	if updated {
		return CatalogUpdated
	}
	return CatalogUnchanged
}

func writeCatalogCache(cacheFile, etag string, doc CatalogDocument) error {
	docRaw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	body, err := json.Marshal(cachedCatalog{ETag: etag, Document: docRaw})
	if err != nil {
		return err
	}
	if err := atomicfile.EnsurePrivateDir(filepath.Dir(cacheFile)); err != nil {
		return err
	}
	return atomicfile.WriteFile(cacheFile, body, 0o644)
}
