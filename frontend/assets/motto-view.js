/* 语录面板逻辑：首屏经 Call.ByName 拉 Service.ListMottos，此后每次召唤收
   motto:hydrate 重新洗牌随机起头；a/d、←/→ 在洗牌序列内循环翻页（纯前端，
   零 Go 往返）。错误/空文案由 apply 写入。 */

import * as wails from "/wails/runtime.js";

const NS = "bugzia-notes/internal/settingsui.Service.";

const quoteEl = document.getElementById("quote");
const sourceEl = document.getElementById("source");
const hintEl = document.getElementById("hint");

let items = []; // 洗牌后的展示序列
let idx = 0;

function shuffle(arr) {
  const a = arr.slice();
  for (let i = a.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [a[i], a[j]] = [a[j], a[i]];
  }
  return a;
}

function render() {
  if (items.length === 0) return;
  const q = items[idx];
  quoteEl.textContent = q.content;
  sourceEl.textContent = q.source ? "——" + q.source : "";
  hintEl.textContent = items.length > 1 ? "a / d 切换" : "";
}

function apply(data) {
  if (data.error) {
    items = [];
    quoteEl.textContent = data.error;
    sourceEl.textContent = "";
    hintEl.textContent = "";
    return;
  }
  if (!Array.isArray(data.items) || data.items.length === 0) {
    items = [];
    quoteEl.textContent = "沉淀区还没有句子";
    sourceEl.textContent = "";
    hintEl.textContent = "";
    return;
  }
  items = shuffle(data.items);
  idx = Math.floor(Math.random() * items.length);
  render();
}

async function load() {
  try {
    apply(await wails.Call.ByName(NS + "ListMottos"));
  } catch (err) {
    apply({ items: [], error: "格言库读取失败" });
  }
}

wails.Events.On("motto:hydrate", (ev) => {
  const data = ev && ev.data;
  if (data) apply(data);
});
load();

window.addEventListener("keydown", (e) => {
  if (items.length <= 1) return;
  if (e.key === "a" || e.key === "A" || e.key === "ArrowLeft") {
    idx = (idx - 1 + items.length) % items.length;
    render();
  } else if (e.key === "d" || e.key === "D" || e.key === "ArrowRight") {
    idx = (idx + 1) % items.length;
    render();
  }
});
