/* 设置面板窗口逻辑（v4.7.0）：便签「设置」浮层的独立窗口化移植。
   目标便签由 main 维护（stylePanelTarget）：首屏 URL 带初值，此后收
   stylepanel:hydrate 整体采纳载荷（wailsOps.Hydrate 对目标便签的中继，
   不做 id 过滤——main 是目标唯一权威）。关闭/就绪回发事件，样式与分类
   操作 Call.ByName 与原窗内面板一致（均带目标 id）。 */

import * as wails from "/wails/runtime.js";

const NS = "bugzia-notes/internal/settingsui.Service.";

const params = new URLSearchParams(location.search);
let id = params.get("id") || "";

const spTitle = document.getElementById("sp-title");
const btnStyleLock = document.getElementById("btn-stylelock");
const lockPath = document.getElementById("lock-path");
const lockLabel = document.getElementById("lock-label");
const btnStyleClose = document.getElementById("btn-styleclose");
const spMsg = document.getElementById("sp-msg");
const spFields = {
  bgA: document.getElementById("bg-a"),
  radius: document.getElementById("radius"), font: document.getElementById("font"),
};
const spBgColor = document.getElementById("bg-color");
const catspanelEl = document.getElementById("catspanel");
const mdRowEl = document.getElementById("md-row");
const mdCheck = document.getElementById("md-render");
const catListEl = document.getElementById("cat-list");
const catNewEl = document.getElementById("cat-new");
const btnCatAdd = document.getElementById("btn-cat-add");
const catMsgEl = document.getElementById("cat-msg");
const swatchBox = document.getElementById("swatches");

let slot = 0;
let locked = false;
let mdOn = false;
let curStyle = null;
let cats = [];
let applying = false;
let mergingCat = null; // 「并」点击后的源分类（进入目标选择模式）

/* 图标：Material Icons lock / lock_open（fonts.google.com/icons，Apache-2.0） */
const LOCK_PATH =
  "M18 8h-1V6c0-2.76-2.24-5-5-5S7 3.24 7 6v2H6c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V10c0-1.1-.9-2-2-2zm-6 9c-1.1 0-2-.9-2-2s.9-2 2-2 2 .9 2 2-.9 2-2 2zm3.1-9H8.9V6c0-1.71 1.39-3.1 3.1-3.1 1.71 0 3.1 1.39 3.1 3.1v2z";
const LOCK_OPEN_PATH =
  "M12 17c1.1 0 2-.9 2-2s-.9-2-2-2-2 .9-2 2 .9 2 2 2zm6-9h-1V6c0-2.76-2.24-5-5-5S7 3.24 7 6h1.9c0-1.71 1.39-3.1 3.1-3.1 1.71 0 3.1 1.39 3.1 3.1v2H6c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V10c0-1.1-.9-2-2-2z";

/* 载荷整体采纳：id 变化（切目标）才清理合并模式等临时态 */
function applyData(d) {
  const retarget = d.id !== id;
  if (retarget) {
    mergingCat = null;
    catMsgEl.textContent = "";
  }
  id = d.id || id;
  slot = d.slot ?? 0;
  spTitle.textContent = d.title ? "正在设置：" + d.title : "";
  locked = !!d.locked;
  mdOn = !!d.md_render;
  curStyle = d.style ?? null;
  if (Array.isArray(d.todoCats) && d.todoCats.length > 0) cats = d.todoCats;
  mdRowEl.hidden = slot === 0; // MD 渲染仅辅助/自由便签（v4.1.0）
  catspanelEl.hidden = slot !== 0; // 分类管理仅主便签（v4.0.0）
  syncLockUI();
  syncMDUI();
  if (slot === 0) renderCatList();
}

function syncLockUI() {
  btnStyleLock.classList.toggle("active", locked);
  lockPath.setAttribute("d", locked ? LOCK_PATH : LOCK_OPEN_PATH);
  const followText = slot >= 1 ? "跟随槽位色" : "跟随全局";
  lockLabel.textContent = locked ? "已锁定（独立样式）" : followText;
  btnStyleLock.title = locked ? "解锁：恢复跟随" : "锁定：样式独立，可单独修改";
  for (const el of Object.values(spFields)) el.disabled = !locked;
  spBgColor.disabled = !locked;
  spMsg.textContent = locked ? ""
    : slot >= 1 ? "当前跟随槽位色，锁定后可单独修改"
    : "当前跟随全局默认，锁定后可单独修改";
  fillForm(curStyle);
}

