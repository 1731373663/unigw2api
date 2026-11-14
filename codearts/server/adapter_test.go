package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"unigw2api/codearts/pool"
)

func TestAdapterRejectsNullBody(t *testing.T) {
	p, err := pool.New(nil, pool.Config{}, "")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(Config{Pool: p})
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader("null"))
	w := httptest.NewRecorder()
	h.ServeChat(w, req, []byte("null"), "codearts:test", "test", false)
	if w.Code != 400 {
		t.Fatalf("null body status=%d body=%s", w.Code, w.Body.String())
	}
}
