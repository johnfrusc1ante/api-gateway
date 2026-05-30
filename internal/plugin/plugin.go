package plugin

import (
	"errors"
	"net/http"
	"time"
)

var ErrAbort = errors.New("chain aborted")

type Response interface {
	http.ResponseWriter

	Status() int
	BodyBytes() []byte
	BodySize() int
	HeaderWasWritten() bool
	Commit() error
}

type response struct {
	http.ResponseWriter

	buffered bool

	statusCode    int
	headerWritten bool
	bodySize      int

	bufferedHeaders http.Header
	bufferedBody    []byte
	committed       bool
}

type ResponseBufferRequired interface {
	RequiresResponseBuffer() bool
}

func NewDirectResponse(w http.ResponseWriter) Response {
	return &response{
		ResponseWriter: w,
		statusCode:     http.StatusOK,
	}
}

func NewResponseRecorder(w http.ResponseWriter) Response {
	return &response{
		ResponseWriter:  w,
		buffered:        true,
		statusCode:      http.StatusOK,
		bufferedHeaders: make(http.Header),
	}
}

func (r *response) Header() http.Header {
	if r.buffered {
		return r.bufferedHeaders
	}

	return r.ResponseWriter.Header()
}

func (r *response) WriteHeader(statusCode int) {
	if r.headerWritten {
		return
	}

	r.statusCode = statusCode
	r.headerWritten = true

	if !r.buffered {
		r.ResponseWriter.WriteHeader(statusCode)
	}
}

func (r *response) Write(b []byte) (int, error) {
	if !r.headerWritten {
		r.WriteHeader(http.StatusOK)
	}

	if r.buffered {
		r.bufferedBody = append(r.bufferedBody, b...)
		return len(b), nil
	}

	n, err := r.ResponseWriter.Write(b)
	r.bodySize += n

	return n, err
}

func (r *response) Status() int {
	return r.statusCode
}

func (r *response) BodyBytes() []byte {
	if !r.buffered {
		return nil
	}

	return r.bufferedBody
}

func (r *response) BodySize() int {
	if r.buffered {
		return len(r.bufferedBody)
	}

	return r.bodySize
}

func (r *response) HeaderWasWritten() bool {
	return r.headerWritten
}

func (r *response) Commit() error {
	if !r.buffered || r.committed {
		return nil
	}

	r.committed = true

	dst := r.ResponseWriter.Header()

	for key, values := range r.bufferedHeaders {
		dst[key] = append(dst[key], values...)
	}

	r.ResponseWriter.WriteHeader(r.statusCode)

	if len(r.bufferedBody) == 0 {
		return nil
	}

	_, err := r.ResponseWriter.Write(r.bufferedBody)
	return err
}

type Route struct {
	Name         string
	Target       string
	ReportResult func(success bool)
}

type Context struct {
	Request  *http.Request
	Response Response

	Route     Route
	StartTime time.Time
	Values    map[string]any
}

func NewBufferedContext(w http.ResponseWriter, r *http.Request) *Context {
	return &Context{
		Request:   r,
		Response:  NewResponseRecorder(w),
		StartTime: time.Now(),
	}
}

func NewDirectContext(w http.ResponseWriter, r *http.Request) *Context {
	return &Context{
		Request:   r,
		Response:  NewDirectResponse(w),
		StartTime: time.Now(),
	}
}

func (c *Context) Set(key string, value any) {
	if c.Values == nil {
		c.Values = make(map[string]any)
	}

	c.Values[key] = value
}

func (c *Context) Get(key string) (any, bool) {
	if c.Values == nil {
		return nil, false
	}

	value, ok := c.Values[key]
	return value, ok
}

func (c *Context) Abort(statusCode int, message string) error {
	if c.Response.HeaderWasWritten() {
		return ErrAbort
	}

	c.Response.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.Response.WriteHeader(statusCode)

	_, _ = c.Response.Write([]byte(message))

	return ErrAbort
}

type NextFunc func(ctx *Context) error

type Plugin interface {
	Name() string
	Handle(ctx *Context, next NextFunc) error
}
