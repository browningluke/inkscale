package core

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"golang.org/x/image/bmp"

	"github.com/browningluke/inkscale/internal/config"
	"github.com/browningluke/inkscale/internal/upscale"
)

// The test binary doubles as a fake realesrgan: -i dir -o dir, each image
// becomes a PNG twice the size. FAKE_MODE=fail exits 1; drop skips one page.
func TestMain(m *testing.M) {
	if os.Getenv("INKSCALE_FAKE") != "" {
		os.Exit(fakeRealesrgan(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeRealesrgan(args []string) int {
	var in, out string
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "-i":
			in = args[i+1]
		case "-o":
			out = args[i+1]
		}
	}
	if slices.Contains(args, "-s") || !slices.Contains(args, "-z") {
		fmt.Fprintln(os.Stderr, "want -z (model scale) and no -s (output resize)")
		return 1
	}
	if os.Getenv("FAKE_MODE") == "fail" {
		fmt.Fprintln(os.Stderr, "vkCreateInstance failed")
		return 1
	}
	ents, _ := os.ReadDir(in)
	for i, e := range ents {
		if os.Getenv("FAKE_MODE") == "drop" && i == 0 {
			continue
		}
		f, err := os.Open(filepath.Join(in, e.Name()))
		if err != nil {
			return 2
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			fmt.Fprintln(os.Stderr, e.Name(), err)
			return 2
		}
		b := img.Bounds()
		big := image.NewRGBA(image.Rect(0, 0, 2*b.Dx(), 2*b.Dy())) // realesrgan writes RGB
		for y := range big.Bounds().Dy() {
			for x := range big.Bounds().Dx() {
				big.Set(x, y, img.At(b.Min.X+x/2, b.Min.Y+y/2))
			}
		}
		o, _ := os.Create(filepath.Join(out, strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))+".png"))
		png.Encode(o, big)
		o.Close()
	}
	return 0
}

func greyPNGBytes() []byte {
	img := image.NewGray(image.Rect(0, 0, 8, 6))
	img.SetGray(1, 1, color.Gray{200})
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func colorJPG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	img.Set(2, 2, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

// greyRGBJPG is a grey page stored as colour, as many scans are.
func greyRGBJPG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Set(3, 3, color.RGBA{40, 40, 40, 255})
	var b bytes.Buffer
	jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

func writeCBZ(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, _ := z.Create(n)
		w.Write(files[n])
	}
	z.Close()
	f.Close()
}

func readCBZ(t *testing.T, path string) (names []string, files map[string][]byte) {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	files = map[string][]byte{}
	for _, f := range z.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		names = append(names, f.Name)
		files[f.Name] = b
	}
	return names, files
}

// newApp is an App using the fake realesrgan with a models dir holding
// realesr-animevideov3 (2x–4x) and realesrgan-x4plus.
func newApp(t *testing.T, mode string) *App {
	t.Helper()
	t.Setenv("INKSCALE_FAKE", "1")
	t.Setenv("FAKE_MODE", mode)
	models := filepath.Join(t.TempDir(), "models")
	os.Mkdir(models, 0o755)
	for _, m := range []string{"realesr-animevideov3-x2", "realesr-animevideov3-x3", "realesr-animevideov3-x4", "realesrgan-x4plus"} {
		os.WriteFile(filepath.Join(models, m+".param"), nil, 0o644)
		os.WriteFile(filepath.Join(models, m+".bin"), nil, 0o644)
	}
	cfg := config.Default()
	cfg.RealESRGAN.Command = os.Args[0]
	cfg.RealESRGAN.Models = models
	cfg.Workers = 2
	cfg.Format = "jpg" // tests run without cjxl; TestUpscaleJXL fakes it
	cfg.Decoders[".jxl"] = config.Tool{Command: "sh", Args: []string{"-c", `cp "$1" "$2"`, "sh", "{in}", "{out}"}}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	up, err := upscale.New(cfg.RealESRGAN)
	if err != nil {
		t.Fatal(err)
	}
	return &App{Cfg: cfg, Up: up, Out: io.Discard}
}

