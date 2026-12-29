// Package core is everything inkscale does: find chapters, upscale their pages
// with realesrgan and write them back as JPEG XL or JPEG.
package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif" // pages Go decodes for realesrgan; see goDecodes
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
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
// block, or mangatools): the output pages are re-encoded, so it no longer applies.
var formatRe = regexp.MustCompile(`(?i) \((jxl|avif|webp)\)$`)

// Output is where path's upscale goes: "<stem> (<scale>x) (<model>)", .cbz for
// archives, in dest or beside path.
func (a *App) Output(path string) string { return a.output(path, ".") }

// output is Output for a chapter found in folder rel under its root: dest
// keeps that structure, so same-named volumes of two series don't clash.
func (a *App) output(path, rel string) string {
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
	if a.Cfg.Dest == "" {
		return filepath.Join(filepath.Dir(path), name)
	}
	return filepath.Join(a.Cfg.Dest, rel, name)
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
	all, err := findChapters(paths, o.FollowSymlinks)
	if err != nil {
		return nil, err
	}
	var chapters []found
	for _, c := range all {
		if !upscaled(c.path) {
			chapters = append(chapters, c)
		}
	}
	if len(chapters) == 0 {
		return nil, errors.New("no chapters (cbz/zip files or directories of images) to upscale")
	}

	w := a.Out
	var res []Result
	lastDir := ""
	outputs := map[string]string{} // output → chapter
	for _, c := range chapters {
		p := c.path
		if dir := filepath.Dir(p); dir != lastDir { // chapters are grouped under their folder
			fmt.Fprintln(w, ui.PathLine("", displayDir(dir)+string(filepath.Separator), ""))
			lastDir = dir
		}
		name := filepath.Base(p)
		r := Result{Path: p, Output: a.output(p, c.rel)}
		if ctx.Err() != nil {
			r.Err = ctx.Err().Error()
			res = append(res, r)
			continue
		}
		var err error
		if other, ok := outputs[r.Output]; ok {
			err = fmt.Errorf("%s is upscaled to the same output, %s", other, r.Output)
		}
		outputs[r.Output] = p
		if _, lerr := os.Lstat(r.Output); err == nil && lerr == nil {
			r.Skipped = true
			fmt.Fprintln(w, ui.Line("  - ", name, "  (already upscaled)"))
			res = append(res, r)
			continue
		}
		switch {
		case err != nil:
		case o.DryRun:
			r.Pages, r.Before, err = a.count(p)
		default:
			start := time.Now()
			err = a.chapter(ctx, p, r.Output, &r)
			if err == nil && o.Remove {
				if err = os.RemoveAll(p); err != nil { // a re-run skips it: say where the upscale is
					err = fmt.Errorf("upscaled to %s, but removing the original failed: %w", r.Output, err)
				} else {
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

// count is the dry run: pages and their bytes, or the error the upscale would stop on before realesrgan.
func (a *App) count(path string) (pages int, size int64, err error) {
	entries, release, err := openChapter(path, !isArchive(path))
	if err != nil {
		return 0, 0, err
	}
	defer release()
	ps, _, err := a.split(entries)
	for _, p := range ps {
		size += p.size
	}
	return len(ps), size, err
}

// split sorts a chapter's entries into pages and other files (ComicInfo.xml…,
// copied as-is). It fails on what would stop the upscale: a page format with no
// decoder, two pages with one output name, or no pages at all.
func (a *App) split(entries []entry) (pages []*page, other []entry, err error) {
	names := map[string]string{} // output name → source name
	for _, e := range entries {
		if !isImage(e.name) {
			other = append(other, e)
			continue
		}
		x := ext(e.name)
		if _, ok := a.Cfg.Decoders[x]; !ok && !readable[x] && !goDecodes[x] {
			return nil, nil, fmt.Errorf("%s: no decoder for %s pages (add one under decoders)", e.name, x)
		}
		n := a.pageName(e.name)
		if prev, ok := names[n]; ok {
			return nil, nil, fmt.Errorf("%s and %s would both become %s", prev, e.name, n)
		}
		names[n] = e.name
		pages = append(pages, &page{entry: e, id: fmt.Sprintf("%04d", len(pages)+1)})
	}
	if len(pages) == 0 {
		return nil, nil, errors.New("no pages")
	}
	return pages, other, nil
}

// goDecodes are page formats decoded in Go when no decoder is configured.
var goDecodes = map[string]bool{".gif": true, ".bmp": true, ".tif": true, ".tiff": true}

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

	pages, other, err := a.split(entries)
	if err != nil {
		return err
	}
	for _, p := range pages {
		r.Before += p.size
	}
	r.Pages = len(pages)
	// Before the upscale, so a wrong or read-only dest fails at once, not after the GPU work.
	undo, err := mkdirs(filepath.Dir(out))
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			undo()
		}
	}()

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
		dec, hasDec := a.Cfg.Decoders[e]
		switch {
		case readable[e]:
			err = os.WriteFile(dst, b, 0o600)
		case hasDec:
			src := filepath.Join(tmp, p.id+e)
			if err := os.WriteFile(src, b, 0o600); err != nil {
				return err
			}
			dst = filepath.Join(in, p.id+".png")
			err = upscale.Exec(ctx, dec, src, dst)
			os.Remove(src)
		default: // GIF, BMP, TIFF
			dst = filepath.Join(in, p.id+".png")
			var img image.Image
			if img, _, err = image.Decode(bytes.NewReader(b)); err == nil {
				err = writePNG(img, dst)
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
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
	os.RemoveAll(in)                 // tmp is often tmpfs: free each copy once it's used

	for _, p := range pages {
		if p.gray {
			r.Gray++
		}
	}

	// 3. up/0001.png → enc/0001.<format>.
	err = a.each(ctx, pages, func(ctx context.Context, p *page) error {
		defer bar.Add(1)
		src := filepath.Join(up, p.id+".png")
		if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) { // checked here: cjxl would only say "exit status 1"
			return fmt.Errorf("%s: realesrgan wrote no output", p.name)
		} else if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		if err := a.encode(ctx, src, filepath.Join(enc, p.id+"."+a.Cfg.Format), p.gray); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		return os.Remove(src)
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

// mkdirs makes dir; undo removes the folders it made, if they're still empty.
func mkdirs(dir string) (undo func(), err error) {
	var made []string // deepest first
	for d := dir; d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			break
		}
		made = append(made, d)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return func() {
		for _, d := range made {
			os.Remove(d)
		}
	}, nil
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
	return writePNG(img, out)
}

func writePNG(img image.Image, out string) error {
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
