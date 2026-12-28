// Package core is everything inkscale does: find chapters, upscale their pages
// with realesrgan and write them back as JPEG.
package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/browningluke/inkscale/internal/config"
	"github.com/browningluke/inkscale/internal/ui"
	"github.com/browningluke/inkscale/internal/upscale"
)

// App runs upscales with one config.
type App struct {
	Cfg config.Config
	Up  *upscale.Upscaler
	Out io.Writer // progress lines; io.Discard under --json
}

// Opts are the run's flags.
type Opts struct {
	DryRun         bool // list what would be upscaled; change nothing
	Remove         bool // delete each original after it's upscaled
	FollowSymlinks bool
}

// Result is the outcome for one chapter.
type Result struct {
	Path    string `json:"path"`
	Output  string `json:"output"`
	Pages   int    `json:"pages"`
	Gray    int    `json:"gray"`   // pages stored 1-channel: they had no colour
	Before  int64  `json:"before"` // page bytes in
	After   int64  `json:"after"`  // page bytes out
	Skipped bool   `json:"skipped,omitempty"`
	Removed bool   `json:"removed,omitempty"`
	Err     string `json:"error,omitempty"`
}

// tagRe matches the tag inkscale (and mangatools before it) appends: " (2x) (model)".
var tagRe = regexp.MustCompile(` \(\dx\) \([^()]+\)$`)

// formatRe matches a format tag left by a converter (mangathr's {converted}
// block, or mangatools): the output pages are JPEG, so it no longer applies.
var formatRe = regexp.MustCompile(`(?i) \((jxl|avif|webp)\)$`)

// Output is where path's upscale goes: "<stem> (<scale>x) (<model>)", .cbz for
// archives, in dest or beside path.
func (a *App) Output(path string) string {
	isDir := !isArchive(path)
	stem := filepath.Base(path)
	if !isDir {
		stem = strings.TrimSuffix(stem, filepath.Ext(stem))
	}
	stem = formatRe.ReplaceAllString(stem, "")
	name := fmt.Sprintf("%s (%dx) (%s)", stem, a.Cfg.Scale, a.Cfg.Model)
	if a.Cfg.Format == "jxl" {
		name += " (jxl)" // as mangathr's {converted} block would tag it
	}
	if !isDir {
		name += ".cbz"
	}
	dir := a.Cfg.Dest
	if dir == "" {
		dir = filepath.Dir(path)
	}
	return filepath.Join(dir, name)
}

func upscaled(path string) bool {
	stem := filepath.Base(path)
	if isArchive(stem) {
		stem = strings.TrimSuffix(stem, filepath.Ext(stem))
	}
	return tagRe.MatchString(formatRe.ReplaceAllString(stem, ""))
}

func (a *App) workers() int {
	if a.Cfg.Workers > 0 {
		return a.Cfg.Workers
	}
	return runtime.NumCPU()
}

// Upscale upscales every chapter found under paths, one at a time.
// Chapters that already carry an upscale tag are left out; chapters whose
// output exists are skipped.
func (a *App) Upscale(ctx context.Context, paths []string, o Opts) ([]Result, error) {
	if err := a.Up.Check(a.Cfg.Model, a.Cfg.Scale); err != nil {
		return nil, err
	}
	if _, err := exec.LookPath(a.Cfg.JXL.Command); a.Cfg.Format == "jxl" && err != nil {
		return nil, fmt.Errorf("jxl.command: %q not found (install libjxl, e.g. brew install jpeg-xl)", a.Cfg.JXL.Command)
	}
	if a.Cfg.Dest != "" {
		if err := os.MkdirAll(a.Cfg.Dest, 0o755); err != nil {
			return nil, err
		}
	}
	found, err := findChapters(paths, o.FollowSymlinks)
	if err != nil {
		return nil, err
	}
	var chapters []string
	outputs := map[string]string{} // output → chapter
	for _, p := range found {
		if upscaled(p) {
			continue
		}
		out := a.Output(p)
		if other, ok := outputs[out]; ok {
			return nil, fmt.Errorf("%s and %s would both be upscaled to %s", other, p, out)
		}
		outputs[out] = p
		chapters = append(chapters, p)
	}
	if len(chapters) == 0 {
		return nil, errors.New("no chapters (cbz/zip files or directories of images) to upscale")
	}

	w := a.Out
	var res []Result
	lastDir := ""
	for _, p := range chapters {
		if dir := filepath.Dir(p); dir != lastDir { // chapters are grouped under their folder
			fmt.Fprintln(w, ui.PathLine("", displayDir(dir)+string(filepath.Separator), ""))
			lastDir = dir
		}
		name := filepath.Base(p)
		r := Result{Path: p, Output: a.Output(p)}
		if ctx.Err() != nil {
			r.Err = ctx.Err().Error()
			res = append(res, r)
			continue
		}
		if _, err := os.Lstat(r.Output); err == nil {
			r.Skipped = true
			fmt.Fprintln(w, ui.Line("  - ", name, "  (already upscaled)"))
			res = append(res, r)
			continue
		}
		var err error
		if o.DryRun {
			r.Pages, r.Before, err = count(p)
		} else {
			start := time.Now()
			err = a.chapter(ctx, p, r.Output, &r)
			if err == nil && o.Remove {
				if err = os.RemoveAll(p); err == nil {
					r.Removed = true
				}
			}
			if err == nil {
				okLine(w, name, r, time.Since(start))
			}
		}
		switch {
		case err != nil:
			r.Err = err.Error()
			fmt.Fprintln(w, ui.Line("  ✗ ", name, ""))
			fmt.Fprintf(w, "      %v\n", err)
		case o.DryRun:
			fmt.Fprintln(w, ui.Line(fmt.Sprintf("  would upscale %4d page(s), %8s  ", r.Pages, ui.Bytes(r.Before)), name, ""))
		}
		if err == nil && !o.DryRun {
			fmt.Fprintln(w, ui.Line("    → ", filepath.Base(r.Output), ""))
		}
		res = append(res, r)
	}
	return res, nil
}

