// 样页里的自定义元素和两种富文本编辑器：一种靠观察页面变化同步内容（ProseMirror 这类），
// 一种自己接管输入（Slate、Lexical 这类）。
window.pageLog = [];

customElements.define("inner-box", class extends HTMLElement {
  connectedCallback() {
    this.attachShadow({ mode: "open" }).innerHTML = "<button id='deep'>第二层按钮</button>";
    this.shadowRoot.getElementById("deep").addEventListener("click", () => pageLog.push("deep"));
  }
});

customElements.define("shop-card", class extends HTMLElement {
  connectedCallback() {
    const root = this.attachShadow({ mode: "open" });
    root.innerHTML =
      "<style>.unused-rule{color:red}</style><span>影子里的价格 88</span>" +
      "<button id='buy'><slot></slot>加入购物车</button><input id='qty' value='1'>" +
      "<div id='note' contenteditable='true'>旧备注</div><p style='display:none'>影子里藏着的字</p><inner-box></inner-box>";
    root.getElementById("buy").addEventListener("click", () => pageLog.push("buy"));
  }
});

customElements.define("sealed-box", class extends HTMLElement {
  connectedCallback() {
    this.attachShadow({ mode: "closed" }).innerHTML = "<button>密封按钮</button>";
  }
});

document.addEventListener("click", e => pageLog.push("bubbled:" + e.composedPath().length));

// 靠观察页面变化同步内容的编辑器：段落节点带着模型编号，段落被整块冲掉就认不回来。
window.modelEditor = (() => {
  const host = document.getElementById("model-editor");
  host.innerHTML = "<p data-node='1'>第一段</p><p data-node='2'>第二段</p>";
  const state = { text: "第一段\n第二段", broken: false, trusted: false };
  host.addEventListener("input", e => { state.trusted = e.isTrusted; });
  new MutationObserver(() => {
    const paras = Array.from(host.childNodes);
    state.broken = paras.length === 0 || paras.some(n => n.nodeName !== "P" || !n.dataset.node);
    state.text = paras.map(n => n.textContent).join("\n");
  }).observe(host, { childList: true, characterData: true, subtree: true });
  return state;
})();

// 自己接管输入的编辑器：取消默认动作、改自己的数据、再重画；页面上多出来的字都算出错。
window.takeoverEditor = (() => {
  const host = document.getElementById("takeover-editor");
  const state = { text: "原文", inserts: 0 };
  const draw = () => { host.innerHTML = "<p><span data-leaf>" + state.text + "</span></p>"; };
  host.addEventListener("beforeinput", e => {
    e.preventDefault();
    state.inserts++;
    state.text = e.inputType === "deleteContentBackward" ? "" : e.data;
    draw();
  });
  draw();
  return state;
})();