func TestUpscale(t *testing.T) {
	a := newApp(t, "")
	dir, _ := filepath.EvalSymlinks(t.TempDir()) // outputs use real paths
	src := filepath.Join(dir, "Vol 1 (jxl).cbz")
	files := map[string][]byte{"ComicInfo.xml": []byte("<ComicInfo/>"), "01.jpg": colorJPG(), "02.png": greyPNGBytes(), "03.jxl": greyPNGBytes(), "04.jpg": greyRGBJPG()}
	writeCBZ(t, src, files)
	orig, _ := os.ReadFile(src)

	res, err := a.Upscale(context.Background(), []string{dir}, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Err != "" || res[0].Pages != 4 || res[0].Gray != 3 {
		t.Fatalf("results = %+v", res)
	}
	want := filepath.Join(dir, "Vol 1 (2x) (realesr-animevideov3).cbz") // format tag dropped
	if res[0].Output != want {
		t.Fatalf("output = %s, want %s", res[0].Output, want)
	}
	names, got := readCBZ(t, want)
	if strings.Join(names, ",") != "01.jpg,02.jpg,03.jpg,04.jpg,ComicInfo.xml" {
		t.Fatalf("entries = %v", names)
	}
	for _, n := range []string{"01.jpg", "02.jpg", "03.jpg", "04.jpg"} {
		c, _, err := image.DecodeConfig(bytes.NewReader(got[n]))
		if err != nil || c.Width != 16 || c.Height != 12 {
			t.Errorf("%s: %+v %v, want 16×12", n, c, err)
		}
		if gray := c.ColorModel == color.GrayModel; gray != (n != "01.jpg") {
			t.Errorf("%s: greyscale = %v", n, gray)
		}
	}
	if string(got["ComicInfo.xml"]) != "<ComicInfo/>" {
		t.Error("ComicInfo.xml changed")
	}
	if b, _ := os.ReadFile(src); !bytes.Equal(b, orig) {
		t.Error("original changed")
	}

	// A re-run skips it: the output exists, and the output itself is tagged.
	res, err = a.Upscale(context.Background(), []string{dir}, Opts{})
	if err != nil || len(res) != 1 || !res[0].Skipped {
		t.Fatalf("re-run = %+v, %v", res, err)
	}
}

func TestUpscaleDir(t *testing.T) {
	a := newApp(t, "")
	dir := filepath.Join(t.TempDir(), "Chapter 1")
	os.Mkdir(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "01.png"), greyPNGBytes(), 0o644)
	res, err := a.Upscale(context.Background(), []string{dir}, Opts{})
	if err != nil || res[0].Err != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir+" (2x) (realesr-animevideov3)", "01.jpg")); err != nil {
		t.Fatal(err)
	}
}

func TestUpscaleFails(t *testing.T) {
	for _, c := range []struct {
		mode  string
		files map[string][]byte
		want  string
	}{
		{"fail", map[string][]byte{"01.jpg": colorJPG()}, "vkCreateInstance failed"},
		{"drop", map[string][]byte{"01.jpg": colorJPG(), "02.jpg": colorJPG()}, "01.jpg: realesrgan wrote no output"},
		{"", map[string][]byte{"01.heic": colorJPG()}, "no decoder for .heic"},
		{"", map[string][]byte{"01.jpg": colorJPG(), "01.png": greyPNGBytes()}, "would both become 01.jpg"},
	} {
		t.Run(c.want, func(t *testing.T) {
			a := newApp(t, c.mode)
			dir := t.TempDir()
			src := filepath.Join(dir, "c.cbz")
			writeCBZ(t, src, c.files)
			res, err := a.Upscale(context.Background(), []string{src}, Opts{Remove: true})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(res[0].Err, c.want) {
				t.Fatalf("error = %q, want %q", res[0].Err, c.want)
			}
			ents, _ := os.ReadDir(dir)
			if len(ents) != 1 || ents[0].Name() != "c.cbz" { // no output, no .part, original kept despite --rm
				t.Fatalf("dir holds %v", ents)
			}
		})
	}
}

func TestRemove(t *testing.T) {
	a := newApp(t, "")
	dir := t.TempDir()
	src := filepath.Join(dir, "c.zip")
	writeCBZ(t, src, map[string][]byte{"01.jpg": colorJPG()})
	res, err := a.Upscale(context.Background(), []string{src}, Opts{Remove: true})
	if err != nil || !res[0].Removed {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Error("original still there")
	}
	if _, err := os.Stat(filepath.Join(dir, "c (2x) (realesr-animevideov3).cbz")); err != nil {
		t.Error(err)
	}
}

