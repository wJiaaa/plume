// image_gen.go 定义模型生图请求/响应契约、ExecuteImageGeneration 统一生图桥接以及 EncodeImageToPNG 图片转码原语。
package media

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image"
	// 注册常用光栅图格式解码器，供生图结果宽高解析与剪贴板 PNG 转码复用。
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"strings"

	_ "golang.org/x/image/webp"
	"plume/internal/core/llm/images"
)

// ModelImageRequest 描述插件发起的图像生成或改图请求（含参考图、数量、宽高比、质量、背景与重试回调）。
type ModelImageRequest struct {
	SessionID          string                                          `json:"sessionId,omitempty"`
	Prompt             string                                          `json:"prompt"`
	ReferenceMediaRefs []string                                        `json:"referenceMediaRefs,omitempty"`
	Count              int                                             `json:"count,omitempty"`
	Model              string                                          `json:"model,omitempty"`
	AspectRatio        string                                          `json:"aspectRatio,omitempty"`
	Size               string                                          `json:"size,omitempty"`
	Quality            string                                          `json:"quality,omitempty"`
	Background         string                                          `json:"background,omitempty"`
	TokenSource        func(context.Context) (string, error)           `json:"-"`
	OnRetry            func(attempt int, delayMs int64, reason string) `json:"-"`
}

// ImageResult 描述模型生图返回的单张落盘媒体元信息（对齐 model.image 线协议 images 数组条目）。
type ImageResult struct {
	Ref           string `json:"ref"`
	MIME          string `json:"mime,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	RevisedPrompt string `json:"revisedPrompt,omitempty"`
	Caption       string `json:"caption,omitempty"`
}

// ModelImageResponse 返回经宿主落盘后的媒体引用列表及模型协议元数据；同时兼容仅填充单张 MediaRef/MIME 的实现。
type ModelImageResponse struct {
	Images   []ImageResult `json:"images,omitempty"`
	Model    string        `json:"model,omitempty"`
	Protocol string        `json:"protocol,omitempty"`
	MediaRef string        `json:"mediaRef,omitempty"`
	MIME     string        `json:"mime,omitempty"`
}

// ExecuteImageGeneration 统一执行宿主生图/改图桥接：加载已授权参考图字节、透传数量/比例/质量/背景与重试回调、
// 落盘全部返回图片并解码像素宽高，供 shell 侧能力宿主直接复用。
func ExecuteImageGeneration(
	ctx context.Context,
	req ModelImageRequest,
	client *images.Client,
	baseURL, apiKey, modelID, defaultSessionID string,
	store MediaOps,
) (ModelImageResponse, error) {
	if client == nil || strings.TrimSpace(baseURL) == "" || strings.TrimSpace(modelID) == "" {
		return ModelImageResponse{}, errors.New("no image generation model configured")
	}
	if store == nil {
		return ModelImageResponse{}, errors.New("media store unavailable")
	}
	callerSID := cmp.Or(strings.TrimSpace(req.SessionID), strings.TrimSpace(defaultSessionID))
	inputImgs := make([]images.InputImage, 0, len(req.ReferenceMediaRefs))
	for _, rawRef := range req.ReferenceMediaRefs {
		ref := strings.TrimSpace(rawRef)
		if ref == "" {
			continue
		}
		_, fileName, err := ValidateAuthorizedMediaRef(callerSID, ref)
		if err != nil {
			return ModelImageResponse{}, err
		}
		mt, data, err := store.Read(ctx, callerSID, ref)
		if err != nil {
			return ModelImageResponse{}, err
		}
		inputImgs = append(inputImgs, images.InputImage{
			Name:      fileName,
			MediaType: cmp.Or(strings.TrimSpace(mt), "image/png"),
			Data:      data,
		})
	}
	cfg := images.Request{
		BaseURL:     baseURL,
		APIKey:      apiKey,
		TokenSource: req.TokenSource,
		ModelID:     modelID,
		Prompt:      req.Prompt,
		Count:       images.NormalizeCount(req.Count),
		AspectRatio: resolveImageAspectRatio(req.AspectRatio, req.Size),
		Quality:     images.NormalizeQuality(images.Quality(req.Quality)),
		Background:  images.NormalizeBackground(images.Background(req.Background)),
		Images:      inputImgs,
		OnRetry:     req.OnRetry,
	}
	res, err := client.Generate(ctx, cfg)
	if err != nil {
		return ModelImageResponse{}, err
	}
	if len(res.Images) == 0 {
		return ModelImageResponse{}, errors.New("image generation returned no images")
	}
	// 生成图归属持久化 _imagegen 作用域，确保跨会话画廊查看/复制/另存及删除来源会话后均保持有效；
	// 当工具结果落库到具体会话时，由 sessions.db media_refs 自动同步登记该会话引用。
	out := make([]ImageResult, 0, len(res.Images))
	for _, img := range res.Images {
		mt := cmp.Or(strings.TrimSpace(img.MediaType), "image/png")
		ref, saveErr := store.Save(ctx, MediaNamespaceImageGen, mt, img.Data)
		if saveErr != nil {
			return ModelImageResponse{}, saveErr
		}
		var w, h int
		if dim, _, decErr := image.DecodeConfig(bytes.NewReader(img.Data)); decErr == nil {
			w, h = dim.Width, dim.Height
		}
		rev := strings.TrimSpace(img.RevisedPrompt)
		out = append(out, ImageResult{
			Ref:           ref,
			MIME:          mt,
			Width:         w,
			Height:        h,
			RevisedPrompt: rev,
			Caption:       rev,
		})
	}
	return ModelImageResponse{
		Images:   out,
		Model:    cmp.Or(strings.TrimSpace(res.ModelID), modelID),
		Protocol: string(res.Protocol),
		MediaRef: out[0].Ref,
		MIME:     out[0].MIME,
	}, nil
}

func resolveImageAspectRatio(aspectRatio, size string) string {
	if ar := strings.TrimSpace(aspectRatio); ar != "" && !strings.EqualFold(ar, "auto") {
		return ar
	}
	switch strings.ToLower(strings.TrimSpace(size)) {
	case "", "auto":
		return ""
	case "1024x1024":
		return "1:1"
	case "1536x1024":
		return "16:9"
	case "1024x1536":
		return "9:16"
	case "1280x960":
		return "4:3"
	case "960x1280":
		return "3:4"
	case "1792x768":
		return "21:9"
	default:
		if strings.Contains(size, ":") {
			return strings.TrimSpace(size)
		}
		return ""
	}
}

// EncodeImageToPNG 将任意受支持格式的图片字节转为 PNG 字节流，供剪贴板图片写入原语复用。
func EncodeImageToPNG(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty image payload")
	}
	if http.DetectContentType(raw) == "image/png" {
		return raw, nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
