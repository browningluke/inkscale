package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/browningluke/inkscale/internal/config"
)

func serve(t *testing.T, c *Comparer) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	urls := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- c.Serve(ctx, "127.0.0.1", 0, func(u string) { urls <- u }) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	select {
	case u := <-urls:
		return u
	case <-time.After(5 * time.Second):
		t.Fatal("server didn't start")
		return ""
	}
}

func get(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r, b
}

func TestCompare(t *testing.T) {
	a := newApp(t, "")
	dir := t.TempDir()
	// A fake djxl (by name: the server asks djxl for PNM) that copies its input.
	djxl := filepath.Join(dir, "djxl")
	os.WriteFile(djxl, []byte("#!/bin/sh\ncp \"$1\" \"$2\"\n"), 0o755)
	a.Cfg.Decoders[".jxl"] = config.Tool{Command: djxl, Args: []string{"{in}", "{out}"}}

	orig, up := filepath.Join(dir, "v.cbz"), filepath.Join(dir, "v (2x).cbz")
	writeCBZ(t, orig, map[string][]byte{"02.jpg": colorJPG(), "01.jpg": colorJPG(), "ComicInfo.xml": nil})
	writeCBZ(t, up, map[string][]byte{"01.jxl": []byte("P5 1 1 255\n\x80"), "02.jxl": []byte("x")})
	c, err := a.NewComparer(orig, up)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	base := serve(t, c)

	if _, b := get(t, base); !strings.Contains(string(b), "inkscale compare") {
		t.Fatal("no page")
	}
	_, b := get(t, base+"api/pages")
	var info struct {
		Pages    []struct{ Name string } `json:"pages"`
		Warnings []string                `json:"warnings"`
	}
	json.Unmarshal(b, &info)
	if len(info.Pages) != 2 || info.Pages[0].Name != "01.jpg" || len(info.Warnings) != 0 {
		t.Fatalf("pages = %s", b)
	}
	r, b := get(t, base+"img/o/0")
	if r.Header.Get("Content-Type") != "image/jpeg" || len(b) == 0 {
		t.Fatalf("original: %s %d bytes", r.Header.Get("Content-Type"), len(b))
	}
	r, b = get(t, base+"img/u/0") // decoded by "djxl" as PNM
	if r.Header.Get("Content-Type") != "image/x-portable-anymap" || string(b) != "P5 1 1 255\n\x80" {
		t.Fatalf("upscaled: %s %q", r.Header.Get("Content-Type"), b)
	}
	for _, p := range []string{"img/x/0", "img/u/2", "img/u/-1", "img/u/a", "img/u/..%2f..%2fetc"} {
		if r, _ := get(t, base+p); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
}

func TestComparePairsByPosition(t *testing.T) {
	a := newApp(t, "")
	dir := t.TempDir()
	orig, up := filepath.Join(dir, "a.cbz"), filepath.Join(dir, "b.cbz")
	writeCBZ(t, orig, map[string][]byte{"a1.jpg": colorJPG(), "a2.jpg": colorJPG()})
	writeCBZ(t, up, map[string][]byte{"b1.jpg": colorJPG(), "b2.jpg": colorJPG(), "b3.jpg": colorJPG()})
	c, err := a.NewComparer(orig, up)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if len(c.pairs) != 2 || c.pairs[1].u.name != "b2.jpg" || len(c.warnings) != 1 {
		t.Fatalf("pairs %+v warnings %v", c.pairs, c.warnings)
	}
}

func TestCompareCacheBoundedByBytes(t *testing.T) {
	a := newApp(t, "")
	dir := t.TempDir()
	orig, up := filepath.Join(dir, "v.cbz"), filepath.Join(dir, "v (2x).cbz")
	pg := colorJPG()
	files := map[string][]byte{"1.jpg": pg, "2.jpg": pg, "3.jpg": pg}
	writeCBZ(t, orig, files)
	writeCBZ(t, up, files)
	c, err := a.NewComparer(orig, up)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.maxCache = 2 * len(pg)
	for i := range 3 {
		if d := c.get(context.Background(), "o", i); d.err != nil {
			t.Fatal(d.err)
		}
	}
	if len(c.cache) != 2 || c.size != 2*len(pg) || c.cache["o0"] != nil {
		t.Fatalf("cache holds %v (%d bytes)", c.order, c.size)
	}
}

func TestPagesNaturalOrder(t *testing.T) {
	var es []entry
	for _, n := range []string{"p10.jpg", "p2.jpg", "p1.jpg", "p02b.jpg", "cover.jpg"} {
		es = append(es, entry{name: n})
	}
	var got []string
	for _, e := range pages(es) {
		got = append(got, e.name)
	}
	if want := "cover.jpg p1.jpg p2.jpg p02b.jpg p10.jpg"; strings.Join(got, " ") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
}
