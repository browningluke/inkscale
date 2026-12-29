# inkscale

Upscale manga chapters and volumes with [Real-ESRGAN](https://github.com/xinntao/Real-ESRGAN).

inkscale takes `.cbz`/`.zip` files, chapter folders, or whole libraries. It upscales every page
with [`upscayl-bin`](https://github.com/upscayl/upscayl-ncnn) (Upscayl's maintained fork of
`realesrgan-ncnn-vulkan`) and writes a new chapter next to the original:

```
Vol 01.cbz  →  Vol 01 (2x) (realesr-animevideov3) (jxl).cbz
```

Pages are stored as JPEG XL by default, about a third smaller than JPEG at the same quality
(see [Page format](#page-format-jpeg-xl-or-jpeg)). It's a companion to
[mangathr](https://github.com/browningluke/mangathr): download with mangathr, upscale with
inkscale.

## Install

1. **inkscale:** `make build` (→ `./bin/inkscale`) or `make install`. Release archives hold
   binaries for macOS and Linux (arm64/amd64).
2. **The upscaler:** inkscale ships no models and no GPU code; you bring two downloads.
   - **Binary:** `upscayl-bin` from the
     [upscayl-ncnn releases](https://github.com/upscayl/upscayl-ncnn/releases) (the `-macos` or
     `-linux` zip). Point `realesrgan.command` at it, or put it in your `PATH`.
   - **Models:** upscayl-bin ships none. Take the `models/` folder from the
     `realesrgan-ncnn-vulkan-*` zip in the
     [Real-ESRGAN releases](https://github.com/xinntao/Real-ESRGAN/releases) and put it next to
     `upscayl-bin`, or set `realesrgan.models`. The folder's path must contain `models`.
   - It needs a Vulkan GPU: Apple Silicon, or a recent AMD, NVIDIA or Intel GPU.
   - On macOS, run `xattr -d com.apple.quarantine upscayl-bin` if Gatekeeper blocks it.
   - The original `realesrgan-ncnn-vulkan` (unchanged since 2022) doesn't work with inkscale:
     it lacks the `-z` flag inkscale uses to pick the model's scale.
3. **libjxl** (`brew install jpeg-xl`, `apt install libjxl-tools`): `cjxl` writes the JPEG XL
   pages, and `djxl` reads chapters that are already JPEG XL. With `-f jpg` only `djxl` is
   needed, and only for such chapters. `avifdec` (libavif) is needed for AVIF chapters.

Check the setup with `inkscale models`.

### Docker

`ghcr.io/browningluke/inkscale` (linux/amd64) contains inkscale, upscayl-bin, the Real-ESRGAN
models, libjxl and the Vulkan drivers, so no setup is needed. Mount your library at `/data`:

```sh
# NVIDIA: needs the NVIDIA Container Toolkit on the host
docker run --rm --gpus all -v ~/manga:/data ghcr.io/browningluke/inkscale "Series"

# AMD or Intel: pass the GPU's device nodes (Mesa's RADV/ANV drivers are in the image)
docker run --rm --device /dev/dri -v ~/manga:/data ghcr.io/browningluke/inkscale "Series"
```

- **Without a GPU:** it falls back to Mesa's lavapipe on the CPU. That works, but it's far
  slower, and it needs a CPU with AVX/F16C.
- **macOS:** Docker Desktop on a Mac gives containers no GPU and emulates an x86 CPU without
  those features, so use the native binary there.
- **File ownership:** the container runs as root. To write files as yourself, add
  `--user "$(id -u):$(id -g)"`, plus `--group-add "$(getent group render | cut -d: -f3)"` with
  `/dev/dri`.
- **Config:** put a config at `/config/inkscale/config.yml` by mounting a folder at `/config`.
- **compare:** publish a port and listen on all addresses:
  ```sh
  docker run --rm -p 8080:8080 -v ~/manga:/data ghcr.io/browningluke/inkscale \
    compare "Vol 01 (jxl).cbz" --host 0.0.0.0 --port 8080 --no-open    # then open http://localhost:8080
  ```

## Usage

```sh
inkscale "Vol 01.cbz"                      # one volume, 2x
inkscale ~/manga/Series -s 4 -m realesrgan-x4plus-anime
inkscale ~/manga -d ~/upscaled --dry-run   # what would be upscaled
inkscale ~/manga/Series --rm               # delete each original once its upscale is written
```

| Flag | |
|---|---|
| `-m, --model` | model (`inkscale models` lists them) |
| `-s, --scale` | 2, 3 or 4 |
| `-f, --format` | `jxl` (default): JPEG XL pages, encoded with `cjxl`; or `jpg` |
| `-q, --quality` | JPEG quality for `-f jpg` (default 80) |
| `-d, --dest` | output folder (default: beside each original). Folders under each path given are kept: `inkscale ~/manga -d out` writes `out/Series/Vol 01 (2x) (…).cbz` |
| `--rm` | delete each original after its upscale is written. It asks first; `-y` skips the question, and is required when not in a terminal. |
| `-L, --follow-symlinks` | search symlinked folders and upscale symlinked files. A chapter reached through a link keeps that path: its output goes beside it, and when the chapter itself is the link, `--rm` removes the link, not its target |
| `--dry-run` | list chapters and page counts, and the chapters that would fail before upscaling (no decoder, name clashes); change nothing |
| `--json` | print results as JSON |

How it behaves:

- **Searching folders:** a chapter is a `.cbz` or `.zip` file, or a folder with images directly
  inside. A folder whose subfolders also hold images or archives directly is a series folder
  instead: it's searched, and its own loose images (a cover) are left alone. Files deeper in a
  chapter folder are part of it, and copied. Symlinks are skipped unless `-L` is given. macOS and Windows clutter (`__MACOSX/`,
  `._*`, `.DS_Store`, `Thumbs.db`) is ignored everywhere and left out of the output.
- **No double work:** chapters whose name already carries an upscale tag (`(2x) (model)`) are
  left out. Chapters whose output already exists are skipped. Re-running on a library only does
  what's new.
- **Pages:** every page is upscaled and stored as JPEG XL (or JPEG) under its original name
  (`012.png` → `012.jxl`). ComicInfo.xml and other files are copied unchanged, and so are
  subfolders of a chapter folder (their images upscaled too). GIF, BMP and TIFF pages are
  decoded by inkscale itself.
- **Greyscale:** a page without any colour is stored greyscale, which is a few percent smaller.
  Every pixel is checked, so this also catches scans saved as RGB; a single pixel that isn't
  exactly neutral keeps the page in colour, so nothing is lost. The run line shows how many
  pages were greyscale.
- **JPEG XL and AVIF:** realesrgan can't read these, so they go through the `decoders` from the
  config first (`djxl`, `avifdec`). A trailing ` (jxl)`, ` (avif)` or ` (webp)` tag is moved
  after the upscale tag, since the pages are re-encoded:
  `Vol 01 (jxl).cbz` → `Vol 01 (2x) (realesr-animevideov3) (jxl).cbz` (or without ` (jxl)`
  with `-f jpg`).
- **Safety:** each chapter is built in a temporary folder and a `.part` file, and moved into
  place only when every page made it. A failure, or Ctrl-C, leaves no output behind and never
  touches the original. `--rm` deletes the original only after a successful upscale. Two
  chapters that would get the same output (`v.cbz` and `v (jxl).cbz`) fail the second one only.
  A second Ctrl-C quits at once, without cleaning up.
- **Exit code:** 1 if any chapter failed. Errors include realesrgan's own last message.

Chapters run one at a time: realesrgan already uses the whole GPU. Decoding and encoding use
`workers` CPU cores.

### Comparing an upscale with its original

```sh
inkscale compare "Vol 01 (jxl).cbz"            # against the upscale inkscale would write for it
inkscale compare original.cbz upscaled.cbz     # or any two chapters
```

This opens a page in your browser (served on 127.0.0.1 until Ctrl-C) for hunting artifacts the
model introduced. The original is stretched to the upscaled size; `S` switches between blocky
and smooth stretching.

- **Flicker** (`1`): hold `Space` to show the other version, `F` to switch, `B` to blink
  automatically (`[` `]` change the speed).
- **Side by side** (`2`): zoom and pan stay in sync.
- **Difference** (`3`): red marks how much each pixel moved from the smoothly stretched original
  (`,` `.` change the gain). Edges always light up; look for red in flat areas and screentones.
- **Zoom:** pinch or ⌘-scroll, `Z` or double-click for 1:1 pixels, `0` to fit. `←` `→` turn
  pages, keeping the zoom while the page size stays the same, and `?` lists the keys.

Switching is instant, even for JPEG XL. inkscale decodes pages with `djxl` into raw bitmaps,
which the browser shows without decoding them, and the two pages either side are loaded ahead.

### Models

The upstream zip includes:

| Model | Scales | |
|---|---|---|
| `realesr-animevideov3` | 2x, 3x, 4x | fast, made for anime/line art; the default |
| `realesrgan-x4plus-anime` | 4x | slower, sharper on illustrations |
| `realesrgan-x4plus` | 4x | general photos |

### Page format: JPEG XL or JPEG

By default (`format: jxl`), pages are encoded straight from realesrgan's lossless output with
`cjxl` at distance 1.5, into `<name> (2x) (<model>) (jxl).cbz`. Tune it with `jxl.args`; `-d`
is the distance: 0 = lossless, 1 = visually lossless, higher = smaller. With `-f jpg` (or
`format: jpg`), pages are JPEG at `quality`, into `<name> (2x) (<model>).cbz`.

On a 19-page chapter (12.0 MB of source JPEGs) upscaled 2×, scored with
[SSIMULACRA 2](https://github.com/cloudinary/ssimulacra2) against realesrgan's lossless output
(90+ looks identical, 80+ is very high quality):

| Pages | Size | Score (mean / worst page) | Time |
|---|---|---|---|
| JPEG q80 (`-f jpg`) | 17.8 MB | 83.6 / 79.9 | 13s |
| JPEG q80, then `mangathr convert` | 13.9 MB | 83.6 / 79.9 | 13s + convert |
| JPEG q90 | 23.9 MB | 87.3 / 84.8 | 13s |
| JXL `-d 0` (lossless) | 29.5 MB | 100 | 22s |
| JXL `-d 1` | 16.2 MB | 87.9 / 87.0 | 22s |
| **JXL `-d 1.5` (default)** | 13.1 MB | 86.4 / 84.8 | 20s |
| JXL `-d 2` | 11.1 MB | 83.8 / 81.3 | 22s |
| JXL `-d 3` | 8.7 MB | 80.3 / 76.4 | 25s |
| JXL `-d 1 -e 9` | 14.8 MB | 87.3 / 86.0 | 82s |

At the same quality JXL is about a third smaller than JPEG: `-d 2` matches JPEG q80 at 38%
less, and `-d 1` beats JPEG q90 at 32% less. The default, `-d 1.5`, is smaller than JPEG q80
followed by `mangathr convert` and scores higher. The catch is that a lossy JXL can't be turned
back into a JPEG, while `mangathr convert`'s JXL can.

### Afterwards: JPEG XL from JPEG pages

With `-f jpg`, to store the JPEG pages as JPEG XL losslessly (about 20% smaller, and byte-for-byte reversible),
run mangathr's converter with `--rename`, which appends ` (jxl)`:

```sh
mangathr convert --rename ~/manga/Series
# Vol 01 (2x) (realesr-animevideov3).cbz → Vol 01 (2x) (realesr-animevideov3) (jxl).cbz
```

inkscale recognises those names, so they won't be upscaled again.

## Config

`~/.config/inkscale/config.yml` (or `$XDG_CONFIG_HOME/inkscale/config.yml`, `--config`, or
`$INKSCALE_CONFIG`). The file is optional; flags override it, and values are checked after flags
apply. A leading `~/` is expanded in every path and command. All keys and their defaults are in
[examples/config.yml](examples/config.yml). Unknown keys are errors.

```yaml
realesrgan:
  command: ~/tools/upscayl/upscayl-bin
  tile: 256          # lower this if the GPU runs out of memory on big pages
model: realesr-animevideov3
scale: 2
quality: 85
```
