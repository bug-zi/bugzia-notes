/* 语录面板逻辑：首屏经 Call.ByName 拉 Service.ListMottos，此后每次召唤/切区收
   motto:hydrate 重新洗牌随机起头；a/d、←/→ 在洗牌序列内循环翻页（纯前端，
   零 Go 往返）。错误/空文案由 apply 写入。v5.2.0 起支持草稿区/沉淀区双区
   视图（hydrate 载荷 area 为准）与流转按钮（入沉淀区/入正式区）。 */

import * as wails from "/wails/runtime.js";

const NS = "bugzia-notes/internal/settingsui.Service.";

const quoteEl = document.getElementById("quote");
const sourceEl = document.getElementById("source");
const hintEl = document.getElementById("hint");
const btnMove = document.getElementById("btn-move");
const btnRecycle = document.getElementById("btn-recycle");
const rootEl = document.getElementById("root");

let items = []; // 洗牌后的展示序列
let idx = 0;
let area = "draft"; // 当前区（以 hydrate 载荷 area 为准；首屏 load 拉 draft，v5.4.0 召唤默认草稿区）
let busy = false;     // 流转写库防连点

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
  hintEl.textContent = (area === "draft" ? "草稿区" : "沉淀区") + (items.length > 1 ? " · a / d 切换" : "");
}

function apply(data) {
  area = data.area === "draft" ? "draft" : "settled";
  btnMove.textContent = area === "draft" ? "入沉淀区" : "入正式区";
  if (data.error) {
    items = [];
    quoteEl.textContent = data.error;
    sourceEl.textContent = "";
    hintEl.textContent = "";
    btnMove.hidden = true;
    btnRecycle.hidden = true;
    return;
  }
  if (!Array.isArray(data.items) || data.items.length === 0) {
    items = [];
    quoteEl.textContent = area === "draft" ? "草稿区已空" : "沉淀区已空";
    sourceEl.textContent = "";
    hintEl.textContent = area === "draft" ? "草稿区" : "沉淀区";
    btnMove.hidden = true;
    btnRecycle.hidden = true;
    return;
  }
  btnMove.hidden = false;
  btnRecycle.hidden = false;
  items = shuffle(data.items);
  idx = Math.floor(Math.random() * items.length);
  render();
}

async function load() {
  try {
    apply(await wails.Call.ByName(NS + "ListMottos", "draft")); // v5.4.0 起召唤默认草稿区
  } catch (err) {
    apply({ items: [], error: "格言库读取失败" });
  }
  wails.Events.Emit("motto:ready", {}); // main 侧权威区非 draft 时据此补推（防御，现两建窗入口均 draft）
}

wails.Events.On("motto:hydrate", (ev) => {
  const data = ev && ev.data;
  if (data) apply(data);
});

/* 流转/丢弃（v5.2.0）：草稿区「入沉淀区」/ 沉淀区「入正式区」/ 两区「入回收站」。
   写库成功本地弹出当前句滑下一句（同知识卡片）；失败 hint 位置临时提示 3s 恢复。 */
let hintTimer = null;
function flashHint(msg) {
  clearTimeout(hintTimer);
  hintEl.textContent = msg;
  hintTimer = setTimeout(() => {
    render(); // 恢复区名提示原文
  }, 3000);
}

function showEmptyArea() {
  quoteEl.textContent = area === "draft" ? "草稿区已空" : "沉淀区已空";
  sourceEl.textContent = "";
  hintEl.textContent = area === "draft" ? "草稿区" : "沉淀区";
  btnMove.hidden = true;
  btnRecycle.hidden = true;
}

async function handleWrite(callName, args) {
  if (busy || items.length === 0) return;
  busy = true;
  btnMove.disabled = true;
  btnRecycle.disabled = true;
  try {
    await wails.Call.ByName(NS + callName, ...args);
    items.splice(idx, 1);
    if (items.length === 0) {
      showEmptyArea();
    } else {
      if (idx >= items.length) idx = 0;
      render();
    }
  } catch (err) {
    flashHint("操作失败：" + err);
  }
  busy = false;
  btnMove.disabled = false;
  btnRecycle.disabled = false;
}

btnMove.addEventListener("click", () => {
  if (items.length === 0) return;
  handleWrite("SetMottoStatus", [items[idx].id, area === "draft" ? "settled" : "formal"]);
});
btnRecycle.addEventListener("click", () => {
  if (items.length === 0) return;
  handleWrite("DiscardMotto", [items[idx].id]);
});

/* 面板样式（v4.6.0）：建窗首屏拉一次 GetSettings 设初值；此后设置窗口
   调整经 motto:style 实时推更新（隐藏窗口收事件由 motto:hydrate 流程实证）。
   载荷防御：非法字段回落默认。只 setProperty，不触碰语录内容逻辑。 */
function applyStyle(ms) {
  const c = ms || {};
  const byte = (v, def) => (Number.isFinite(v) && v >= 0 && v <= 255 ? Math.round(v) : def);
  const r = byte(c.bg_r, 201);
  const g = byte(c.bg_g, 88);
  const b = byte(c.bg_b, 119);
  const a = Number.isFinite(c.bg_alpha) && c.bg_alpha > 0 && c.bg_alpha <= 1 ? c.bg_alpha : 0.9;
  rootEl.style.setProperty("--motto-rgb", `${r}, ${g}, ${b}`);
  rootEl.style.setProperty("--motto-alpha", String(a));
}

async function loadStyle() {
  try {
    applyStyle((await wails.Call.ByName(NS + "GetSettings")).motto_style);
  } catch { /* 拉取失败保持 CSS 默认值 */ }
}
wails.Events.On("motto:style", (ev) => {
  if (ev && ev.data) applyStyle(ev.data);
});
load();
loadStyle();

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
