// protocol_chat.go 实现 /v1/chat/completions（modalities:["image","text"]）生图与改图协议适配（兼容 OpenRouter 与多模态中转）。
package images

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
)

var dataURLImageRe = regexp.MustCompile(`data:image/(?:png|jpeg|jpg|webp|gif);base64,[A-Za-z0-9+/=]+`)

func (c *Client) generateViaChat(ctx context.Context, req Request) (Result, error) {
	var userContent any = req.Prompt
	if len(req.Images) > 0 {
		parts := make([]map[string]any, 0, len(req.Images)+1)
		for _, img := range req.Images {
			if len(img.Data) == 0 {
				continue
			}
			mt := strings.TrimSpace(img.MediaType)
			if mt == "" {
				mt = sniffImageMIME(img.Data)
			}
			dataURL := "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
			parts = append(parts, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": dataURL},
			})
		}
		parts = append(parts, map[string]any{
			"type": "text",
			"text": req.Prompt,
		})
		userContent = parts
	}

	payload := map[string]any{
		"model":      req.ModelID,
		"modalities": []string{"image", "text"},
		"messages": []map[string]any{{
			"role":    "user",
			"content": userContent,
		}},
	}
	if req.Count > 1 {
		payload["n"] = req.Count
	}
	imgCfg := map[string]any{}
	if ratio := strings.TrimSpace(req.AspectRatio); ratio != "" {
		imgCfg["aspect_ratio"] = ratio
	}
	if req.Quality != "" {
		imgCfg["quality"] = string(req.Quality)
	}
	if req.Background != "" {
		imgCfg["background"] = string(req.Background)
	}
	if len(imgCfg) > 0 {
		payload["image_config"] = imgCfg
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return Result{}, err
	}
	endpoint := buildEndpoint(req.BaseURL, "/chat/completions")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return Result{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	applyAuthHeaders(httpReq.Header, req.APIKey, req.Headers)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024*1024))
	if err != nil {
		return Result{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{}, ClassifyHTTPResponse(resp.StatusCode, resp.Header, string(raw))
	}

	out, err := c.parseChatImagesResponse(ctx, raw)
	if err != nil {
		return Result{}, err
	}
	if len(out) == 0 {
		return Result{}, &APIError{StatusCode: resp.StatusCode, Kind: ErrUpstream, Message: "chat completions returned no images"}
	}
	if len(out) > req.Count {
		out = out[:req.Count]
	}
	return Result{Images: out, Protocol: ProtocolChat, ModelID: req.ModelID}, nil
}

func (c *Client) parseChatImagesResponse(ctx context.Context, raw []byte) ([]GeneratedImage, error) {
	var parsed struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
				Images  []struct {
					ImageURL struct {
						URL string `json:"url"`
					} `json:"image_url"`
					URL     string `json:"url"`
					B64JSON string `json:"b64_json"`
				} `json:"images"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, &APIError{Kind: ErrUpstream, Message: "invalid chat completions json: " + err.Error()}
	}

	var out []GeneratedImage
	appendURLOrB64 := func(rawURL, b64 string) error {
		if s := strings.TrimSpace(b64); s != "" {
			data, err := decodeBase64OrDataURL(s)
			if err != nil {
				return err
			}
			out = append(out, GeneratedImage{Data: data, MediaType: sniffImageMIME(data)})
			return nil
		}
		if u := strings.TrimSpace(rawURL); u != "" {
			data, mt, err := c.downloadImageURL(ctx, u)
			if err != nil {
				return err
			}
			out = append(out, GeneratedImage{Data: data, MediaType: mt})
		}
		return nil
	}

	for _, ch := range parsed.Choices {
		for _, img := range ch.Message.Images {
			u := img.ImageURL.URL
			if u == "" {
				u = img.URL
			}
			if err := appendURLOrB64(u, img.B64JSON); err != nil {
				return nil, err
			}
		}
		if len(ch.Message.Content) == 0 {
			continue
		}
		// 情况 A：content 为结构化数组（含 image_url 块）
		var parts []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
			B64JSON string `json:"b64_json"`
		}
		if err := json.Unmarshal(ch.Message.Content, &parts); err == nil {
			for _, part := range parts {
				if part.ImageURL.URL != "" || part.B64JSON != "" {
					if err := appendURLOrB64(part.ImageURL.URL, part.B64JSON); err != nil {
						return nil, err
					}
				} else if part.Text != "" {
					for _, match := range dataURLImageRe.FindAllString(part.Text, -1) {
						if err := appendURLOrB64(match, ""); err != nil {
							return nil, err
						}
					}
				}
			}
			continue
		}
		// 情况 B：content 为纯字符串，包含内联 data:image/...;base64,...
		var text string
		if err := json.Unmarshal(ch.Message.Content, &text); err == nil && text != "" {
			for _, match := range dataURLImageRe.FindAllString(text, -1) {
				if err := appendURLOrB64(match, ""); err != nil {
					return nil, err
				}
			}
		}
	}
	return out, nil
}
