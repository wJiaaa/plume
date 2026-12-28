package ota

import (
	"context"
	"strings"
)

const (
	// mirroredReleases 是镜像站同步的发布页；其他仓库的更新地址不走镜像。
	mirroredReleases = "https://github.com/wJiaaa/plume/releases/"
	// mirrorEndpoint 按访问地区跳转：中国大陆去对象存储桶，其他地区去 GitHub。
	mirrorEndpoint = "https://plume.07230805.xyz/ota/"
)

// downloadSources 返回同一个发布文件的下载地址，按尝试顺序排列。
// 因为中国大陆常常连不上 GitHub，所以先问镜像站，原地址留作镜像站不可用时的退路。
func downloadSources(rawURL string) []string {
	if rest, ok := strings.CutPrefix(rawURL, mirroredReleases); ok {
		return []string{mirrorEndpoint + rest, rawURL}
	}
	return []string{rawURL}
}

// downloadFromSources 依次尝试各下载来源；换来源时已下载的部分继续有效。
func downloadFromSources(ctx context.Context, rawURL, destPath string, opts DownloadOptions) (DownloadResult, error) {
	var lastErr error
	for _, source := range downloadSources(rawURL) {
		res, err := DownloadWithResume(ctx, source, destPath, opts)
		if err == nil || ctx.Err() != nil {
			return res, err
		}
		lastErr = err
	}
	return DownloadResult{}, lastErr
}
