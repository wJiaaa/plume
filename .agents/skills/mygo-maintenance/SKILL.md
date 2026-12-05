---
name: mygo-maintenance
description: Maintain Go applications using github.com/egoist/mygo, including UI changes, crash fixes, and dependency upgrades. Apply MyGo-specific lifetime, identity, threading, and testing practices.
---

# MyGo app maintenance

Check the app's pinned MyGo version and existing conventions before changing APIs. Locate its source with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`; read `ui/doc.go` and relevant implementation comments. Read `docs/ui/migration.md` only for major-version upgrades, including minor-version bumps while on `0.x` (for example, `0.2.x` to `0.3.x`, or `1.x` to `2.x`). Confirm API availability against the pinned source.

The native UI rules below apply where the app uses package `ui`; preserve a web app's frontend and typed Go/TypeScript bindings.

## UI lifetime and identity

- Views receive a stable `*ui.Context` for their window. `Children(func())` shares it and changes its parent scope during the callback. Keep Context out of app state and workers; capture `c.Services()` for persistent clipboard/URL callbacks and background redraws.
- Constructors return checked `ui.Element` values. Elements and custom parts expire before the next build pass, including another pass in the same frame. Store app data, widget state and `ui.Handle`, never an element or parts. Zero elements are safe and `Valid()` is a quiet check; stale operations panic in development/Tester and become empty results or no-ops in production. Fix the ownership rather than relying on validity guards or recovery.
- Bind persistent identity with `.Bind(&handle)`. `handle.Focused(c)` and `FocusWithin(c)` read committed focus independently of construction order. `handle.Focus(c)` requests focus and waits while hidden; `SelectAll(c)` also selects all of a text input's text; `CancelFocus(c)` cancels it. Handles support several windows; select one with its Context, and keep widget state separate per window.
- Use `.FocusBind(&a.pane, files)` when app data should request focus. The field holds desired focus; `ui.FocusedValue(c, &a.pane)` reads actual focus while a hidden target waits. Use a comparable field, unique target values and its zero value for no focus.
- Use `handle.Bounds(c)` for committed geometry in input callbacks. `c.Resolve(handle)` returns only the current build's element. Do not capture an element in a later input callback to query its bounds.
- Give controls stable, unique identity before construction with `c.Key(key)`, including stateful widgets. Container `.Key(key)` must precede children and local state. Configure fluent lists before `.Rows`; use `.ItemKey` for stable item identity and `ui.ListRow.Selected()`/`ListFocused()`/`Hovered()`/`Pressed()`/`PointerPosition()` for row styling, rather than `Hovered()`/`Pressed()` on an element inside the row, which takes the row's click.

## Input and actions

- Bound values update after construction and configuration. `Changed`/`Submitted` notices appear in the following build pass. Bind directly to persistent model fields when possible. A local value recomputed each pass loses the edit before its notice; write derived checkbox or segmented values back in `OnClick`, after that build's bound input updates them.
- `OnClick`/`OnShortcut` run after construction and bound input; `OnChange`/`OnSubmit` observe the rebuilt view's notices. Prefer deferred actions when changing a collection being built. `Clicked()` and shortcut queries remain supported for local interactions.
- Declare scoped commands with `handle.OnShortcut(c, mods, key, fn)`, before or after Bind. Only an enabled control present in the current build takes its command. Use `c.OnShortcut` for commands in the current parent scope.

## State, work, and rendering

- Views may rebuild several times for one event. Trigger external side effects through handled actions or explicit guarded jobs, not unconditional rendering code.
- Keep slow I/O and expensive computation off the UI thread. Publish results through `Window.Update`; it is asynchronous. `Invalidate` requests redraws without synchronizing model writes. Cancel obsolete jobs or reject stale results after source changes or window closure.
- Keep drawing callbacks limited to painting; they can run repeatedly. Prefer MyGo widgets/base widgets to preserve keyboard, focus, disabled, and accessibility behavior. Follow the app's theme and sizing conventions.

