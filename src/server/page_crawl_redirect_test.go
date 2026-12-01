package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type hostRoutingTransport struct {
	routes map[string]*url.URL
}

func (t *hostRoutingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	target, ok := t.routes[req.URL.Host]
	if !ok {
		return http.DefaultTransport.RoundTrip(req)
	}
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = target.Scheme
	cloned.URL.Host = target.Host
	return http.DefaultTransport.RoundTrip(cloned)
}

func TestPageCrawlUsesFinalURLAfterRedirect(t *testing.T) {
	article := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<!doctype html>
<html>
<head><title>Redirected article</title></head>
<body>
<article>
<h1>Redirected article</h1>
<p>This is the first paragraph with enough text to make readability select the article node.</p>
<p>This is a second paragraph with enough words and punctuation to keep the article body together.</p>
<iframe src="/embed/video/12345" width="640" height="360"></iframe>
<p>A closing paragraph after the embedded video with additional content for the extractor.</p>
</article>
</body>
</html>`)
	}))
	t.Cleanup(article.Close)

	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://article.example/article", http.StatusFound)
	}))
	t.Cleanup(short.Close)

	articleURL, err := url.Parse(article.URL)
	if err != nil {
		t.Fatal(err)
	}
	shortURL, err := url.Parse(short.URL)
	if err != nil {
		t.Fatal(err)
	}

	server := testServer()
	server.crawlClient = &http.Client{
		Transport: &hostRoutingTransport{routes: map[string]*url.URL{
			"short.example":   shortURL,
			"article.example": articleURL,
		}},
	}

	recorder := crawlPage(t, server, "http://short.example/short", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	var response map[string]string
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}

	content := response["content"]
	wantEmbed := `src="http://` + articleURL.Host + `/embed/video/12345"`
	if !strings.Contains(content, wantEmbed) {
		t.Errorf("expected embed resolved against the final host %q in content:\n%s", wantEmbed, content)
	}
	if strings.Contains(content, "short.example/embed") {
		t.Errorf("embed must not be resolved against the short link host:\n%s", content)
	}
}
