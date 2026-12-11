package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestHTTPOkWithPhasesAndAssets(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head><link rel="stylesheet" href="/a.css"><script src="/app.js"></script><script src="https://cdn.other.com/x.js"></script></head><body>Привет</body></html>`))
	})
	mux.HandleFunc("/a.css", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("body{}")) })
	mux.HandleFunc("/app.js", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(strings.Repeat("x", 100000))) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := HTTP(context.Background(), CheckSpec{ID: "t", URL: srv.URL + "/", Contains: "Привет", Assets: true})
	if !r.OK {
		t.Fatalf("expected ok, got %+v", r)
	}
	if r.Status != 200 || r.Assets != 2 || r.AssetBytes < 100000 || r.IP == "" {
		t.Fatalf("unexpected result %+v", r)
	}
}

func TestHTTPBrokenAsset(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<script src="/_next/static/chunk.js"></script>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := HTTP(context.Background(), CheckSpec{ID: "t", URL: srv.URL + "/", Assets: true})
	if r.OK || r.Kind != "assets" || !strings.Contains(r.Err, "404") {
		t.Fatalf("expected asset failure, got %+v", r)
	}
}

func TestHTTPStatusAndContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down" {
			w.WriteHeader(502)
			return
		}
		if r.URL.Path == "/rel" {
			w.Header().Set("Location", "/login")
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "https://example.com/new", http.StatusMovedPermanently)
			return
		}
		w.Write([]byte("hello"))
	}))
	defer srv.Close()
	if r := HTTP(context.Background(), CheckSpec{URL: srv.URL + "/down"}); r.OK || r.Kind != "status" || r.Err != "HTTP 502" {
		t.Fatalf("502 not detected: %+v", r)
	}
	if r := HTTP(context.Background(), CheckSpec{URL: srv.URL + "/", Contains: "bye"}); r.OK || r.Kind != "content" {
		t.Fatalf("content not detected: %+v", r)
	}
	if r := HTTP(context.Background(), CheckSpec{URL: srv.URL + "/old", Location: "https://example.com/"}); !r.OK {
		t.Fatalf("redirect expectation failed: %+v", r)
	}
	if r := HTTP(context.Background(), CheckSpec{URL: srv.URL + "/rel", Location: srv.URL + "/login"}); !r.OK {
		t.Fatalf("relative redirect not resolved: %+v", r)
	}
	if r := HTTP(context.Background(), CheckSpec{URL: srv.URL + "/old", Location: "https://other.com/"}); r.OK || r.Kind != "redirect" {
		t.Fatalf("wrong redirect not detected: %+v", r)
	}
}

func TestHTTPSelfSignedIsTLSError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	r := HTTP(context.Background(), CheckSpec{URL: srv.URL + "/"})
	if r.OK || r.Kind != "tls" {
		t.Fatalf("self-signed must fail as tls, got %+v", r)
	}
}

func TestHTTPTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()
	r := HTTP(context.Background(), CheckSpec{URL: srv.URL + "/", Timeout: 1})
	if r.OK || r.Kind != "timeout" {
		t.Fatalf("expected timeout, got %+v", r)
	}
}

func TestTCP(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	if r := TCP(context.Background(), CheckSpec{Addr: u.Host}); !r.OK {
		t.Fatalf("tcp failed: %+v", r)
	}
	if r := TCP(context.Background(), CheckSpec{Addr: "127.0.0.1:1", Timeout: 2}); r.OK {
		t.Fatalf("closed port reported ok")
	}
}
