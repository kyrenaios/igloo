# About Dialog Implementation Plan

**Goal:** An About dialog with an animated igloo, version, license and components.
**Spec:** `docs/superpowers/specs/2026-12-24-about-dialog-design.md`

## Review Focus

- Tiny windows: text and toggle stay usable; the igloo goes first.
- Animation stops when the dialog closes.
- Clicking a component neither closes the dialog nor hides the list.
- `A` typed in a message is just a letter.
- Dependencies change: a test fails.

## Tasks

- [x] **1. `internal/about`:** `const Version = "0.1.0"`, `Components() []Component`
  (`Name, Version, License string`) from an embedded `components.tsv`.
  `TestComponentsMatchBuild` compares it with `go list -deps`.
- [x] **2. `igloo --version`** prints `igloo 0.1.0`. Test: `TestVersion`.
- [x] **3. `internal/ui/about.go`:** `iglooArt(frame int) []string` and
  `aboutDialog(open bool, since time.Time) *dialog`. `dialog` gains `art` and
  `tab`; `upkeep` ticks while a dialog has art. Tests in `about_test.go`.
- [x] **4.** README and `?` help. Run everything, and look at the result.
