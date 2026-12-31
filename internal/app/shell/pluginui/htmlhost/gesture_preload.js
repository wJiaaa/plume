// 由宿主在插件脚本运行之前注入。钥匙只留在这个闭包里，页面读不到，所以只有真实的点击和按键换得到手势令牌。
(() => {
  const key = "__PLUME_GESTURE_KEY__";
  const url = "__PLUME_GESTURE_URL__";
  const send = window.fetch.bind(window);
  const now = Date.now;
  const WINDOW_MS = 2000;
  let at = 0;
  let kind = "";

  // 不收 click 和 submit：脚本调用 label.click() 或 form.requestSubmit() 也会生出受信任的这两种事件。
  // 用户点击必先有 pointer 或 mouse 事件，辅助功能触发的点击也会先发 mousedown。
  const record = (e) => {
    if (e.isTrusted !== true) return;
    at = now();
    kind = e.type === "keydown" ? "keydown" : "pointerdown";
  };
  for (const type of ["pointerdown", "pointerup", "mousedown", "mouseup", "keydown"]) {
    window.addEventListener(type, record, true);
  }

  // 一次真实操作只换一个令牌；没有真实操作时返回 null。
  const take = () => {
    const recent = at > 0 && now() - at <= WINDOW_MS;
    at = 0;
    if (!recent) return null;
    // 直接拼字符串，不用 JSON.stringify：页面改写 Object.prototype.toJSON 就能截走里面的钥匙。
    return send(url, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: '{"eventType":"' + kind + '","key":"' + key + '"}',
    });
  };
  Object.defineProperty(window, "__plumeTakeGesture", { value: take, configurable: true });
})();
