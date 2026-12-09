---
name: mygo-maintenance
description: Maintain Go applications using github.com/egoist/mygo, including UI changes, crash fixes, and dependency upgrades. Apply MyGo-specific signal, lifetime, threading, and testing practices.
---

# MyGo app maintenance

Check the app's pinned MyGo version and existing conventions before changing APIs. Locate its source with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`; read `ui/doc.go` and relevant implementation comments. Read `docs/ui/migration.md` only for major-version upgrades, including minor-version bumps while on `0.x` (for example, `0.2.x` to `0.3.x`, or `1.x` to `2.x`). Confirm API availability against the pinned source.

The native UI rules below apply where the app uses package `ui`; preserve a web app's frontend and typed Go/TypeScript bindings.

## Views, signals and identity

- A view (`func()`) runs once, as its window opens, and a component is a plain function that runs once, as its elements are made. Elements go into the current parent: the window's root, or the element whose `Children`, `Show`, `For` or `Dynamic` function runs. Making one in a handler, a goroutine, `init` or a package variable panics; change a signal and let `Show`, `For` or `Dynamic` make it.
- State lives in signals: `ui.NewSignal` for comparable values, `ui.NewSignalFunc(v, equal)` for slices, maps and structs holding them (with an equal function, `Set` a copy, never the slice mutated in place), `ui.NewMemo` for values derived from others. State local to a component is made in it; state that outlives it or that several share lives in signals of the app's model, passed to the components that show it.
- A signal read in a component's body, outside a property's function, is read once and never updates. Give the property the signal, a memo or a function (`ui.Text(title)`, `ui.Textf("%d", count)`, `.Style(s.Width(w))`, `.Style(s.Dynamic(func() s.Attr {…}))`, `.Disabled(func() bool {…})`), or read it in `Show`, `For`, `Dynamic`, `ui.Effect` or `ui.Watch`. `Peek` reads once on purpose, as a handler reading the state it acts on does.
- A plain `if` or `for` in a component decides once. Structure that changes is `ui.Show`, `ui.For` and `ui.Dynamic` (keep it small: it makes its elements anew on every change). `For` keys come from the item (an ID), never a constant or the item's address; keep a row's mutable fields in signals of their own so an edit updates only what shows them. Long collections take `ui.List`, `ui.Table`, `ui.Tree` or `ui.GridView`, which make only the rows in view.
- A `ui.Element` lasts as long as its element: keep it in a variable or with `.Ref(&el)` to call `Focus`, `Bounds` or `Repaint` from handlers. Its methods do nothing once the element is gone; `Valid()` tells.
- The window's services (theme, clock, clipboard, toasts, `OpenURL`, `Post`, `Size`, `WindowActive`…) are methods of `c := ui.Current()`, taken in the view or a handler, effect or timer. Never call `ui.Current()` in a goroutine or `init`.

## Input and actions

- Actions are handlers: `OnClick`, `OnSubmit`, `OnKey`, `OnHover`, `OnFocus`, `OnPointer`, and `ui.Shortcut(mods, key, fn)` for keys anywhere in the window. They run on the main thread between frames, batched: what their changes wake runs once before the next frame.
- Widgets that edit a value take its signal and write the user's edits to it (`ui.TextInput(draft)`, `ui.Checkbox(done, "Done")`, `ui.Slider(volume, 0, 1)`). React to a change with a binding, a memo, `ui.Effect` or `ui.Watch`, not with a handler of the widget.
- Interactive looks are state attributes (`s.Hover(…)`, `s.Pressed(…)`, `s.Focused(…)`, `s.Disabled(…)`, `s.Checked(…)`, and `s.GroupHover(…)` under an `Element.Group`), which change without running any binding.

## State, work, and rendering

