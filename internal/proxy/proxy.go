package proxy

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"diplo/internal/httphelper"
	"diplo/internal/plugin"
)

type Proxy struct {
	client *http.Client
}

func New(timeout time.Duration) *Proxy {
	return &Proxy{
		client: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				MaxIdleConns:        1000,
				MaxIdleConnsPerHost: 100,
				IdleConnTimeout:     90 * time.Second,

				DialContext: (&net.Dialer{
					Timeout:   5 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ForceAttemptHTTP2:     true,
				MaxConnsPerHost:       0,
				TLSHandshakeTimeout:   5 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			},
		},
	}
}

func (p *Proxy) Forward(ctx *plugin.Context) error {
	if ctx == nil {
		return fmt.Errorf("context is nil")
	}

	if ctx.Route.Target == "" {
		return fmt.Errorf("route target is empty")
	}

	targetURL, err := buildTargetURL(ctx.Route.Target, ctx.Request)
	if err != nil {
		return err
	}

	outReq, err := http.NewRequestWithContext(
		ctx.Request.Context(),
		ctx.Request.Method,
		targetURL.String(),
		ctx.Request.Body,
	)
	if err != nil {
		return fmt.Errorf("create upstream request: %w", err)
	}

	copyHeaders(outReq.Header, ctx.Request.Header)
	removeHopByHopHeaders(outReq.Header)

	appendForwardedHeaders(outReq, ctx.Request)

	outReq.Host = targetURL.Host
	outReq.ContentLength = ctx.Request.ContentLength

	resp, err := p.client.Do(outReq)
	if err != nil {
		if ctx.Route.ReportResult != nil {
			ctx.Route.ReportResult(false)
		}
		return fmt.Errorf("forward request to upstream: %w", err)
	}
	if ctx.Route.ReportResult != nil {
		ctx.Route.ReportResult(resp.StatusCode < 500) // 5xx считаеется отказом
	}
	defer resp.Body.Close()

	copyHeaders(ctx.Response.Header(), resp.Header)
	removeHopByHopHeaders(ctx.Response.Header())

	ctx.Response.WriteHeader(resp.StatusCode)

	_, err = io.Copy(ctx.Response, resp.Body)
	if err != nil {
		return fmt.Errorf("copy upstream response: %w", err)
	}

	return nil
}

func buildTargetURL(target string, req *http.Request) (*url.URL, error) {
	base, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("parse target url: %w", err)
	}

	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, fmt.Errorf("unsupported proxy target scheme: %s", base.Scheme)
	}

	if base.Host == "" {
		return nil, fmt.Errorf("target url must have host")
	}

	result := *base
	result.Path = joinPaths(base.Path, req.URL.Path)
	result.RawQuery = req.URL.RawQuery

	return &result, nil
}

func joinPaths(basePath string, requestPath string) string {
	if basePath == "" {
		return requestPath
	}

	if requestPath == "" {
		return basePath
	}

	baseSlash := strings.HasSuffix(basePath, "/")
	requestSlash := strings.HasPrefix(requestPath, "/")

	switch {
	case baseSlash && requestSlash:
		return basePath + requestPath[1:]
	case !baseSlash && !requestSlash:
		return basePath + "/" + requestPath
	default:
		return basePath + requestPath
	}
}

func copyHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func appendForwardedHeaders(outReq *http.Request, inReq *http.Request) {
	clientIP := httphelper.ClientIP(inReq, false)

	if clientIP != "" {
		prior := outReq.Header.Get("X-Forwarded-For")
		if prior != "" {
			clientIP = prior + ", " + clientIP
		}

		outReq.Header.Set("X-Forwarded-For", clientIP)
	}

	outReq.Header.Set("X-Forwarded-Host", inReq.Host)
	outReq.Header.Set("X-Forwarded-Proto", requestScheme(inReq))
}

func requestScheme(req *http.Request) string {
	if req.TLS != nil {
		return "https"
	}

	return "http"
}

func removeHopByHopHeaders(header http.Header) {
	for _, value := range header.Values("Connection") {
		for _, field := range strings.Split(value, ",") {
			if field = strings.TrimSpace(field); field != "" {
				header.Del(field)
			}
		}
	}

	for _, key := range hopByHopHeaders {
		header.Del(key)
	}
}

var hopByHopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"TE",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}