function rgbToHex(c) {
  const h = (v) => v.toString(16).padStart(2, "0");
  return "#" + h(c.r) + h(c.g) + h(c.b);
}
function hexToRgb(hex) {
  const m = /^#([0-9a-f]{6})$/i.exec(hex);
  if (!m) return null;
  const n = parseInt(m[1], 16);
  return { r: (n >> 16) & 255, g: (n >> 8) & 255, b: n & 255 };
}

function fillForm(s) {
  if (!s) return;
  spBgColor.value = rgbToHex({ r: s.bg_r ?? 201, g: s.bg_g ?? 88, b: s.bg_b ?? 119 });
  spFields.bgA.value = s.bg_alpha ?? 0.9;
  spFields.radius.value = s.radius ?? 10;
  spFields.font.value = s.font_size ?? 14;
}

async function applySpStyle() {
  if (!locked || applying) return;
  const rgb = hexToRgb(spBgColor.value);
  if (rgb === null) return;
  const v = {};
  for (const [k, el] of Object.entries(spFields)) {
    const n = parseFloat(el.value);
    if (!Number.isFinite(n)) return; // 输入未完整：忽略本次
    v[k] = n;
  }
  applying = true;
  try {
    await wails.Call.ByName(NS + "ApplyNoteStyleFor", id, {
      bg_r: rgb.r, bg_g: rgb.g, bg_b: rgb.b, bg_alpha: v.bgA,
      radius: v.radius, font_size: v.font,
    });
  } catch (err) {
    spMsg.textContent = "应用失败：" + err;
  }
  applying = false;
}

/* 玫红同源色系预设（与设置窗口一致） */
const spPresets = [
  { name: "玫红", rgb: [201, 88, 119] },
  { name: "深红", rgb: [158, 27, 50] },
  { name: "暖橙", rgb: [217, 126, 74] },
  { name: "浅紫", rgb: [170, 140, 200] },
  { name: "青灰", rgb: [94, 122, 139] },
  { name: "墨绿", rgb: [74, 124, 89] },
];
for (const p of spPresets) {
  const b = document.createElement("button");
  b.className = "swatch";
  b.title = p.name;
  b.style.background = `rgb(${p.rgb.join(",")})`;
  b.addEventListener("click", () => {
    spBgColor.value = rgbToHex({ r: p.rgb[0], g: p.rgb[1], b: p.rgb[2] });
    applySpStyle();
  });
  swatchBox.appendChild(b);
}

for (const el of Object.values(spFields)) {
  el.addEventListener("change", applySpStyle);
}

/* 背景色调色盘：拖动取色实时生效；applying 互斥可能丢最后一次 input，
   尾随 200ms 补应用保证最终值落盘（与设置窗口同款） */
let spBgTimer = null;
spBgColor.addEventListener("input", () => {
  applySpStyle();
  clearTimeout(spBgTimer);
  spBgTimer = setTimeout(applySpStyle, 200);
});

btnStyleLock.addEventListener("click", async () => {
  try {
    // 成功后 Go 单窗重推（经中继到达），UI 状态经 hydrate 回填
    await wails.Call.ByName(NS + "SetNoteStyleLock", id, !locked);
  } catch (err) {
    spMsg.textContent = String(err);
  }
});

function syncMDUI() {
  mdCheck.checked = mdOn;
}

mdCheck.addEventListener("click", async () => {
  try {
    await wails.Call.ByName(NS + "SetMDRender", id, mdCheck.checked);
  } catch (err) {
    mdCheck.checked = mdOn; // 失败回弹
    spMsg.textContent = String(err);
  }
});

btnStyleClose.addEventListener("click", () => {
  wails.Events.Emit("stylepanel:close", {});
});

/* ── 分类管理（自 note.js 迁入，cats 来源改为 hydrate 载荷）────────── */

