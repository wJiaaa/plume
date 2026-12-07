// protocol_images.go 实现 OpenAI Images 协议：/v1/images/generations 与 multipart /v1/images/edits。
package images

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"

	"plume/internal/infra/netguard"
)

const (
	maxDownloadImageBytes = 25 * 1024 * 1024
	maxDownloadRedirects  = 5
)

var blockedDownloadPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // RFC 1122 "This" network
	netip.MustParsePrefix("100.64.0.0/10"),   // RFC 6598 CGNAT
	netip.MustParsePrefix("198.18.0.0/15"),   // RFC 2544 Benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),     // RFC 1112 Reserved / Broadcast
	netip.MustParsePrefix("64:ff9b::/96"),    // RFC 6052 IPv6 NAT64 well-known
	netip.MustParsePrefix("64:ff9b:1::/48"),  // RFC 8215 IPv6 NAT64 local-use
	netip.MustParsePrefix("2002::/16"),       // RFC 3056 6to4
	netip.MustParsePrefix("2001::/32"),       // RFC 4380 Teredo
	netip.MustParsePrefix("100::/64"),        // RFC 6666 Discard-Only
	netip.MustParsePrefix("::ffff:0:0:0/96"), // RFC 2765 SIIT
}

func (c *Client) generateViaImages(ctx context.Context, req Request) (Result, error) {
	if len(req.Images) > 0 {
		return c.callImagesEdits(ctx, req)
	}
	return c.callImagesGenerations(ctx, req)
}

func (c *Client) callImagesGenerations(ctx context.Context, req Request) (Result, error) {
	payload := map[string]any{
		"model":  req.ModelID,
		"prompt": req.Prompt,
		"n":      req.Count,
		"size":   AspectRatioToSize(req.AspectRatio),
	}
	if req.Quality != "" {
		payload["quality"] = mapImagesQuality(req.Quality)
	}
	if req.Background != "" {
		payload["background"] = string(req.Background)
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return Result{}, err
	}
	endpoint := buildEndpoint(req.BaseURL, "/images/generations")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return Result{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	applyAuthHeaders(httpReq.Header, req.APIKey, req.Headers)
	return c.doAndParseImagesResponse(ctx, httpReq, req.ModelID)
}

func (c *Client) callImagesEdits(ctx context.Context, req Request) (Result, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", req.ModelID)
	_ = mw.WriteField("prompt", req.Prompt)
	_ = mw.WriteField("n", strconv.Itoa(req.Count))
	_ = mw.WriteField("size", AspectRatioToSize(req.AspectRatio))
	if req.Quality != "" {
		_ = mw.WriteField("quality", mapImagesQuality(req.Quality))
	}
	if req.Background != "" {
		_ = mw.WriteField("background", string(req.Background))
	}
	fieldName := "image"
	if len(req.Images) > 1 {
		fieldName = "image[]"
	}
	for i, img := range req.Images {
		if len(img.Data) == 0 {
			continue
		}
		name := strings.TrimSpace(img.Name)
		if name == "" {
			name = fmt.Sprintf("ref-%d.png", i+1)
		}
		mimeType := strings.TrimSpace(img.MediaType)
		if mimeType == "" {
			mimeType = sniffImageMIME(img.Data)
		}
		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, sanitizeMultipartFilename(name)))
		hdr.Set("Content-Type", mimeType)
		part, err := mw.CreatePart(hdr)
		if err != nil {
			return Result{}, err
		}
		if _, err := part.Write(img.Data); err != nil {
			return Result{}, err
		}
	}
	if err := mw.Close(); err != nil {
		return Result{}, err
	}

	endpoint := buildEndpoint(req.BaseURL, "/images/edits")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &buf)
	if err != nil {
		return Result{}, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	applyAuthHeaders(httpReq.Header, req.APIKey, req.Headers)
	return c.doAndParseImagesResponse(ctx, httpReq, req.ModelID)
}

