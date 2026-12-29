// Command inkscale upscales manga chapters and volumes with Real-ESRGAN.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/browningluke/inkscale/internal/config"
	"github.com/browningluke/inkscale/internal/core"
	"github.com/browningluke/inkscale/internal/ui"
	"github.com/browningluke/inkscale/internal/upscale"
)

// Set via -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "none"
)

// errFailed exits 1 without another message: the chapter lines said why.
var errFailed = errors.New("")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The first Ctrl-C cancels ctx so the run can clean up; after that the
	// default handling is back, so a second one kills the process.
	go func() {
		<-ctx.Done()
		stop()
	}()

	err := root().ExecuteContext(ctx)
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(os.Stderr, "interrupted")
		os.Exit(130)
	case errors.Is(err, errFailed):
		os.Exit(1)
	default:
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

type flags struct {
	config  string
	model   string
	scale   int
	quality int
	format  string
	dest    string
	rm, yes bool
	follow  bool
	dryRun  bool
	json    bool
}

func root() *cobra.Command {
	var f flags
	cmd := &cobra.Command{
		Use:   "inkscale <path>...",
		Short: "Upscale manga chapters and volumes with Real-ESRGAN",
		Long: `Upscale manga chapters and volumes with Real-ESRGAN.

Paths can be .cbz/.zip files, chapter directories (directories of images), or
folders to search. Each chapter is written beside the original (or into --dest)
as "<name> (2x) (<model>) (jxl).cbz", with its pages as JPEG XL (encoded with
cjxl), or with -f jpg as JPEG in "<name> (2x) (<model>).cbz"; the original is kept
unless --rm is given. Chapters already tagged like that are left out, and
chapters whose output exists are skipped, so re-runs only do what's new.

Pages realesrgan can't read (JPEG XL, AVIF) are decoded with the decoders from
the config (djxl, avifdec) first. A " (jxl)" style tag at the end of the name
is dropped, since the pages are re-encoded.

Symlinks found while searching are skipped unless -L is given.`,
		Args:          cobra.MinimumNArgs(1),
		Version:       version + " (" + commit + ")",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(cmd, args, f)
		},
	}
	pf := cmd.PersistentFlags()
	pf.StringVar(&f.config, "config", "", "config file (default $INKSCALE_CONFIG, else $XDG_CONFIG_HOME/inkscale/config.yml)")
	fl := cmd.Flags()
	pf.StringVarP(&f.model, "model", "m", "", "model (default from config: realesr-animevideov3); see: inkscale models")
	pf.IntVarP(&f.scale, "scale", "s", 0, "upscale ratio, 2–4 (default from config: 2)")
	pf.StringVarP(&f.format, "format", "f", "", "page format: jxl (via cjxl) or jpg (default from config: jxl)")
	fl.IntVarP(&f.quality, "quality", "q", 0, "JPEG quality for -f jpg, 1–100 (default from config: 80); for jxl, set jxl.args")
	pf.StringVarP(&f.dest, "dest", "d", "", "write outputs here (default: beside each original)")
	fl.BoolVar(&f.rm, "rm", false, "delete each original after it's upscaled")
	fl.BoolVarP(&f.yes, "yes", "y", false, "don't ask before --rm")
	fl.BoolVarP(&f.follow, "follow-symlinks", "L", false, "search symlinked folders and upscale symlinked files")
	fl.BoolVar(&f.dryRun, "dry-run", false, "list what would be upscaled")
	fl.BoolVar(&f.json, "json", false, "print machine-readable JSON")
	cmd.AddCommand(modelsCmd(&f), compareCmd(&f))
	return cmd
}

// loadConfig reads the config, with the flags that change outputs applied.
func loadConfig(f flags) (config.Config, error) {
	path, required := f.config, f.config != ""
	if path == "" {
		path = config.Path()
		required = os.Getenv("INKSCALE_CONFIG") != ""
	}
	cfg, err := config.Load(path, required)
	if err != nil {
		return cfg, err
	}
	if f.model != "" {
		cfg.Model = f.model
	}
	if f.scale != 0 {
		cfg.Scale = f.scale
	}
	if f.format != "" {
		cfg.Format = f.format
	}
	if f.quality != 0 {
		cfg.Quality = f.quality
	}
	if f.dest != "" {
		cfg.Dest = f.dest
	}
	return cfg, cfg.Validate()
}

