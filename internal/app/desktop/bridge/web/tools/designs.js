(() => {
  const { designs, only } = JSON.parse(document.getElementById("designs").textContent);
  const sizes = { computer: { width: 1280, height: 860 }, phone: { width: 390, height: 760 } };
  const stage = document.querySelector(".stage");
  const picks = [...document.querySelectorAll(".picks button")];
  const notes = [...document.querySelectorAll(".note span")];
  const widths = [...document.querySelectorAll(".widths button")];
  const saved = window.plume.state || {};
  window.__plumeCopyText = () => designs.map((d) => "- " + d.name + (d.note ? ": " + d.note : "")).join("\n");
  let at = Math.max(0, designs.findIndex((d) => d.name === saved.design));
  let chosen = sizes[only] ? only : sizes[saved.width] ? saved.width : "";

  const say = (i, text) => console.error("design \"" + designs[i].name + "\": " + text);
  window.__plumeDesign = (i, text) => say(i, text);

  // 每个方案开头先装上这段：把出错告诉外层，并拦下会离开当前页面的链接和表单。
  const guard = (i) => "<style>html{scrollbar-width:none}::-webkit-scrollbar{display:none}body{margin:0}</style><script>(()=>{" +
    "const say=(m)=>{try{parent.__plumeDesign(" + i + ",String(m))}catch(_){}};" +
    "addEventListener('error',(e)=>say(e.message||'script error'));" +
    "addEventListener('unhandledrejection',(e)=>say(e.reason||'unhandled rejection'));" +
    "const log=console.error.bind(console);console.error=(...a)=>{say(a.join(' '));log(...a)};" +
    "addEventListener('submit',(e)=>e.preventDefault());" +
    "addEventListener('click',(e)=>{const a=e.target.closest&&e.target.closest('a[href]');if(!a)return;e.preventDefault();" +
    "const to=a.getAttribute('href');const el=to[0]==='#'&&to.length>1&&document.getElementById(to.slice(1));" +
    "if(el)scrollTo({top:el.getBoundingClientRect().top+scrollY,behavior:'smooth'})});" +
    "})()</" + "script>";

  function dress(html, i) {
    const head = /<head(\s[^>]*)?>/i.exec(html) || /<html(\s[^>]*)?>/i.exec(html) || /<!doctype[^>]*>/i.exec(html);
    if (!head) return "<!doctype html>" + guard(i) + html;
    const cut = head.index + head[0].length;
    return html.slice(0, cut) + guard(i) + html.slice(cut);
  }

  const pages = designs.map((d, i) => {
    const box = document.createElement("div");
    box.className = "page";
    const frame = document.createElement("iframe");
    frame.title = d.name;
    frame.addEventListener("load", () => { opened(i); layout(); });
    frame.srcdoc = dress(d.html, i);
    box.append(frame);
    return { box, frame };
  });
  stage.append(...pages.map((p) => p.box)); // 空框一放进页面就会触发 load，所以内容先写好、最后才放进去

  // 指针进了方案页面，外层就收不到它的移动，离开时由里面代为告知，悬停按钮才不会停在那里。
  function opened(i) {
    const doc = pages[i].frame.contentDocument;
    if (!doc || !doc.body) return;
    doc.documentElement.addEventListener("pointerleave", () => document.documentElement.dispatchEvent(new PointerEvent("pointerleave")));
    doc.documentElement.addEventListener("pointerenter", () => document.documentElement.dispatchEvent(new PointerEvent("pointerenter")));
    if (window.ResizeObserver) new ResizeObserver(soon).observe(doc.body);
    for (const key of only ? [only] : ["computer", "phone"]) {
      const { frame } = pages[i];
      frame.style.width = sizes[key].width + "px";
      const over = doc.documentElement.scrollWidth - sizes[key].width;
      if (over > 1) say(i, "at " + key + " width (" + sizes[key].width + "px) the content is " + over + "px too wide; let it wrap or shrink");
    }
    if (doc.documentElement.scrollHeight < 24 || (!doc.body.innerText.trim() && !doc.body.querySelector("svg,canvas,img,button,input"))) say(i, "the page shows nothing");
  }

  let timer = 0;
  function soon() {
    if (!timer) timer = setTimeout(() => { timer = 0; layout(); }, 60);
  }

  // 所有方案共用一个高度：切换时下面的内容不动。
  function layout() {
    const room = stage.clientWidth;
    if (room < 160) return;
    const key = chosen || (room < 520 ? "phone" : "computer");
    const size = sizes[key];
    const wide = key === "computer" ? Math.max(size.width, room) : size.width;
    const scale = Math.min(1, room / wide);
    let tall = 0;
    for (const { frame } of pages) {
      frame.style.width = wide + "px";
      const doc = frame.contentDocument;
      if (!doc || !doc.body) continue;
      const kept = frame.style.height;
      const from = doc.documentElement.scrollTop;
      frame.style.height = "0px";
      tall = Math.max(tall, Math.min(size.height, doc.documentElement.scrollHeight));
      frame.style.height = kept;
      doc.documentElement.scrollTop = from;
    }
    tall = Math.max(tall, 160);
    pages.forEach(({ box, frame }, i) => {
      frame.style.height = tall + "px";
      frame.style.transform = scale < 1 ? "scale(" + scale + ")" : "";
      box.style.width = wide * scale + "px";
      box.style.height = tall * scale + "px";
      box.style.left = (room - wide * scale) / 2 + "px";
      box.classList.toggle("on", i === at);
      frame.tabIndex = i === at ? 0 : -1;
    });
    stage.style.height = tall * scale + "px";
    picks.forEach((b, i) => b.setAttribute("aria-pressed", String(i === at)));
    notes.forEach((n, i) => { n.classList.toggle("on", i === at); n.setAttribute("aria-hidden", String(i !== at)); });
    widths.forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.width === key)));
  }

  function keep() {
    window.plume.setState({ ...window.plume.state, design: designs[at].name, ...(chosen && !only ? { width: chosen } : {}) });
    layout();
  }
  picks.forEach((b, i) => b.addEventListener("click", () => { at = i; keep(); }));
  widths.forEach((b) => b.addEventListener("click", () => { chosen = b.dataset.width; keep(); }));
  let room = 0;
  new ResizeObserver(() => { if (stage.clientWidth !== room) { room = stage.clientWidth; soon(); } }).observe(stage);
  layout();
})();