// Two chapters with one output: the second fails, the run goes on.
func TestClash(t *testing.T) {
	a := newApp(t, "")
	dir := t.TempDir()
	writeCBZ(t, filepath.Join(dir, "v (jxl).cbz"), map[string][]byte{"01.jpg": colorJPG()})
	writeCBZ(t, filepath.Join(dir, "v.cbz"), map[string][]byte{"01.jpg": colorJPG()})
	res, err := a.Upscale(context.Background(), []string{dir}, Opts{Remove: true})
	if err != nil || len(res) != 2 || res[0].Err != "" || !strings.Contains(res[1].Err, "same output") {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "v.cbz")); err != nil {
		t.Error("original of the failed chapter removed")
	}
}

// --dest keeps the folders under each root, so same-named volumes don't clash.
// A dry run creates nothing.
func TestDestStructure(t *testing.T) {
	a := newApp(t, "")
	lib, dest := t.TempDir(), filepath.Join(t.TempDir(), "out")
	a.Cfg.Dest = dest
	for _, s := range []string{"A", "B"} {
		os.Mkdir(filepath.Join(lib, s), 0o755)
		writeCBZ(t, filepath.Join(lib, s, "Vol 01.cbz"), map[string][]byte{"01.jpg": colorJPG()})
	}
	if _, err := a.Upscale(context.Background(), []string{lib}, Opts{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("dry run made dest: %v", err)
	}
	res, err := a.Upscale(context.Background(), []string{lib, filepath.Join(lib, "A", "Vol 01.cbz")}, Opts{})
	if err != nil || len(res) != 2 || res[0].Err != "" || res[1].Err != "" {
		t.Fatalf("%+v %v", res, err)
	}
	for _, s := range []string{"A", "B"} {
		if _, err := os.Stat(filepath.Join(dest, s, "Vol 01 (2x) (realesr-animevideov3).cbz")); err != nil {
			t.Error(err)
		}
	}
	// A chapter named itself goes straight into dest.
	if got := a.Output(filepath.Join(lib, "A", "Vol 01.cbz")); got != filepath.Join(dest, "Vol 01 (2x) (realesr-animevideov3).cbz") {
		t.Errorf("Output = %s", got)
	}
}

// --rm on a folder chapter: subfolders are copied too, so nothing is lost.
// macOS junk is neither a page nor copied.
func TestRemoveDirSubfolders(t *testing.T) {
	a := newApp(t, "")
	dir := filepath.Join(t.TempDir(), "Chapter 1")
	os.MkdirAll(filepath.Join(dir, "extra"), 0o755)
	os.MkdirAll(filepath.Join(dir, "__MACOSX"), 0o755)
	os.WriteFile(filepath.Join(dir, "01.png"), greyPNGBytes(), 0o644)
	os.WriteFile(filepath.Join(dir, "._01.png"), []byte("resource fork"), 0o644)
	os.WriteFile(filepath.Join(dir, ".DS_Store"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "__MACOSX", "._01.png"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "extra", "notes.txt"), []byte("keep me"), 0o644)
	res, err := a.Upscale(context.Background(), []string{dir}, Opts{Remove: true})
	if err != nil || res[0].Err != "" || !res[0].Removed || res[0].Pages != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	var got []string
	out := dir + " (2x) (realesr-animevideov3)"
	filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			rel, _ := filepath.Rel(out, p)
			got = append(got, filepath.ToSlash(rel))
		}
		return nil
	})
	if strings.Join(got, ",") != "01.jpg,extra/notes.txt" {
		t.Fatalf("output holds %v", got)
	}
}

func TestJunkInArchive(t *testing.T) {
	a := newApp(t, "")
	src := filepath.Join(t.TempDir(), "c.cbz")
	writeCBZ(t, src, map[string][]byte{"01.jpg": colorJPG(), "__MACOSX/._01.jpg": []byte("x"), "._02.jpg": []byte("x"), "Thumbs.db": []byte("x")})
	res, err := a.Upscale(context.Background(), []string{src}, Opts{})
	if err != nil || res[0].Err != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if names, _ := readCBZ(t, res[0].Output); strings.Join(names, ",") != "01.jpg" {
		t.Fatalf("entries = %v", names)
	}
}

// With -L, a symlinked chapter is upscaled beside the link, and --rm removes the link, not its target.
func TestFollowSymlinkKeepsLink(t *testing.T) {
	a := newApp(t, "")
	real, lib := t.TempDir(), t.TempDir()
	target := filepath.Join(real, "v.cbz")
	writeCBZ(t, target, map[string][]byte{"01.jpg": colorJPG()})
	os.Symlink(target, filepath.Join(lib, "v.cbz"))
	res, err := a.Upscale(context.Background(), []string{lib}, Opts{FollowSymlinks: true, Remove: true})
	if err != nil || len(res) != 1 || res[0].Err != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if want := filepath.Join(lib, "v (2x) (realesr-animevideov3).cbz"); res[0].Output != want {
		t.Fatalf("output = %s, want %s", res[0].Output, want)
	}
	if _, err := os.Stat(target); err != nil {
		t.Error("link target removed")
	}
	if _, err := os.Lstat(filepath.Join(lib, "v.cbz")); !os.IsNotExist(err) {
		t.Error("link kept")
	}
}

