(() => {
  if (window.__plumePreviewInstalled) return;
  const defineProp = Object.defineProperty;
  const stringifyJSON = JSON.stringify;
  function lockProp(name, value) {
    try {
      defineProp(window, name, { value, writable: false, configurable: false, enumerable: false });
    } catch (_) {}
  }
  lockProp("__plumePreviewInstalled", true);

  const diag = { exceptions: [], consoleErrors: [] };
  lockProp("__plumeDiag", diag);

  window.addEventListener("error", (e) => {
    diag.exceptions.push(String(e && (e.message || e.error) || "runtime error"));
    postBridge({ type: "error", message: String(e && e.message || "runtime error") });
  });
  window.addEventListener("unhandledrejection", (e) => {
    const msg = e && e.reason ? String(e.reason) : "unhandled promise rejection";
    diag.exceptions.push(msg);
    postBridge({ type: "error", message: msg });
  });
  const origConsoleErr = console.error ? console.error.bind(console) : () => {};
  console.error = function (...args) {
    diag.consoleErrors.push(args.map(a => {
      try { return typeof a === "string" ? a : stringifyJSON(a); } catch (_) { return String(a); }
    }).join(" "));
    return origConsoleErr(...args);
  };

  let lastTrustedGestureAt = 0;
  function markTrusted(e) {
    if (e && e.isTrusted) lastTrustedGestureAt = Date.now();
  }
  document.addEventListener("click", markTrusted, true);
  document.addEventListener("submit", markTrusted, true);
  document.addEventListener("pointerup", markTrusted, true);

  function postBridge(payload) {
    try {
      return fetch("/__plume_bridge", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: stringifyJSON(payload),
      });
    } catch (_) {
      return Promise.resolve();
    }
  }

  let currentState = window.__PLUME_INITIAL_STATE__ && typeof window.__PLUME_INITIAL_STATE__ === "object"
    ? window.__PLUME_INITIAL_STATE__
    : {};
  let tweakCallback = null;

  lockProp("__plumeApplyTweaks", function (values) {
    if (typeof tweakCallback === "function") {
      try { tweakCallback(values); } catch (err) {
        diag.exceptions.push(String(err));
      }
    }
  });

  // 内容自身的高度：量正文里实际画出来的东西，而不是视口高度，避免把留白也算进去。
  function contentHeight() {
    const body = document.body;
    if (!body) return 0;
    const range = document.createRange();
    range.selectNodeContents(body);
    const box = range.getBoundingClientRect();
    if (!box.width && !box.height) return 0;
    const cs = getComputedStyle(body);
    const pad = (v) => parseFloat(v) || 0;
    return Math.ceil(box.height + pad(cs.paddingTop) + pad(cs.paddingBottom) + pad(cs.marginTop) + pad(cs.marginBottom));
  }

  function shown(el) {
    for (let n = el; n && n.nodeType === 1; n = n.parentElement) {
      const cs = getComputedStyle(n);
      if (cs.display === "none" || cs.visibility === "hidden" || Number(cs.opacity) < 0.05) return false;
      if (n.getAttribute("aria-hidden") === "true") return false;
    }
    return true;
  }

  function describe(el) {
    const cls = typeof el.className === "string" && el.className.trim() ? "." + el.className.trim().split(/\s+/)[0] : "";
    return el.tagName.toLowerCase() + (el.id ? "#" + el.id : cls);
  }

  function widestElement() {
    let worst = null;
    let right = window.innerWidth + 1;
    for (const el of Array.from(document.body ? document.body.querySelectorAll("*") : []).slice(0, 2000)) {
      const r = el.getBoundingClientRect();
      if (r.width > 0 && r.right > right) {
        right = r.right;
        worst = el;
      }
    }
    return worst ? describe(worst) : "";
  }

  // 两段看得见的文字互相盖住一半以上才算重叠，紧挨着或轻微相交不算。
  function overlappingText() {
    const leaves = [];
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    while (leaves.length < 160 && walker.nextNode()) {
      const text = walker.currentNode.nodeValue.trim();
      const el = walker.currentNode.parentElement;
      if (!text || !el || /^(script|style|option|title|desc)$/i.test(el.tagName) || !shown(el)) continue;
      const range = document.createRange();
      range.selectNodeContents(walker.currentNode);
      const box = range.getBoundingClientRect();
      if (box.width > 1 && box.height > 1) leaves.push({ text: text.slice(0, 24), box });
    }
    const out = [];
    for (let i = 0; i < leaves.length && out.length < 3; i++) {
      for (let j = i + 1; j < leaves.length && out.length < 3; j++) {
        const a = leaves[i].box;
        const b = leaves[j].box;
        const w = Math.min(a.right, b.right) - Math.max(a.left, b.left);
        const h = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
        if (w <= 0 || h <= 0) continue;
        if (w * h > 0.5 * Math.min(a.width * a.height, b.width * b.height)) {
          out.push(stringifyJSON(leaves[i].text) + " / " + stringifyJSON(leaves[j].text));
        }
      }
    }
    return out;
  }

  function painted(el) {
    if (/^(svg|canvas|img|video|input|button|select|textarea)$/i.test(el.tagName)) return true;
    const box = el.getBoundingClientRect();
    if (box.width < 2 || box.height < 2) return false;
    const cs = getComputedStyle(el);
    return cs.backgroundImage !== "none" || !/^(transparent|rgba\(.*, 0\))$/.test(cs.backgroundColor) || parseFloat(cs.borderTopWidth) > 0;
  }

  function isBlank() {
    const body = document.body;
    if (!body || contentHeight() < 8) return true;
    if (body.innerText.trim()) return false;
    return !Array.from(body.querySelectorAll("*")).slice(0, 400).some((el) => painted(el) && shown(el));
  }

  // 复制和导出时代表这个页面的文字；页面自己给出说明时用它的。
  function plainText() {
    try {
      const own = typeof window.__plumeCopyText === "function" ? window.__plumeCopyText() : "";
      const text = String(own || (document.body ? document.body.innerText : ""));
      return text.replace(/[ \t]+\n/g, "\n").replace(/\n{3,}/g, "\n\n").trim().slice(0, 8000);
    } catch (_) {
      return "";
    }
  }

  lockProp("__plumeMeasure", function () {
    const docEl = document.documentElement;
    const body = document.body;
    const width = Math.max(docEl ? docEl.scrollWidth : 0, body ? body.scrollWidth : 0, window.innerWidth || 0);
    const height = Math.max(docEl ? docEl.scrollHeight : 0, body ? body.scrollHeight : 0, window.innerHeight || 0);
    const viewportWidth = window.innerWidth || 0;
    return stringifyJSON({
      width,
      height,
      viewportWidth,
      viewportHeight: window.innerHeight || 0,
      contentHeight: contentHeight(),
      blank: isBlank(),
      text: plainText(),
      widest: width > viewportWidth + 1 ? widestElement() : "",
      overlaps: body ? overlappingText() : [],
      exceptions: diag.exceptions.slice(0, 20),
      consoleErrors: diag.consoleErrors.slice(0, 20),
    });
  });

  // 网页嵌在正文里时由外层决定它有多高，所以内容高度一变就上报。
  // 用 100vh 撑开的网页会跟着外层一起长，发现它只是在追视口就停下，不会越撑越高。
  let sentHeight = 0;
  let sentViewport = 0;
  let sizeTimer = 0;
  let chasing = 0;
  function reportSize() {
    sizeTimer = 0;
    const h = contentHeight();
    const viewport = window.innerHeight || 0;
    // 刚放进界面时宽度还没给到，这时量出来的高度是一字一行的结果，等有了真实宽度再报。
    if ((window.innerWidth || 0) < 160) return;
    if (h <= 0 || Math.abs(h - sentHeight) < 1) return;
    const grew = h - sentHeight;
    chasing = sentHeight && grew > 0 && Math.abs(grew - (viewport - sentViewport)) <= 1 ? chasing + 1 : 0;
    if (chasing >= 2) return;
    sentHeight = h;
    sentViewport = viewport;
    postBridge({ type: "size", height: h });
  }
  function scheduleSize() {
    if (!sizeTimer) sizeTimer = setTimeout(reportSize, 32);
  }
  function watchSize() {
    if (window.ResizeObserver && document.body) {
      const observer = new ResizeObserver(scheduleSize);
      observer.observe(document.body);
      for (const el of document.body.children) observer.observe(el);
    }
    new MutationObserver(scheduleSize).observe(document.body, { childList: true, subtree: true, characterData: true, attributes: true });
    if (document.fonts && document.fonts.ready) document.fonts.ready.then(scheduleSize);
    window.addEventListener("resize", scheduleSize);
    window.addEventListener("load", scheduleSize);
    reportSize();
  }
  if (document.body) watchSize();
  else document.addEventListener("DOMContentLoaded", watchSize);

  // 基础样式给按钮留了内边距；网页把按钮定得很小时（如 26px 见方的加减号），字会被内边距挤到一边。
  // 放不下时收起内边距，字就回到正中；只管跟随界面主题的网页，不改用户自己的网页文件。
  function centerLabel(el) {
    if (!el.offsetWidth || !document.getElementById("plume-theme")) return;
    const cs = getComputedStyle(el);
    const px = (v) => parseFloat(v) || 0;
    const range = document.createRange();
    range.selectNodeContents(el);
    const zoom = el.getBoundingClientRect().width / el.offsetWidth || 1;
    const label = range.getBoundingClientRect().width / zoom;
    if (label > el.clientWidth - px(cs.paddingLeft) - px(cs.paddingRight) + 0.5) {
      el.style.paddingLeft = el.style.paddingRight = "0";
    }
    if (px(cs.lineHeight) > el.clientHeight - px(cs.paddingTop) - px(cs.paddingBottom) + 0.5) {
      el.style.paddingTop = el.style.paddingBottom = "0";
      if (px(cs.lineHeight) > el.clientHeight) el.style.lineHeight = el.clientHeight + "px";
    }
  }
  function watchButtons() {
    if (!window.ResizeObserver || !document.body) return;
    // 藏着的按钮这时没有大小，等它显示出来、有了大小再看；在画出来之前就改好，不会闪一下。
    const sizes = new ResizeObserver((list) => list.forEach((it) => centerLabel(it.target)));
    const watch = (root) => {
      if (root.matches("button")) sizes.observe(root);
      root.querySelectorAll("button").forEach((el) => sizes.observe(el));
    };
    watch(document.body);
    new MutationObserver((records) => {
      for (const rec of records) {
        rec.addedNodes.forEach((n) => n.nodeType === 1 && watch(n));
        const near = rec.target.nodeType === 1 ? rec.target : rec.target.parentElement;
        const host = near && near.closest("button");
        if (host) centerLabel(host);
      }
    }).observe(document.body, { childList: true, subtree: true, characterData: true });
  }
  if (document.body) watchButtons();
  else document.addEventListener("DOMContentLoaded", watchButtons);

  // 指针在网页上方时原生界面收不到悬停，由网页告诉外层何时该露出操作按钮。
  let inside = false;
  function reportHover(next) {
    if (next === inside) return;
    inside = next;
    postBridge({ type: "hover", inside: next });
  }
  document.documentElement.addEventListener("pointerenter", () => reportHover(true));
  document.documentElement.addEventListener("pointermove", () => reportHover(true), { passive: true });
  document.documentElement.addEventListener("pointerleave", () => reportHover(false));

  // 安全说明：window.plume.send() 不再向后端发送任何可伪造的 trusted 字段，真实点击手势完全由 Go 原生宿主裁决。
  if (!window.plume) lockProp("plume", Object.freeze({
    get state() {
      return currentState;
    },
    setState(next) {
      const encoded = stringifyJSON(next ?? {});
      if (new TextEncoder().encode(encoded).length > 16384) {
        throw new Error("plume.state exceeds 16 KB limit");
      }
      currentState = JSON.parse(encoded);
      return postBridge({ type: "state", state: currentState });
    },
    tweak(schema, onChange) {
      tweakCallback = typeof onChange === "function" ? onChange : null;
      return postBridge({ type: "tweak", schema });
    },
    send(text) {
      const hasLocalGesture = Date.now() - lastTrustedGestureAt < 500;
      const str = String(text ?? "");
      if (!hasLocalGesture) {
        throw new Error("plume.send must be called from a real user click or submit");
      }
      if (Array.from(str).length > 2000) {
        throw new Error("plume.send exceeds 2000 characters");
      }
      return postBridge({ type: "send", text: str });
    },
  }));
})();
