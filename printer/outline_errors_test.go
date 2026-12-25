package printer

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// gotenbergStub answers the convert route with a PDF, and each PDF-engine
// route with its entry in routes (a body, or an error status for "!").
func gotenbergStub(t *testing.T, routes map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/forms/chromium/convert/html" {
			_, _ = w.Write([]byte("%PDF-1.7 printed"))
			return
		}
		body, ok := routes[strings.TrimPrefix(r.URL.Path, "/forms/pdfengines/")]
		if !ok || body == "!" {
			http.Error(w, "engine failed", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A step of the outline that fails fails the print: a PDF with a broken
// outline is not handed out as if it were whole.
func TestGotenbergOutlineFailures(t *testing.T) {
	hint := `{"report.pdf":{"Title":"psy-outline:{\"title\":\"R\",\"headings\":[{\"level\":1,\"text\":\"R\",\"keep\":true}]}"}}`
	marks := `{"report.pdf":[{"title":"R","page":1}]}`
	for name, routes := range map[string]map[string]string{
		"metadata cannot be read":   {},
		"metadata is not JSON":      {"metadata/read": "nope"},
		"the outline is not JSON":   {"metadata/read": `{"report.pdf":{"Title":"psy-outline:{"}}`},
		"bookmarks cannot be read":  {"metadata/read": hint},
		"bookmarks are not JSON":    {"metadata/read": hint, "bookmarks/read": "nope"},
		"bookmarks cannot be set":   {"metadata/read": hint, "bookmarks/read": marks},
		"the title cannot be reset": {"metadata/read": hint, "bookmarks/read": marks, "bookmarks/write": "%PDF-1.7 marked"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := gotenbergStub(t, routes)
			if _, err := NewGotenberg(srv.URL, Options{Outline: true}).PDF(t.Context(), Document{HTML: []byte("x")}); err == nil {
				t.Error("want an error")
			}
		})
	}
}

// Gotenberg that cannot be reached is an error, not a hang.
func TestGotenbergUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := NewGotenberg(url, Options{}).PDF(t.Context(), Document{HTML: []byte("x")}); err == nil {
		t.Error("want an error")
	}
	g := NewGotenberg(url, Options{})
	if _, err := g.engine(t.Context(), "metadata/read", []byte("%PDF"), nil); err == nil {
		t.Error("engine: want an error")
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate([]byte("abcdef"), 3); got != "abc…" {
		t.Errorf("got %q", got)
	}
	if got := truncate([]byte("ab"), 3); got != "ab" {
		t.Errorf("got %q", got)
	}
}
