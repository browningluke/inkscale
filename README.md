# inkscale

Upscale manga chapters and volumes with [Real-ESRGAN](https://github.com/xinntao/Real-ESRGAN).

inkscale takes `.cbz`/`.zip` files, chapter folders, or whole libraries. It upscales every page
with `realesrgan-ncnn-vulkan` and writes a new chapter next to the original:

```
Vol 01.cbz  →  Vol 01 (2x) (realesr-animevideov3).cbz
```

It's a companion to [mangathr](https://github.com/browningluke/mangathr): download with
mangathr, upscale with inkscale, then shrink with `mangathr convert`.

## Install

1. **inkscale:** `make build` (→ `./bin/inkscale`) or `make install`. Release archives hold
   binaries for macOS and Linux (arm64/amd64).
2. **Real-ESRGAN:** inkscale ships no models and no GPU code. Download the
   `realesrgan-ncnn-vulkan-*` zip for your OS from the
   [Real-ESRGAN releases](https://github.com/xinntao/Real-ESRGAN/releases) and unzip it.
   - Point `realesrgan.command` at the binary, or put it in your `PATH`. The zip's `models/`
     folder is found automatically when it sits next to the binary; otherwise set
     `realesrgan.models`.
   - It needs a Vulkan GPU: Apple Silicon, or a recent AMD, NVIDIA or Intel GPU.
   - On macOS, run `xattr -d com.apple.quarantine realesrgan-ncnn-vulkan` if Gatekeeper
     blocks it.
3. **Optional, for JPEG XL or AVIF chapters:** `djxl` (libjxl, e.g. `brew install jpeg-xl`) and
   `avifdec` (libavif).

Check the setup with `inkscale models`.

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
| `-f, --format` | `jpg` (default) or `jxl`: JPEG XL pages, encoded with `cjxl` |
| `-q, --quality` | JPEG quality of the output pages (default 80) |
| `-d, --dest` | output folder (default: beside each original) |
| `--rm` | delete each original after its upscale is written. It asks first; `-y` skips the question, and is required when not in a terminal. |
| `-L, --follow-symlinks` | search symlinked folders and upscale symlinked files |
| `--dry-run` | list chapters and page counts; change nothing |
| `--json` | print results as JSON |

How it behaves:

- **Searching folders:** a chapter is a `.cbz` or `.zip` file, or a folder with images directly
  inside. Symlinks are skipped unless `-L` is given.
- **No double work:** chapters whose name already carries an upscale tag (`(2x) (model)`) are
  left out. Chapters whose output already exists are skipped. Re-running on a library only does
  what's new.
- **Pages:** every page is upscaled and stored as JPEG under its original name (`012.png` →
  `012.jpg`). ComicInfo.xml and other files are copied unchanged.
- **Greyscale:** a page without any colour is stored greyscale, which is about 5% smaller.
  Every pixel is checked, so this also catches scans saved as RGB; a single pixel that isn't
  exactly neutral keeps the page in colour, so nothing is lost. The run line shows how many
  pages were greyscale.
- **JPEG XL and AVIF:** realesrgan can't read these, so they go through the `decoders` from the
  config first (`djxl`, `avifdec`). A trailing ` (jxl)`, ` (avif)` or ` (webp)` tag is dropped
  from the name, since the pages are JPEG afterwards:
  `Vol 01 (jxl).cbz` → `Vol 01 (2x) (realesr-animevideov3).cbz`.
- **Safety:** each chapter is built in a temporary folder and a `.part` file, and moved into
  place only when every page made it. A failure, or Ctrl-C, leaves no output behind and never
  touches the original. `--rm` deletes the original only after a successful upscale.
- **Exit code:** 1 if any chapter failed. Errors include realesrgan's own last message.

Chapters run one at a time: realesrgan already uses the whole GPU. Decoding and JPEG encoding
use `workers` CPU cores.

### Models

The upstream zip includes:

| Model | Scales | |
|---|---|---|
| `realesr-animevideov3` | 2x, 3x, 4x | fast, made for anime/line art; the default |
| `realesrgan-x4plus-anime` | 4x | slower, sharper on illustrations |
| `realesrgan-x4plus` | 4x | general photos |

### Page format: JPEG or JPEG XL

With `-f jxl` (or `format: jxl`), pages are encoded straight from realesrgan's lossless output
with `cjxl` (`brew install jpeg-xl`), into `<name> (2x) (<model>) (jxl).cbz`. Tune it with
`jxl.args`; `-d` is the distance: 0 = lossless, 1 = visually lossless, higher = smaller.

On a 19-page chapter (12.0 MB of source JPEGs) upscaled 2×, scored with
[SSIMULACRA 2](https://github.com/cloudinary/ssimulacra2) against realesrgan's lossless output
(90+ looks identical, 80+ is very high quality):

| Pages | Size | Score (mean / worst page) | Time |
|---|---|---|---|
| JPEG q80 (default) | 17.8 MB | 83.6 / 79.9 | 13s |
| JPEG q80, then `mangathr convert` | 13.9 MB | 83.6 / 79.9 | 13s + convert |
| JPEG q90 | 23.9 MB | 87.3 / 84.8 | 13s |
| JXL `-d 0` (lossless) | 29.5 MB | 100 | 22s |
| JXL `-d 1` (default for jxl) | 16.2 MB | 87.9 / 87.0 | 22s |
| JXL `-d 1.5` | 13.1 MB | 86.4 / 84.8 | 20s |
| JXL `-d 2` | 11.1 MB | 83.8 / 81.3 | 22s |
| JXL `-d 3` | 8.7 MB | 80.3 / 76.4 | 25s |
| JXL `-d 1 -e 9` | 14.8 MB | 87.3 / 86.0 | 82s |

At the same quality JXL is about a third smaller than JPEG: `-d 2` matches JPEG q80 at 38%
less, and `-d 1` beats JPEG q90 at 32% less. The catch is that a lossy JXL can't be turned back
into a JPEG, while `mangathr convert`'s JXL can.

### Afterwards: JPEG XL from JPEG pages

To store JPEG pages as JPEG XL losslessly (about 20% smaller, and byte-for-byte reversible),
run mangathr's converter with `--rename`, which appends ` (jxl)`:

```sh
mangathr convert --rename ~/manga/Series
# Vol 01 (2x) (realesr-animevideov3).cbz → Vol 01 (2x) (realesr-animevideov3) (jxl).cbz
```

inkscale recognises those names, so they won't be upscaled again.

## Config

`~/.config/inkscale/config.yml` (or `$XDG_CONFIG_HOME/inkscale/config.yml`, `--config`, or
`$INKSCALE_CONFIG`). The file is optional; flags override it. All keys and their defaults are
in [examples/config.yml](examples/config.yml). Unknown keys are errors.

```yaml
realesrgan:
  command: ~/tools/realesrgan/realesrgan-ncnn-vulkan
  tile: 256          # lower this if the GPU runs out of memory on big pages
model: realesr-animevideov3
scale: 2
quality: 85
```
