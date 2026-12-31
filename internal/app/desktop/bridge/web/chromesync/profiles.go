// profiles.go 实现 Chrome Local State 解析、配置文件发现与排序、Cookie 载荷等价比较，
// 以及同步错误规范化与脱敏辅助函数（严禁任何 Cookie 值进入日志或报错）。
package chromesync

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"plume/internal/app/state/kit/browserdata"
)

// EnvChromeUserDataDir 指定 Chrome 用户数据根目录的测试隔离环境变量名；
// 显式设置后仅探测该目录，绝不回退 os.UserHomeDir()，设为空或 "none" 时直接返回空配置列表。
const EnvChromeUserDataDir = "PLUME_CHROME_USER_DATA_DIR"

// ChromeProfileInfo 描述从 Chrome Local State 或配置目录解析出的单个配置文件脱敏元数据。
type ChromeProfileInfo struct {
	Dir         string
	DisplayName string
	Active      bool
	CookiesPath string
}

type chromeLocalState struct {
	Profile struct {
		LastUsed           string                         `json:"last_used"`
		LastActiveProfiles []string                       `json:"last_active_profiles"`
		InfoCache          map[string]chromeProfileRecord `json:"info_cache"`
	} `json:"profile"`
}

type chromeProfileRecord struct {
	Name         string `json:"name"`
	ShortcutName string `json:"shortcut_name"`
	GAIAName     string `json:"gaia_name"`
	IsEphemeral  bool   `json:"is_ephemeral"`
}

func readChromeLocalState(root string) (chromeLocalState, error) {
	var state chromeLocalState
	raw, err := os.ReadFile(filepath.Join(root, "Local State"))
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return state, ErrFDARequired
		}
		if errors.Is(err, os.ErrNotExist) {
			return state, nil
		}
		return state, err
	}
	if json.Unmarshal(raw, &state) != nil {
		return chromeLocalState{}, nil
	}
	return state, nil
}

