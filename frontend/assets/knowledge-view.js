/* 知识卡片面板逻辑（v5.1.0）：首屏经 Call.ByName 拉 Service.ListKnowledgeCards
  （待学习区元数据，id 降序原始序），此后每次召唤收 knowledge:hydrate 重读；
  Fisher-Yates 洗牌随机起头，正文按需 KnowledgeCard(id) 拉取；「丢弃/学会了」
  写库成功后本地滑到下一张，全部处理完显示已空；a/d、←/→ 仅重排查看顺序
  （循环翻页，不写库）。样式链同 motto-view.js（GetSettings 首屏 + knowledge:style）。 */

import * as wails from "/wails/runtime.js";
import { mdRender } from "/assets/md.js";

const NS = "bugzia-notes/internal/settingsui.Service.";

const termEl = document.getElementById("term");
const sectionEl = document.getElementById("section");
const countEl = document.getElementById("count");
const bodyEl = document.getElementById("body");
const msgEl = document.getElementById("msg");
const hintEl = document.getElementById("hint");
const btnDiscard = document.getElementById("btn-discard");
const btnLearn = document.getElementById("btn-learn");
const rootEl = document.getElementById("root");

let cards = []; // 洗牌后的展示序列（元数据）
let idx = 0;
let busy = false; // 写库转场防连点

function shuffle(arr) {
  const a = arr.slice();
  for (let i = a.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [a[i], a[j]] = [a[j], a[i]];
  }
  return a;
}

let msgTimer = null;
function flashMsg(text) {
  msgEl.textContent = text;
  clearTimeout(msgTimer);
  msgTimer = setTimeout(() => { msgEl.textContent = ""; }, 3000);
}

function showEmpty(text) {
  cards = [];
  termEl.textContent = "";
  sectionEl.textContent = "";
  countEl.textContent = "";
  hintEl.textContent = "";
  bodyEl.innerHTML = `<div class="knowledge-empty"></div>`;
  bodyEl.querySelector(".knowledge-empty").textContent = text;
  btnDiscard.hidden = true;
  btnLearn.hidden = true;
}

async function render() {
  if (cards.length === 0) return;
  const c = cards[idx];
  termEl.textContent = c.term;
  sectionEl.textContent = c.section || "";
  countEl.textContent = `剩余 ${cards.length} 张`;
  hintEl.textContent = cards.length > 1 ? "a / d 切换" : "";
  btnDiscard.hidden = false;
  btnLearn.hidden = false;
  bodyEl.innerHTML = `<div class="knowledge-placeholder">加载中…</div>`;
  let md = "";
  try {
    md = await wails.Call.ByName(NS + "KnowledgeCard", c.id);
  } catch {
    md = "";
  }
  // 异步回来时序列可能已变（翻页/写库转场）：只渲染仍是当前张的结果
  if (cards.length === 0 || cards[idx].id !== c.id) return;
  bodyEl.innerHTML = md ? mdRender(md)
    : `<div class="knowledge-placeholder">（卡文文件缺失）</div>`;
  bodyEl.scrollTop = 0;
}

function apply(data) {
  if (data.error) {
    showEmpty(data.error);
    return;
  }
  if (!Array.isArray(data.cards) || data.cards.length === 0) {
    showEmpty("待学习区已空");
    return;
  }
  cards = shuffle(data.cards);
  idx = 0;
  render();
}

async function load() {
  try {
    apply(await wails.Call.ByName(NS + "ListKnowledgeCards"));
  } catch {
    showEmpty("知识库读取失败");
  }
}

wails.Events.On("knowledge:hydrate", (ev) => {
  const data = ev && ev.data;
  if (data) apply(data);
});

/* 面板样式（v5.1.0）：建窗首屏拉一次 GetSettings 设初值；设置窗口调整经
   knowledge:style 实时推更新。载荷防御同 motto-view.js。 */
function applyStyle(ks) {
  const c = ks || {};
  const byte = (v, def) => (Number.isFinite(v) && v >= 0 && v <= 255 ? Math.round(v) : def);
  const r = byte(c.bg_r, 201);
  const g = byte(c.bg_g, 88);
  const b = byte(c.bg_b, 119);
  const a = Number.isFinite(c.bg_alpha) && c.bg_alpha > 0 && c.bg_alpha <= 1 ? c.bg_alpha : 0.9;
  rootEl.style.setProperty("--kbg-rgb", `${r}, ${g}, ${b}`);
  rootEl.style.setProperty("--kbg-alpha", String(a));
}

async function loadStyle() {
  try {
    applyStyle((await wails.Call.ByName(NS + "GetSettings")).knowledge_style);
  } catch { /* 拉取失败保持 CSS 默认值 */ }
}
wails.Events.On("knowledge:style", (ev) => {
  if (ev && ev.data) applyStyle(ev.data);
});
load();
loadStyle();

/* 丢弃/学会了：写库 → 成功后本地弹出当前张滑到下一张；失败行内提示保留当前张 */
async function handleWrite(callName) {
  if (busy || cards.length === 0) return;
  const c = cards[idx];
  busy = true;
  btnDiscard.disabled = true;
  btnLearn.disabled = true;
  try {
    await wails.Call.ByName(NS + callName, c.id);
    cards.splice(idx, 1);
    if (cards.length === 0) {
      showEmpty("待学习区已空");
    } else {
      if (idx >= cards.length) idx = 0;
      await render();
    }
  } catch (err) {
    flashMsg("操作失败：" + err);
  }
  busy = false;
  btnDiscard.disabled = false;
  btnLearn.disabled = false;
}

btnDiscard.addEventListener("click", () => handleWrite("DiscardKnowledge"));
btnLearn.addEventListener("click", () => handleWrite("MarkLearned"));

/* a/d、←/→：洗牌序列内循环翻页（仅查看顺序，不写库） */
window.addEventListener("keydown", (e) => {
  if (cards.length <= 1) return;
  if (e.key === "a" || e.key === "A" || e.key === "ArrowLeft") {
    idx = (idx - 1 + cards.length) % cards.length;
    render();
  } else if (e.key === "d" || e.key === "D" || e.key === "ArrowRight") {
    idx = (idx + 1) % cards.length;
    render();
  }
});
