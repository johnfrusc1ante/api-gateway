package logger

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"strings"
)

type readCloser struct {
	io.Reader
	io.Closer
}

func (l *Logger) shouldLogRequestBody(req *http.Request) bool {
	if !l.config.LogRequestBody {
		return false
	}

	if req == nil {
		return false
	}

	return l.allowedContentType(req.Header.Get("Content-Type"))
}

func (l *Logger) shouldLogResponseBody(header http.Header) bool {
	if !l.config.LogResponseBody {
		return false
	}

	return l.allowedContentType(header.Get("Content-Type"))
}

func (l *Logger) allowedContentType(raw string) bool {
	if raw == "" {
		return false
	}

	contentType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		contentType = raw
	}

	contentType = strings.ToLower(strings.TrimSpace(contentType))

	for _, allowed := range l.config.AllowedBodyContentTypes {
		if contentType == strings.ToLower(strings.TrimSpace(allowed)) {
			return true
		}
	}

	return false
}

func readRequestBodyPreview(req *http.Request, limit int) (string, error) {
	if req == nil || req.Body == nil || limit <= 0 {
		return "", nil
	}

	originalBody := req.Body

	preview, err := io.ReadAll(io.LimitReader(originalBody, int64(limit+1)))
	if err != nil {
		req.Body = originalBody
		return "", err
	}

	req.Body = &readCloser{
		Reader: io.MultiReader(bytes.NewReader(preview), originalBody),
		Closer: originalBody,
	}

	return bodyPreview(preview, limit), nil
}

func bodyPreview(body []byte, limit int) string {
	if limit <= 0 || len(body) == 0 {
		return ""
	}

	if len(body) <= limit {
		return string(body)
	}

	return string(body[:limit]) + "...(truncated)"
}
