# Backlog

From a full code review (2026-12-29). Line numbers are as of v1.1.0 (e3783f4).

## Bugs

- [ ] **B1. `--rm` on a folder chapter deletes subfolders that were never copied.** `openChapter` skips subfolders, then `RemoveAll` runs on the original. `internal/core/chapter.go:152`, `internal/core/core.go:166`. Fix: copy subfolders across, or refuse `--rm` when there are any.
- [ ] **B2. `-d/--dest` flattens outputs.** Any two same-named volumes (`A/Vol 01.cbz`, `B/Vol 01.cbz`), or `v.cbz` alongside `v (jxl).cbz`, abort the whole run with a clash error. `internal/core/core.go:80-84,128`. Fix: see I2.
- [ ] **B3. macOS junk is treated as pages.** `__MACOSX/._001.jpg` and `._*` files pass `isImage`, realesrgan can't read them, and the chapter fails. `compare` pairs them too. `internal/core/chapter.go:22`. Fix: skip `__MACOSX/`, `._*`, `.DS_Store`, `Thumbs.db`.
- [ ] **B4. Ctrl-C is ignored at the `--rm` prompt, and a second Ctrl-C never force-quits.** `signal.NotifyContext` holds SIGINT for the whole run. `cmd/inkscale/main.go:37`, `internal/ui/ui.go:34`. Fix: call `stop()` once the context is cancelled.
- [ ] **B5. compare: zoom and pan reset on every page turn.** `resized` is computed but unused, and `show()` always calls `fit()`. `internal/core/compare.html:159-169`. Fix: re-fit only when the size changes.
- [ ] **B6. compare: frees a bitmap that's still on screen.** `show()` sets `st.i` and prunes before the new page loads. A jump followed by `S` or `,`/`.` in diff mode draws a closed ImageBitmap, and a failed load leaves the counter wrong. `internal/core/compare.html:150-157`.
- [ ] **B7. compare cache is bounded by count (16), not bytes.** Raw PNM at 4× colour is about 134 MB per page, so up to about 2 GB. `internal/core/compare.go:59`.
- [ ] **B8. `-L` resolves roots to their real paths.** Outputs land at the link target, and `--rm` deletes the real file behind a symlinked cbz. `internal/core/chapter.go:40`. Fix: keep link paths for output and removal.
- [ ] **B9. Minor:**
  - `--dry-run` still runs `MkdirAll(dest)` (`core.go:112`).
  - `~/` is only expanded for three keys, not `jxl.command` or decoders (`config.go:120`).
  - Config is validated before flags apply, so `format: png` plus `-f jpg` errors (`config.go:93`).
  - In jxl mode, a missing realesrgan output surfaces as cjxl's "exit status 1" (`core.go:384`).
  - A failed `--rm` marks the chapter ✗ and is never retried (`core.go:165-176`).
  - Stale "JPEG" comments remain (`core.go:2,61`), and `examples/config.yml:2` omits `-f`.

## Improvements

- [ ] **I1. CI test job on push and PR.** Docker currently publishes `:main` untested.
- [ ] **I2. Keep the relative folder structure under `--dest`.** A clash should fail one chapter, not the run. Fixes B2.
- [ ] **I3. Free temp space as you go.** `in/`, `up/` and `enc/` hold about three copies of a volume until the chapter ends, and `/tmp` is often tmpfs. Delete `in/` after `Run`, and delete each `up/` PNG once encoded.
- [ ] **I4. Decode GIF (stdlib) and BMP/TIFF (`x/image`) in Go.** They're in `imageExts` but fail with "no decoder".
- [ ] **I5. Make the dry run predict failures** (missing decoders, page and dest clashes) via a shared entry-split helper (see S4).
- [ ] **I6. compare:**
  - Natural page sort (`compare.go:114`).
  - Handle `pointercancel` (`compare.html:250`).
  - Keep zoom across same-size pages.
- [ ] **I7. `Confirm` should work when only stdout is piped.** It should check whether stdin is a TTY (`ui.go:25`).

## Simplification / YAGNI

- [ ] **S1.** Delete the dead collision check at `internal/core/core.go:292-296`.
- [ ] **S2.** Validate config once, after flags are applied. Drop the validation in `Load`. Fixes part of B9.
- [ ] **S3.** `sync.OnceValue(z.Close)` → `z.Close` (`chapter.go:177`).
- [ ] **S4.** `count()` (`core.go:240`) duplicates `chapter()`'s entry split. Use one helper.
- [ ] **S5.** Makefile: drop `-extldflags "-static"`, make `deps` `.PHONY`, and collapse the `DIST_DIRS` finds.
