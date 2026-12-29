// 验证动态工具同步在解码前按原始字节计量。
package pluginapi

import (
	"bytes"
	"testing"
)

func TestToolsSyncPayloadLimit(t *testing.T) {
	body := []byte(`{"tools":[]}`)
	body = append(body, bytes.Repeat([]byte(" "), MaxPayloadBytes-len(body))...)
	if _, err := DecodeToolsSync(body); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeToolsSync(append(body, ' ')); err == nil {
		t.Fatal("超出原始载荷上限的通知被接受")
	}
}
