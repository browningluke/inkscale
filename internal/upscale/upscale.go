// Package upscale runs the user's own upscayl-bin (Upscayl's maintained fork of
// realesrgan-ncnn-vulkan) and page
// decoders. Nothing is shipped: inkscale only knows their command lines.
package upscale

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/browningluke/inkscale/internal/config"
)

// Upscaler is one realesrgan setup. Safe for concurrent use, but realesrgan
// already uses the whole GPU, so callers run one at a time.
type Upscaler struct {
	cfg    config.RealESRGAN
	bin    string // resolved command
	models string // resolved models dir
}

// New resolves the binary and models dir. It fails when realesrgan isn't
// installed; nothing else needs it.
func New(cfg config.RealESRGAN) (*Upscaler, error) {
	bin, err := exec.LookPath(cfg.Command)
	if err != nil {
		return nil, fmt.Errorf("realesrgan.command: %q not found (install upscayl-bin; see the README)", cfg.Command)
	}
	models := cfg.Models
	if models == "" {
		real, err := filepath.EvalSymlinks(bin) // the upstream zip keeps models/ beside the binary
		if err != nil {
			return nil, err
		}
		models = filepath.Join(filepath.Dir(real), "models")
	}
	if _, err := os.Stat(models); err != nil {
		return nil, fmt.Errorf("realesrgan.models: %w", err)
	}
	if !strings.Contains(models, "models") { // the binary picks its settings by this substring and refuses otherwise
		return nil, fmt.Errorf("realesrgan.models: %s: the folder's path must contain \"models\"", models)
	}
	return &Upscaler{cfg: cfg, bin: bin, models: models}, nil
}

// Models maps each model in the models dir to the scales it supports. A model
// file named <model>-x<N>.param supports N; a plain <model>.param supports 4.
func (u *Upscaler) Models() (map[string][]int, error) {
	params, err := filepath.Glob(filepath.Join(u.models, "*.param"))
	if err != nil {
		return nil, err
	}
	out := map[string][]int{}
	for _, p := range params {
		name := strings.TrimSuffix(filepath.Base(p), ".param")
		scale := 4
		if i := strings.LastIndex(name, "-x"); i > 0 && len(name) == i+3 && name[i+2] >= '2' && name[i+2] <= '4' {
			scale = int(name[i+2] - '0')
			name = name[:i]
		}
		if _, err := os.Stat(strings.TrimSuffix(p, ".param") + ".bin"); err == nil {
			out[name] = append(out[name], scale)
		}
	}
	for _, s := range out {
		slices.Sort(s)
	}
	return out, nil
}

// Check fails when model can't upscale by scale, listing what's available.
func (u *Upscaler) Check(model string, scale int) error {
	models, err := u.Models()
	if err != nil {
		return err
	}
	if slices.Contains(models[model], scale) {
		return nil
	}
	var avail []string
	for _, m := range slices.Sorted(maps.Keys(models)) {
		avail = append(avail, fmt.Sprintf("%s (%s)", m, Scales(models[m])))
	}
	if len(avail) == 0 {
		return fmt.Errorf("no models in %s", u.models)
	}
	if s, ok := models[model]; ok {
		return fmt.Errorf("model %s supports %s, not %dx", model, Scales(s), scale)
	}
	return fmt.Errorf("model %s not found in %s; available: %s", model, u.models, strings.Join(avail, ", "))
}

// Scales formats scales as "2x,3x,4x".
func Scales(s []int) string {
	parts := make([]string, len(s))
	for i, n := range s {
		parts[i] = fmt.Sprintf("%dx", n)
	}
	return strings.Join(parts, ",")
}

// Run upscales every image in dir in into PNGs of the same base name in out.
// -z picks the model's scale (realesr-animevideov3-x<z>); -s is never passed:
// upscayl-bin would then resize the output, even to the size it already has.
func (u *Upscaler) Run(ctx context.Context, in, out, model string, scale int) error {
	args := []string{"-i", in, "-o", out, "-z", fmt.Sprint(scale), "-n", model, "-m", u.models,
		"-t", fmt.Sprint(u.cfg.Tile), "-j", u.cfg.Threads, "-f", "png"}
	if u.cfg.GPU != "" && u.cfg.GPU != "auto" {
		args = append(args, "-g", u.cfg.GPU)
	}
	return run(ctx, u.bin, args)
}

// Exec runs tool to turn the file at in into out (a decoder or the JXL encoder).
func Exec(ctx context.Context, d config.Tool, in, out string) error {
	r := strings.NewReplacer("{in}", in, "{out}", out)
	args := make([]string, len(d.Args))
	for i, a := range d.Args {
		args[i] = r.Replace(a)
	}
	if err := run(ctx, d.Command, args); err != nil {
		return err
	}
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		return fmt.Errorf("%s wrote no output", d.Command)
	}
	return nil
}

// run runs a command; its error carries the last line of stderr.
func run(ctx context.Context, bin string, args []string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s not found in PATH", bin)
	}
	name := filepath.Base(bin)
	if msg := lastLine(stderr.String()); msg != "" {
		return fmt.Errorf("%s: %w: %s", name, err, msg)
	}
	return fmt.Errorf("%s: %w", name, err)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