func resolveProfileCookiesPath(root, profileDir string) (string, error) {
	if !browserdata.IsSafeChromeProfileDir(profileDir) {
		return "", errors.New("browser: invalid chrome profile")
	}
	for _, cand := range []string{
		filepath.Join(root, profileDir, "Network", "Cookies"),
		filepath.Join(root, profileDir, "Cookies"),
	} {
		info, err := os.Stat(cand)
		if err == nil && !info.IsDir() {
			return cand, nil
		}
		if errors.Is(err, os.ErrPermission) {
			return "", ErrFDARequired
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if _, err := os.Stat(filepath.Join(root, profileDir)); errors.Is(err, os.ErrPermission) {
		return "", ErrFDARequired
	}
	return "", os.ErrNotExist
}

func discoverChromeProfilesInDir(root string) ([]ChromeProfileInfo, string, error) {
	if strings.TrimSpace(root) == "" {
		return []ChromeProfileInfo{}, "", nil
	}
	ls, err := readChromeLocalState(root)
	if err != nil {
		return nil, "", err
	}
	cache := ls.Profile.InfoCache
	usable := func(dir string) bool {
		if !browserdata.IsSafeChromeProfileDir(dir) {
			return false
		}
		rec, ok := cache[dir]
		return !ok || !rec.IsEphemeral
	}
	lastUsed := ""
	if usable(ls.Profile.LastUsed) {
		lastUsed = ls.Profile.LastUsed
	} else {
		for _, cand := range ls.Profile.LastActiveProfiles {
			if usable(cand) {
				lastUsed = cand
				break
			}
		}
	}
	candidates := make(map[string]struct{}, len(cache)+2)
	for dir, rec := range cache {
		if browserdata.IsSafeChromeProfileDir(dir) && !rec.IsEphemeral {
			candidates[dir] = struct{}{}
		}
	}
	if lastUsed != "" {
		candidates[lastUsed] = struct{}{}
	}
	for _, dir := range ls.Profile.LastActiveProfiles {
		if usable(dir) {
			candidates[dir] = struct{}{}
		}
	}
	entries, readErr := os.ReadDir(root)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		if errors.Is(readErr, os.ErrPermission) {
			return nil, "", ErrFDARequired
		}
		return nil, "", readErr
	}
	for _, ent := range entries {
		dir := ent.Name()
		if !ent.IsDir() || !usable(dir) {
			continue
		}
		if _, seen := candidates[dir]; seen {
			continue
		}
		p, pErr := resolveProfileCookiesPath(root, dir)
		if errors.Is(pErr, ErrFDARequired) {
			return nil, "", ErrFDARequired
		}
		if pErr == nil && p != "" {
			candidates[dir] = struct{}{}
		}
	}
	profiles := make([]ChromeProfileInfo, 0, len(candidates))
	cookiePathByDir := make(map[string]string, len(candidates))
	for dir := range candidates {
		cPath, pErr := resolveProfileCookiesPath(root, dir)
		if errors.Is(pErr, ErrFDARequired) {
			return nil, "", ErrFDARequired
		}
		if pErr != nil && !errors.Is(pErr, os.ErrNotExist) {
			return nil, "", pErr
		}
		rec, inCache := cache[dir]
		if !inCache && cPath == "" {
			continue
		}
		cookiePathByDir[dir] = cPath
		disp := cmp.Or(
			strings.TrimSpace(rec.Name),
			strings.TrimSpace(rec.ShortcutName),
			strings.TrimSpace(rec.GAIAName),
			strings.TrimSpace(dir),
		)
		profiles = append(profiles, ChromeProfileInfo{
			Dir: dir, DisplayName: disp, Active: dir == lastUsed, CookiesPath: cPath,
		})
	}
	slices.SortFunc(profiles, func(a, b ChromeProfileInfo) int {
		if a.Active != b.Active {
			if a.Active {
				return -1
			}
			return 1
		}
		if (a.CookiesPath != "") != (b.CookiesPath != "") {
			if a.CookiesPath != "" {
				return -1
			}
			return 1
		}
		if a.Dir == "Default" && b.Dir != "Default" {
			return -1
		}
		if b.Dir == "Default" && a.Dir != "Default" {
			return 1
		}
		return cmp.Compare(a.Dir, b.Dir)
	})
	return profiles, pickActiveChromeProfile(lastUsed, ls.Profile.LastActiveProfiles, profiles, cookiePathByDir), nil
}

func pickActiveChromeProfile(lastUsed string, lastActive []string, profiles []ChromeProfileInfo, cookiePathByDir map[string]string) string {
	if lastUsed != "" && cookiePathByDir[lastUsed] != "" {
		return lastUsed
	}
	for _, cand := range lastActive {
		if cookiePathByDir[cand] != "" {
			return cand
		}
	}
	if cookiePathByDir["Default"] != "" {
		return "Default"
	}
	for _, prof := range profiles {
		if prof.CookiesPath != "" {
			return prof.Dir
		}
	}
	if lastUsed != "" {
		return lastUsed
	}
	return "Default"
}

func sameCookiePayload(a, b SyncCookie) bool {
	return a.Name == b.Name &&
		a.Domain == b.Domain &&
		a.Path == b.Path &&
		a.Value == b.Value &&
		a.Secure == b.Secure &&
		a.HTTPOnly == b.HTTPOnly &&
		a.SameSite == b.SameSite &&
		a.Partitioned == b.Partitioned &&
		a.Expires.IsZero() == b.Expires.IsZero() &&
		(a.Expires.IsZero() || a.Expires.Unix() == b.Expires.Unix())
}

// ErrSkipInvalidCookie 标识单条 Chrome Cookie 因属性或格式不被目标 WebView 接受而跳过，不触发整条同步链路暂停。
var ErrSkipInvalidCookie = errors.New("browser: skip incompatible cookie")

// NormalizeSetCookieErr 将目标 WebView 拒绝单条不兼容 Cookie 的底层错误归类为 ErrSkipInvalidCookie，致命错误原样返回。
func NormalizeSetCookieErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.HasPrefix(msg, "mygo: cookies: invalid ") ||
		strings.HasPrefix(msg, "mygo: cookies: Set could not construct NSHTTPCookie") ||
		strings.HasPrefix(msg, "mygo: cookies: Set made NSHTTPCookie ") {
		return ErrSkipInvalidCookie
	}
	return err
}

func redactSyncError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrFDARequired) {
		return ErrFDARequired.Error()
	}
	if errors.Is(err, ErrChromeSyncUnsupported) {
		return ErrChromeSyncUnsupported.Error()
	}
	if errors.Is(err, ErrKeychainUnavailable) {
		return ErrKeychainUnavailable.Error()
	}
	return "Chrome cookie sync failed"
}