// GIF and BMP pages are decoded in Go; a dry run reports pages that have no decoder.
func TestGoDecodersAndDryRun(t *testing.T) {
	a := newApp(t, "")
	img := image.NewPaletted(image.Rect(0, 0, 8, 6), color.Palette{color.Black, color.White})
	var g, b bytes.Buffer
	gif.Encode(&g, img, nil)
	bmp.Encode(&b, img)
	dir := t.TempDir()
	writeCBZ(t, filepath.Join(dir, "ok.cbz"), map[string][]byte{"01.gif": g.Bytes(), "02.bmp": b.Bytes()})
	writeCBZ(t, filepath.Join(dir, "no.cbz"), map[string][]byte{"01.heic": colorJPG()})
	res, err := a.Upscale(context.Background(), []string{dir}, Opts{DryRun: true})
	if err != nil || len(res) != 2 || !strings.Contains(res[0].Err, "no decoder for .heic") || res[1].Err != "" || res[1].Pages != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = a.Upscale(context.Background(), []string{filepath.Join(dir, "ok.cbz")}, Opts{})
	if err != nil || res[0].Err != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if names, _ := readCBZ(t, res[0].Output); strings.Join(names, ",") != "01.jpg,02.jpg" {
		t.Fatalf("entries = %v", names)
	}
}

func TestModelCheck(t *testing.T) {
	a := newApp(t, "")
	for _, c := range []struct {
		model string
		scale int
		want  string // "" = ok
	}{
		{"realesr-animevideov3", 2, ""},
		{"realesr-animevideov3", 3, ""},
		{"realesrgan-x4plus", 4, ""},
		{"realesrgan-x4plus", 2, "supports 4x, not 2x"},
		{"nope", 2, "available: realesr-animevideov3 (2x,3x,4x), realesrgan-x4plus (4x)"},
	} {
		err := a.Up.Check(c.model, c.scale)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("Check(%s, %d) = %v, want %q", c.model, c.scale, err, c.want)
		}
	}
}

func TestUpscaled(t *testing.T) {
	for name, want := range map[string]bool{
		"Vol 1.cbz":                                   false,
		"Vol 1 (jxl).cbz":                             false,
		"Vol 1 (2x) (realesr-animevideov3).cbz":       true,
		"Vol 1 (2x) (realesr-animevideov3) (jxl).cbz": true, // converted afterwards
		"Chapter 1 (4x) (realesrgan-x4plus)":          true,
		"Chapter 1 (Official)":                        false,
	} {
		if got := upscaled(name); got != want {
			t.Errorf("upscaled(%q) = %v", name, got)
		}
	}
}

// format: jxl hands each page to jxl.command (faked: copy the PNG), grey pages as grey PNGs.
func TestUpscaleJXL(t *testing.T) {
	a := newApp(t, "")
	a.Cfg.Format = "jxl"
	a.Cfg.JXL = config.Tool{Command: "sh", Args: []string{"-c", `cp "$1" "$2"`, "sh", "{in}", "{out}"}}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	src := filepath.Join(dir, "Vol 2 (jxl).cbz")
	writeCBZ(t, src, map[string][]byte{"01.jpg": colorJPG(), "02.jpg": greyRGBJPG()})
	res, err := a.Upscale(context.Background(), []string{src}, Opts{})
	if err != nil || res[0].Err != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if want := filepath.Join(dir, "Vol 2 (2x) (realesr-animevideov3) (jxl).cbz"); res[0].Output != want {
		t.Fatalf("output = %s, want %s", res[0].Output, want)
	}
	names, got := readCBZ(t, res[0].Output)
	if strings.Join(names, ",") != "01.jxl,02.jxl" {
		t.Fatalf("entries = %v", names)
	}
	for n, gray := range map[string]bool{"01.jxl": false, "02.jxl": true} {
		c, _, err := image.DecodeConfig(bytes.NewReader(got[n])) // the fake "JXL" is the encoder's PNG input
		if err != nil || (c.ColorModel == color.GrayModel) != gray || c.Width != 16 {
			t.Errorf("%s: %+v %v, want grey=%v at 16px", n, c, err, gray)
		}
	}
	// A re-run skips the original and leaves the tagged output out.
	res, err = a.Upscale(context.Background(), []string{dir}, Opts{})
	if err != nil || len(res) != 1 || !res[0].Skipped {
		t.Fatalf("re-run = %+v, %v", res, err)
	}
}

