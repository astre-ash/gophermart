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

		if r.Method == http.MethodHead || !acceptsGzip(r) {
			next.ServeHTTP(w, r)
			return
		}

		gw := &gzipResponseWriter{ResponseWriter: w}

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

func (g *gzipReadCloser) Close() error {
	return errors.Join(g.Reader.Close(), g.origBody.Close())
}

type gzipResponseWriter struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
	gz          *gzip.Writer
}

func (w *gzipResponseWriter) WriteHeader(statusCode int) {
	if w.wroteHeader || w.statusCode != 0 {
		return
	}

	w.statusCode = statusCode
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if w.statusCode == 0 {
		w.statusCode = http.StatusOK
	}

	if !w.wroteHeader {
		if len(p) == 0 {

			return 0, nil
		}

		if statusAllowsBody(w.statusCode) && w.Header().Get("Content-Encoding") == "" {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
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

func (w *gzipResponseWriter) Close() error {
	if !w.wroteHeader && w.statusCode != 0 {
		w.wroteHeader = true

		w.ResponseWriter.WriteHeader(w.statusCode)
	}

	if w.gz != nil {
		err := w.gz.Close()

		w.gz.Reset(io.Discard)
		gzipWriterPool.Put(w.gz)
		w.gz = nil

		return err
	}

	return nil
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
