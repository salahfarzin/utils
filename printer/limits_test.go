package printer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// One Timeout covers the whole print: an outlined print's steps share it, so
// slow steps that each stay under it still fail the print together.
func TestTimeoutCoversEveryStep(t *testing.T) {
	hint := `{"report.pdf":{"Title":"psy-outline:{\"title\":\"R\",\"headings\":[{\"level\":1,\"text\":\"R\",\"keep\":true}]}"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(40 * time.Millisecond)
		switch r.URL.Path {
		case "/forms/pdfengines/metadata/read":
			_, _ = w.Write([]byte(hint))
		case "/forms/pdfengines/bookmarks/read":
			_, _ = w.Write([]byte(`{"report.pdf":[{"title":"R","page":1}]}`))
		default:
			_, _ = w.Write([]byte("%PDF-1.7"))
		}
	}))
	defer srv.Close()

	g := NewGotenberg(srv.URL, Options{Outline: true, Timeout: 100 * time.Millisecond})
	_, err := g.PDF(t.Context(), Document{HTML: []byte("x")})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want the print's deadline", err)
	}
}

// A print waits at most MaxWait for a slot, even when its caller's context has
// no deadline, then is busy.
func TestMaxWaitBoundsTheSlotWait(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write([]byte("%PDF-1.7"))
	}))
	defer srv.Close()
	defer close(release)

	g := NewGotenberg(srv.URL, Options{Concurrency: 1, MaxWait: 50 * time.Millisecond})
	go func() { _, _ = g.PDF(context.Background(), Document{HTML: []byte("first")}) }()
	for len(g.slots) == 0 {
		time.Sleep(time.Millisecond)
	}

	start := time.Now()
	_, err := g.PDF(context.Background(), Document{HTML: []byte("second")})
	if !errors.Is(err, ErrBusy) {
		t.Errorf("got %v, want ErrBusy", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("waited %v", waited)
	}
}

// outlineServer answers an outlined print: the page's hint, Chromium's
// bookmarks, and every request recorded.
type outlineServer struct {
	mu       sync.Mutex
	requests []printRequest
}

func (o *outlineServer) start(t *testing.T, hint, chromium string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		var got printRequest
		got.record(t, r)
		o.mu.Lock()
		o.requests = append(o.requests, got)
		o.mu.Unlock()
		switch r.URL.Path {
		case "/forms/pdfengines/metadata/read":
			b, _ := json.Marshal(map[string]map[string]string{"report.pdf": {"Title": OutlinePrefix + hint}})
			_, _ = w.Write(b)
		case "/forms/pdfengines/bookmarks/read":
			_, _ = w.Write([]byte(chromium))
		default:
			_, _ = w.Write([]byte("%PDF-1.7 " + r.URL.Path))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (o *outlineServer) paths() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]string, 0, len(o.requests))
	for _, r := range o.requests {
		out = append(out, r.path)
	}
	return out
}

// A heading with no text is never in Chromium's outline, so it doesn't count
// against it: the other headings still get their bookmarks.
func TestEmptyHeadingsDoNotCount(t *testing.T) {
	hint := `{"title":"R","headings":[{"level":1,"text":"R","keep":true},{"level":2,"text":"  ","keep":true},{"level":2,"text":"A","keep":true}]}`
	var o outlineServer
	srv := o.start(t, hint, `{"report.pdf":[{"title":"R","page":1,"children":[{"title":"A","page":2}]}]}`)

	if _, err := NewGotenberg(srv.URL, Options{Outline: true}).PDF(t.Context(), Document{HTML: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	var wrote string
	for _, r := range o.requests {
		if r.path == "/forms/pdfengines/bookmarks/write" {
			wrote = r.fields["bookmarks"]
		}
	}
	if wrote != `[{"title":"R","page":1,"children":[{"title":"A","page":2}]}]` {
		t.Errorf("bookmarks %s", wrote)
	}
}

// Where Chromium's outline doesn't match, the PDF is printed again without an
// outline (an empty bookmarks write would leave Chromium's), the mismatch is
// reported, and the title is restored.
func TestOutlineMismatchPrintsAgainWithoutBookmarks(t *testing.T) {
	hint := `{"title":"R","headings":[{"level":1,"text":"R","keep":true},{"level":2,"text":"A","keep":true},{"level":2,"text":"B","keep":true}]}`
	var o outlineServer
	srv := o.start(t, hint, `{"report.pdf":[{"title":"R","page":1}]}`)

	var heard [2]int
	g := NewGotenberg(srv.URL, Options{Outline: true, OnOutlineMismatch: func(headings, bookmarks int) { heard = [2]int{headings, bookmarks} }})
	pdf, err := g.PDF(t.Context(), Document{HTML: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if string(pdf) != "%PDF-1.7 /forms/pdfengines/metadata/write" {
		t.Errorf("pdf %q", pdf)
	}
	if heard != [2]int{3, 1} {
		t.Errorf("heard %v", heard)
	}
	want := []string{
		"/forms/chromium/convert/html",
		"/forms/pdfengines/metadata/read",
		"/forms/pdfengines/bookmarks/read",
		"/forms/chromium/convert/html",
		"/forms/pdfengines/metadata/write",
	}
	if got := o.paths(); len(got) != len(want) {
		t.Fatalf("requests %v", got)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("request %d: %s, want %s", i, got[i], want[i])
			}
		}
	}
	if o.requests[3].fields["generateDocumentOutline"] != "" {
		t.Errorf("the second print asked for an outline: %+v", o.requests[3].fields)
	}
	if o.requests[4].fields["metadata"] != `{"Title":"R"}` {
		t.Errorf("metadata %s", o.requests[4].fields["metadata"])
	}
}
