// packaged_images.go 解码插件包里自带的小图片，供 <PlumeImageRef imageRef="ui/…"> 显示。
package tsxhost

import (
	"io"
	"os"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
)

// packagedImages 保存一个表面的自带图片：raw 在挂载时随界面文件读好，位图第一次显示时才解码并留用。
// 只在 UI 主线程访问。
type packagedImages struct {
	raw     map[string][]byte
	decoded map[string]*ui.Bitmap
}

// bitmap 返回清单路径 ref 对应的位图；包里没有这张图或解不开时返回 false。
func (p *packagedImages) bitmap(ref string) (*ui.Bitmap, bool) {
	if bmp, ok := p.decoded[ref]; ok {
		return bmp, bmp != nil
	}
	raw, ok := p.raw[ref]
	if !ok {
		return nil, false
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		bmp = nil
	}
	if p.decoded == nil {
		p.decoded = map[string]*ui.Bitmap{}
	}
	p.decoded[ref] = bmp
	return bmp, bmp != nil
}

// 插件自带图片随界面文件一起进内存，所以按头像、图标的大小设限；超限的图片不载入，界面显示回退图标。
const (
	maxPackagedImageBytes  int64 = 256 * 1024
	maxPackagedImagesTotal int64 = 4 * 1024 * 1024
)

func isPackagedImage(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".png", ".jpg", ".jpeg", ".webp":
		return true
	}
	return false
}

// stagedImages 收集挂载时载入的自带图片，键为清单里的完整路径。
type stagedImages struct {
	files map[string][]byte
	total int64
}

// accepts 报告 rel 是不是能显示的图片，且按清单大小算没有超限。
func (s *stagedImages) accepts(rel string, size int64) bool {
	return isPackagedImage(rel) && size <= maxPackagedImageBytes && s.total+size <= maxPackagedImagesTotal
}

// load 读入一张图片。清单大小在暂存时核对过，这里再按真实字节数拦一次，超限的跳过。
func (s *stagedImages) load(ref, full string) error {
	raw, err := readStagedFile(full, maxPackagedImageBytes)
	if err != nil {
		return err
	}
	if int64(len(raw)) <= maxPackagedImageBytes {
		s.total += int64(len(raw))
		s.files[ref] = raw
	}
	return nil
}

// readStagedFile 读取暂存文件，最多多读一个字节，供调用方判断超限。
func readStagedFile(full string, limit int64) ([]byte, error) {
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	_ = f.Close() // 只读快照文件关闭错误不影响已读内容
	return raw, err
}
