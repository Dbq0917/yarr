package middleware

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestGzipPassThrough(t *testing.T) {
	payload := "hello world"
	handler := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, payload)
	}))

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("content-encoding = %q; want empty", got)
	}
	if got := rec.Body.String(); got != payload {
		t.Errorf("body = %q; want %q", got, payload)
	}
}

func TestGzipCompressed(t *testing.T) {
	payload := "hello world"
	handler := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, payload)
	}))

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Errorf("content-encoding = %q; want %q", got, "gzip")
	}
	reader, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(body); got != payload {
		t.Errorf("body = %q; want %q", got, payload)
	}
}

func TestGzipSkipsHead(t *testing.T) {
	payload := "hello world"
	handler := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, payload)
	}))

	req := httptest.NewRequest(http.MethodHead, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("content-encoding = %q; want empty", got)
	}
	if got := rec.Body.String(); got != payload {
		t.Errorf("body = %q; want %q", got, payload)
	}
}

func TestGzipSkipsBodylessStatus(t *testing.T) {
	statuses := []int{
		http.StatusNoContent,
		http.StatusResetContent,
		http.StatusNotModified,
	}

	for _, status := range statuses {
		t.Run(http.StatusText(status), func(t *testing.T) {
			handler := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "11")
				w.WriteHeader(status)
			}))

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != status {
				t.Errorf("status = %d; want %d", rec.Code, status)
			}
			if got := rec.Header().Get("Content-Encoding"); got != "" {
				t.Errorf("content-encoding = %q; want empty", got)
			}
			if got := rec.Header().Get("Content-Length"); got != "" {
				t.Errorf("content-length = %q; want empty", got)
			}
			if got := rec.Body.String(); got != "" {
				t.Errorf("body = %q; want empty", got)
			}
		})
	}
}

func TestGzipSkipsEmptyResponse(t *testing.T) {
	handler := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d; want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("content-encoding = %q; want empty", got)
	}
	if got := rec.Body.String(); got != "" {
		t.Errorf("body = %q; want empty", got)
	}
}

func TestGzipRemovesContentLength(t *testing.T) {
	payload := "hello world"
	handler := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, payload)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got := rec.Header().Get("Content-Length"); got != "" {
		t.Errorf("content-length = %q; want empty", got)
	}
	reader, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(body); got != payload {
		t.Errorf("body = %q; want %q", got, payload)
	}
}

func TestGzipWriterResetDetachesDestination(t *testing.T) {
	var previous bytes.Buffer
	gz := gzip.NewWriter(&previous)
	if _, err := io.WriteString(gz, "first response body"); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	before := previous.Len()

	resetGzipWriter(gz)

	if _, err := io.WriteString(gz, "second response body"); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if previous.Len() != before {
		t.Errorf("previous destination grew from %d to %d bytes; writer still attached", before, previous.Len())
	}
}
