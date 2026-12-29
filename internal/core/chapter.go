package core

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
	".bmp": true, ".avif": true, ".jxl": true, ".heic": true, ".tif": true, ".tiff": true}

// readable is what realesrgan opens itself; other pages need a decoder.
var readable = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

func ext(name string) string   { return strings.ToLower(filepath.Ext(name)) }
func isImage(name string) bool { return imageExts[ext(name)] }

// junk is OS clutter, not part of a chapter: macOS resource forks (._*,
// __MACOSX/) and folder metadata. It's never a page and never copied.
func junk(name string) bool {
	n := filepath.ToSlash(name)
	base := path.Base(n)
	return strings.HasPrefix(base, "._") || base == ".DS_Store" || base == "Thumbs.db" || strings.Contains("/"+n+"/", "/__MACOSX/")
}

// isArchive reports whether a file is a chapter archive (.cbz or .zip).
func isArchive(name string) bool { e := ext(name); return e == ".cbz" || e == ".zip" }

// found is one chapter from findChapters.
type found struct {
	path string // as named or walked: a symlink stays a link, so outputs and --rm use it, not its target
	rel  string // path's folder relative to the root it was found under; "." for the root itself
}

// findChapters returns the archives and chapter directories (directories with
// images directly inside) under roots. Symlinks met while walking are skipped,
// or with follow, walked: each real folder once (so cycles end), and each real
// chapter is returned once, by the first path that reached it.
func findChapters(roots []string, follow bool) ([]found, error) {
	var out []found
	walked, seen := map[string]bool{}, map[string]bool{} // real paths
	var walk func(root, path string) error
	walk = func(root, path string) error {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		if walked[real] {
			return nil
		}
		walked[real] = true
		return filepath.WalkDir(real, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			lp := filepath.Join(path, strings.TrimPrefix(p, real)) // p as reached through path
			if strings.HasSuffix(d.Name(), ".part") || (p != real && junk(d.Name())) {
				return skip(d)
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if !follow {
					return nil
				}
				if err := walk(root, lp); err != nil && !errors.Is(err, fs.ErrNotExist) { // dangling links are ignored
					return err
				}
				return nil
			}
			add := func() {
				if seen[p] {
					return
				}
				seen[p] = true
				rel, err := filepath.Rel(root, filepath.Dir(lp))
				if lp == root || err != nil {
					rel = "."
				}
				out = append(out, found{lp, rel})
			}
			if !d.IsDir() {
				if isArchive(p) {
					add()
				}
				return nil
			}
			if isChapterDir(p) {
				add()
				return fs.SkipDir
			}
			return nil
		})
	}
	for _, root := range roots {
		abs, err := filepath.Abs(root) // "." would otherwise name its output ". (2x) …"
		if err != nil {
			return nil, err
		}
		if err := walk(abs, abs); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func skip(d fs.DirEntry) error {
	if d.IsDir() {
		return fs.SkipDir
	}
	return nil
}

// isChapterDir reports whether dir is a chapter of loose images: it has images
// directly inside, and neither it nor its subfolders hold archives or (for
// subfolders) images directly. Such a folder is a series or library folder, even
// with a cover.jpg beside its volumes; its loose files are left alone.
// ponytail: so Ch 01/extras/credits.png makes extras/ the chapter and Ch 01's own pages
// are skipped; nothing is lost, but a deeper rule would need page counts.
func isChapterDir(dir string) bool {
	images, archives := direct(dir)
	if !images || archives {
		return false
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.IsDir() && !junk(e.Name()) {
			if i, a := direct(filepath.Join(dir, e.Name())); i || a {
				return false
			}
		}
	}
	return true
}

// direct reports whether dir has images, and archives, directly inside.
func direct(dir string) (images, archives bool) {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		switch n := e.Name(); {
		case e.IsDir(), junk(n):
		case isArchive(n):
			archives = true
		case isImage(n):
			images = true
		}
	}
	return images, archives
}

// displayDir shows dir relative to the working directory when it's inside it.
func displayDir(dir string) string {
	wd, err := os.Getwd()
	if err != nil {
		return dir
	}
	if rel, err := filepath.Rel(wd, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return rel
	}
	return dir
}

// entry is one file of a chapter. Its bytes are read only when needed, so a
// volume is never held in memory whole.
type entry struct {
	name string
	size int64
	read func() ([]byte, error)
}

// openChapter lists a chapter's files without reading them, subfolders
// included (so --rm loses nothing), junk left out. release frees the archive.
func openChapter(dir string, isDir bool) (entries []entry, release func() error, err error) {
	if isDir {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p != dir && junk(d.Name()) {
				return skip(d)
			}
			if d.IsDir() {
				return nil
			}
			info, err := os.Stat(p) // through symlinks
			if err != nil {
				return err
			}
			if info.IsDir() { // ponytail: a linked folder inside a chapter is left out; --rm removes only the link
				return nil
			}
			name, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			entries = append(entries, entry{filepath.ToSlash(name), info.Size(), func() ([]byte, error) { return os.ReadFile(p) }})
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		return entries, func() error { return nil }, nil
	}
	z, err := zip.OpenReader(dir)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range z.File {
		if f.FileInfo().IsDir() || junk(f.Name) {
			continue
		}
		entries = append(entries, entry{f.Name, int64(f.UncompressedSize64), func() ([]byte, error) {
			rc, err := f.Open() // zip entries can be opened concurrently
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}})
	}
	return entries, z.Close, nil
}

// writer is a chapter being written: a cbz or a directory.
type writer interface {
	Add(name string, b []byte) error
	Close() error
}

// openWriter starts a chapter at path, replacing any stale one.
func openWriter(path string, dir bool) (writer, error) {
	os.RemoveAll(path) // stale from an interrupted run
	if dir {
		return dirWriter(path), os.MkdirAll(path, 0o755)
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &zipWriter{f: f, z: zip.NewWriter(f)}, nil
}

type dirWriter string

func (d dirWriter) Add(name string, b []byte) error {
	if !filepath.IsLocal(filepath.FromSlash(name)) { // "../x" in a hostile archive
		return errors.New("unsafe entry name " + name)
	}
	p := filepath.Join(string(d), filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}
func (dirWriter) Close() error { return nil }

type zipWriter struct {
	f *os.File
	z *zip.Writer
}

func (z *zipWriter) Add(name string, b []byte) error {
	// Images are already compressed; Store avoids wasting CPU.
	w, err := z.z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now()})
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func (z *zipWriter) Close() error {
	return errors.Join(z.z.Close(), z.f.Close())
}
