# Agent Instructions

## Build Commands

```bash
go mod download && go mod verify   # dependencies
make build                         # ./bin/inkscale (CGO disabled, static)
make test                          # go vet + go test -race ./...
make cross-build VERSION=v1.0.0    # dist/<os>-<arch>/ for darwin/linux × arm64/amd64
make clean
```

The module targets **Go 1.24**; CI pins it. When adding dependencies, pin versions whose `go.mod` declares ≤ 1.24 (for example `GOTOOLCHAIN=go1.24.0 go get …`), or `go get` will raise the module's Go version. Use the same versions as mangathr where they overlap.

`make build` also rebuilds when `*.html` changes (embedded files). Version info is injected with `-ldflags "-X main.version=… -X main.commit=…"`. `.github/workflows/test.yml` runs `make test` on every branch push and pull request. `.github/workflows/go-build.yml` publishes release archives on `v*.*.*` tags. Docker: `docker/build/Dockerfile` makes one linux/amd64 image (upscayl-bin has no linux/arm64 build). It contains inkscale, upscayl-bin and the Real-ESRGAN models, both downloaded with pinned checksums, plus libjxl-tools and the Vulkan loader with Mesa drivers: radv/anv for `--device /dev/dri`, lavapipe as the CPU fallback. NVIDIA's driver comes from the NVIDIA Container Toolkit (`--gpus all`). `.github/workflows/docker-publish.yml` runs `test.yml` first, then builds it and runs a real upscale on the runner's CPU before pushing to ghcr.io: `:main`/`:sha-…` on every push, `:latest`/`:X.Y.Z` on release tags. Lavapipe crashes under Docker Desktop's x86 emulation on Apple Silicon (no AVX/F16C), so test the image on x86, or rely on CI. Bumping upscayl-bin or the models means changing the version and checksum ARGs together.

## Architecture

```
cmd/inkscale/       Cobra root (upscale) + `models`. Thin: flags → config → core → render.
internal/
  config/           Load(path, required): YAML onto Default(), KnownFields (typos are errors). Callers apply flags,
                    then call Validate() once (it also expands ~/ in every path and command).
  upscale/          Upscaler: upscayl-bin (realesrgan-ncnn-vulkan fork) + models dir (New, Models, Check, Run); Exec runs a config.Tool (decoders, cjxl).
  core/             Upscale: find chapters → per chapter: pages → tmp/in (decode non-readable) → realesrgan → JXL (cjxl) or JPEG → .part → rename.
                    chapter.go: findChapters (paths as named: -L keeps link paths; folders relative to each root for
                    --dest)/openChapter (recursive for folders, junk() filtered; compare uses it too)/writers.
                    compare.go + compare.html (embedded): `inkscale compare`, a 127.0.0.1 server and a page with no
                    external assets. Pages the browser can't decode go through the page's decoder, as PNM for djxl
                    (raw: the browser builds an ImageData, no decoding). The browser keeps ±2 pages as ImageBitmaps.
  ui/               Line/PathLine (fit to terminal width), Progress, Confirm (y/N), JSON, Bytes.
examples/           config.yml: every key with its default.
```

The pipeline for one chapter lives in `core.(*App).chapter`, in four steps. Pages go to temp files named `0001…`, not their own names, so hostile archive names never reach realesrgan or the filesystem. The original order is restored when the chapter is written. Pages are never all held in memory: volumes can be hundreds of MB.

Chapters run one at a time, because realesrgan uses the whole GPU. `workers` bounds the decoding and encoding of pages within a chapter.

Progress lines put the fixed-width parts (status, counts, sizes) first and the name last, and go through `ui.Line` (or `ui.PathLine` for paths). That way only the name is shortened to the terminal width; off a terminal nothing is cut. Errors get their own line, in full.

Errors are plain `error`s returned up to `main`, which prints them and exits 1 (130 on interrupt). Chapter failures are reported per chapter and turn into exit 1 at the end. Never call `os.Exit` below `main`.

## Invariants

- **Output name:** `<stem> (<N>x) (<model>)` (+ `.cbz` for archives). This is the tag mangatools used, and `upscaled()` uses it to leave tagged chapters out. Changing it makes existing libraries get upscaled twice.
- **Format tag:** a trailing format tag (`(jxl)`, `(avif)`, `(webp)`; mangathr's `{converted}` block) is dropped from the input's name, because the pages are re-encoded. With `format: jxl` the output gets ` (jxl)` after the upscale tag, as mangathr would tag it.
- **Originals:** never modified. `--rm` deletes one only after its output has been renamed into place, so
  everything in a chapter (subfolders included) must reach its output.
- **Greyscale pages** (`gray.go`): a page counts as grey only if every pixel is exactly neutral, so the 1-channel output loses nothing. Grey JPEGs go through `lumaOnlyDQT`, because Go's encoder writes an unused chroma table that makes libjxl refuse lossless recompression, which would break `mangathr convert` on inkscale's output. Keep that step.
- **Tool knowledge:** the upscaler is `upscayl-bin`, not xinntao's `realesrgan-ncnn-vulkan`. inkscale passes `-z` (model scale) and never `-s`, because `-s` makes upscayl-bin resize its output afterwards, even when the size doesn't change. Its CLI flags live only in `upscale.Run`, and the model-file naming (`<model>-x<N>.param`, or plain = 4x) only in `upscale.Models`.

## Extending

- **New page format:** add a default entry to `Decoders` in `config.Default()` (and to `examples/config.yml`) if a common CLI decoder exists. Users can add their own in config.
- **New output format** (e.g. AVIF pages): add it to `App.encode` in `core.go` (an external `config.Tool` like `jxl`), to the `format` check in `config.Validate`, and to the tag in `Output`. The default is `jxl` at `-d 1.5`, chosen from the README benchmark.

## Conventions

- Prefer the stdlib. Don't add a dependency for something a few lines can do.
- Tests: `core` fakes realesrgan by re-executing the test binary (`INKSCALE_FAKE`; see `TestMain`) and fakes decoders with `sh -c`. Run `make test` before committing.

## Releasing

Every time you tag or release a version (`vX.Y.Z`), also open a PR on the Homebrew tap, [browningluke/homebrew-tap](https://github.com/browningluke/homebrew-tap). The PR bumps `Formula/inkscale.rb`: set `tag:` to the new tag and `revision:` to the commit it points to (`git rev-parse vX.Y.Z^{commit}`). Run `brew style Formula/` before pushing. Merge the PR once the tap's CI passes on macOS and Linux.

## Keeping This File Up-to-Date

Update this file when you change the build, config loading, the output naming or the pipeline, or when you add an extension point. Stale instructions are worse than none.
