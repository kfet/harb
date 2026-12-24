package poll

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchHTMLRejectsNonHTML(t *testing.T) {
	page := "<html><body><article>" + strings.Repeat("<p>words words words</p>", 50) + "</article></body></html>"
	cases := []struct {
		ct, body string
		ok       bool
	}{
		{"application/pdf", "%PDF-1.5\n\x00\x01binary", false},
		{"image/png", "\x89PNG\r\n", false},
		{"text/html; charset=utf-8", page, true},
		{"application/xhtml+xml", page, true},
		{"", "%PDF-1.5\n\x00\x01binary", false},
		{"", page, true},
		{"text/html; =bad", page, false},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header()["Content-Type"] = []string{c.ct}
			if c.ct == "" {
				w.Header()["Content-Type"] = nil
			}
			_, _ = w.Write([]byte(c.body))
		}))
		got := fetchHTML(context.Background(), srv.Client(), "t", srv.URL)
		srv.Close()
		if (got != nil) != c.ok {
			t.Errorf("ct=%q: got body=%v, want ok=%v", c.ct, got != nil, c.ok)
		}
	}
}
