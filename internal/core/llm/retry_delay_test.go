// retry_delay_test.go 覆盖服务端 Retry-After、响应体延迟与限流重置头解析白盒回归。
package llm

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestServerRetryDelayHeaderAndBodyParsing(t *testing.T) {
	now := time.Now()
	if d := parseServerRetryDelay(http.Header{"X-Should-Retry": []string{"false"}, "Retry-After": []string{"60"}}, "", now); d != 0 {
		t.Fatalf("x-should-retry=false 时应忽略延迟，got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{"Retry-After-Ms": []string{"1500"}}, "", now); d != 1500*time.Millisecond {
		t.Fatalf("retry-after-ms 解析失败：got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{
		"X-Ratelimit-Remaining-Requests": []string{"0"},
		"X-Ratelimit-Reset-Requests":     []string{"1m30s"},
	}, "", now); d != 90*time.Second {
		t.Fatalf("x-ratelimit-reset-requests 解析失败：got=%v", d)
	}
	if d := parseServerRetryDelay(nil, `{"error":{"message":"please retry in 45s"}}`, now); d != 45*time.Second {
		t.Fatalf("正文 retry in 45s 解析失败：got=%v", d)
	}
	if d := parseBodyRetryDelay(`{"error":{"message":"please retry after 2 messages"}}`); d != 0 {
		t.Fatalf("P1-8 回归：'retry after 2 messages' 不应误判为 2 分钟，got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{"Retry-After-Ms": []string{"1e18"}}, "", now); d != MaxServerRetryWait {
		t.Fatalf("P1-8 回归：超大 retry-after-ms 不应溢出变负，应封顶 5min，got=%v", d)
	}
	msTarget := fmt.Sprintf("%d", now.Add(25*time.Second).UnixMilli())
	if d := parseRateLimitResetHeader(http.Header{
		"X-Ratelimit-Remaining": []string{"0"},
		"X-Ratelimit-Reset":     []string{msTarget},
	}, now); d < 20*time.Second || d > 30*time.Second {
		t.Fatalf("P1-8 回归：毫秒时间戳限流头解析错误，got=%v", d)
	}
}
