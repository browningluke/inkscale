package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		p := filepath.Join(dir, "config.yml")
		os.WriteFile(p, []byte(s), 0o644)
		return p
	}

	// Missing: defaults, unless the file was named.
	load := func(path string, required bool) (Config, error) {
		c, err := Load(path, required)
		if err != nil {
			return c, err
		}
		return c, c.Validate()
	}
	c, err := load(filepath.Join(dir, "none.yml"), false)
	if err != nil || c.Scale != 2 || c.Quality != 80 || c.Format != "jxl" || c.JXL.Args[1] != "1.5" || c.Decoders[".jxl"].Command != "djxl" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	if _, err := Load(filepath.Join(dir, "none.yml"), true); err == nil {
		t.Error("a named missing file should fail")
	}

	// Values apply; decoders merge with the defaults.
	c, err = load(write("scale: 4\nrealesrgan:\n  command: ~/x/realesrgan\n  tile: 200\njxl: {command: ~/x/cjxl, args: ['{in}', '{out}']}\ndecoders:\n  .HEIC: {command: ~/x/heif-dec, args: ['{in}', '{out}']}\n"), true)
	h, _ := os.UserHomeDir()
	if err != nil || c.Scale != 4 || c.RealESRGAN.Tile != 200 || c.RealESRGAN.Command != filepath.Join(h, "x/realesrgan") || c.JXL.Command != filepath.Join(h, "x/cjxl") || c.Decoders[".heic"].Command != filepath.Join(h, "x/heif-dec") || c.Decoders[".jxl"].Command != "djxl" {
		t.Fatalf("got %+v %v", c, err)
	}

	for in, want := range map[string]string{
		"scael: 4\n":                             "field scael not found",
		"quality: 0\n":                           "quality 0",
		"scale: 5\n":                             "scale 5",
		"format: png\n":                          "format \"png\"",
		"jxl: {command: cjxl, args: ['{in}']}\n": "jxl needs a command",
		"decoders:\n  .jxl: {command: djxl, args: ['{in}']}\n":         "must contain {in} and {out}",
		"decoders:\n  jxl: {command: djxl, args: ['{in}', '{out}']}\n": "must start with '.'",
	} {
		if _, err := load(write(in), true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", in, err, want)
		}
	}
}

// Flags are applied before validation, so a flag can fix a bad config value.
func TestValidateAfterFlags(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yml")
	os.WriteFile(p, []byte("format: png\n"), 0o644)
	c, err := Load(p, true)
	if err != nil {
		t.Fatal(err)
	}
	c.Format = "jpg" // -f jpg
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}
