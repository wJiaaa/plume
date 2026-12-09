---
name: mygo-maintenance
description: Maintain Go applications using github.com/egoist/mygo, including UI changes, crash fixes, and dependency upgrades. Apply MyGo-specific lifetime, identity, threading, and testing practices.
---

# MyGo app maintenance

Check the app's pinned MyGo version and existing conventions before changing APIs. Locate its source with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`; read `ui/doc.go` and relevant implementation comments. Read `docs/ui/migration.md` only for major-version upgrades, including minor-version bumps while on `0.x` (for example, `0.2.x` to `0.3.x`, or `1.x` to `2.x`). Confirm API availability against the pinned source.

The native UI rules below apply where the app uses package `ui`; preserve a web app's frontend and typed Go/TypeScript bindings.

## UI lifetime, identity, and reactivity (MyGo v1.0.0-beta.8 Retained Mode)

- Views mount once in Retained Mode and react via signals (`ui.Signal`, `ui.Memo`, `ui.Watch`, `ui.Effect`, `ui.Show`, `ui.DynamicOn`, `ui.Each`). Access the active window context via `ui.Current()` during build; never store `*ui.Context` in long-lived workers—capture `c.Services()` or `Window.Update` instead.
- Elements returned by constructors stay live across frames until their owning reactive scope unmounts. Capture handles with `.Ref(&el)` and read geometry/focus through `el.Bounds()`, `el.Size()`, `el.Focused()`, `el.FocusWithin()`. Bind `sz := el.Size()` once at mount time; never call `el.Size().Get()` repeatedly inside closures.
- Keep `Signal.Set` out of view build bodies and `ui.Effect` (use `ui.NewMemo` or `ui.Watch` callbacks; enforced by `go tool mygo vet .`). Never read `Signal.Get()` inside `Draw`/`DrawOver` callbacks (read `Peek()` and schedule repaints via `ui.Effect`/`ui.Watch` calling `el.Repaint()`).
- `ui.Watch` does not fire on initial mount—perform initial synchronization explicitly at mount when needed.
- `ui.OnFrame` stops the loop whenever the callback returns `false` even if `loop.Start()` was called inside it—create the loop once at mount and return a `needNextFrame` boolean to continue driving frames.
- Avoid destroying/rebuilding interactive controls via `ui.Dynamic` on click when they have native `.Tooltip(...)` (stable `nodeID` preserves `Tooltip.dismissed` so `KeyEscape` isn't swallowed by a re-opened tooltip).

## Plume MyGo v1.0.0-beta.8 Verified Pitfalls (CI-Enforced)

When editing Plume UI, overlays, terminals, drag lists, or desktop shell code, obey these verified MyGo 1.0 runtime contracts (enforced by `scripts/ci/check-mygo-pitfalls.sh`, `scripts/ci/check-theme-transitions.sh`, and `go tool mygo vet .`):

- **Build & test flags**: Always set `GOWORK=off` and pass `-trimpath=false` to `go test` so MyGo 1.0 call-site identity tracking works deterministically.
- **Style & theme safety**: Never construct non-zero `style.Color{...}` literals (use `style.RGB`/`RGBA`/`Hex` or `theme.Palette`); never pass negative `s.Px(-...)` to `s.Left/Top/Right/Bottom` (use `s.X`/`s.Y`); never call `c.SetTheme(...)` (let `theme.Resolver` track system appearance). On `terminal.View`, always configure both `Options.Theme` and `Options.DarkTheme` and update with `term.SetTheme(light, dark)`—never call `term.UseTheme(...)`.
- **Reduced motion & root stability**: Zero `ui.Animation{}` (`Duration == 0` without `Spring`) falls back to a **500ms Smooth spring**; use `theme.AnimateToOrJump` / `theme.AnimatePoseOrInstant` (and direct `ScrollState.Y` for instant scroll). Keep `p.Reduced = false` in root `DynamicOn` keys so toggling system ReduceMotion does not destroy `ui.List` scroll state; pass dynamic readers (`CollapseDynamic`, `NativeScrollOptions.ReducedFn`, `a.ReduceMotion()`) to motion-sensitive components.
- **Nested editor scroll (`Placer` Pass 2)**: `editor.View`/`DiffView` use `Placer`, so scroll dispatch runs in Pass 2 after outer ordinary `box.OnScroll` (Pass 1). Guard nested scroll pass-through with `kit.GuardNestedEditorScroll`.
- **Overlay stacking, `Modal()`, Popover & Toast safety**: Never attach `.Tooltip(...)` inside Toast cards (`coreOverlay`). Never pair `card.OnPressOutside` with a full-screen `backdrop.OnPress` (clicks on top-layer Toasts would dismiss the modal). Never attach `.Modal()` to invisible prewarm/leaving overlay frames (it makes the entire underlying window inert and breaks Hover/Accessibility). For popovers inside modals, prefer `overlay.Popover` (`ui.AttachTo` + `OnPressOutside`) over `ui.PopoverBase` (whose `layerOutside` lacks `layerSwallow` and leaks clicks to underlying modal backdrops).
- **Drag & tray contracts**: Stateful drags using `DragEnded()` must pair with `PressCanceled()`; never use single-frame `dx*dx+dy*dy` thresholds. Never register `mygo.Tray.OnClick` when `Menu:` is configured.

## Verification

- Reproduce UI failures with `ui.NewTester`. Exercise extra frames while elements disappear and return, plus relevant focus, typing, and shortcut behavior.
- Follow the tiered concurrent verification policy in `AGENTS.md` (all gates/tests use isolated temp dirs and can run concurrently across sessions without queuing):
  - **L1 default (5–15s per task)**: run `make check-fast` (parallel `gofmt`, single-pass `go tool mygo vet .`, static gates, conditional `TestRegressionSmoke`, and Go-cached changed subpackage tests). If touching concurrency primitives, `internal/plugin/`, `internal/core/agent/`, or `internal/app/state/`, add `make race-changed` (or `bash scripts/ci/check-fast.sh --race`) instead of full-repo `make race`.
  - **L2 shared/cross-domain edits**: add `make test` (parallel + Go cache) and `make race-changed`; if touching `internal/app/shell`, use `make test-shell` (multi-process sharded, ~20–28s) when full shell coverage is needed.
  - **L3 before merge/push**: run `make check`, `make merge-parity`, and `make build` when verifying macOS packaging (stop any existing single-instance `Plume.app` before launching the freshly built bundle). Leave full 135-package `make race` to major concurrent refactors or GitHub CI `macos-race`.
- Use `make snapshots` when changing UI layout/themes to render an 8-screen headless overview PNG under `build/visual-snapshots/overview.png`.
- For upgrades, preview with `go tool mygo migrate-ui .`, apply with `-write`, and review persistent identity/services, separately assigned keys and derived bound values manually. Verify affected API/lifecycle assumptions against the new pinned source and rerun relevant UI tests. Report remaining platform-specific verification limits.
