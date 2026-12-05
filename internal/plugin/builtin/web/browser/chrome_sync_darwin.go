//go:build darwin

// chrome_sync_darwin.go 在 macOS 下以零 cgo 方式实现 Chrome Cookies SQLite 只读拷贝解析与 Keychain AES-128-CBC 解密。
// Cookie 明文与 Keychain 口令仅驻留内存并在同步后立即丢弃，严禁写入日志或错误信息。
package browser

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
	"golang.org/x/crypto/pbkdf2"
)

const (
	chromeEpochOffsetSeconds = 11644473600 // 1601-01-01 到 1970-01-01 的秒数差
	chromeSalt               = "saltysalt"
	chromePBKDF2Iterations   = 1003
	chromeKeyLen             = 16
)

func isChromeSyncSupported() bool { return true }

func defaultChromeCookieReader() ChromeCookieReader {
	return &darwinChromeReader{}
}

type darwinChromeReader struct {
	keyMu    sync.Mutex
	keyReady bool
	aesKey   []byte
}

func chromeCookiesPath(profile string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("browser: home directory unavailable")
	}
	prof := strings.TrimSpace(profile)
	if prof == "" || strings.ContainsAny(prof, `/\`) || strings.Contains(prof, "..") {
		prof = "Default"
	}
	return filepath.Join(home, "Library", "Application Support", "Google", "Chrome", prof, "Cookies"), nil
}

func (r *darwinChromeReader) CheckAccess(profile string) error {
	p, err := chromeCookiesPath(profile)
	if err != nil {
		return err
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return ErrFDARequired
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	_ = f.Close()
	return nil
}

func (r *darwinChromeReader) ReadCookies(ctx context.Context, profile string) ([]SyncCookie, error) {
	srcPath, err := chromeCookiesPath(profile)
	if err != nil {
		return nil, err
	}
	if _, statErr := os.Stat(srcPath); errors.Is(statErr, os.ErrNotExist) {
		return nil, nil
	} else if errors.Is(statErr, os.ErrPermission) {
		return nil, ErrFDARequired
	}

	tmpDir, err := os.MkdirTemp("", "plume-chrome-cookies-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	dstDB := filepath.Join(tmpDir, "Cookies")
	if err := copyFileReadOnly(srcPath, dstDB); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, ErrFDARequired
		}
		return nil, err
	}
	for _, suf := range []string{"-wal", "-shm"} {
		_ = copyFileReadOnly(srcPath+suf, dstDB+suf)
	}

	key, keyErr := r.deriveKey(ctx)
	db, err := sqlite.Open(ctx, dstDB, sqlite.OpenOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	// Chrome v114+ 存在 top_frame_site_key 与 has_cross_site_ancestor 列；若旧表缺少则回退基础查询。
	rows, err := db.Query(ctx,
		`SELECT host_key, name, path, value, encrypted_value, expires_utc, is_secure, is_httponly, samesite,
		        COALESCE(top_frame_site_key, ''), COALESCE(has_cross_site_ancestor, 0)
		 FROM cookies`)
	withPartitionCols := true
	if err != nil {
		withPartitionCols = false
		rows, err = db.Query(ctx,
			`SELECT host_key, name, path, value, encrypted_value, expires_utc, is_secure, is_httponly, samesite
			 FROM cookies`)
		if err != nil {
			return nil, err
		}
	}

	return parseChromeCookieRows(rows.Values, withPartitionCols, key, keyErr, time.Now())
}

func parseChromeCookieRows(rows [][]any, withPartitionCols bool, key []byte, keyErr error, now time.Time) ([]SyncCookie, error) {
	var out []SyncCookie
	for _, row := range rows {
		if len(row) < 9 {
			continue
		}
		host := sqlStr(row[0])
		name := sqlStr(row[1])
		path := sqlStr(row[2])
		plainVal := sqlStr(row[3])
		encVal := sqlBytes(row[4])
		expiresUTC := sqlInt64(row[5])
		isSecure := sqlInt64(row[6])
		isHTTPOnly := sqlInt64(row[7])
		sameSite := sqlInt64(row[8])
		partitioned := false
		if withPartitionCols && len(row) >= 11 {
			partitioned = strings.TrimSpace(sqlStr(row[9])) != "" || sqlInt64(row[10]) != 0
		}
		val := plainVal
		if val == "" && len(encVal) > 0 {
			// Keychain 解密失败时绝不写入空值 Cookie 覆写已有登录态，立即返回脱敏错误。
			if keyErr != nil || len(key) != chromeKeyLen {
				return nil, ErrKeychainUnavailable
			}
			dec, ok := decryptChromeCookieValue(key, host, encVal)
			if !ok {
				continue
			}
			val = dec
		}
		exp := chromeExpiresToTime(expiresUTC)
		if !exp.IsZero() && exp.Before(now) {
			continue
		}
		out = append(out, SyncCookie{
			Name:        name,
			Value:       val,
			Domain:      host,
			Path:        path,
			Expires:     exp,
			Secure:      isSecure != 0,
			HTTPOnly:    isHTTPOnly != 0,
			SameSite:    chromeSameSite(sameSite),
			Partitioned: partitioned,
		})
	}
	return out, nil
}

func sqlStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return ""
	}
}

func sqlBytes(v any) []byte {
	switch x := v.(type) {
	case []byte:
		return x
	case string:
		return []byte(x)
	default:
		return nil
	}
}

func sqlInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	default:
		return 0
	}
}

func (r *darwinChromeReader) deriveKey(ctx context.Context) ([]byte, error) {
	r.keyMu.Lock()
	if r.keyReady && len(r.aesKey) == chromeKeyLen {
		cp := append([]byte(nil), r.aesKey...)
		r.keyMu.Unlock()
		return cp, nil
	}
	r.keyMu.Unlock()

	cmd := exec.CommandContext(ctx, "security", "find-generic-password", "-w", "-s", "Chrome Safe Storage", "-a", "Chrome")
	rawSecret, err := cmd.Output()
	if err != nil {
		return nil, ErrKeychainUnavailable
	}
	pass := bytes.TrimSpace(rawSecret)
	derived := pbkdf2.Key(pass, []byte(chromeSalt), chromePBKDF2Iterations, chromeKeyLen, sha1.New)
	// 清空原始口令缓冲。
	for i := range rawSecret {
		rawSecret[i] = 0
	}

	r.keyMu.Lock()
	r.aesKey = derived
	r.keyReady = true
	cp := append([]byte(nil), derived...)
	r.keyMu.Unlock()
	return cp, nil
}

// decryptChromeCookieValue 解密 macOS Chrome v10 AES-128-CBC 加密 Cookie，兼容 Chrome v130+ 32 字节域 SHA-256 前缀。
func decryptChromeCookieValue(key []byte, hostKey string, encrypted []byte) (string, bool) {
	if len(encrypted) <= 3 || string(encrypted[:3]) != "v10" {
		return "", false
	}
	ct := encrypted[3:]
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return "", false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", false
	}
	iv := bytes.Repeat([]byte{' '}, aes.BlockSize)
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ct)
	unpadded, ok := stripPKCS7Padding(plain, aes.BlockSize)
	if !ok {
		return "", false
	}
	// Chrome v130+ (DB version >= 24) 在明文前附带 SHA-256(host_key) 32 字节域绑定哈希。
	if len(unpadded) >= sha256.Size {
		sum := sha256.Sum256([]byte(hostKey))
		if bytes.Equal(unpadded[:sha256.Size], sum[:]) {
			unpadded = unpadded[sha256.Size:]
		}
	}
	return string(unpadded), true
}

func stripPKCS7Padding(data []byte, blockSize int) ([]byte, bool) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, false
	}
	pad := int(data[len(data)-1])
	if pad <= 0 || pad > blockSize || pad > len(data) {
		return nil, false
	}
	for i := len(data) - pad; i < len(data); i++ {
		if int(data[i]) != pad {
			return nil, false
		}
	}
	return data[:len(data)-pad], true
}

func chromeExpiresToTime(micros int64) time.Time {
	if micros <= 0 {
		return time.Time{}
	}
	unixSec := micros/1_000_000 - chromeEpochOffsetSeconds
	if unixSec <= 0 {
		return time.Time{}
	}
	return time.Unix(unixSec, 0).UTC()
}

func chromeSameSite(v int64) string {
	switch v {
	case 0:
		return "none"
	case 1:
		return "lax"
	case 2:
		return "strict"
	default:
		return ""
	}
}

func copyFileReadOnly(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
