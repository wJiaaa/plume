// Package image 提供 plume.image AI 生图纯契约插件实现：
// 仅依赖 Go 1.22 标准库与 pkg/{pluginapi,pluginsdk}，零 internal 包与第三方依赖；
// 包含纯标准库图片魔数与尺寸解析（含 WebP VP8/VP8L/VP8X）、会话历史与工作区参考图解析及越界审批护栏、
// image_generate 工具、media.rw/upsert_asset 通用媒体资产元数据落库及生图工具卡载荷（NewServer / ContractSpec）。
package image
