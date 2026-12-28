package core

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
	".bmp": true, ".avif": true, ".jxl": true, ".heic": true, ".tif": true, ".tiff": true}

// readable is what realesrgan opens itself; other pages need a decoder.
var readable = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

func ext(name string) string   { return strings.ToLower(filepath.Ext(name)) }
func isImage(name string) bool { return imageExts[ext(name)] }

// isArchive reports whether a file is a chapter archive (.cbz or .zip).
func isArchive(name string) bool { e := ext(name); return e == ".cbz" || e == ".zip" }

// findChapters returns the archives and chapter directories (directories with
// images directly inside) under paths. Each path is resolved first. Symlinks
// met while walking are skipped, or with follow, resolved: folders are walked
// once each (so cycles end) and chapters are returned by their real path, once.
func findChapters(paths []string, follow bool) ([]string, error) {
	var out []string
	walked, found := map[string]bool{}, map[string]bool{} // real paths
	var walk func(root string) error
	walk = func(root string) error {
		abs, err := filepath.Abs(root) // "." would otherwise name its output ". (2x) …"
		if err != nil {
			return err
		}
		real, err := filepath.EvalSymlinks(abs)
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
			if strings.HasSuffix(d.Name(), ".part") {
				return skip(d)
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if !follow {
					return nil
				}
				if err := walk(p); err != nil && !errors.Is(err, fs.ErrNotExist) { // dangling links are ignored
					return err
				}
				return nil
			}
			add := func() {
				if !found[p] {
					found[p] = true
					out = append(out, p)
				}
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
	for _, root := range paths {
		if err := walk(root); err != nil {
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
// directly inside and no archives. A folder holding archives is a series or
// library folder, even with a cover.jpg beside its volumes.
func isChapterDir(dir string) bool {
	ents, _ := os.ReadDir(dir)
	images := false
	for _, e := range ents {
		switch {
		case e.IsDir():
		case isArchive(e.Name()):
			return false
		case isImage(e.Name()):
			images = true
		}
	}
	return images
}

// displayDir shows dir relative to the working directory when it's inside it.
func displayDir(dir string) string {
	wd, err := os.Getwd()
	if err != nil {
		return dir
	}
	if wd, err = filepath.EvalSymlinks(wd); err != nil { // chapter paths are resolved too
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

// openChapter lists a chapter's files without reading them. release frees the
// archive; it's safe to call more than once.
func openChapter(path string, isDir bool) (entries []entry, release func() error, err error) {
	if isDir {
		ents, err := os.ReadDir(path)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range ents {
			info, err := e.Info()
			if err != nil {
				return nil, nil, err
			}
			if info.IsDir() {
				continue
			}
			p := filepath.Join(path, e.Name())
			entries = append(entries, entry{e.Name(), info.Size(), func() ([]byte, error) { return os.ReadFile(p) }})
		}
		return entries, func() error { return nil }, nil
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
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
	return entries, sync.OnceValue(z.Close), nil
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
