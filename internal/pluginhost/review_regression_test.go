package pluginhost

import (
	"testing"
	"time"
)

func TestSignatureTrailingJunkAndPrefixBoundary(t *testing.T) {
	// 签名 JSON 末尾附加非法垃圾文本必须被拒绝。
	junk := []byte(`{"alg":"Ed25519","keyId":"k1","sig":"AAAA"} JUNK`)
	if _, err := parseStrictSignatureFile(junk); err == nil {
		t.Fatal("签名文件末尾非法垃圾文本应被拒绝")
	}

	// AllowedPrefixes 未带尾点时必须按命名空间段边界匹配。
	key := TrustedKey{AllowedPrefixes: []string{"com.acme"}}
	if !key.allowsPluginID("com.acme.demo") {
		t.Fatal("com.acme 应允许 com.acme.demo")
	}
	if key.allowsPluginID("com.acmeevil.plugin") {
		t.Fatal("com.acme 不应越权匹配 com.acmeevil.plugin")
	}
}

func TestUIBatchClockRollbackDispatchesImmediately(t *testing.T) {
	b := NewUIBatch(UIBatchConfig{
		Deliver:     func(fn func()) { fn() },
		MinInterval: 16 * time.Millisecond,
	})
	defer b.Close()

	// 模拟系统时钟回拨：lastDelivery 处于未来 10 秒，scheduleLocked 应立即派发而非等待 10 秒。
	b.mu.Lock()
	b.lastDelivery = time.Now().Add(10 * time.Second)
	b.dirty = true
	dispatchNow := b.scheduleLocked()
	b.mu.Unlock()
	if !dispatchNow {
		t.Fatal("系统时钟回拨时 UIBatch 应立即派发而非挂起等待")
	}
}
