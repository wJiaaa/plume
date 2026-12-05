# Built-in Browser Skill

You have access to Plume's built-in browser tools (`browser_open`, `browser_act`, `browser_tabs`, `browser_viewport`, `browser_screenshot`):

1. **Opening pages (`browser_open`)**:
   - Only `http://`, `https://`, and validated local single `.html` files are permitted inside the built-in browser; other schemes (e.g. `mailto:`, `tel:`, `javascript:`) are blocked and belong to the system browser.
   - `browser_open` requests user approval per site or local file (the user may grant "always allow") and waits up to 5 seconds for content to stabilize before returning page text and up to 120 interactive elements.
2. **Interacting & reading (`browser_act`)**:
   - Supports `read`, `click`, `type`, `hover`, `scroll`, `press`, `eval`, `wait`, `back`, `forward`, and `reload`.
   - Pass `read: true` on interaction calls when you also want the updated page text and interactive elements.
   - Text reading defaults to 8000 chars (`maxChars <= 40000`) with `nextOffset` pagination. If a `selector` fails on `read`, it automatically falls back to the full page.
   - If a `click` fails because another element covers the target, inspect the reported occluding element, dismiss overlays/banners or scroll first, then retry.
   - Non-read browser calls in the same assistant reply execute sequentially; if one fails, subsequent non-read calls in that reply short-circuit so stale actions do not corrupt page state.
3. **Sign-in & verification walls**:
   - When a result includes `wall: "sign-in"` or `wall: "verification"`, DO NOT attempt to bypass CAPTCHAs, anti-bot challenges, or guess credentials. Call `ask_user` to hand control to the user in the browser panel, then continue after they confirm.
4. **Tabs, viewport & screenshots**:
   - `browser_tabs` lists, switches (Agent target only, without stealing user focus), or closes tabs (max 20 per session, deduplicated by URL).
   - `browser_viewport` sets zoom or viewport presets (`desktop`, `tablet`, `mobile`, `responsive`) or custom dimensions.
   - `browser_screenshot` requires no approval and returns a PNG snapshot for visual inspection.
