package core

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/browningluke/inkscale/internal/upscale"
)

//go:embed compare.html
var compareHTML []byte

// browserNative are page types a browser decodes itself; anything else goes
// through the page's decoder first.
var browserNative = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
	".webp": "image/webp", ".gif": "image/gif", ".avif": "image/avif", ".bmp": "image/bmp"}

// pair is one page shown in both versions.
type pair struct {
	Name string `json:"name"`
	o, u *entry
}

// Comparer serves a page-by-page comparison of two chapters to a browser.
type Comparer struct {
	a        *App
	Original string
	Upscaled string
	pairs    []pair
	warnings []string
	release  func()

	sem   chan struct{} // decodes at once
	mu    sync.Mutex
	cache map[string]*decoded // key: side+index
	order []string            // cache keys, oldest first
}

type decoded struct {
	done        chan struct{}
	b           []byte
	contentType string
	err         error
}

// cacheSize bounds decoded pages kept in memory (both sides): the browser
// prefetches two pages each way, so this covers its window with room to spare.
const cacheSize = 16

// NewComparer opens both chapters and pairs their pages: by name, or, when the
// names don't line up, by position.
func (a *App) NewComparer(original, upscaled string) (*Comparer, error) {
	oe, orel, err := openChapter(original, !isArchive(original))
	if err != nil {
		return nil, err
	}
	ue, urel, err := openChapter(upscaled, !isArchive(upscaled))
	if err != nil {
		orel()
		return nil, err
	}
	c := &Comparer{a: a, Original: original, Upscaled: upscaled, sem: make(chan struct{}, a.workers()),
		cache: map[string]*decoded{}, release: func() { orel(); urel() }}
	op, up := pages(oe), pages(ue)
	byStem := map[string]*entry{}
	for _, e := range up {
		byStem[stem(e.name)] = e
	}
	matched := len(op) == len(up)
	for _, e := range op {
		if byStem[stem(e.name)] == nil {
			matched = false
		}
	}
	switch {
	case matched:
		for _, e := range op {
			c.pairs = append(c.pairs, pair{Name: e.name, o: e, u: byStem[stem(e.name)]})
		}
	default:
		c.warnings = append(c.warnings, fmt.Sprintf("page names don't match (%d original, %d upscaled pages): paired by position", len(op), len(up)))
		for i := range min(len(op), len(up)) {
			c.pairs = append(c.pairs, pair{Name: op[i].name, o: op[i], u: up[i]})
		}
	}
	if len(c.pairs) == 0 {
		c.release()
		return nil, errors.New("no pages to compare")
	}
	return c, nil
}

func (c *Comparer) Close() { c.release() }

// pages are a chapter's images, sorted by name (reading order).
func pages(entries []entry) []*entry {
	var out []*entry
	for i := range entries {
		if isImage(entries[i].name) {
			out = append(out, &entries[i])
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func stem(name string) string { return strings.TrimSuffix(name, filepath.Ext(name)) }

// Serve listens on host:port (port 0 = any free one) and calls ready with the
// URL once it accepts connections. It returns when ctx ends.
func (c *Comparer) Serve(ctx context.Context, host string, port int, ready func(url string)) error {
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(compareHTML)
	})
	mux.HandleFunc("GET /api/pages", c.list)
	mux.HandleFunc("GET /img/{side}/{i}", c.image)
	srv := &http.Server{Handler: mux}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	addr := ln.Addr().(*net.TCPAddr)
	shown := addr.String()
	if addr.IP.IsUnspecified() { // 0.0.0.0 or ::: this machine is reachable as localhost
		shown = net.JoinHostPort("localhost", strconv.Itoa(addr.Port))
	}
	ready("http://" + shown + "/")
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (c *Comparer) list(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"original": filepath.Base(c.Original),
		"upscaled": filepath.Base(c.Upscaled),
		"pages":    c.pairs,
		"warnings": c.warnings,
	})
}

func (c *Comparer) image(w http.ResponseWriter, r *http.Request) {
	side := r.PathValue("side")
	i, err := strconv.Atoi(r.PathValue("i"))
	if err != nil || i < 0 || i >= len(c.pairs) || (side != "o" && side != "u") {
		http.NotFound(w, r)
		return
	}
	d := c.get(r.Context(), side, i)
	if d.err != nil {
		http.Error(w, d.err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", d.contentType)
	w.Header().Set("Cache-Control", "no-store") // the browser keeps decoded bitmaps itself
	w.Write(d.b)
}

// get returns a page ready for the browser, decoding it once (concurrent
// requests for the same page wait for the same decode).
func (c *Comparer) get(ctx context.Context, side string, i int) *decoded {
	key := side + strconv.Itoa(i)
	c.mu.Lock()
	if d, ok := c.cache[key]; ok {
		c.mu.Unlock()
		<-d.done
		return d
	}
	d := &decoded{done: make(chan struct{})}
	c.cache[key] = d
	c.order = append(c.order, key)
	if len(c.order) > cacheSize {
		delete(c.cache, c.order[0])
		c.order = c.order[1:]
	}
	c.mu.Unlock()

	e := c.pairs[i].o
	if side == "u" {
		e = c.pairs[i].u
	}
	c.sem <- struct{}{}
	d.b, d.contentType, d.err = c.decode(context.WithoutCancel(ctx), e) // others may be waiting on it
	<-c.sem
	if d.err != nil { // don't keep failures: a retry may work
		c.mu.Lock()
		if c.cache[key] == d {
			delete(c.cache, key)
		}
		c.mu.Unlock()
	}
	close(d.done)
	return d
}

// decode is the page as the browser should get it: its own bytes when the
// browser can decode them, else a raw bitmap (PNM) from the page's decoder.
// PNM costs the browser no decoding, and djxl writes it 5–10× faster than PNG.
func (c *Comparer) decode(ctx context.Context, e *entry) ([]byte, string, error) {
	b, err := e.read()
	if err != nil {
		return nil, "", err
	}
	x := ext(e.name)
	if ct, ok := browserNative[x]; ok {
		return b, ct, nil
	}
	dec, ok := c.a.Cfg.Decoders[x]
	if !ok {
		return nil, "", fmt.Errorf("no decoder for %s pages", x)
	}
	dir, err := os.MkdirTemp("", "inkscale-compare-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in"+x)
	if err := os.WriteFile(in, b, 0o600); err != nil {
		return nil, "", err
	}
	// ponytail: .pnm assumes the decoder picks its output type by extension (djxl does); other decoders get .png.
	out, ct := filepath.Join(dir, "out.pnm"), "image/x-portable-anymap"
	if filepath.Base(dec.Command) != "djxl" {
		out, ct = filepath.Join(dir, "out.png"), "image/png"
	}
	if err := upscale.Exec(ctx, dec, in, out); err != nil {
		return nil, "", err
	}
	b, err = os.ReadFile(out)
	return b, ct, err
}
