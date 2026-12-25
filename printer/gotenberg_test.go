package printer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// zwnj is the zero-width non-joiner Persian writes inside a word.
const zwnj = "\u200c"

// printRequest is what a print request sent Gotenberg.
type printRequest struct {
	path   string
	files  map[string]string
	fields map[string]string
}

// record keeps r's path, form fields and files.
func (p *printRequest) record(t *testing.T, r *http.Request) {
	t.Helper()
	p.path = r.URL.Path
	p.fields = map[string]string{}
	for k, v := range r.MultipartForm.Value {
		p.fields[k] = v[0]
	}
	p.files = map[string]string{}
	for _, header := range r.MultipartForm.File["files"] {
		f, err := header.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(f)
		p.files[header.Filename] = string(b)
	}
}

// A plain page prints at once, with no outline step.
func TestGotenbergPDF(t *testing.T) {
	var got printRequest
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		got.record(t, r)
		_, _ = w.Write([]byte("%PDF-1.7 printed"))
	}))
	defer srv.Close()

	pdf, err := NewGotenberg(srv.URL+"/", Options{Concurrency: 2}).PDF(t.Context(), Document{
		HTML: []byte("<!doctype html><p>hi"), Footer: []byte("<!doctype html><p>foot"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(pdf) != "%PDF-1.7 printed" || calls != 1 {
		t.Errorf("pdf %q after %d calls", pdf, calls)
	}
	if got.path != "/forms/chromium/convert/html" || len(got.files) != 2 ||
		got.files["index.html"] != "<!doctype html><p>hi" || got.files["footer.html"] != "<!doctype html><p>foot" {
		t.Errorf("request: %+v", got)
	}
	for field, want := range map[string]string{
		"preferCssPageSize": "true", "printBackground": "true", "emulatedMediaType": "print",
		"failOnResourceLoadingFailed": "true", "marginTop": "0", "failOnConsoleExceptions": "true",
		"generateTaggedPdf": "true",
	} {
		if got.fields[field] != want {
			t.Errorf("%s = %q, want %q", field, got.fields[field], want)
		}
	}
	for _, field := range []string{"waitForExpression", "generateDocumentOutline"} {
		if _, ok := got.fields[field]; ok {
			t.Errorf("%s sent without its option", field)
		}
	}
}

// A page its script renders waits on the expression; an outlined one asks
// Chromium for bookmarks, and a page that hands over no outline keeps them.
func TestGotenbergOptions(t *testing.T) {
	var got printRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		if r.URL.Path == "/forms/pdfengines/metadata/read" {
			_, _ = w.Write([]byte(`{"report.pdf":{"Title":"A report"}}`))
			return
		}
		got.record(t, r)
		_, _ = w.Write([]byte("%PDF-1.7 printed"))
	}))
	defer srv.Close()

	g := NewGotenberg(srv.URL, Options{WaitForExpression: "window.ready", Outline: true, Timeout: time.Second})
	pdf, err := g.PDF(t.Context(), Document{HTML: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if string(pdf) != "%PDF-1.7 printed" {
		t.Errorf("pdf %q", pdf)
	}
	if got.fields["waitForExpression"] != "window.ready" || got.fields["generateDocumentOutline"] != "true" {
		t.Errorf("fields: %+v", got.fields)
	}
	if g.timeout != time.Second || g.maxWait != defaultMaxWait || g.client.Timeout != 0 {
		t.Errorf("timeout %v, max wait %v, client timeout %v", g.timeout, g.maxWait, g.client.Timeout)
	}
}

func TestGotenbergErrors(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"an error status": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "chromium failed", http.StatusBadRequest)
		},
		"a body that is not a PDF": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<html>oops"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(handler)
			defer srv.Close()
			if _, err := NewGotenberg(srv.URL, Options{Concurrency: 1}).PDF(t.Context(), Document{HTML: []byte("x")}); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestGotenbergBusy(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write([]byte("%PDF-1.7"))
	}))
	defer srv.Close()
	defer close(release)

	g := NewGotenberg(srv.URL, Options{Concurrency: 1})
	go func() { _, _ = g.PDF(context.Background(), Document{HTML: []byte("first")}) }()
	// Wait until the first print holds the only slot.
	for len(g.slots) == 0 {
		time.Sleep(time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := g.PDF(ctx, Document{HTML: []byte("second")})
	if !errors.Is(err, ErrBusy) {
		t.Errorf("got %v, want ErrBusy", err)
	}
	if err != nil && !strings.Contains(err.Error(), "deadline") {
		t.Errorf("want the deadline in %v", err)
	}
}

// A page that hands over its outline gets bookmarks with its own titles and
// Chromium's pages, only for the headings it keeps, and its real title.
func TestGotenbergOutline(t *testing.T) {
	hint := `{"title":"گزارش بک","headings":[` +
		`{"level":1,"text":"پرسشنامه افسردگی بک","keep":true},` +
		`{"level":2,"text":"خلاصه","keep":true},` +
		`{"level":3,"text":"Elevated scales","keep":false},` +
		`{"level":2,"text":"پاسخ` + zwnj + `های شما","keep":true}]}`
	chromium := `{"report.pdf":[{"title":"بک افسردگی پرسشنامه","page":1,"children":[` +
		`{"title":"خلاصه","page":1,"children":[{"title":"Elevatedscales","page":1}]},` +
		`{"title":"شما پاسخ` + zwnj + `های","page":3}]}]}`
	var wrote struct{ bookmarks, metadata string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/forms/chromium/convert/html":
			_, _ = w.Write([]byte("%PDF-1.7 printed"))
		case "/forms/pdfengines/metadata/read":
			b, _ := json.Marshal(map[string]map[string]string{"report.pdf": {"Title": OutlinePrefix + hint}})
			_, _ = w.Write(b)
		case "/forms/pdfengines/bookmarks/read":
			_, _ = w.Write([]byte(chromium))
		case "/forms/pdfengines/bookmarks/write":
			wrote.bookmarks = r.FormValue("bookmarks")
			_, _ = w.Write([]byte("%PDF-1.7 bookmarked"))
		case "/forms/pdfengines/metadata/write":
			wrote.metadata = r.FormValue("metadata")
			_, _ = w.Write([]byte("%PDF-1.7 final"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pdf, err := NewGotenberg(srv.URL, Options{Outline: true}).PDF(t.Context(), Document{HTML: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if string(pdf) != "%PDF-1.7 final" {
		t.Errorf("pdf %q", pdf)
	}
	want := `[{"title":"پرسشنامه افسردگی بک","page":1,"children":[` +
		`{"title":"خلاصه","page":1},{"title":"پاسخ` + zwnj + `های شما","page":3}]}]`
	if wrote.bookmarks != want {
		t.Errorf("bookmarks\n got %s\nwant %s", wrote.bookmarks, want)
	}
	if wrote.metadata != `{"Title":"گزارش بک"}` {
		t.Errorf("metadata %s", wrote.metadata)
	}
}

// Where Chromium's outline and the page's headings differ in number, the
// PDF gets no bookmarks rather than ones pointing at the wrong pages.
func TestNestNeedsOneBookmarkPerHeading(t *testing.T) {
	headings := []outlineHeading{{Level: 1, Text: "T", Keep: true}, {Level: 2, Text: "A", Keep: true}}
	if got := nest(headings, []int{1, 2}); len(got) != 1 || len(got[0].Children) != 1 || got[0].Children[0].Page != 2 {
		t.Errorf("nest: %+v", got)
	}
	if got := flatten([]bookmark{{Page: 1, Children: []bookmark{{Page: 2}}}, {Page: 4}}); fmt.Sprint(got) != "[1 2 4]" {
		t.Errorf("flatten: %v", got)
	}
}
