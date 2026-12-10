// register_validation_test.go 回归验证 Server.OnService 与 Server.OnResource 经统一校验规则拦截非法服务名与保留协议名。
package pluginsdk_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func TestServerOnServiceAndOnResourceValidationBoundaries(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.reg", Version: "1.0.0"})
	noopSvc := func(context.Context, pluginapi.ServiceCallRequest, *pluginsdk.Host) (pluginapi.ServiceCallResponse, error) {
		return pluginapi.ServiceCallResponse{}, nil
	}
	noopRes := pluginsdk.ResourceHandlers{
		List: func(context.Context, pluginapi.ResourceListRequest, *pluginsdk.Host) ([]pluginapi.ResourceEntry, error) {
			return nil, nil
		},
	}

	// 1. 合法服务名边界（长度 1、64、多段与连字符/下划线）。
	for _, name := range []string{"a", "idx.search", "svc_1-beta", "a" + strings.Repeat("x", 63)} {
		if err := srv.OnService(name, noopSvc); err != nil {
			t.Fatalf("OnService(%q) unexpected error: %v", name, err)
		}
	}

	// 2. 非法服务名（长度 0、65、首尾点/连字符、双点、大写）均返回 CodeInvalidArgument。
	for _, bad := range []string{"", "a" + strings.Repeat("x", 64), ".svc", "-svc", "svc.", "svc-", "svc..bad", "BadSvc"} {
		err := srv.OnService(bad, noopSvc)
		var apiErr *pluginapi.Error
		if !errors.As(err, &apiErr) || apiErr.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("OnService(%q) err = %v, want CodeInvalidArgument", bad, err)
		}
	}

	// 3. 合法自定义协议名（长度 2、32、含 +.- 字符）。
	for _, scheme := range []string{"kb", "my+doc-1.v2", "a" + strings.Repeat("z", 31)} {
		if err := srv.OnResource(scheme, noopRes); err != nil {
			t.Fatalf("OnResource(%q) unexpected error: %v", scheme, err)
		}
	}

	// 4. 非法与全部 13 个保留协议名均被拒绝并返回 CodeInvalidArgument。
	badSchemes := []string{
		"", "a", "a" + strings.Repeat("z", 32), "1bad", "MyScheme", "bad_scheme",
		"http", "https", "file", "data", "blob", "javascript", "ws", "wss",
		"plume", "plume-plugin-ui", "media", "artifact", "scratch",
	}
	for _, bad := range badSchemes {
		err := srv.OnResource(bad, noopRes)
		var apiErr *pluginapi.Error
		if !errors.As(err, &apiErr) || apiErr.Code != pluginapi.CodeInvalidArgument {
			t.Fatalf("OnResource(%q) err = %v, want CodeInvalidArgument", bad, err)
		}
	}
}
