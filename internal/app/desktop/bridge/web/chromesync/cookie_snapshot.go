// cookie_snapshot.go 整理一次从 Chrome 读到的 Cookie，判断哪些要写入、哪些真的没了，核心入口为 newCookieSnapshot。
package chromesync

import "strings"

// cookieSnapshot 是一次读取整理后的结果。
type cookieSnapshot struct {
	cookies     map[string]SyncCookie // 可以写入的条目
	unreadable  map[string]bool       // 还在、但值解不开的条目
	skippedPart int
	profile     string // 实际读取的 Chrome 配置目录
	keepMissing bool   // 源文件不见了，这次的空结果不能用来删除
}

// newCookieSnapshot 整理 raw；lastProfile 是上次同步用的配置，用来区分「库突然不见」和「用户换了配置」。
func newCookieSnapshot(reader ChromeCookieReader, raw []SyncCookie, profile, lastProfile string) cookieSnapshot {
	snap := cookieSnapshot{
		cookies:    make(map[string]SyncCookie, len(raw)),
		unreadable: map[string]bool{},
		profile:    profile,
	}
	for _, c := range raw {
		switch {
		case c.Partitioned:
			snap.skippedPart++
		case strings.TrimSpace(c.Domain) == "" || strings.TrimSpace(c.Name) == "":
			continue
		case c.Unreadable:
			snap.unreadable[c.Key()] = true
		default:
			snap.cookies[c.Key()] = c
		}
	}
	if resolver, ok := reader.(interface{ ResolvedProfile(string) string }); ok {
		if resolved := strings.TrimSpace(resolver.ResolvedProfile(profile)); resolved != "" {
			snap.profile = resolved
		}
	}
	// 同一个配置的库突然找不到，不等于用户退出了登录，已同步的要留着；换了配置则照旧清掉上一个的。
	sameProfile := lastProfile == "" || lastProfile == snap.profile
	if source, ok := reader.(interface{ SourceFingerprint(string) string }); ok && len(raw) == 0 {
		snap.keepMissing = sameProfile && source.SourceFingerprint(profile) == ""
	}
	return snap
}

// gone 报告曾同步过的条目是不是确实从 Chrome 里消失了，只有这种才跟着删。
func (s cookieSnapshot) gone(key string) bool {
	_, present := s.cookies[key]
	return !present && !s.unreadable[key] && !s.keepMissing
}
