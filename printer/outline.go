package printer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
)

// OutlinePrefix starts a page title that hands the printer the page's
// outline: the prefix, then JSON (outlineHint). Used with Options.Outline;
// the assessments engine's report page writes it.
//
// Chromium builds a PDF's bookmarks from the page's headings
// (generateDocumentOutline) and gets each one's page right, but takes its
// title from the laid-out lines: a heading that wraps loses the space at
// the break, and right-to-left text comes out word by word in reverse. So
// a page that prints in Persian or Sorani says what its headings are, in
// its title, which the PDF keeps as its Title; the printer then writes the
// bookmarks again with those titles and Chromium's pages, keeps only the
// headings the page marked, and puts the page's real title back.
const OutlinePrefix = "psy-outline:"

// outlineHint is the page's outline: its real title, and its headings (h1-h6)
// in document order, as Chromium's outline lists them. Chromium leaves out a
// heading with no text and one hidden in print (display: none, visibility:
// hidden), so the page leaves those out too; the printer drops any with no
// text itself.
type outlineHint struct {
	Title    string           `json:"title"`
	Headings []outlineHeading `json:"headings"`
}

type outlineHeading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	// Keep puts the heading in the PDF's bookmarks.
	Keep bool `json:"keep"`
}

// bookmark is Gotenberg's bookmark: a title, its page, and those under it.
type bookmark struct {
	Title    string     `json:"title"`
	Page     int        `json:"page"`
	Children []bookmark `json:"children,omitempty"`
}

const pdfName = "report.pdf"

// outline rewrites pdf's bookmarks from the outline its page handed over,
// and restores its title. A PDF whose page handed none is returned as it is.
// Where Chromium's outline doesn't match the page's headings one for one, its
// pages can't be trusted for them, and Gotenberg won't clear bookmarks (an
// empty list writes nothing): doc is printed again without an outline, so the
// PDF has no bookmarks rather than wrong ones.
func (g *Gotenberg) outline(ctx context.Context, doc Document, pdf []byte) ([]byte, error) {
	raw, err := g.engine(ctx, "metadata/read", pdf, nil)
	if err != nil {
		return nil, err
	}
	var meta map[string]map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, fmt.Errorf("printer: read metadata: %w", err)
	}
	title, _ := meta[pdfName]["Title"].(string)
	encoded, ok := strings.CutPrefix(title, OutlinePrefix)
	if !ok {
		return pdf, nil
	}
	var hint outlineHint
	if err := json.Unmarshal([]byte(encoded), &hint); err != nil {
		return nil, fmt.Errorf("printer: the page's outline: %w", err)
	}

	if raw, err = g.engine(ctx, "bookmarks/read", pdf, nil); err != nil {
		return nil, err
	}
	var read map[string][]bookmark
	if err := json.Unmarshal(raw, &read); err != nil {
		return nil, fmt.Errorf("printer: read bookmarks: %w", err)
	}
	if pdf, err = g.bookmark(ctx, doc, pdf, listed(hint.Headings), flatten(read[pdfName])); err != nil {
		return nil, err
	}
	encodedMeta, err := json.Marshal(map[string]string{"Title": hint.Title})
	if err != nil {
		return nil, err
	}
	return g.engine(ctx, "metadata/write", pdf, map[string]string{"metadata": string(encodedMeta)})
}

// bookmark writes the page's own bookmarks over Chromium's when Chromium
// made one for each heading listed, pages holding each one's page. When the
// counts differ, which heading a bookmark is can't be told, so the page is
// printed again without bookmarks: writing none over Chromium's leaves them.
func (g *Gotenberg) bookmark(ctx context.Context, doc Document, pdf []byte, headings []outlineHeading, pages []int) ([]byte, error) {
	if len(pages) != len(headings) {
		if g.opts.OnOutlineMismatch != nil {
			g.opts.OnOutlineMismatch(len(headings), len(pages))
		}
		return g.convert(ctx, doc, false)
	}
	marks, err := json.Marshal(nest(headings, pages))
	if err != nil {
		return nil, err
	}
	return g.engine(ctx, "bookmarks/write", pdf, map[string]string{"bookmarks": string(marks)})
}

// listed is the headings Chromium's outline can list: those with text. A
// heading with none is never in it.
func listed(headings []outlineHeading) []outlineHeading {
	out := make([]outlineHeading, 0, len(headings))
	for _, h := range headings {
		if strings.TrimSpace(h.Text) != "" {
			out = append(out, h)
		}
	}
	return out
}

// flatten lists each bookmark's page in document order.
func flatten(marks []bookmark) []int {
	var pages []int
	for _, m := range marks {
		pages = append(pages, m.Page)
		pages = append(pages, flatten(m.Children)...)
	}
	return pages
}

// nest builds the bookmarks for the headings kept, each under the nearest
// kept heading of a higher level before it. pages holds each heading's page.
func nest(headings []outlineHeading, pages []int) []bookmark {
	type node struct {
		mark  bookmark
		level int
		kids  []*node
	}
	var top, open []*node // open: the path from a root to the last heading
	for i, h := range headings {
		text := strings.TrimSpace(h.Text)
		if !h.Keep || text == "" {
			continue
		}
		n := &node{mark: bookmark{Title: text, Page: pages[i]}, level: h.Level}
		for len(open) > 0 && open[len(open)-1].level >= h.Level {
			open = open[:len(open)-1]
		}
		if len(open) == 0 {
			top = append(top, n)
		} else {
			parent := open[len(open)-1]
			parent.kids = append(parent.kids, n)
		}
		open = append(open, n)
	}
	var build func(*node) bookmark
	build = func(n *node) bookmark {
		b := n.mark
		for _, k := range n.kids {
			b.Children = append(b.Children, build(k))
		}
		return b
	}
	marks := make([]bookmark, 0, len(top))
	for _, n := range top {
		marks = append(marks, build(n))
	}
	return marks
}

// engine posts pdf to one of Gotenberg's PDF-engine routes.
func (g *Gotenberg) engine(ctx context.Context, route string, pdf []byte, fields map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return nil, err
		}
	}
	part, err := w.CreateFormFile("files", pdfName)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(pdf); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+"/forms/pdfengines/"+route, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("printer: %s: %w", route, err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, maxPDFBytes+1))
	if err != nil {
		return nil, fmt.Errorf("printer: %s: %w", route, err)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("printer: %s: status %d: %s", route, res.StatusCode, truncate(out, 300))
	}
	if len(out) > maxPDFBytes {
		return nil, errors.New("printer: PDF too large")
	}
	return out, nil
}