func (c *Client) doAndParseImagesResponse(ctx context.Context, httpReq *http.Request, modelID string) (Result, error) {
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

	var parsed struct {
		Data []struct {
			B64JSON       string `json:"b64_json"`
			URL           string `json:"url"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Result{}, &APIError{StatusCode: resp.StatusCode, Kind: ErrUpstream, Message: "invalid images json: " + err.Error()}
	}
	out := make([]GeneratedImage, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		if b64 := strings.TrimSpace(item.B64JSON); b64 != "" {
			imgBytes, decErr := decodeBase64OrDataURL(b64)
			if decErr != nil {
				return Result{}, &APIError{Kind: ErrUpstream, Message: "decode image b64_json failed: " + decErr.Error()}
			}
			out = append(out, GeneratedImage{
				Data:          imgBytes,
				MediaType:     sniffImageMIME(imgBytes),
				RevisedPrompt: strings.TrimSpace(item.RevisedPrompt),
			})
			continue
		}
		if u := strings.TrimSpace(item.URL); u != "" {
			imgBytes, mimeType, dlErr := c.downloadImageURL(ctx, u)
			if dlErr != nil {
				return Result{}, dlErr
			}
			out = append(out, GeneratedImage{
				Data:          imgBytes,
				MediaType:     mimeType,
				RevisedPrompt: strings.TrimSpace(item.RevisedPrompt),
			})
		}
	}
	if len(out) == 0 {
		return Result{}, &APIError{StatusCode: resp.StatusCode, Kind: ErrUpstream, Message: "images api returned no image data"}
	}
	return Result{Images: out, Protocol: ProtocolImages, ModelID: modelID}, nil
}

func (c *Client) downloadImageURL(ctx context.Context, rawURL string) ([]byte, string, error) {
	if strings.HasPrefix(strings.ToLower(rawURL), "data:") {
		b, err := decodeBase64OrDataURL(rawURL)
		if err != nil {
			return nil, "", err
		}
		return b, sniffImageMIME(b), nil
	}
	allowPrivate := c.privateDownloadAllowed()
	if err := validateDownloadTargetURL(ctx, rawURL, allowPrivate); err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	dlClient := c.buildDownloadHTTPClient(allowPrivate)
	resp, err := dlClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", &APIError{StatusCode: resp.StatusCode, Kind: ErrUpstream, Message: "download image url failed"}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadImageBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 || len(data) > maxDownloadImageBytes {
		return nil, "", &APIError{Kind: ErrUpstream, Message: "downloaded image empty or too large"}
	}
	return data, sniffImageMIME(data), nil
}

func (c *Client) buildDownloadHTTPClient(allowPrivate bool) *http.Client {
	base := c.httpClient
	if base == nil {
		base = &http.Client{Timeout: DefaultTimeout}
	}
	cp := *base
	if !allowPrivate {
		dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
		cp.Transport = &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				ip, err := resolveAndVerifyPublicIP(ctx, host)
				if err != nil {
					return nil, err
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			},
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxDownloadRedirects {
			return &APIError{Kind: ErrInvalid, Message: "too many image download redirects"}
		}
		return validateDownloadTargetURL(req.Context(), req.URL.String(), allowPrivate)
	}
	return &cp
}

func validateDownloadTargetURL(ctx context.Context, rawURL string, allowPrivate bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return &APIError{Kind: ErrInvalid, Message: "invalid image download url: " + err.Error()}
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return &APIError{Kind: ErrInvalid, Message: "image download url scheme must be http or https"}
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return &APIError{Kind: ErrInvalid, Message: "image download url missing host"}
	}
	if u.User != nil {
		return &APIError{Kind: ErrInvalid, Message: "image download url must not contain userinfo"}
	}
	if allowPrivate {
		return nil
	}
	lowHost := strings.ToLower(strings.TrimSuffix(host, "."))
	if lowHost == "localhost" || strings.HasSuffix(lowHost, ".localhost") || strings.HasSuffix(lowHost, ".local") {
		return &APIError{Kind: ErrInvalid, Message: "blocked private/loopback image download host"}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if isBlockedDownloadAddr(addr) {
			return &APIError{Kind: ErrInvalid, Message: "blocked private/loopback image download IP"}
		}
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	_, err = resolveAndVerifyPublicIP(ctx, host)
	return err
}

func resolveAndVerifyPublicIP(ctx context.Context, host string) (netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		if isBlockedDownloadAddr(addr) {
			return netip.Addr{}, &APIError{Kind: ErrInvalid, Message: "blocked private/loopback image download IP"}
		}
		return addr.Unmap(), nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return netip.Addr{}, &APIError{Kind: ErrUpstream, Message: "resolve image download host failed"}
	}
	for _, ip := range ips {
		if isBlockedDownloadAddr(ip) && !netguard.IsAllowedTUNFakeIP(host, ip) {
			return netip.Addr{}, &APIError{Kind: ErrInvalid, Message: "blocked private/loopback image download IP"}
		}
	}
	return ips[0].Unmap(), nil
}

func isBlockedDownloadAddr(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	for _, pfx := range blockedDownloadPrefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

func mapImagesQuality(q Quality) string {
	switch q {
	case QualityMax:
		return "high"
	default:
		return string(q)
	}
}

func decodeBase64OrDataURL(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, ","); strings.HasPrefix(strings.ToLower(s), "data:") && idx >= 0 {
		s = strings.TrimSpace(s[idx+1:])
	}
	return base64.StdEncoding.DecodeString(s)
}

func sniffImageMIME(raw []byte) string {
	if len(raw) >= 12 && bytes.Equal(raw[0:4], []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP")) {
		return "image/webp"
	}
	mt := http.DetectContentType(raw)
	if strings.HasPrefix(mt, "image/") {
		return mt
	}
	return "image/png"
}

func sanitizeMultipartFilename(name string) string {
	r := strings.NewReplacer(`"`, "_", "\r", "_", "\n", "_", "/", "_", `\`, "_")
	return r.Replace(name)
}