// okLine is "  ✓  24 pages   11.6 MB → 31.0 MB    1m02s  name".
func okLine(w io.Writer, name string, r Result, took time.Duration) {
	suffix := fmt.Sprintf("  (%d grey)", r.Gray)
	if r.Removed {
		suffix = fmt.Sprintf("  (%d grey, original removed)", r.Gray)
	}
	fmt.Fprintln(w, ui.Line(fmt.Sprintf("  ✓ %4d pages  %8s → %-8s %6s  ", r.Pages, ui.Bytes(r.Before), ui.Bytes(r.After),
		took.Round(time.Second)), name, suffix))
}

// Summary is the end-of-run line, e.g.
// "Upscaled 3 chapters, 212 pages: 48.1 MB → 131.0 MB in 6m12s; 1 skipped, 1 failed".
func Summary(rs []Result, took time.Duration) string {
	var done, pages, skipped, failed int
	var before, after int64
	for _, r := range rs {
		switch {
		case r.Err != "":
			failed++
		case r.Skipped:
			skipped++
		default:
			done++
			pages += r.Pages
			before += r.Before
			after += r.After
		}
	}
	s := fmt.Sprintf("Upscaled %d chapter(s), %d pages: %s → %s in %s", done, pages, ui.Bytes(before), ui.Bytes(after),
		took.Round(time.Second))
	if skipped > 0 {
		s += fmt.Sprintf("; %d skipped", skipped)
	}
	if failed > 0 {
		s += fmt.Sprintf("; %d failed", failed)
	}
	return s
}

// Failed reports whether any chapter failed.
func Failed(rs []Result) bool {
	for _, r := range rs {
		if r.Err != "" {
			return true
		}
	}
	return false
}

// count is the dry run: pages and their bytes.
func count(path string) (pages int, size int64, err error) {
	entries, release, err := openChapter(path, !isArchive(path))
	if err != nil {
		return 0, 0, err
	}
	defer release()
	for _, e := range entries {
		if isImage(e.name) {
			pages++
			size += e.size
		}
	}
	return pages, size, nil
}

// page is one image of a chapter on its way through the pipeline.
type page struct {
	entry
	id   string // temp file stem: 0001…
	gray bool   // source has no colour: store the output 1-channel
}

