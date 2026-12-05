(() => {
  if (window.__plumePreviewInstalled) return;
  window.__plumePreviewInstalled = true;

  const diag = { exceptions: [], consoleErrors: [] };
  window.__plumeDiag = diag;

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
      try { return typeof a === "string" ? a : JSON.stringify(a); } catch (_) { return String(a); }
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
        body: JSON.stringify(payload),
      });
    } catch (_) {
      return Promise.resolve();
    }
  }

  let currentState = window.__PLUME_INITIAL_STATE__ && typeof window.__PLUME_INITIAL_STATE__ === "object"
    ? window.__PLUME_INITIAL_STATE__
    : {};
  let tweakCallback = null;

  window.__plumeApplyTweaks = function (values) {
    if (typeof tweakCallback === "function") {
      try { tweakCallback(values); } catch (err) {
        diag.exceptions.push(String(err));
      }
    }
  };

  window.__plumeMeasure = function () {
    const docEl = document.documentElement;
    const body = document.body;
    const width = Math.max(docEl ? docEl.scrollWidth : 0, body ? body.scrollWidth : 0, window.innerWidth || 0);
    const height = Math.max(docEl ? docEl.scrollHeight : 0, body ? body.scrollHeight : 0, window.innerHeight || 0);
    return JSON.stringify({
      width,
      height,
      viewportHeight: window.innerHeight || 0,
      exceptions: diag.exceptions.slice(0, 20),
      consoleErrors: diag.consoleErrors.slice(0, 20),
    });
  };

  window.plume = Object.freeze({
    get state() {
      return currentState;
    },
    setState(next) {
      const encoded = JSON.stringify(next ?? {});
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
      const trusted = Date.now() - lastTrustedGestureAt < 500;
      const str = String(text ?? "");
      if (!trusted) {
        throw new Error("plume.send must be called from a real user click or submit");
      }
      if (Array.from(str).length > 2000) {
        throw new Error("plume.send exceeds 2000 characters");
      }
      return postBridge({ type: "send", text: str, trusted: true });
    },
  });
})();
