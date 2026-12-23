// serving.go 从后台任务流式输出中零轮询识别本机 Dev Server 监听地址（含带协议 URL 与无 http:// 前缀的标准监听日志），
// 命中后将任务标记为 standing（常驻服务，不阻塞会话进入闲置，且为端口发现补充路径与协议）。
package bgjobs

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const servingCarryChars = 256

var (
	ansiColorRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	localURLRe  = regexp.MustCompile(`https?://[^\s\x1b<>"'()]+`)
	// 匹配 "Serving HTTP on 0.0.0.0 port 8123" / "Listening on :8123" / "Listening on port 8123" / "bound to [::]:8080" 等标准监听日志。
	listenCtxHostPortRe = regexp.MustCompile(`(?i)\b(?:serving(?:\s+https?)?|listening|listen|bound|binding|running|started|ready|available|accepting)\b[^\r\n]{0,60}?(?:(?:on|at|to)\s+)?(\[::1?\]|0\.0\.0\.0|127\.0\.0\.1|localhost|\*)?:(\d{2,5})\b`)
	listenCtxPortWordRe = regexp.MustCompile(`(?i)\b(?:serving(?:\s+https?)?|listening|listen|bound|binding|running|started|ready|available|accepting)\b[^\r\n]{0,60}?\bport\s+(\d{2,5})\b`)
	bareLocalHostPortRe = regexp.MustCompile(`(?i)(?:^|[\s(\["'=])(\[::1?\]|0\.0\.0\.0|127\.0\.0\.1|localhost):(\d{2,5})(?:\b|$)`)
)

// AdvertisedURL 表示从进程输出或 OS 端口扫描中观测到的本机服务地址。
type AdvertisedURL struct {
	URL  string
	Host string
	Port int
}

// ServingDetector 跨 chunk 增量扫描进程输出中的本机监听 URL 与常见无协议头监听日志。
type ServingDetector struct {
	carry     string
	seen      map[string]bool
	seenPorts map[string]bool
	urls      []AdvertisedURL
	standing  bool
}

// Feed 喂入一块原始输出文本，返回本次是否首次发现本机服务监听地址。
func (d *ServingDetector) Feed(chunk string) bool {
	if chunk == "" || d.standing {
		return false
	}
	clean := chunk
	if strings.IndexByte(chunk, '\x1b') >= 0 {
		clean = ansiColorRe.ReplaceAllString(chunk, "")
	}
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
		port, ok := parseValidPort(u.Port())
		if !ok {
			continue
		}
		host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
		if !isLocalServeHost(host) {
			continue
		}
		if d.recordURL(u.String(), normalizeLocalHost(host), port, true) {
			foundNew = true
		}
	}

	for _, line := range strings.Split(window, "\n") {
		if d.scanBareListenLine(line) {
			foundNew = true
		}
	}
	if foundNew {
		d.standing = true
		d.carry = ""
	}
	return foundNew
}

// RecordLocalPort 登记从 OS 套接字扫描确认的本机监听端口，返回本次是否首次记录该端口。
func (d *ServingDetector) RecordLocalPort(host string, port int) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	normHost := normalizeLocalHost(host)
	added := d.recordURL(fmt.Sprintf("http://%s:%d/", normHost, port), normHost, port, false)
	if added {
		d.standing = true
		d.carry = ""
	}
	return added
}

func (d *ServingDetector) scanBareListenLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || isClientConnectErrorLine(trimmed) {
		return false
	}
	found := false
	for _, m := range listenCtxHostPortRe.FindAllStringSubmatchIndex(trimmed, -1) {
		if len(m) < 6 {
			continue
		}
		host := ""
		if m[2] >= 0 && m[3] >= 0 {
			host = trimmed[m[2]:m[3]]
		} else if m[4] >= 2 && isASCIIDigit(trimmed[m[4]-2]) {
			// 排除形如 "12:34" 的时间戳片段，仅接受前字符非数字的 ":port"。
			continue
		}
		port, ok := parseValidPort(trimmed[m[4]:m[5]])
		if !ok {
			continue
		}
		if host != "" && !isLocalServeHostOrWildcard(host) {
			continue
		}
		if d.RecordLocalPort(host, port) {
			found = true
		}
	}
	for _, m := range listenCtxPortWordRe.FindAllStringSubmatch(trimmed, -1) {
		if len(m) < 2 {
			continue
		}
		port, ok := parseValidPort(m[1])
		if !ok {
			continue
		}
		if d.RecordLocalPort("", port) {
			found = true
		}
	}
	for _, m := range bareLocalHostPortRe.FindAllStringSubmatch(trimmed, -1) {
		if len(m) < 3 {
			continue
		}
		port, ok := parseValidPort(m[2])
		if !ok {
			continue
		}
		if d.RecordLocalPort(m[1], port) {
			found = true
		}
	}
	return found
}

func (d *ServingDetector) recordURL(rawURL, normHost string, port int, explicitURL bool) bool {
	if d.seen == nil {
		d.seen = map[string]bool{}
	}
	if d.seenPorts == nil {
		d.seenPorts = map[string]bool{}
	}
	portKey := fmt.Sprintf("%s:%d", normHost, port)
	if !explicitURL && d.seenPorts[portKey] {
		return false
	}
	if d.seen[rawURL] {
		return false
	}
	d.seen[rawURL] = true
	d.seenPorts[portKey] = true
	d.urls = append(d.urls, AdvertisedURL{URL: rawURL, Host: normHost, Port: port})
	return true
}

func parseValidPort(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port <= 0 || port > 65535 {
		return 0, false
	}
	return port, true
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

func isClientConnectErrorLine(line string) bool {
	low := strings.ToLower(line)
	for _, token := range []string{
		"connection refused", "econnrefused", "dial tcp", "failed to connect", "cannot connect", "connect: ",
	} {
		if strings.Contains(low, token) {
			return true
		}
	}
	return false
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

func isLocalServeHostOrWildcard(host string) bool {
	clean := strings.ToLower(strings.Trim(host, "[]"))
	return clean == "*" || isLocalServeHost(clean)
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
