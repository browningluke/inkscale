# Backlog

What's left after the 2026-12-29 review. The fixed items were merged into main from the `fix/*` branches.

## Open

- [ ] **A failed `--rm` is never retried.** The chapter is marked ✗, and a re-run skips it because the output exists. A naive retry would delete a `v (jxl).cbz` that was never upscaled, because it maps to the same output as `v.cbz`. Needs a safe rule, e.g. retry only when the output's page count matches this original's.
- [ ] **Partial upscale of a folder chapter goes unmentioned.** For `Ch 01/` holding pages plus `extras/*.png`, `Ch 01` counts as a series, so only `extras/` is upscaled and Ch 01's own pages are left alone. Nothing is lost, but nothing says so either. Warn when a series folder holds loose images.
- [ ] **Flat `--dest` outputs from earlier versions aren't recognised.** After v1.1.0, `--dest` keeps the folder structure, so a library upscaled flat with v1.1.0 or earlier is upscaled again. Mention this in the next release's notes.

## Nits

- **compare:**
  - A failed load doesn't prune again, so one extra bitmap is held until the next page turn.
  - A failed first load leaves the position blank.
  - Drag doesn't filter by `pointerId` (multi-touch).
  - The cache is FIFO, not LRU, and doesn't count pages still decoding.
- **Config errors:** they no longer name the config file, because validation now runs after flags apply.
- **CI runs tests twice** on pushes to main (test.yml plus docker-publish's `workflow_call`).
