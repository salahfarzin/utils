// Package printer prints HTML to PDF through Gotenberg, a headless Chromium
// behind an HTTP API (https://gotenberg.dev). Every service that prints
// shares the one Gotenberg container and this client; each keeps its own
// templates and data.
package printer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// maxPDFBytes caps the response read back, far above a report's size.
const maxPDFBytes = 32 << 20

// defaultTimeout bounds one print, outline steps included.
const defaultTimeout = 60 * time.Second

// ErrBusy is returned when every print slot stayed taken until the request
// gave up.
var ErrBusy = errors.New("printer: busy")

// Gotenberg prints with Chromium's HTML route. It is safe for concurrent
// use and prints at most the configured number of documents at once.
type Gotenberg struct {
	base   string // Gotenberg's URL
	url    string // its Chromium HTML route
	client *http.Client
	slots  chan struct{}
	opts   Options
}

// Options says how a Gotenberg prints. The zero value prints a plain,
// self-contained page at once, one at a time.
type Options struct {
	// Concurrency is how many documents print at once (at least 1). One
	// printer shared by a whole service bounds every print it makes.
	Concurrency int
	// Timeout bounds one print; 60 seconds when zero.
	Timeout time.Duration
	// WaitForExpression, when set, is a JavaScript expression Chromium
	// waits on before printing, for a page its own script renders. Gotenberg
	// runs it even where the page's JavaScript is off.
	WaitForExpression string
	// Outline gives the PDF bookmarks from the page's headings, and lets the
	// page name them itself through its title (see OutlinePrefix).
	Outline bool
}

// NewGotenberg prints through the Gotenberg at baseURL (e.g.
// http://gotenberg:3000).
func NewGotenberg(baseURL string, opts Options) *Gotenberg {
	base := strings.TrimRight(baseURL, "/")
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Gotenberg{
		base:   base,
		url:    base + "/forms/chromium/convert/html",
		client: &http.Client{Timeout: timeout},
		slots:  make(chan struct{}, max(1, opts.Concurrency)),
		opts:   opts,
	}
}

// Document is what is printed: a self-contained HTML page, and optionally a
// footer printed at the foot of every page, in the page's bottom margin.
type Document struct {
	// HTML must embed everything it shows, as the printer is sent nothing
	// else. Paper size and margins come from its @page rule.
	HTML []byte
	// Footer is a self-contained HTML page of its own. Chromium fills its
	// elements of class pageNumber and totalPages.
	Footer []byte
}

// PDF prints doc.
func (g *Gotenberg) PDF(ctx context.Context, doc Document) ([]byte, error) {
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %v", ErrBusy, ctx.Err())
	}

	body, contentType, err := g.form(doc)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)

	res, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("printer: %w", err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, maxPDFBytes+1))
	if err != nil {
		return nil, fmt.Errorf("printer: read response: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("printer: status %d: %s", res.StatusCode, truncate(out, 300))
	}
	if len(out) > maxPDFBytes {
		return nil, errors.New("printer: PDF too large")
	}
	if !bytes.HasPrefix(out, []byte("%PDF-")) {
		return nil, errors.New("printer: response is not a PDF")
	}
	if !g.opts.Outline {
		return out, nil
	}
	return g.outline(ctx, out)
}

// form builds Gotenberg's multipart request. Gotenberg's Chromium prints
// the file named index.html, with footer.html at the foot of each page.
func (g *Gotenberg) form(doc Document) (io.Reader, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fields := [][2]string{
		// The document's @page rule sets A4 and the margins.
		{"preferCssPageSize", "true"},
		{"marginTop", "0"},
		{"marginBottom", "0"},
		{"marginLeft", "0"},
		{"marginRight", "0"},
		{"printBackground", "true"},
		{"emulatedMediaType", "print"},
		// Fail rather than print a page whose fonts did not load.
		{"failOnResourceLoadingFailed", "true"},
		// Fail rather than print a page whose script threw while rendering.
		{"failOnConsoleExceptions", "true"},
		// A tagged PDF that screen readers can follow.
		{"generateTaggedPdf", "true"},
	}
	if g.opts.WaitForExpression != "" {
		fields = append(fields, [2]string{"waitForExpression", g.opts.WaitForExpression})
	}
	if g.opts.Outline {
		// Bookmarks from the page's headings, to move between sections.
		fields = append(fields, [2]string{"generateDocumentOutline", "true"})
	}
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			return nil, "", err
		}
	}
	files := []struct {
		name string
		body []byte
	}{{"index.html", doc.HTML}}
	if len(doc.Footer) > 0 {
		files = append(files, struct {
			name string
			body []byte
		}{"footer.html", doc.Footer})
	}
	for _, f := range files {
		part, err := w.CreateFormFile("files", f.name)
		if err != nil {
			return nil, "", err
		}
		if _, err := part.Write(f.body); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "…"
	}
	return string(b)
}
