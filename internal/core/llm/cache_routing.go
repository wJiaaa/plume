// cache_routing.go 负责生成跨协议缓存粘性路由键、防截断碰撞摘要、Anthropic 会话元数据与端点必填会话头。
package llm

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
)

const (
	routingBodyKeyMax   = 64
	routingHeaderKeyMax = 256
)

var (
	routingDeviceOnce sync.Once
	routingDeviceID   string
)

func routingDigest16(text string) string {
	run := func(seed uint32) uint32 {
		h := seed
		for i := 0; i < len(text); i++ {
			h ^= uint32(text[i])
			h *= 0x01000193
		}
		return h
	}
	return fmt.Sprintf("%08x%08x", run(0x811c9dc5), run(0x050c5d1f))
}

func isVisibleASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// FitRoutingKey 将任意会话标识压进 maxLen 且满足可见 ASCII 约束；超长或含不可见字符时保留可读前缀并附加全量 FNV 摘要，
// 防止主会话与子代理长前缀截断后撞成同一个缓存路由键。
func FitRoutingKey(key string, maxLen int) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || maxLen <= 0 {
		return ""
	}
	if len(trimmed) <= maxLen && isVisibleASCII(trimmed) {
		return trimmed
	}
	hash := routingDigest16(trimmed)
	var clean strings.Builder
	clean.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		b := trimmed[i]
		if b >= 0x21 && b <= 0x7e {
			clean.WriteByte(b)
		}
	}
	headLimit := maxLen - len(hash) - 1
	if headLimit <= 0 {
		if maxLen < len(hash) {
			return hash[:maxLen]
		}
		return hash
	}
	head := clean.String()
	if len(head) > headLimit {
		head = head[:headLimit]
	}
	if head == "" {
		return hash
	}
	return head + "-" + hash
}

// OpenAICacheRouting 生成 OpenAI Chat / Responses 共用的缓存粘性请求体键与会话请求头。
// 若该端点已拒收 prompt_cache_key，仅省略请求体字段，仍保留对 OpenRouter 与号池生效的 x-session-id / session_id 头。
func OpenAICacheRouting(sessionID string, cacheKeyDropped bool) (bodyKey string, headers map[string]string) {
	trimmed := strings.TrimSpace(sessionID)
	if trimmed == "" {
		return "", nil
	}
	hdrVal := FitRoutingKey(trimmed, routingHeaderKeyMax)
	headers = map[string]string{
		"x-session-id": hdrVal,
		"session_id":   hdrVal,
	}
	if !cacheKeyDropped {
		bodyKey = FitRoutingKey(trimmed, routingBodyKeyMax)
	}
	return bodyKey, headers
}

func stableRoutingDeviceID() string {
	routingDeviceOnce.Do(func() {
		host, _ := os.Hostname()
		home, _ := os.UserHomeDir()
		sum := sha256.Sum256([]byte("plume-device\x00" + host + "\x00" + home))
		routingDeviceID = hex.EncodeToString(sum[:])
	})
	return routingDeviceID
}

// AnthropicMetadataUserID 生成与 Claude Code / 号池兼容的 metadata.user_id JSON 字符串；空 sessionID 返回空串。
func AnthropicMetadataUserID(sessionID string) string {
	trimmed := strings.TrimSpace(sessionID)
	if trimmed == "" {
		return ""
	}
	payload := struct {
		DeviceID    string `json:"device_id"`
		AccountUUID string `json:"account_uuid"`
		SessionID   string `json:"session_id"`
	}{
		DeviceID:    stableRoutingDeviceID(),
		AccountUUID: "",
		SessionID:   FitRoutingKey(trimmed, routingBodyKeyMax),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return FitRoutingKey(trimmed, routingBodyKeyMax)
	}
	return string(raw)
}

func isOpenCodeGoEndpoint(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host != "opencode.ai" && !strings.HasSuffix(host, ".opencode.ai") {
		return false
	}
	cleanPath := strings.ToLower(strings.TrimRight(u.Path, "/"))
	return cleanPath == "/zen/go" || cleanPath == "/zen/go/v1"
}

func randomSessionToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "plume-ephemeral"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// RequiredSessionHeaders 返回端点硬性要求的会话头（如 OpenCode Go 必填的 x-opencode-session）；
// 应在单次调用入口计算一次并在重试中复用。
func RequiredSessionHeaders(baseURL, sessionID string) map[string]string {
	if !isOpenCodeGoEndpoint(baseURL) {
		return nil
	}
	key := strings.TrimSpace(sessionID)
	if key == "" {
		key = randomSessionToken()
	}
	return map[string]string{
		"x-opencode-session": FitRoutingKey(key, routingHeaderKeyMax),
	}
}