## Plume MyGo v0.10.0 Verified Pitfalls (CI-Enforced)

When editing Plume UI, overlays, terminals, drag lists, or desktop shell code, obey these verified MyGo v0.10.0 runtime contracts (enforced by `scripts/ci/check-mygo-pitfalls.sh`):

- **Terminal theming**: Never call `term.UseTheme(...)` on a `terminal.View`-backed terminal (`terminal/view.go` overwrites it every frame from `Options.Theme`/`DarkTheme`). Always pass both `Theme` and `DarkTheme` in `terminal.Options` and call `term.SetTheme(light, dark)` during theme transitions.
- **Reduced motion / instant animations**: A zero `ui.Animation{}` (`Duration == 0` without `Spring`) does **not** jump instantly in MyGo—it falls back to a **500ms default Smooth spring**. Never pass `ui.Animation{}` or `Duration: 0` (without `Spring`) to `AnimateTo`, `AnimatePose`, or `ScrollTo`. Use `theme.AnimateToOrJump`, `theme.AnimatePoseOrInstant` (or root `animateToOrJump`/`animatePoseOrInstant`), and set `ScrollState.Y` directly for instant scroll.
- **Overlay stacking & Toast safety**: `ui.ToastViewportBase` renders inside `coreOverlay`—never attach `.Tooltip(...)` to controls inside Toast cards. For full-screen modal overlays that already have a `backdrop.Pressed()` handler, never also check `card.PressedOutside()`, or clicking a top-layer Toast will dismiss the modal underneath.
- **List dragging (`Dragged()` 0px click contract)**: During pointer drag, `rt.hover` stays frozen on the press target, `Dragged()` returns single-frame deltas, and a **0px click immediately yields `Dragged() -> held=true` on press while releasing in place leaves both `DragEnded()` and `PressCanceled()` false**. Always accumulate deltas, collect full-list `frameRects` before hit-testing `(X, Y)` bounds so downward dragging works, clear drag state on the `!held` branch (plus `PressCanceled()` and target-missing guards), and guard `el.Clicked()` synchronously with a local `dragSuppressed` boolean.
- **Tray menu contract**: `mygo.Tray.OnClick` only fires when `Menu` is omitted; never register `OnClick` on a tray that also configures `Menu:`.

## Verification

- Reproduce UI failures with `ui.NewTester`. Exercise extra frames while elements disappear and return, plus relevant focus, typing, and shortcut behavior.
- Follow the tiered concurrent verification policy in `AGENTS.md` (all gates/tests use isolated temp dirs and can run concurrently across sessions without queuing):
  - **L1 default (5–15s per task)**: run `make check-fast` (parallel `gofmt`, single-pass `go tool mygo vet .`, static gates, conditional `TestRegressionSmoke`, and Go-cached changed subpackage tests). If touching concurrency primitives, `internal/plugin/`, `internal/core/agent/`, or `internal/app/state/`, add `make race-changed` (or `bash scripts/ci/check-fast.sh --race`) instead of full-repo `make race`.
  - **L2 shared/cross-domain edits**: add `make test` (parallel + Go cache) and `make race-changed`; if touching `internal/app/shell`, use `make test-shell` (multi-process sharded, ~20–28s) when full shell coverage is needed.
  - **L3 before merge/push**: run `make check`, `make merge-parity`, and `make build` when verifying macOS packaging (stop any existing single-instance `Plume.app` before launching the freshly built bundle). Leave full 135-package `make race` to major concurrent refactors or GitHub CI `macos-race`.
- Use `make snapshots` when changing UI layout/themes to render an 8-screen headless overview PNG under `build/visual-snapshots/overview.png`.
- For upgrades, preview with `go tool mygo migrate-ui .`, apply with `-write`, and review persistent identity/services, separately assigned keys and derived bound values manually. Verify affected API/lifecycle assumptions against the new pinned source and rerun relevant UI tests. Report remaining platform-specific verification limits.
