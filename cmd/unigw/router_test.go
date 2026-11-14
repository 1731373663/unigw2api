package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"unigw2api/codearts/pool"
	codeartserver "unigw2api/codearts/server"
	"unigw2api/internal/provider"
)

func TestUnifiedRoutesAndDisabledServices(t *testing.T) {
	gateway := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("gateway")) })
	console := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("console")) })
	p, _ := pool.New(nil, pool.Config{}, "")
	ca := codeartserver.NewHandler(codeartserver.Config{Pool: p})
	for _, tc := range []struct {
		path, want string
		status     int
	}{
		{"/", "console", 200}, {"/codearts", "console", 200}, {"/accounts/123", "console", 200},
		{"/v1/models", "gateway", 200}, {"/status", "gateway", 200},
		{"/oauth/callback", "", 400}, {"/codearts-api/admin/api/overview", `"accounts"`, 200},
	} {
		w := httptest.NewRecorder()
		unifiedRouter(gateway, console, ca).ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	unifiedRouter(gateway, nil, nil).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Body.String() != "gateway" {
		t.Fatal("disabled GUI did not fall back to gateway")
	}
}

func TestLoopbackAddresses(t *testing.T) {
	for listen, want := range map[string]string{":7863": "http://127.0.0.1:7863", "0.0.0.0:9000": "http://127.0.0.1:9000", "127.0.0.1:9001": "http://127.0.0.1:9001", "[::]:9002": "http://[::1]:9002"} {
		if got := loopbackURL(listen); got != want {
			t.Errorf("%s => %s want %s", listen, got, want)
		}
	}
}

func TestReservedProviderNamespace(t *testing.T) {
	for _, name := range []string{"codearts", "CN", " global "} {
		t.Run(name, func(t *testing.T) {
			cfg := Default()
			cfg.APIKey = "test"
			cfg.Providers = []provider.Config{{Name: name}}
			if err := cfg.normalize(); err == nil || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("reserved provider accepted: %v", err)
			}
		})
	}
	cfg := Default()
	cfg.APIKey = "test"
	cfg.Providers = []provider.Config{{Name: "custom"}}
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
}

func TestAPIKeyRequired(t *testing.T) {
	cfg := Default()
	cfg.APIKey = "test"
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	cfg.APIKey = ""
	if err := cfg.normalize(); err == nil {
		t.Fatal("missing API key accepted")
	}
}
