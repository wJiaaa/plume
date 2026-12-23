// server.go 实现 plume.image 的纯 v2 契约插件服务端装配（NewServer / ContractSpec）：
// 按需激活，注册 image_generate 工具、image-card 槽位极简 ui.mount/ui.unmount 生命周期与 OnLocaleChanged 语言同步，零业务 UI RPC。
package image

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

type imageService struct {
	pluginID string

	// mu 保护当前界面语言标识 locale，绝不跨 RPC 持有。
	mu     sync.Mutex
	locale string
}

// NewServer 构造发行身份参数化的 AI 生图纯契约插件服务端与对应 v2 清单。
func NewServer(id pluginapi.Identity) (*pluginsdk.Server, pluginapi.Manifest) {
	normID := normalizeIdentity(id)
	manifest := buildManifest(normID)
	srv := pluginsdk.New(normID)

	svc := &imageService{
		pluginID: normID.ID,
	}

	if err := srv.Tool(ToolName, imageGenerateInputSchema, svc.handleGenerateTool); err != nil {
		panic("image: register tool " + ToolName + ": " + err.Error())
	}
	// 以下回调在未启动的新 Server 上仅校验非空处理器，恒定成功。
	_ = srv.OnUIMount(svc.handleUIMount)
	_ = srv.OnUIUnmount(svc.handleUIUnmount)
	_ = srv.OnLocaleChanged(svc.handleLocaleChanged)

	return srv, manifest
}

// ContractSpec 返回便于应用壳层零 pluginsdk 导入装配的内置契约插件清单与双向流运行器。
// 每次调用 RunStream 都会构造独立 Server 实例，确保热停用后重启用时状态干净收敛。
func ContractSpec(id pluginapi.Identity) (pluginapi.Manifest, func(context.Context, io.Reader, io.Writer) error) {
	normID := normalizeIdentity(id)
	manifest := buildManifest(normID)
	return manifest, func(ctx context.Context, in io.Reader, out io.Writer) error {
		srv, _ := NewServer(normID)
		return srv.RunStream(ctx, in, out)
	}
}

func (s *imageService) handleUIMount(_ context.Context, req pluginapi.UIMountRequest, _ *pluginsdk.Host) error {
	if strings.TrimSpace(req.SurfaceID) == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "surfaceId is required")
	}
	if req.Kind != pluginapi.UISlotToolCard {
		return pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("unsupported ui slot kind %q", req.Kind))
	}
	slotID := strings.TrimSpace(req.SlotID)
	if slotID != toolCardSlotID {
		return pluginapi.NewError(pluginapi.CodeNotFound, fmt.Sprintf("unknown ui slot %q", slotID))
	}
	return nil
}

func (s *imageService) handleUIUnmount(_ context.Context, _ pluginapi.UIUnmountBody, _ *pluginsdk.Host) error {
	return nil
}

func (s *imageService) handleLocaleChanged(_ context.Context, locale string, _ *pluginsdk.Host) error {
	s.mu.Lock()
	s.locale = strings.TrimSpace(locale)
	s.mu.Unlock()
	return nil
}

func (s *imageService) currentLocale(host *pluginsdk.Host) string {
	if host != nil {
		if loc := strings.TrimSpace(host.Locale()); loc != "" {
			return loc
		}
	}
	s.mu.Lock()
	loc := s.locale
	s.mu.Unlock()
	return loc
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
