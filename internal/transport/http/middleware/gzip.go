// Package middleware provides HTTP middleware components for request handling,
// compression, and structured request logging.
package middleware

import (
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

// Gzip decompresses incoming HTTP request bodies with Content-Encoding: gzip
// and compresses outgoing non-empty response bodies when the client sends Accept-Encoding: gzip.
// It ensures Vary: Accept-Encoding is set on responses eligible for content negotiation
// and preserves streaming and ResponseController capabilities via Flush, FlushError, and Unwrap.
func Gzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isGzipEncoded(r) {
			gzReader, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, "invalid gzip request body", http.StatusBadRequest)
				return
			}

			r.Body = &gzipReadCloser{
				Reader:   gzReader,
				origBody: r.Body,
			}

			r.ContentLength = -1
			r.Header.Del("Content-Encoding")
		}

		gw := &gzipResponseWriter{
			ResponseWriter: w,
			compress:       r.Method != http.MethodHead && acceptsGzip(r),
		}

		defer func() {
			_ = gw.Close()
		}()

		next.ServeHTTP(gw, r)
	})
}

type gzipReadCloser struct {
	*gzip.Reader
	origBody io.ReadCloser
}

// Close closes both the gzip reader and the underlying request body.
func (g *gzipReadCloser) Close() error {
	return errors.Join(g.Reader.Close(), g.origBody.Close())
}

type gzipResponseWriter struct {
	http.ResponseWriter
	compress    bool
	statusCode  int
	wroteHeader bool
	gz          *gzip.Writer
}

// WriteHeader records the response status code and forwards informational,
// uncompressed, or bodyless responses immediately.
func (w *gzipResponseWriter) WriteHeader(statusCode int) {
	if statusCode >= 100 && statusCode <= 199 && statusCode != http.StatusSwitchingProtocols {
		if !w.wroteHeader {
			w.ResponseWriter.WriteHeader(statusCode)
		}
		return
	}

	if w.wroteHeader || w.statusCode != 0 {
		return
	}

	w.statusCode = statusCode

	if !w.compress || !statusAllowsBody(statusCode) {
		addVaryAcceptEncoding(w.Header())
		w.wroteHeader = true
		w.ResponseWriter.WriteHeader(statusCode)
	}
}

// Write writes the response body, compressing non-empty payloads when negotiated and allowed.
func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if w.statusCode == 0 {
		w.statusCode = http.StatusOK
	}

	if !w.wroteHeader {
		if w.compress && len(p) == 0 {
			return 0, nil
		}

		addVaryAcceptEncoding(w.Header())

		if w.compress && statusAllowsBody(w.statusCode) && w.Header().Get("Content-Encoding") == "" {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Del("Content-Length")

			gz, _ := gzipWriterPool.Get().(*gzip.Writer)
			if gz == nil {
				gz = gzip.NewWriter(w.ResponseWriter)
			} else {
				gz.Reset(w.ResponseWriter)
			}

			w.gz = gz
		}

		w.wroteHeader = true
		w.ResponseWriter.WriteHeader(w.statusCode)
	}

	if w.gz != nil {
		return w.gz.Write(p)
	}

	return w.ResponseWriter.Write(p)
}

// FlushError flushes buffered compressed data and delegates flushing to the underlying ResponseWriter.
func (w *gzipResponseWriter) FlushError() error {
	if !w.wroteHeader {
		if w.statusCode == 0 {
			w.statusCode = http.StatusOK
		}
		addVaryAcceptEncoding(w.Header())
		w.wroteHeader = true
		w.ResponseWriter.WriteHeader(w.statusCode)
	}

	if w.gz != nil {
		if err := w.gz.Flush(); err != nil {
			return err
		}
	}

	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Flush implements http.Flusher by flushing buffered compressed data and the underlying ResponseWriter.
func (w *gzipResponseWriter) Flush() {
	_ = w.FlushError()
}

// Unwrap exposes the underlying ResponseWriter for http.ResponseController.
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Close finalizes headers for empty responses, closes the gzip writer, and returns it to the pool.
func (w *gzipResponseWriter) Close() error {
	if !w.wroteHeader {
		addVaryAcceptEncoding(w.Header())
		if w.statusCode != 0 {
			w.wroteHeader = true
			w.ResponseWriter.WriteHeader(w.statusCode)
		}
	}

	if w.gz != nil {
		err := w.gz.Close()
		if err == nil {
			w.gz.Reset(io.Discard)
			gzipWriterPool.Put(w.gz)
		}
		w.gz = nil

		return err
	}

	return nil
}

func addVaryAcceptEncoding(h http.Header) {
	for _, val := range h.Values("Vary") {
		for part := range strings.SplitSeq(val, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "*" || strings.EqualFold(trimmed, "Accept-Encoding") {
				return
			}
		}
	}

	h.Add("Vary", "Accept-Encoding")
}

func statusAllowsBody(code int) bool {
	return code >= 200 && code != http.StatusNoContent && code != http.StatusNotModified
}

func isGzipEncoded(r *http.Request) bool {
	for _, val := range r.Header.Values("Content-Encoding") {
		for part := range strings.SplitSeq(val, ",") {
			token, _, _ := strings.Cut(part, ";")
			if strings.EqualFold(strings.TrimSpace(token), "gzip") {
				return true
			}
		}
	}

	return false
}

func acceptsGzip(r *http.Request) bool {
	for _, val := range r.Header.Values("Accept-Encoding") {
		for part := range strings.SplitSeq(val, ",") {
			token, params, hasParams := strings.Cut(part, ";")
			if strings.EqualFold(strings.TrimSpace(token), "gzip") {
				if hasParams && strings.EqualFold(strings.ReplaceAll(params, " ", ""), "q=0") {
					return false
				}

				return true
			}
		}
	}

	return false
}
