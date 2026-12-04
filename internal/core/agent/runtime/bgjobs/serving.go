// serving.go 从后台任务流式输出中零轮询识别本机 Dev Server URL（localhost/127.0.0.1/::1/0.0.0.0/::），
// 命中后将任务标记为 standing（常驻服务，不阻塞会话进入闲置，且为端口发现补充路径与协议）。
package bgjobs

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const servingCarryChars = 256

var (
	ansiColorRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	localURLRe  = regexp.MustCompile(`https?://[^\s\x1b<>"'()]+`)
)

// AdvertisedURL 表示从进程输出中观测到的本机服务地址。
type AdvertisedURL struct {
	URL  string
	Host string
	Port int
}

// ServingDetector 跨 chunk 增量扫描进程输出中的本机监听 URL。
type ServingDetector struct {
	carry string
	seen  map[string]bool
	urls  []AdvertisedURL
}

// Feed 喂入一块原始输出文本，返回本次是否首次发现本机服务 URL。
func (d *ServingDetector) Feed(chunk string) bool {
	if chunk == "" {
		return false
	}
	clean := ansiColorRe.ReplaceAllString(chunk, "")
	window := d.carry + clean
	if len(clean) > servingCarryChars {
		d.carry = clean[len(clean)-servingCarryChars:]
	} else if len(window) > servingCarryChars {
		d.carry = window[len(window)-servingCarryChars:]
	} else {
		d.carry = window
	}

	foundNew := false
	for _, raw := range localURLRe.FindAllString(window, -1) {
		cand := strings.TrimRight(raw, ".,;:]")
		u, err := url.Parse(cand)
		if err != nil || u.Host == "" {
			continue
		}
		portStr := u.Port()
		if portStr == "" {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			continue
		}
		host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
		if !isLocalServeHost(host) {
			continue
		}
		if d.seen == nil {
			d.seen = map[string]bool{}
		}
		norm := u.String()
		if !d.seen[norm] {
			d.seen[norm] = true
			d.urls = append(d.urls, AdvertisedURL{URL: norm, Host: normalizeLocalHost(host), Port: port})
			foundNew = true
		}
	}
	return foundNew
}

// URLs 返回按发现顺序去重后的本机服务地址列表副本。
func (d *ServingDetector) URLs() []AdvertisedURL {
	return append([]AdvertisedURL(nil), d.urls...)
}

func isLocalServeHost(host string) bool {
	switch host {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0", "::":
		return true
	default:
		return false
	}
}

func normalizeLocalHost(host string) string {
	switch strings.ToLower(strings.Trim(host, "[]")) {
	case "", "*", "0.0.0.0", "::":
		return "127.0.0.1"
	case "::1":
		return "127.0.0.1"
	default:
		return host
	}
}
