// 在样页里逐项检查注入脚本，结果写进 #result，由 preload_pages_test.go 读取。
(() => {
  const results = [];
  const check = (name, ok, detail) => results.push({ name, ok: !!ok, detail: ok ? "" : JSON.stringify(detail) });
  const act = req => JSON.parse(window.__plumeAct(req));
  const read = (selector, max) => JSON.parse(window.__plumeReadSnapshot(selector || "", 0, max || 40000));
  const settle = () => new Promise(done => setTimeout(done, 30));
  const loaded = frame => new Promise(done => {
    if (frame.contentDocument && frame.contentDocument.readyState === "complete" && frame.contentWindow.log) done();
    else frame.addEventListener("load", done, { once: true });
  });

  async function run() {
    const same = document.getElementById("same");
    const other = document.getElementById("other");
    await loaded(same);
    const otherReady = new Promise(done => other.addEventListener("load", done, { once: true }));
    other.src = new URLSearchParams(location.search).get("other");
    await otherReady;

    const snap = read();
    const find = text => snap.elements.find(el => el.text.includes(text));
    for (const text of ["顶层标题", "插槽里的说明", "影子里的价格 88", "第二层按钮", "框内正文"]) {
      check("读得到：" + text, snap.text.includes(text), snap.text);
    }
    for (const text of ["密封按钮", "跨源正文", "影子里藏着的字", "unused-rule"]) {
      check("不该读到：" + text, !snap.text.includes(text), snap.text);
    }
    check("影子里的文字不重复", snap.text.split("影子里的价格 88").length === 2, snap.text);
    for (const text of ["普通按钮", "加入购物车", "第二层按钮", "框内确认"]) {
      check("列出了可操作元素：" + text, find(text), snap.elements);
    }
    const typed = act({ action: "type", selector: "#model-editor", text: "改过的内容" });
    await settle();
    check("观察型编辑器结构完好", typed.ok && !modelEditor.broken && modelEditor.text === "改过的内容", [typed, modelEditor, document.getElementById("model-editor").innerHTML]);
    check("编辑器收到的是真实输入", modelEditor.trusted, modelEditor);
    act({ action: "type", selector: "#model-editor > p", text: "再改一次" });
    await settle();
    check("只改其中一段", !modelEditor.broken && modelEditor.text === "再改一次", [modelEditor, document.getElementById("model-editor").innerHTML]);
    const cleared = act({ action: "type", selector: "#model-editor", text: "" });
    await settle();
    check("清空富文本", cleared.ok && modelEditor.text.trim() === "", [cleared, modelEditor]);
    const took = act({ action: "type", selector: "#takeover-editor", text: "接管的内容" });
    await settle();
    check("接管型编辑器只写一次", took.ok && takeoverEditor.inserts === 1 && takeoverEditor.text === "接管的内容", [took, takeoverEditor]);
    check("接管型编辑器页面和数据一致", document.getElementById("takeover-editor").innerText.trim() === "接管的内容", document.getElementById("takeover-editor").innerHTML);

    check("普通元素的选择器不变", find("普通按钮").selector === "#plain", find("普通按钮"));
    check("影子元素的选择器", find("第二层按钮").selector === "#card >>> inner-box >>> #deep", find("第二层按钮"));
    check("框内元素的选择器", find("框内确认").selector === "#same >>> #ask", find("框内确认"));
    check("只读一层", read("#same").text.includes("框内正文") && !read("#same").text.includes("顶层标题"), read("#same").text);

    pageLog.length = 0;
    check("按编号点影子按钮", act({ action: "click", ref: find("加入购物车").ref }).ok && pageLog[0] === "buy", pageLog);
    check("影子里的点击传得到外面", pageLog.some(item => item.startsWith("bubbled")), pageLog);
    check("按选择器点第二层按钮", act({ action: "click", selector: find("第二层按钮").selector }).ok && pageLog.includes("deep"), pageLog);
    pageLog.length = 0;
    check("普通选择器也能找到影子里的元素", act({ action: "click", selector: "#deep" }).ok && pageLog.includes("deep"), pageLog);
    const deepBox = document.querySelector("#card").shadowRoot.querySelector("inner-box").shadowRoot.getElementById("deep").getBoundingClientRect();
    pageLog.length = 0;
    check("按坐标点影子按钮", act({ action: "click", x: Math.round(deepBox.left + 5), y: Math.round(deepBox.top + 5) }).ok && pageLog.includes("deep"), pageLog);
    const cardRoot = document.querySelector("#card").shadowRoot;
    act({ action: "type", selector: "#card >>> #qty", text: "12" });
    check("影子输入框", cardRoot.getElementById("qty").value === "12", cardRoot.getElementById("qty").value);
    const note = act({ action: "type", selector: "#card >>> #note", text: "新备注" });
    check("影子富文本", note.ok && cardRoot.getElementById("note").textContent === "新备注", [note, cardRoot.getElementById("note").innerHTML]);

    const frameLog = same.contentWindow.log;
    window.__plumeBrowserSetMode(true);
    const asked = act({ action: "click", ref: find("框内确认").ref });
    const askBox = same.contentDocument.getElementById("ask").getBoundingClientRect();
    const hit = frameLog[0] || {};
    check("点得到框内按钮", asked.ok && hit.kind === "ask", [asked, frameLog]);
    check("框内事件用框内坐标", hit.x >= askBox.left && hit.x <= askBox.right && hit.y >= askBox.top && hit.y <= askBox.bottom, [hit, askBox]);
    check("框内弹窗被接管并带回", hit.answer === false && (asked.dialogs || []).some(d => d.message === "确定吗"), [hit, asked]);
    const frameBox = same.getBoundingClientRect();
    const askTop = same.contentDocument.getElementById("ask").getBoundingClientRect();
    const atPoint = act({ action: "click", x: Math.round(frameBox.left + 10 + askTop.left + 5), y: Math.round(frameBox.top + 10 + askTop.top + 5) });
    check("按坐标点框内按钮", atPoint.ok && frameLog.length === 2, [atPoint, frameLog]);
    check("框内要滚动的按钮", act({ action: "click", selector: "#same >>> #low" }).ok && frameLog.some(l => l.kind === "low"), frameLog);
    act({ action: "type", selector: "#same >>> #name", text: "小狐" });
    check("框内输入框", same.contentDocument.getElementById("name").value === "小狐", same.contentDocument.getElementById("name").value);
    let framePressed = "";
    same.contentDocument.getElementById("name").addEventListener("keydown", e => { framePressed = e.key; });
    act({ action: "press", key: "a" });
    check("按键送到框内焦点", framePressed === "a", framePressed);
    check("等框内文字", act({ action: "wait_for", text: "框内正文" }).ok, "");
    check("等框内元素", act({ action: "wait_for", selector: "#same >>> #ask" }).ok, "");
    window.__plumeBrowserSetMode(false);

    const covered = act({ action: "click", selector: "#lid-btn" });
    check("被挡住仍会报告", covered.occluded && covered.occludedSelector === "#lid-cover", covered);
    act({ action: "type", selector: "#plain-input", text: "新值" });
    check("普通输入框", document.getElementById("plain-input").value === "新值", document.getElementById("plain-input").value);
    check("找不到要报错", !act({ action: "click", selector: "#same >>> #nope" }).ok, "");
  }

  run().catch(err => check("检查脚本没跑完", false, String(err && err.stack || err))).then(() => {
    document.getElementById("result").textContent = JSON.stringify(results);
    document.title = "done";
  });
})();
