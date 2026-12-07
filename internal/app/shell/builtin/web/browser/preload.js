(() => {
  if (window.__plumeBrowserInstalled) return;

  const defineProp = Object.defineProperty;
  const stringifyJSON = JSON.stringify;
  const arrayFrom = Array.from;

  function lockBridgeProp(name, value) {
    try {
      defineProp(window, name, {
        value,
        writable: false,
        configurable: false,
        enumerable: false,
      });
    } catch (_) {}
  }

  lockBridgeProp("__plumeBrowserInstalled", true);

  let agentMode = false;
  let inspectMode = false;
  const dialogLog = [];
  let lastInspect = null;

  const nativeAlert = window.alert ? window.alert.bind(window) : () => {};
  const nativeConfirm = window.confirm ? window.confirm.bind(window) : () => false;
  const nativePrompt = window.prompt ? window.prompt.bind(window) : () => null;

  window.alert = function (msg) {
    if (agentMode) {
      dialogLog.push({ type: "alert", message: String(msg ?? "") });
      return;
    }
    return nativeAlert(msg);
  };
  window.confirm = function (msg) {
    if (agentMode) {
      dialogLog.push({ type: "confirm", message: String(msg ?? "") });
      return false;
    }
    return nativeConfirm(msg);
  };
  function drainDialogs() {
    if (!dialogLog.length) return [];
    return dialogLog.splice(0, dialogLog.length);
  }
  window.prompt = function (msg, defVal) {
    if (agentMode) {
      dialogLog.push({ type: "prompt", message: String(msg ?? "") });
      return defVal ?? "";
    }
    return nativePrompt(msg, defVal);
  };
  window.addEventListener("beforeunload", function (e) {
    if (agentMode) {
      e.stopImmediatePropagation();
      try { delete e.returnValue; } catch (_) {}
    }
  }, true);

  function setBrowserMode(isAgent) {
    agentMode = !!isAgent;
  }

  function isVisible(el) {
    if (!el || el.nodeType !== 1) return false;
    const style = window.getComputedStyle(el);
    if (!style || style.display === "none" || style.visibility === "hidden" || parseFloat(style.opacity || "1") <= 0.01) {
      return false;
    }
    // 后台未挂载视口（0x0）下跳过几何宽高检查，确保隐藏 WebView 仍能提取可见元素。
    if (window.innerWidth === 0 && window.innerHeight === 0) {
      return true;
    }
    const r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  }

  function cssPath(el) {
    if (!el || el.nodeType !== 1) return "";
    if (el.id) return "#" + CSS.escape(el.id);
    const parts = [];
    let cur = el;
    while (cur && cur.nodeType === 1 && parts.length < 5) {
      let seg = cur.tagName.toLowerCase();
      if (cur.id) {
        parts.unshift("#" + CSS.escape(cur.id));
        break;
      }
      if (cur.parentElement) {
        const sibs = arrayFrom(cur.parentElement.children).filter(c => c.tagName === cur.tagName);
        if (sibs.length > 1) {
          seg += ":nth-of-type(" + (sibs.indexOf(cur) + 1) + ")";
        }
      }
      parts.unshift(seg);
      cur = cur.parentElement;
    }
    return parts.join(" > ");
  }

  function collectWallSignals() {
    const inputs = [];
    const widgets = [];
    function scanDoc(doc, sameOriginFrame) {
      if (!doc) return;
      doc.querySelectorAll("input").forEach(inp => {
        inputs.push({
          type: (inp.getAttribute("type") || "text").toLowerCase(),
          name: inp.getAttribute("name") || "",
          id: inp.id || "",
          autocomplete: inp.getAttribute("autocomplete") || "",
          inputMode: inp.getAttribute("inputmode") || "",
          placeholder: inp.getAttribute("placeholder") || "",
          ariaLabel: inp.getAttribute("aria-label") || "",
          visible: isVisible(inp),
          inSameOrigin: sameOriginFrame,
        });
      });
      doc.querySelectorAll("iframe, div[class*='captcha'], div[class*='turnstile'], div[class*='geetest'], div[id*='captcha'], div[id*='tcaptcha'], div[class*='nc-container']").forEach(node => {
        const r = node.getBoundingClientRect();
        widgets.push({
          tag: node.tagName.toLowerCase(),
          src: node.getAttribute("src") || "",
          id: node.id || "",
          className: typeof node.className === "string" ? node.className : "",
          title: node.getAttribute("title") || "",
          text: (node.textContent || "").slice(0, 80),
          visible: isVisible(node),
          width: Math.round(r.width),
          height: Math.round(r.height),
        });
      });
      doc.querySelectorAll("iframe").forEach(fr => {
        try {
          if (fr.contentDocument) scanDoc(fr.contentDocument, true);
        } catch (_) {}
      });
    }
    scanDoc(document, false);
    return { url: location.href, title: document.title || "", inputs, widgets };
  }

  function showVirtualClick(x, y) {
    try {
      const ring = document.createElement("div");
      ring.style.cssText = `position:fixed;left:${x - 14}px;top:${y - 14}px;width:28px;height:28px;border-radius:50%;border:2px solid #2563eb;background:rgba(37,99,235,0.18);pointer-events:none;z-index:2147483647;transition:transform .28s ease,opacity .28s ease;transform:scale(.6);opacity:1;`;
      document.documentElement.appendChild(ring);
      requestAnimationFrame(() => {
        ring.style.transform = "scale(1.45)";
        ring.style.opacity = "0";
      });
      setTimeout(() => ring.remove(), 320);
    } catch (_) {}
  }

  function readSnapshot(selector, offset, maxChars) {
    if (!document.body && !document.documentElement) return "";
    let root = document.body || document.documentElement;
    let fallbackFullPage = false;
    if (selector) {
      try {
        const found = document.querySelector(selector);
        if (found) root = found;
        else fallbackFullPage = true;
      } catch (_) {
        fallbackFullPage = true;
      }
    }
    const fullText = (root && root.innerText ? root.innerText : "").trim();
    if (document.readyState === "loading" && fullText.length === 0) {
      return "";
    }
    const chars = arrayFrom(fullText);
    const totalChars = chars.length;
    const off = Math.max(0, offset | 0);
    const limit = Math.min(40000, Math.max(1, (maxChars | 0) || 8000));
    const slice = chars.slice(off, off + limit).join("");
    const nextOffset = off + limit < totalChars ? off + limit : 0;

    const interactiveSel = "a[href],button,input,textarea,select,[role='button'],[role='link'],[tabindex]:not([tabindex='-1'])";
    const elements = [];
    const nodes = document.querySelectorAll(interactiveSel);
    for (let i = 0; i < nodes.length && elements.length < 120; i++) {
      const el = nodes[i];
      if (!isVisible(el)) continue;
      elements.push({
        index: elements.length,
        tag: el.tagName.toLowerCase(),
        role: el.getAttribute("role") || "",
        type: el.getAttribute("type") || "",
        text: (el.innerText || el.value || el.getAttribute("aria-label") || el.getAttribute("placeholder") || "").trim().slice(0, 120),
        selector: cssPath(el),
        href: el.getAttribute("href") || "",
        disabled: !!el.disabled,
      });
    }
    return stringifyJSON({
      url: location.href,
      title: document.title || "",
      text: slice,
      totalChars,
      offset: off,
      nextOffset,
      fallbackFullPage,
      elements,
      dialogs: drainDialogs(),
      wallSignals: collectWallSignals(),
    });
  }

  function performAct(req) {
    const out = performActInner(req);
    const dialogs = drainDialogs();
    if (dialogs.length > 0) {
      out.dialogs = dialogs;
    }
    return stringifyJSON(out);
  }

  function performActInner(req) {
    const action = (req && req.action) || "";
    if (action === "click" || action === "hover" || action === "type") {
      let el = null;
      let cx = req.x || 0, cy = req.y || 0;
      if (req.selector) {
        el = document.querySelector(req.selector);
        if (!el) return { ok: false, message: "element not found: " + req.selector };
        el.scrollIntoView({ block: "center", inline: "center" });
        const r = el.getBoundingClientRect();
        cx = Math.round(r.left + r.width / 2);
        cy = Math.round(r.top + r.height / 2);
      } else {
        el = document.elementFromPoint(cx, cy);
        if (!el) return { ok: false, message: "no element at point" };
      }
      if (action === "click") {
        const hit = document.elementFromPoint(cx, cy);
        if (hit && hit !== el && !el.contains(hit) && !hit.contains(el)) {
          return {
            ok: false,
            occluded: true,
            occludedBy: hit.tagName.toLowerCase() + (hit.className ? "." + String(hit.className).trim().split(/\s+/).join(".") : ""),
            occludedSelector: cssPath(hit),
          };
        }
        showVirtualClick(cx, cy);
        el.focus && el.focus();
        el.click();
        return { ok: true, message: "clicked " + cssPath(el) };
      }
      if (action === "hover") {
        el.dispatchEvent(new MouseEvent("mouseover", { bubbles: true, clientX: cx, clientY: cy }));
        el.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true, clientX: cx, clientY: cy }));
        return { ok: true, message: "hovered " + cssPath(el) };
      }
      if (action === "type") {
        el.focus && el.focus();
        if ("value" in el) {
          el.value = String(req.text ?? "");
          el.dispatchEvent(new Event("input", { bubbles: true }));
          el.dispatchEvent(new Event("change", { bubbles: true }));
        }
        return { ok: true, message: "typed into " + cssPath(el) };
      }
    }
    if (action === "scroll") {
      window.scrollBy(req.dx || 0, req.dy || 0);
      return { ok: true, message: "scrolled" };
    }
    if (action === "press") {
      const target = document.activeElement || document.body;
      const key = req.key || "Enter";
      target.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true }));
      target.dispatchEvent(new KeyboardEvent("keyup", { key, bubbles: true }));
      return { ok: true, message: "pressed " + key };
    }
    if (action === "eval") {
      if (!agentMode) {
        return { ok: false, message: "eval disabled outside approved agent mode" };
      }
      try {
        const val = (0, eval)(String(req.script || ""));
        return { ok: true, value: val };
      } catch (err) {
        return { ok: false, message: String(err) };
      }
    }
    return { ok: false, message: "unsupported action: " + action };
  }

  let hoverBox = null;
  function ensureHoverBox() {
    if (hoverBox) return hoverBox;
    hoverBox = document.createElement("div");
    hoverBox.style.cssText = "position:fixed;pointer-events:none;z-index:2147483646;border:2px solid #2563eb;background:rgba(37,99,235,0.12);display:none;";
    document.documentElement.appendChild(hoverBox);
    return hoverBox;
  }
  function onInspectMove(e) {
    if (!inspectMode) return;
    const el = document.elementFromPoint(e.clientX, e.clientY);
    if (!el || el === hoverBox) return;
    const r = el.getBoundingClientRect();
    const b = ensureHoverBox();
    b.style.display = "block";
    b.style.left = r.left + "px";
    b.style.top = r.top + "px";
    b.style.width = r.width + "px";
    b.style.height = r.height + "px";
  }
  function setInspect(on) {
    inspectMode = !!on;
    if (hoverBox) hoverBox.style.display = "none";
    if (inspectMode) {
      lastInspect = null;
      document.addEventListener("mousemove", onInspectMove, true);
      document.addEventListener("click", onInspectClick, true);
    } else {
      document.removeEventListener("mousemove", onInspectMove, true);
      document.removeEventListener("click", onInspectClick, true);
    }
  }
  function onInspectClick(e) {
    if (!inspectMode) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    const el = document.elementFromPoint(e.clientX, e.clientY);
    if (!el || el === hoverBox) return;
    const cs = window.getComputedStyle(el);
    const r = el.getBoundingClientRect();
    lastInspect = {
      url: location.href,
      title: document.title || "",
      selector: cssPath(el),
      tag: el.tagName.toLowerCase(),
      text: (el.innerText || "").trim().slice(0, 300),
      outerHTML: (el.outerHTML || "").slice(0, 1200),
      styles: {
        display: cs.display,
        color: cs.color,
        backgroundColor: cs.backgroundColor,
        fontSize: cs.fontSize,
        fontFamily: cs.fontFamily,
        padding: cs.padding,
        margin: cs.margin,
        width: Math.round(r.width) + "px",
        height: Math.round(r.height) + "px",
      },
    };
    setInspect(false);
  }
  function popInspect() {
    if (!lastInspect) return "";
    const out = stringifyJSON(lastInspect);
    lastInspect = null;
    return out;
  }

  lockBridgeProp("__plumeBrowserSetMode", setBrowserMode);
  lockBridgeProp("__plumeReadSnapshot", readSnapshot);
  lockBridgeProp("__plumeAct", performAct);
  lockBridgeProp("__plumeSetInspect", setInspect);
  lockBridgeProp("__plumePopInspect", popInspect);
  lockBridgeProp("__plumeDrainDialogs", function () { return stringifyJSON(drainDialogs()); });
})();
