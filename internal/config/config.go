// Package config loads inkscale's YAML config. The file is optional; flags
// override it (see cmd/inkscale).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	RealESRGAN RealESRGAN      `yaml:"realesrgan"`
	Model      string          `yaml:"model"`
	Scale      int             `yaml:"scale"`
	Decoders   map[string]Tool `yaml:"decoders"`
	Format     string          `yaml:"format"`  // page format written: jpg | jxl
	Quality    int             `yaml:"quality"` // jpg only
	JXL        Tool            `yaml:"jxl"`     // encoder for format: jxl
	Workers    int             `yaml:"workers"` // 0 = CPU count; resolved by the caller
	Dest       string          `yaml:"dest"`
}

type RealESRGAN struct {
	Command string `yaml:"command"`
	Models  string `yaml:"models"` // "" = ./models next to the binary
	GPU     string `yaml:"gpu"`
	Tile    int    `yaml:"tile"`
	Threads string `yaml:"threads"`
}

// Tool is a command that turns the file {in} into {out}: a decoder (page →
// PNG) or the JPEG XL encoder (PNG → page). {in} and {out} in Args are
// replaced with the paths.
type Tool struct {
	Command string   `yaml:"command"`
	Args    []string `yaml:"args"`
}

func Default() Config {
	return Config{
		RealESRGAN: RealESRGAN{Command: "upscayl-bin", GPU: "auto", Threads: "1:2:2"},
		Model:      "realesr-animevideov3",
		Scale:      2,
		Decoders: map[string]Tool{
			".jxl":  {Command: "djxl", Args: []string{"{in}", "{out}"}},
			".avif": {Command: "avifdec", Args: []string{"{in}", "{out}"}},
		},
		Format:  "jxl",
		Quality: 80,
		JXL:     Tool{Command: "cjxl", Args: []string{"-d", "1.5", "-e", "7", "--num_threads=1", "{in}", "{out}"}},
	}
}

// Dir is $XDG_CONFIG_HOME/inkscale, else ~/.config/inkscale.
func Dir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "inkscale")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "inkscale")
}

// Path is $INKSCALE_CONFIG, else Dir()/config.yml.
func Path() string {
	if p := os.Getenv("INKSCALE_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(Dir(), "config.yml")
}

// Load reads path onto the defaults. A missing file is fine unless required
// (it was named with --config or $INKSCALE_CONFIG). Call Validate once flags
// are applied.
func Load(path string, required bool) (Config, error) {
	c := Default()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !required {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true) // typos are errors
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Validate checks values, normalises decoder extensions and expands a leading
// "~/" in paths and commands. Call it once, after flags are applied.
func (c *Config) Validate() error {
	var errs []error
	if c.RealESRGAN.Command == "" {
		errs = append(errs, errors.New("realesrgan.command is empty"))
	}
	if c.Model == "" {
		errs = append(errs, errors.New("model is empty"))
	}
	if c.Scale < 2 || c.Scale > 4 {
		errs = append(errs, fmt.Errorf("scale %d: must be 2, 3 or 4", c.Scale))
	}
	if c.Quality < 1 || c.Quality > 100 {
		errs = append(errs, fmt.Errorf("quality %d: must be 1–100", c.Quality))
	}
	if c.Workers < 0 {
		errs = append(errs, fmt.Errorf("workers %d: must be ≥ 0", c.Workers))
	}
	if c.RealESRGAN.Tile < 0 {
		errs = append(errs, fmt.Errorf("realesrgan.tile %d: must be ≥ 0", c.RealESRGAN.Tile))
	}
	for _, p := range []*string{&c.RealESRGAN.Command, &c.RealESRGAN.Models, &c.Dest, &c.JXL.Command} {
		*p = home(*p)
	}
	if c.Format != "jpg" && c.Format != "jxl" {
		errs = append(errs, fmt.Errorf("format %q: must be jpg or jxl", c.Format))
	}
	if c.JXL.Command == "" || !hasPaths(c.JXL.Args) {
		errs = append(errs, errors.New("jxl needs a command, and args containing {in} and {out}"))
	}
	norm := map[string]Tool{}
	for ext, d := range c.Decoders {
		key := strings.ToLower(ext)
		switch {
		case !strings.HasPrefix(ext, "."):
			errs = append(errs, fmt.Errorf("decoders: %q must start with '.'", ext))
		case d.Command == "":
			errs = append(errs, fmt.Errorf("decoders.%s.command is empty", ext))
		case !hasPaths(d.Args):
			errs = append(errs, fmt.Errorf("decoders.%s.args must contain {in} and {out}", ext))
		}
		d.Command = home(d.Command)
		norm[key] = d
	}
	c.Decoders = norm
	return errors.Join(errs...)
}

func hasPaths(args []string) bool {
	all := strings.Join(args, " ")
	return strings.Contains(all, "{in}") && strings.Contains(all, "{out}")
}

// home expands a leading "~/".
func home(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, rest)
		}
	}
	return p
}
