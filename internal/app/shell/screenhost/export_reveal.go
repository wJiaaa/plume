// export_reveal.go 实现 files.export/reveal 能力（capext.MediaRevealOps），
// 严格按「手势一次性核验 → media:// 跨会话授权与常规非软链文件解析 → 主线程调用 ShowItemInFolder」顺序执行。
package screenhost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/media"
)

var _ capext.MediaRevealOps = (*Service)(nil)

// RevealMediaFile 经一次性手势核验与跨会话媒体授权校验后，在系统文件管理器中定位显示目标常规非软链文件。
func (s *Service) RevealMediaFile(ctx context.Context, pluginID, callerSessionID string, req capext.RevealMediaRequest) error {
	if s == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "screenhost unavailable")
	}
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "pluginId is required")
	}
	// ① 先核验并消费用户手势令牌，避免未授权调用借报错差异探测受管媒体存在性。
	if !s.verifyGesture(pid, req.GestureToken) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "reveal gesture verification failed")
	}

	// ② 校验 media:// 跨会话授权，解析并二次复核目标为本地常规非软链文件。
	mediaRef := strings.TrimSpace(req.MediaRef)
	if !pluginapi.IsSafeMediaRef(mediaRef) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "reveal requires safe media:// mediaRef")
	}
	targetSID, fileName, err := media.ValidateAuthorizedMediaRef(callerSessionID, mediaRef)
	if err != nil {
		return err
	}
	if s.cfg.ResolveMediaPath == nil {
		return pluginapi.NewError(pluginapi.CodeUnsupported, "media path resolver unavailable")
	}
	canonicalRef := "media://" + targetSID + "/" + fileName
	rawPath, err := s.cfg.ResolveMediaPath(ctx, callerSessionID, canonicalRef)
	if err != nil {
		return err
	}
	realPath, err := validateRevealRegularFile(rawPath)
	if err != nil {
		return err
	}

	// ③ 切回主线程调用系统文件管理器定位，遵循 ctx 与宿主 lifeCtx 取消。
	showFn := s.cfg.ShowItemInFolder
	if showFn == nil {
		showFn = mygo.Shell.ShowItemInFolder
	}
	return s.runOnMain(ctx, func() {
		showFn(realPath)
	})
}

func validateRevealRegularFile(rawPath string) (string, error) {
	if strings.ContainsRune(rawPath, 0) || !filepath.IsAbs(strings.TrimSpace(rawPath)) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "resolved media path must be an absolute path")
	}
	cleanPath := filepath.Clean(strings.TrimSpace(rawPath))
	info, err := os.Lstat(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", pluginapi.NewError(pluginapi.CodeNotFound, "media file does not exist")
		}
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "failed to stat media file")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing to reveal symlink media target")
	}
	if !info.Mode().IsRegular() {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "media reveal target must be a regular file")
	}
	realPath, err := filepath.EvalSymlinks(cleanPath)
	if err != nil {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "failed to resolve media file")
	}
	realPath = filepath.Clean(realPath)
	realInfo, err := os.Stat(realPath)
	if err != nil || !realInfo.Mode().IsRegular() {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "resolved media target is not a regular file")
	}
	return realPath, nil
}
