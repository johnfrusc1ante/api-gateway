package httphelper

import (
	"net"
	"net/http"
	"strings"
)

func ClientIP(req *http.Request, trustForwarded bool) string {
	if req == nil {
		return ""
	}

	if trustForwarded {
		if forwarded := req.Header.Get("X-Forwarded-For"); forwarded != "" {
			parts := strings.Split(forwarded, ",")
			return strings.TrimSpace(parts[0])
		}

		if realIP := req.Header.Get("X-Real-IP"); realIP != "" {
			return strings.TrimSpace(realIP)
		}
	}

	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err == nil {
		return host
	}

	return req.RemoteAddr
}