func load(f flags) (config.Config, *upscale.Upscaler, error) {
	cfg, err := loadConfig(f)
	if err != nil {
		return cfg, nil, err
	}
	up, err := upscale.New(cfg.RealESRGAN)
	return cfg, up, err
}

func run(cmd *cobra.Command, args []string, f flags) error {
	cfg, up, err := load(f)
	if err != nil {
		return err
	}
	if f.rm && !f.yes && !f.dryRun {
		ok, err := ui.Confirm(cmd.Context(), "--rm deletes each original after it's upscaled. Continue?")
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("not confirmed")
		}
	}

	var out io.Writer = os.Stdout
	if f.json {
		out = io.Discard
	}
	a := &core.App{Cfg: cfg, Up: up, Out: out}
	start := time.Now()
	res, err := a.Upscale(cmd.Context(), args, core.Opts{DryRun: f.dryRun, Remove: f.rm, FollowSymlinks: f.follow})
	if err != nil {
		return err
	}
	if f.json {
		if err := ui.JSON(os.Stdout, res); err != nil {
			return err
		}
	} else if !f.dryRun {
		fmt.Println(core.Summary(res, time.Since(start)))
	}
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	if core.Failed(res) {
		return errFailed
	}
	return nil
}

func modelsCmd(f *flags) *cobra.Command {
	return &cobra.Command{
		Use:   "models",
		Short: "List the models (and scales) in realesrgan's models folder",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, up, err := load(*f)
			if err != nil {
				return err
			}
			models, err := up.Models()
			if err != nil {
				return err
			}
			if len(models) == 0 {
				return errors.New("no models found")
			}
			for _, m := range slices.Sorted(maps.Keys(models)) {
				fmt.Printf("%-28s %s\n", m, upscale.Scales(models[m]))
			}
			return nil
		},
	}
}

func compareCmd(f *flags) *cobra.Command {
	var port int
	var host string
	var noOpen bool
	cmd := &cobra.Command{
		Use:   "compare <original> [upscaled]",
		Short: "Compare a chapter with its upscale, page by page, in the browser",
		Long: `Compare a chapter with its upscale, page by page, in the browser.

Without [upscaled], the output inkscale would write for <original> (with the
current config and -m/-s/-f/-d flags) is used. Pages are decoded ahead of time,
so switching between the two versions is instant: flicker, blink, side by side
or a difference heatmap, with the original stretched to the upscaled size.
Press ? on the page for keys. Serves on 127.0.0.1 (see --host) until Ctrl-C.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(*f)
			if err != nil {
				return err
			}
			a := &core.App{Cfg: cfg, Out: os.Stdout}
			upscaled := a.Output(args[0])
			if len(args) == 2 {
				upscaled = args[1]
			}
			if _, err := os.Stat(upscaled); err != nil {
				return fmt.Errorf("upscaled chapter: %w", err)
			}
			c, err := a.NewComparer(args[0], upscaled)
			if err != nil {
				return err
			}
			defer c.Close()
			if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
				fmt.Fprintf(os.Stderr, "note: listening on %s, so other machines that can reach it can view these pages\n", host)
			}
			return c.Serve(cmd.Context(), host, port, func(url string) {
				fmt.Printf("Comparing\n  %s\n  %s\nat %s (Ctrl-C to stop)\n", c.Original, c.Upscaled, url)
				if !noOpen {
					openBrowser(url)
				}
			})
		},
	}
	cmd.Flags().IntVar(&port, "port", 0, "port to serve on (default: any free one)")
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "address to serve on; 0.0.0.0 inside a container (with -p)")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "don't open the browser")
	return cmd
}

func openBrowser(url string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	if err := exec.Command(name, url).Start(); err != nil {
		fmt.Fprintln(os.Stderr, "open the URL yourself:", err)
	}
}
