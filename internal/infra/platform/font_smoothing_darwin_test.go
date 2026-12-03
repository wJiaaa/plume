//go:build darwin && !ios

package platform

import (
	"fmt"
	"os"
	"testing"
)

func TestMacFontSmoothingNSUserDefaultsRoundTrip(t *testing.T) {
	key := fmt.Sprintf("PlumeFontSmoothingUnitTest_%d", os.Getpid())
	defer syncMacUserDefaultFontSmoothing(key, false)

	syncMacUserDefaultFontSmoothing(key, true)
	val, exists := readMacUserDefaultInt(key)
	if !exists || val != 0 {
		t.Fatalf("开启字体平滑后应写入整数 0：exists=%v val=%d", exists, val)
	}

	syncMacUserDefaultFontSmoothing(key, false)
	val, exists = readMacUserDefaultInt(key)
	if exists {
		t.Fatalf("关闭字体平滑后应移除应用域键：exists=%v val=%d", exists, val)
	}
}
