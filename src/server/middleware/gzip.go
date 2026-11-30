package middleware

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

// gzipResponseWriter wraps http.ResponseWriter and only starts compressing once
// the response actually has an entity to write.
type gzipResponseWriter struct {
	http.ResponseWriter
	writer *gzip.Writer

	status        int
	wroteHeader   bool
	headerWritten bool
	compressing   bool
	finished      bool
}

func (w *gzipResponseWriter) WriteHeader(status int) {
	if status >= 100 && status <= 199 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if w.wroteHeader {
		return
	}

	w.wroteHeader = true
	w.status = status
	if !bodyAllowedForStatus(status) {
		w.Header().Del("Content-Length")
		w.Header().Del("Content-Encoding")
		w.writeHeader()
	}
}

func (w *gzipResponseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if !bodyAllowedForStatus(w.status) {
		return w.ResponseWriter.Write(b)
	}
	if len(b) == 0 && !w.compressing {
		return 0, nil
	}
	if !w.compressing {
		w.startCompression()
	}
	return w.writer.Write(b)
}

func (w *gzipResponseWriter) startCompression() {
	if w.compressing {
		return
	}

	w.compressing = true
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Del("Content-Length")
	w.writer.Reset(w.ResponseWriter)
	w.writeHeader()
}

func (w *gzipResponseWriter) writeHeader() {
	if w.headerWritten {
		return
	}

	w.headerWritten = true
	w.ResponseWriter.WriteHeader(w.status)
}

func (w *gzipResponseWriter) finish() {
	if w.finished {
		return
	}
	w.finished = true

	if !w.wroteHeader {
		w.wroteHeader = true
		w.status = http.StatusOK
	}
	if w.compressing {
		w.writer.Close()
		return
	}
	w.writeHeader()
}

func bodyAllowedForStatus(status int) bool {
	switch {
	case status >= 100 && status <= 199:
		return false
	case status == http.StatusNoContent:
		return false
	case status == http.StatusResetContent:
		return false
	case status == http.StatusNotModified:
		return false
	}
	return true
}

// gzipPool keeps only fixed-size compression buffers. Writers are detached
// from their destination before entering and after leaving the pool so they
// cannot retain a previous request's ResponseWriter and response body.
var gzipPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

func resetGzipWriter(gz *gzip.Writer) {
	gz.Reset(io.Discard)
}

func acquireGzipWriter() *gzip.Writer {
	gz := gzipPool.Get().(*gzip.Writer)
	resetGzipWriter(gz)
	return gz
}

func releaseGzipWriter(gz *gzip.Writer) {
	resetGzipWriter(gz)
	gzipPool.Put(gz)
}

func Gzip(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip") {
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Vary", "Accept-Encoding")

		if r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}

		gz := acquireGzipWriter()
		defer releaseGzipWriter(gz)

		gzw := &gzipResponseWriter{
			ResponseWriter: w,
			writer:         gz,
		}
		defer gzw.finish()

		next.ServeHTTP(gzw, r)
	}
}