- Write signals in handlers. Never set one while a binding runs (a property's function, a memo): it loops or glitches. Derive values with `ui.NewMemo` rather than an effect copying one signal into another.
- `ui.Effect` is for what the interface does outside itself, as saving or logging; what an element shows is a binding. `ui.OnCleanup` stops what a component, a `Show` branch or a `For` row started, as it goes; `ui.Untrack` reads without following.
- Keep slow I/O and expensive computation off the main thread. Take `c := ui.Current()` before starting a goroutine and change signals through `c.Post(func() {…})`, or `Window.Update` outside a view; never set a signal from a goroutine. Cancel obsolete jobs (in `ui.OnCleanup`) or reject stale results after source changes or window closure.
- `Draw` callbacks only paint and follow no signal: read with `Peek`, and call `el.Repaint()` from an `Effect` or `Watch` when what they paint changes. Prefer MyGo widgets/base widgets to preserve keyboard, focus, disabled, and accessibility behavior.
- Style with attributes of package `style` (imported as `s`): `.Style(s.Padding(8), s.Gap(4))`, bundles made once with `s.Of(…)` (package variables; later attributes win), and the theme's `s.Palette` colors, which follow the theme. Zero means zero: `s.Width(0)` is no width. An attribute given a signal, memo or function follows it (`s.Width(w)`), and `s.When(cond, …)` switches attributes on. Follow the app's theme and sizing conventions.

## Verification

- Reproduce UI failures with `ui.NewTester`: click, type and press shortcuts as a user would, advance its clock with `Advance` (never sleep; it starts at a fixed time, `time.Unix(1_000_000, 0)`, and every step adds a 16 ms frame), exercise elements disappearing and returning, and check that `tt.Untracked()` is empty (signals read once, outside any binding) and `tt.StaticEffects()` too (a `Watch` or `Effect` that read no signal, as one returning on a plain Go value first, never runs again).
- Run targeted regression tests, `go tool mygo vet .` for signal reads outside bindings, elements made outside views and other native UI mistakes, and `CGO_ENABLED=0 go test ./...`. Use race checks when changing shared state, and inspect rendered output or the native app when changing layout/platform behavior, respecting the user's verification preferences.
- For upgrades, preview with `go tool mygo migrate-ui .`, apply with `-write`, then work through the `// TODO(mygo 1.0)` comments it leaves (state to move into signals, `if`/`for` to turn into `ui.Show`/`ui.For`, removed APIs) and run `go tool mygo vet .`. Verify affected API/lifecycle assumptions against the new pinned source and rerun relevant UI tests. Report remaining platform-specific verification limits.

## Plume MyGo v1.0.0-beta.8 Verified Pitfalls (CI-Enforced)

The Plume-specific contracts below are enforced by `scripts/ci/check-mygo-pitfalls.sh`, `scripts/ci/check-theme-transitions.sh`, and `go tool mygo vet .`:

- **Build & test flags**: Always set `GOWORK=off` and pass `-trimpath=false` to `go test` so MyGo 1.0 call-site identity tracking stays deterministic.
- **Zero-rebuild theme & locale**: Bind window palettes via `theme.Bind(palRes)` (synced to `c.SetThemes` for `s.Palette.*`); UI builders never accept a naked `p theme.Palette` value param—read via `theme.Reader()` / `theme.Peek()` + `theme.ColorOf` / `theme.StyleOf` / `s.Palette.*` (use `theme.With` / `theme.ThemedBox` for local previews or custom-palette unit tests). Never call `c.Locale()` / `i18n.Locale()` directly in mounted build bodies (sets `e.langInBody=true` and forces full-tree rebuilds on locale switch); read locale inside reactive closures, `ui.NewMemo`, `ui.Watch`, or `ui.DynamicOn` keys.
- **Style, theme & terminal safety**: Never construct non-zero `style.Color{...}` literals (use `style.RGB`/`RGBA`/`Hex` or `theme.Palette`); never pass negative `s.Px(-...)` to `s.Left/Top/Right/Bottom` (use `s.X`/`s.Y`); never pass dynamic color functions inside `s.Hover`/`s.Pressed`/`s.When`/`s.Enter`/`s.Exit` (wrap in `s.Dynamic`); never call `c.SetTheme(...)`; never write bare `.Transition(`/`.Cache()`/`el.AnimateColor`/`p.Dark`; never call `win.Invalidate()`. On `terminal.View`, configure both `Options.Theme` and `Options.DarkTheme` and call `term.SetTheme(light, dark)`—never `term.UseTheme(...)`.
- **Reactive signal, `ui.Watch`, `ui.OnFrame` & `ui.List` contracts**: Never call `Signal.Set` or synchronous `Signals.Notify(...)` inside build bodies or `ui.Effect` (use `ui.NewMemo`, `ui.Watch`, or `c.Post`); never write `*Rects[...]` or call `Signal.Get()` inside `Draw`/`DrawOver` (use `Peek()` + `theme.RepaintOn` and `el.Bounds()`); bind `sz := el.Size()` once at mount. In `mygo@v1.0.0-beta.8`, `ui.Watch` fires synchronously once on initial mount with `(initVal, zero)` (add a `first := true` guard when only subsequent changes matter). `ui.OnFrame` stops the loop whenever the callback returns `false`. Memoize `ui.List` item slices with `ui.NewMemoFunc` structural equality so unrelated domain notifications do not clear virtual height caches.
- **Reduced motion, nested scroll, overlays & 3-layer shortcuts**: Zero `ui.Animation{}` falls back to a 500ms Smooth spring—use `theme.AnimateToOrJump` / `theme.AnimatePoseOrInstant` and reactive `theme.Reduced()` / `theme.ReducedOf(r)` / `a.ReduceMotion()` (never static `p.Reduced`). Guard nested `editor.View`/`DiffView` scroll (`Placer` Pass 2) with `kit.GuardNestedEditorScroll`. Never attach `.Tooltip(...)` inside Toast cards; never pair `card.OnPressOutside` with a full-screen `backdrop.OnPress`; never attach `.Modal()` to invisible prewarm/leaving overlay frames (reopenable persistent modals use `theme.MountModalGuardLayer` + `theme.DialogReopenGen` for focus return). Never use `.OnShortcut(0, ui.KeyEscape, ...)` in production UI—use 3-layer consumption: control `OnKey` → overlay `.OverlayShortcut(0, ui.KeyEscape, ...)` → `ui.Show`-gated `ui.Shortcut`. Stateful drags using `DragEnded()` must pair with `PressCanceled()`; never register `mygo.Tray.OnClick` when `Menu:` is configured.

## Plume Tiered Verification

- **L1 default (5–15s)**: `make check-fast` (+ `make race-changed` when touching concurrency, `internal/plugin/`, `internal/core/agent/`, or `internal/app/state/`).
- **L2 shared/cross-domain**: `make check-fast` + `make test` + `make race-changed` (+ `make test-shell` when shell coverage is needed; `make check-sdk` when touching `pkg/` / `internal/plugin/` / `scripts/ci/`).
- **L3 before merge/push**: `make check` + `make merge-parity` (+ `make snapshots` for UI overview PNG and `python3 scripts/e2e/bg_driver.py smoke` for zero-interference background E2E).