// A page realesrgan skipped is named as such, not as the encoder's failure.
func TestUpscaleJXLMissingOutput(t *testing.T) {
	a := newApp(t, "drop")
	a.Cfg.Format = "jxl"
	a.Cfg.JXL = config.Tool{Command: "sh", Args: []string{"-c", `cp "$1" "$2"`, "sh", "{in}", "{out}"}}
	src := filepath.Join(t.TempDir(), "c.cbz")
	writeCBZ(t, src, map[string][]byte{"01.jpg": colorJPG(), "02.jpg": colorJPG()})
	res, err := a.Upscale(context.Background(), []string{src}, Opts{})
	if err != nil || !strings.Contains(res[0].Err, "01.jpg: realesrgan wrote no output") {
		t.Fatalf("%+v %v", res, err)
	}
}

// upscayl-bin refuses a models folder whose path lacks "models"; inkscale says so up front.
func TestModelsDirName(t *testing.T) {
	cfg := config.Default().RealESRGAN
	cfg.Command, cfg.Models = os.Args[0], t.TempDir()
	if _, err := upscale.New(cfg); err == nil || !strings.Contains(err.Error(), `must contain "models"`) {
		t.Fatalf("err = %v", err)
	}
}

// A folder whose subfolders hold images is a series: its own images are left
// alone, even by --rm.
func TestSeriesOfFolders(t *testing.T) {
	a := newApp(t, "")
	series := filepath.Join(t.TempDir(), "Series")
	os.MkdirAll(filepath.Join(series, "Vol 01"), 0o755)
	os.WriteFile(filepath.Join(series, "cover.png"), greyPNGBytes(), 0o644)
	os.WriteFile(filepath.Join(series, "Vol 01", "01.png"), greyPNGBytes(), 0o644)
	res, err := a.Upscale(context.Background(), []string{series}, Opts{Remove: true})
	if err != nil || len(res) != 1 || res[0].Path != filepath.Join(series, "Vol 01") || !res[0].Removed {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(series, "cover.png")); err != nil {
		t.Error(err)
	}
}

// dest is made before the upscale, so a bad one fails first; a failed chapter leaves no empty folders.
func TestDestFailsEarly(t *testing.T) {
	a := newApp(t, "fail")
	lib, tmp := t.TempDir(), t.TempDir()
	os.Mkdir(filepath.Join(lib, "A"), 0o755)
	writeCBZ(t, filepath.Join(lib, "A", "v.cbz"), map[string][]byte{"01.jpg": colorJPG()})
	a.Cfg.Dest = filepath.Join(tmp, "file")
	os.WriteFile(a.Cfg.Dest, nil, 0o644)
	res, err := a.Upscale(context.Background(), []string{lib}, Opts{})
	if err != nil || !strings.Contains(res[0].Err, "not a directory") {
		t.Fatalf("%+v %v", res, err)
	}
	a.Cfg.Dest = filepath.Join(tmp, "out")
	res, err = a.Upscale(context.Background(), []string{lib}, Opts{})
	if err != nil || !strings.Contains(res[0].Err, "vkCreateInstance") {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(a.Cfg.Dest); !os.IsNotExist(err) {
		t.Errorf("dest left behind: %v", err)
	}
}

// A series folder with a cover beside its volumes is searched, not upscaled as
// one chapter; "." works as a path.
func TestFindSeriesFolder(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(dir, "cover.jpg"), colorJPG(), 0o644)
	writeCBZ(t, filepath.Join(dir, "Vol 1.cbz"), map[string][]byte{"01.jpg": colorJPG()})
	ch := filepath.Join(dir, "Chapter 2")
	os.Mkdir(ch, 0o755)
	os.WriteFile(filepath.Join(ch, "01.png"), greyPNGBytes(), 0o644)
	t.Chdir(dir)
	got, err := findChapters([]string{"."}, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "Chapter 2"), filepath.Join(dir, "Vol 1.cbz")}
	var paths []string
	for _, c := range got {
		paths = append(paths, c.path)
	}
	if strings.Join(paths, "|") != strings.Join(want, "|") {
		t.Fatalf("found %v, want %v", got, want)
	}
}
