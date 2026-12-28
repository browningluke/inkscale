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
	c, err := Load(filepath.Join(dir, "none.yml"), false)
	if err != nil || c.Scale != 2 || c.Quality != 80 || c.Format != "jxl" || c.JXL.Args[1] != "1.5" || c.Decoders[".jxl"].Command != "djxl" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	if _, err := Load(filepath.Join(dir, "none.yml"), true); err == nil {
		t.Error("a named missing file should fail")
	}

	// Values apply; decoders merge with the defaults.
	c, err = Load(write("scale: 4\nrealesrgan:\n  command: ~/x/realesrgan\n  tile: 200\ndecoders:\n  .HEIC: {command: heif-dec, args: ['{in}', '{out}']}\n"), true)
	h, _ := os.UserHomeDir()
	if err != nil || c.Scale != 4 || c.RealESRGAN.Tile != 200 || c.RealESRGAN.Command != filepath.Join(h, "x/realesrgan") || c.Decoders[".heic"].Command != "heif-dec" || c.Decoders[".jxl"].Command != "djxl" {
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
		if _, err := Load(write(in), true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", in, err, want)
		}
	}
}