// chapter upscales path into out. The output is built at out+".part" and
// renamed into place only when every page made it; the original is never touched.
func (a *App) chapter(ctx context.Context, path, out string, r *Result) (err error) {
	isDir := !isArchive(path)
	entries, release, err := openChapter(path, isDir)
	if err != nil {
		return err
	}
	defer release()

	var pages []*page
	var other []entry
	names := map[string]string{} // output name → source name
	for _, e := range entries {
		if !isImage(e.name) {
			other = append(other, e) // ComicInfo.xml…: copied as-is
			continue
		}
		if !readable[ext(e.name)] {
			if _, ok := a.Cfg.Decoders[ext(e.name)]; !ok {
				return fmt.Errorf("%s: no decoder for %s pages (add one under decoders)", e.name, ext(e.name))
			}
		}
		if prev, ok := names[a.pageName(e.name)]; ok {
			return fmt.Errorf("%s and %s would both become %s", prev, e.name, a.pageName(e.name))
		}
		names[a.pageName(e.name)] = e.name
		pages = append(pages, &page{entry: e, id: fmt.Sprintf("%04d", len(pages)+1)})
		r.Before += e.size
	}
	for _, e := range other {
		if _, ok := names[e.name]; ok {
			return fmt.Errorf("%s would be overwritten by an upscaled page", e.name)
		}
	}
	if len(pages) == 0 {
		return errors.New("no pages")
	}
	r.Pages = len(pages)

	tmp, err := os.MkdirTemp("", "inkscale-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	in, up, enc := filepath.Join(tmp, "in"), filepath.Join(tmp, "up"), filepath.Join(tmp, "enc")
	for _, d := range []string{in, up, enc} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return err
		}
	}

	bar := ui.Progress(3*len(pages), "  "+filepath.Base(path))
	defer bar.Finish()

	// 1. pages → in/0001.<ext>, decoding what realesrgan can't read.
	err = a.each(ctx, pages, func(ctx context.Context, p *page) error {
		defer bar.Add(1)
		b, err := p.read()
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		e := ext(p.name)
		dst := filepath.Join(in, p.id+e)
		if !readable[e] {
			src := filepath.Join(tmp, p.id+e)
			if err := os.WriteFile(src, b, 0o600); err != nil {
				return err
			}
			dst = filepath.Join(in, p.id+".png")
			if err := upscale.Exec(ctx, a.Cfg.Decoders[e], src, dst); err != nil {
				return fmt.Errorf("%s: %w", p.name, err)
			}
			os.Remove(src)
		} else if err := os.WriteFile(dst, b, 0o600); err != nil {
			return err
		}
		p.gray = isGray(dst)
		return nil
	})
	if err != nil {
		return err
	}

	// 2. in/ → up/0001.png. ponytail: progress by polling up/, since realesrgan reports none we can parse.
	stop := make(chan struct{})
	polled := make(chan struct{})
	seen := 0 // read only after polled is closed
	go func() {
		defer close(polled)
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if n := countFiles(up); n > seen {
					bar.Add(n - seen)
					seen = n
				}
			}
		}
	}()
	err = a.Up.Run(ctx, in, up, a.Cfg.Model, a.Cfg.Scale)
	close(stop)
	<-polled
	if err != nil {
		return err
	}
	bar.Add(max(len(pages)-seen, 0)) // the last tick's worth

	for _, p := range pages {
		if p.gray {
			r.Gray++
		}
	}

	// 3. up/0001.png → enc/0001.<format>.
	err = a.each(ctx, pages, func(ctx context.Context, p *page) error {
		defer bar.Add(1)
		err := a.encode(ctx, filepath.Join(up, p.id+".png"), filepath.Join(enc, p.id+"."+a.Cfg.Format), p.gray)
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s: realesrgan wrote no output", p.name)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	// 4. Write the chapter in its original order, then move it into place.
	part := out + ".part"
	wr, err := openWriter(part, isDir)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(part)
		}
	}()
	for _, p := range pages {
		b, err := os.ReadFile(filepath.Join(enc, p.id+"."+a.Cfg.Format))
		if err != nil {
			return errors.Join(err, wr.Close())
		}
		r.After += int64(len(b))
		if err := wr.Add(a.pageName(p.name), b); err != nil {
			return errors.Join(err, wr.Close())
		}
	}
	for _, e := range other {
		b, err := e.read()
		if err == nil {
			err = wr.Add(e.name, b)
		}
		if err != nil {
			return errors.Join(fmt.Errorf("%s: %w", e.name, err), wr.Close())
		}
	}
	if err := wr.Close(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return os.Rename(part, out)
}

// each runs fn on every page, `workers` at a time; the first error stops the rest.
func (a *App) each(ctx context.Context, pages []*page, fn func(context.Context, *page) error) error {
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(a.workers())
	for _, p := range pages {
		g.Go(func() error {
			if err := gctx.Err(); err != nil {
				return err
			}
			return fn(gctx, p)
		})
	}
	return g.Wait()
}

// pageName is a page's name in the output: same folder and stem, the output format's extension.
func (a *App) pageName(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + "." + a.Cfg.Format
}

// encode turns realesrgan's PNG at in into the output page at out: JPEG in
// Go, or JPEG XL with jxl.command. Grey pages are made 1-channel first.
func (a *App) encode(ctx context.Context, in, out string, gray bool) error {
	if a.Cfg.Format == "jxl" {
		if gray { // cjxl keeps an RGB PNG 3-channel; hand it a grey one
			g := strings.TrimSuffix(out, filepath.Ext(out)) + ".gray.png"
			if err := grayPNG(in, g); err != nil {
				return err
			}
			defer os.Remove(g)
			in = g
		}
		return upscale.Exec(ctx, a.Cfg.JXL, in, out)
	}
	img, err := decode(in, gray)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: a.Cfg.Quality}); err != nil {
		return err
	}
	b := buf.Bytes()
	if gray {
		if b, err = lumaOnlyDQT(b); err != nil {
			return err
		}
	}
	return os.WriteFile(out, b, 0o600)
}

// decode reads a PNG, as *image.Gray when gray.
func decode(path string, gray bool) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	if _, ok := img.(*image.Gray); gray && !ok {
		g := image.NewGray(img.Bounds())
		draw.Draw(g, g.Bounds(), img, img.Bounds().Min, draw.Src)
		img = g
	}
	return img, nil
}

func grayPNG(in, out string) error {
	img, err := decode(in, true)
	if err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed} // a temp file: speed over size
	return errors.Join(enc.Encode(f, img), f.Close())
}

func countFiles(dir string) int {
	ents, _ := os.ReadDir(dir)
	return len(ents)
}