function renderCatList() {
  catListEl.textContent = "";
  const inMerge = mergingCat !== null;
  cats.forEach((cat, i) => {
    const row = document.createElement("div");
    row.className = "note-cat-row";
    const name = document.createElement("span");
    name.className = "note-cat-name";
    name.textContent = cat;
    row.appendChild(name);
    if (inMerge) {
      if (cat !== mergingCat) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "note-btn mini";
        b.textContent = "并入";
        b.title = "把「" + mergingCat + "」的待办并入「" + cat + "」";
        b.addEventListener("click", () => {
          const src = mergingCat;
          mergingCat = null;
          catApply(cats.filter((c) => c !== src), { [src]: cat });
        });
        row.appendChild(b);
      }
    } else if (cat === "未分类") {
      const hint = document.createElement("span");
      hint.className = "note-cat-fixed";
      hint.textContent = "固定";
      row.appendChild(hint);
    } else {
      name.title = "双击改名";
      name.addEventListener("dblclick", () => startCatRename(row, cat, i));
      const mk = (label, title, fn) => {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "note-btn mini";
        b.textContent = label;
        b.title = title;
        b.addEventListener("click", fn);
        return b;
      };
      if (i > 0) row.appendChild(mk("上", "上移", () => catMove(i, -1)));
      if (i < cats.length - 2) row.appendChild(mk("下", "下移", () => catMove(i, 1))); // 未分类恒最后
      row.appendChild(mk("并", "合并到其他分类", () => {
        mergingCat = cat;
        catMsgEl.textContent = "点击目标分类的「并入」完成合并；点「取消合并」放弃";
        renderCatList();
      }));
      row.appendChild(mk("删", "删除（待办移入未分类）", () => {
        catApply(cats.filter((c) => c !== cat), { [cat]: "未分类" });
      }));
    }
    catListEl.appendChild(row);
  });
  if (inMerge) {
    const cancel = document.createElement("button");
    cancel.type = "button";
    cancel.className = "note-btn mini";
    cancel.textContent = "取消合并";
    cancel.addEventListener("click", () => {
      mergingCat = null;
      catMsgEl.textContent = "";
      renderCatList();
    });
    catListEl.appendChild(cancel);
  }
}

function catMove(i, d) {
  const next = cats.slice();
  const tmp = next[i];
  next[i] = next[i + d];
  next[i + d] = tmp;
  catApply(next, {});
}

function startCatRename(row, oldName, i) {
  if (row.querySelector("input")) return;
  const input = document.createElement("input");
  input.type = "text";
  input.maxLength = 30;
  input.value = oldName;
  input.className = "note-cat-rename";
  const name = row.querySelector(".note-cat-name");
  name.hidden = true;
  row.insertBefore(input, name);
  input.focus();
  input.select();
  let done = false;
  const finish = (ok) => {
    if (done) return;
    done = true;
    input.remove();
    name.hidden = false;
    if (!ok) return;
    const v = input.value.trim();
    if (v === "" || v === oldName) return;
    const next = cats.slice();
    next[i] = v;
    catApply(next, { [oldName]: v });
  };
  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.isComposing) {
      e.preventDefault();
      finish(true);
    } else if (e.key === "Escape") {
      e.preventDefault();
      finish(false);
    }
  });
  input.addEventListener("blur", () => finish(true));
}

async function catApply(nextCats, rewrites) {
  try {
    await wails.Call.ByName(NS + "ApplyTodoCategories", nextCats, rewrites);
    catMsgEl.textContent = "";
    // 成功后 Go 单窗重推 → 经中继到达 → applyData 重绘分类列表
  } catch (err) {
    catMsgEl.textContent = "应用失败：" + err;
    renderCatList();
  }
}

function addCat() {
  const v = catNewEl.value.trim();
  if (v === "") return;
  catNewEl.value = "";
  const rest = cats.slice(0, cats.length - 1); // 未分类之前追加
  catApply(rest.concat([v, "未分类"]), {});
}
btnCatAdd.addEventListener("click", addCat);
catNewEl.addEventListener("keydown", (e) => {
  if (e.key === "Enter" && !e.isComposing) {
    e.preventDefault();
    addCat();
  }
});

/* ── 首屏与推送 ───────────────────────────────────────────────────── */

async function load() {
  try {
    applyData(await wails.Call.ByName(NS + "GetStylePanel", id));
  } catch (err) {
    // 便签不存在（销毁竞态等）：禁用表单 + 行内提示，面板不崩
    spMsg.textContent = String(err);
    for (const el of Object.values(spFields)) el.disabled = true;
    spBgColor.disabled = true;
    btnStyleLock.disabled = true;
  }
  wails.Events.Emit("stylepanel:ready", { id });
}

wails.Events.On("stylepanel:hydrate", (ev) => {
  const data = ev && ev.data;
  if (data && data.id) applyData(data);
});

load();
