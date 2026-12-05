'use strict';
/* ── 状态 ─────────────────────────────────────────────────────────── */
const LS_KEY = 'wb2api.key', LS_THEME = 'wb2api.theme';

/* 纯函数层（logic.js）：转义 / 时间解析 / 各种格式化。这些函数不碰 DOM，单独成文件
   才能用 node 直接跑断言（见 logic_test.js）。加载顺序由 index.html 保证——logic.js
   必须排在 app.js 之前，否则这里解构到 undefined，整份脚本在首行就抛 TypeError。 */
const {
  esc, ago, dur, parseAPITime, fmtLocalDateTime, fmtK, fmtBytes,
  fmtTok, fmtMs, fmtRate, trimFixed, fmtCredit, fmtCreditRatio, fmtModelRate,
  fmtCreditWan, accState, accNeed, accRank, pkCreditLevel,
  pkToggleFilter, pkParseSegLabel, renewDeadTip,
} = window.WBLogic;

/* lsGet/lsSet：localStorage 安全包装——隐私模式/禁用存储的浏览器直接访问会抛
   SecurityError 中断整份脚本（此前顶层多处的裸访问让面板整体白屏）。 */
function lsGet(k) { try { return localStorage.getItem(k); } catch (e) { return null; } }
function lsSet(k, v) { try { localStorage.setItem(k, v); } catch (e) { /* 存不了就算了 */ } }
let pollLastOKAt = 0; // 最近一次轮询成功时刻（离线指示用）

/* ── mk()：DOM 工厂（新代码优先用这个，别再拼 innerHTML）──────────────
   text 一律走 textContent，用户/服务端数据从结构上不可能变成 HTML——XSS 防护
   不再依赖"每处都记得调 esc()"。参照 yetone/magpie（其 app.js 24903 行只有 7 处
   innerHTML 且全是 SVG 常量）。本文件既有的 innerHTML 已逐行核过转义
   （见 frontend_ratchet_test.go 的 TestAppJSServerFieldsEscaped），不强制迁移；但新写
   的渲染一律用 mk()，innerHTML 总数由 TestAppJSInnerHTMLRatchet 锁住只能减不能增。

   为什么不叫 el()（magpie 的名字）：本文件已有 10 处局部变量 `const el = ...`，
   同名会被遮蔽——那 10 个函数里调 el('div') 会拿到 DOM 元素而非工厂，报
   "el is not a function"。mk 零冲突。

   用法：
     mk('span', 'chip-meta', 'Free')                      → <span class="chip-meta">Free</span>
     mk('td', { class: 'num', title: uid }, fmtTok(n))    → 属性走 setAttribute
     mk('div', 'row', [mk('b', '', 'a'), mk('i', '', 'b')]) → 子节点数组
     mk('input', { type: 'checkbox', 'data-u': uid })      → 空元素
     mk('b', '', '无 class 的文本')                         → 省 class 传 ''
   第二参分派规则（**字符串一律视为 class**，不做魔法猜测——mk('b','hello') 会把 hello
   当 class，这是故意的：与 magpie 的 el(tag, cls, text) 签名一致，可预测性优先）：
     string 且非空 → class；plain object → props；数组 / Node / 其它 → 当作 children，
     此时第三参忽略。
   mkProps 等价于 mk 但属性必填；appendAny 是子节点分派（string→textContent 不转义）。 */
function mk(tag, cls, text) {
  const e = document.createElement(tag);
  if (typeof cls === 'string') {
    if (cls) e.className = cls;
  } else if (cls && typeof cls === 'object' && !Array.isArray(cls) && !(cls instanceof Node)) {
    applyProps(e, cls);
  } else if (cls !== undefined && cls !== null) {
    // 数组 / Node / 其它非对象值：直接当 children，省掉第三参。
    appendAny(e, cls);
    return e;
  }
  appendAny(e, text);
  return e;
}
/* mkProps：属性必填版，mk('input', {...}, text) 的显式写法。 */
function mkProps(tag, props, text) {
  const e = document.createElement(tag);
  applyProps(e, props);
  appendAny(e, text);
  return e;
}
function applyProps(e, props) {
  for (const k in props) {
    const v = props[k];
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class' || k === 'className') e.className = v;
    else if (k === 'style' && typeof v === 'object') Object.assign(e.style, v);
    else if (k === 'text') e.textContent = v;
    else if (k.slice(0, 2) === 'on' && typeof v === 'function') e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? '' : v);
  }
}
/* appendAny：string → textContent；Node → append；数组 → 逐个；null/undefined/false 跳过。 */
function appendAny(e, v) {
  if (v === undefined || v === null || v === false) return;
  if (Array.isArray(v)) { v.forEach(x => appendAny(e, x)); return; }
  if (v instanceof Node) { e.appendChild(v); return; }
  e.appendChild(document.createTextNode(String(v)));
}

/* ── Esc 关闭弹窗（注册表模式）──────────────────────────────────────
   有清理逻辑的弹窗（定时器/轮询/选中态）注册专属 close 函数，其余默认 remove
   class；keyVeil 带 data-lock（鉴权锁，密钥没填不能 Esc 关）。声明置顶：文件
   中段的注册调用（btnCloseAdd 等绑定处）先于本段执行，const 会 TDZ。 */
const veilClosers = new Map(); // veilId -> closeFn
function registerVeilCloser(id, fn) { veilClosers.set(id, fn); }

/* ── 弹窗无障碍：语义 + 焦点 ─────────────────────────────────────────
   .veil/.dlg 是纯 div，浏览器与读屏都不知道它是对话框：没有 role/aria-modal，
   焦点也不受约束，键盘用户 Tab 会跑到遮罩背后的页面上。这里统一补语义，并在
   打开时把焦点移入、关闭时还给触发元素、Tab 循环锁在弹窗内。
   不动结构与 CSS；各调用点只把 classList 开关换成 showVeil/hideVeil。 */
let veilReturnFocus = null;
const VEIL_FOCUSABLE = 'a[href],button:not([disabled]),input:not([type=hidden]),select,textarea,[tabindex]:not([tabindex="-1"])';

/* 弹窗打开时给主容器加 inert：Tab 陷阱只管键盘，读屏仍能浏览遮罩背后的内容
   （aria-modal 只是提示，不强制隔离）。inert 让整棵子树退出可聚焦树与无障碍树，
   是 aria-modal 缺的那一半。.veil 是 .shell 的兄弟节点，所以不会把自己也封掉。
   老浏览器不认识 inert 就退化为原来的行为，无副作用。 */
function setShellInert(on) {
  const shell = document.querySelector('.shell');
  if (!shell) return;
  if (on) shell.setAttribute('inert', '');
  else shell.removeAttribute('inert');
}

function showVeil(id) {
  const v = $(id);
  if (!v) return;
  const dlg = v.querySelector('.dlg');
  if (dlg) {
    dlg.setAttribute('role', 'dialog');
    dlg.setAttribute('aria-modal', 'true');
    const h = dlg.querySelector('h3');
    const label = h && h.textContent.trim();
    if (label) dlg.setAttribute('aria-label', label); // 无 h3 时保留原样，不编造名字
  }
  if (!v.classList.contains('on')) veilReturnFocus = document.activeElement;
  v.classList.add('on');
  setShellInert(true);
  const first = v.querySelector(VEIL_FOCUSABLE);
  // 与既有的 openKey() 手写 focus 不冲突：都指向弹窗内首个可聚焦元素。
  if (first) setTimeout(() => { if (v.classList.contains('on')) first.focus(); }, 30);
}
function hideVeil(id) {
  const v = $(id);
  if (!v) return;
  v.classList.remove('on');
  // 只有确实没有弹窗留在屏上时才解锁背景（当前不支持嵌套弹窗，防御性写法）。
  if (!document.querySelector('.veil.on')) setShellInert(false);
  if (veilReturnFocus && document.contains(veilReturnFocus)) veilReturnFocus.focus();
  veilReturnFocus = null;
}
addEventListener('keydown', e => {
  if (e.key !== 'Tab') return;
  const v = document.querySelector('.veil.on');
  if (!v) return;
  const f = Array.from(v.querySelectorAll(VEIL_FOCUSABLE)).filter(el => el.offsetParent !== null);
  if (!f.length) return;
  const first = f[0], last = f[f.length - 1];
  if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
  else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
});
addEventListener('keydown', e => {
  if (e.key !== 'Escape') return;
  const on = document.querySelector('.veil.on');
  if (!on || on.dataset.lock) return;
  const fn = veilClosers.get(on.id);
  if (fn) fn();
  else hideVeil(on.id);
});
let theme = lsGet(LS_THEME) || 'auto';   // auto | light | dark
let view = 'accounts';
let overviewData = null, cfgLoaded = null;
/* overviewReqSeq 防竞态：5s 轮询与动作后刷新可并发，慢的旧响应不得覆盖新状态。 */
let overviewReqSeq = 0;
let logPin = true, loginState = null, loginTimer = null, loginCloseTimer = null;
let refTimer = null;
/* 视图级筛选状态（模块级声明放在文件顶部，避免顶层 go() 早于声明执行时踩 TDZ）。 */
let mdFilter = { q: '', realm: '', cap: '', effort: '', promo: '', sort: 'default' };
let mdAll = [], mdProbes = {}, mdProbeOf = () => undefined;
let reqFilter = { q: '', outcome: '' };
let reqEntries = [];
let usDim = 'account', usCreditDim = 'account', usSort = 'total';
let usageData = null;
let reqRangeState = null; // 请求记录的时间范围（用量页的见 trangeState）

const $ = id => document.getElementById(id);

/* ── 主题 ─────────────────────────────────────────────────────────── */
/* 两态翻转（浅/深），首次访问跟随系统偏好；点击总是切换可见外观，符合直觉。 */
function effTheme() {
  return theme === 'auto' ? (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark') : theme;
}
function applyTheme() {
  const eff = effTheme();
  document.documentElement.dataset.theme = eff;
  $('icoTheme').innerHTML = eff === 'light'
    ? '<circle cx="8" cy="8" r="3"/><path d="M8 1v2M8 13v2M1 8h2M13 8h2M3.2 3.2l1.4 1.4M11.4 11.4l1.4 1.4M12.8 3.2l-1.4 1.4M4.6 11.4l-1.4 1.4"/>'
    : '<path d="M13.2 9.6A5.6 5.6 0 0 1 6.4 2.8a5.6 5.6 0 1 0 6.8 6.8z"/>';
  $('btnTheme').title = eff === 'light' ? '切换到深色' : '切换到浅色';
}
addEventListener('change', applyTheme);
$('btnTheme').onclick = () => {
  theme = effTheme() === 'light' ? 'dark' : 'light';
  lsSet(LS_THEME, theme);
  applyTheme();
};
applyTheme();

/* ── 请求 ─────────────────────────────────────────────────────────── */
async function api(path, opts = {}) {
  const h = Object.assign({}, opts.headers || {});
  const k = lsGet(LS_KEY);
  if (k) h['Authorization'] = 'Bearer ' + k;
  if (opts.body && !(opts.body instanceof FormData)) h['Content-Type'] = 'application/json';
  const r = await fetch('/panel/api/' + path, Object.assign({}, opts, { headers: h }));
  if (r.status === 401) { openKey(); throw new Error('密钥无效或未填写'); }
  // raw：调用方要自己消费 Response（导出/下载/导入等二进制或流式场景），
  // 只做 401 归一与 ok 检查，不强制 json 解析。
  if (opts.raw) {
    if (!r.ok) {
      const d = await r.json().catch(() => ({}));
      throw new Error(d.error || ('HTTP ' + r.status));
    }
    return r;
  }
  const d = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(d.error || ('HTTP ' + r.status));
  return d;
}
/* tstDismiss Toast 退场：先加 .out 跑淡出，再移除节点。直接 remove 会瞬间抽掉 flex
   高度、下方 Toast 跳位。
   移除用 setTimeout 而非 animationend——prefers-reduced-motion 规则会把 animation 设为
   none，animationend 永不触发，依赖它会让 Toast 在无动画偏好的用户屏幕上永久堆积
   （已在 1.19.1 分支实测复现）。200ms > 180ms 退场时长，留一帧余量。
   重复调用安全：已带 .out 的直接 return，避免点击「撤销」与超时撞车时二次移除。 */
function tstDismiss(el) {
  if (!el || el.classList.contains('out')) return;
  el.classList.add('out');
  setTimeout(() => el.remove(), 200);
}
function toast(msg, cls) {
  const el = document.createElement('div');
  el.className = 'tst ' + (cls || '');
  el.textContent = msg;
  $('toasts').appendChild(el);
  setTimeout(() => tstDismiss(el), 3600);
}

/* toastAction 带动作按钮的 toast（移除撤销用）。
   保留 toast() 原签名不变，旧调用点无需改动；超时后按钮消失，不可再撤销。 */
function toastAction(msg, actionText, fn, ms) {
  const btn = mk('button', { class: 'xs ghost', style: { marginLeft: '10px' } }, actionText);
  let used = false;
  btn.onclick = async () => {
    if (used) return;
    used = true;
    btn.disabled = true;
    try { await fn(); tstDismiss(box); }
    catch (e) { btn.disabled = false; toast('恢复失败：' + e.message, 'err'); }
  };
  // mk() 迁移示范（原 20 行手动 createElement）：text 走 textContent，结构上免转义。
  const box = mk('div', 'tst ok', [mk('span', '', msg), btn]);
  $('toasts').appendChild(box);
  setTimeout(() => tstDismiss(box), ms || 8000);
}
// esc 文本/属性双安全转义。不能只用 div.innerHTML（它转义 <>& 但不转义引号），
// 否则字符串拼进 HTML 属性（如 title="uid: ..."）时引号可闭合属性并注入事件处理器。
// 显式替换 5 个字符：& < > " '（& 必须最先，避免二次转义）。
/* ── 时间范围控件（用量 / 请求记录共用）────────────────────────────────
   预设项：今天 / 近 24 小时 / 近 3 天 / 近 7 天 / 近 30 天 / 全部历史 / 自定义。

   为什么区间一律由前端算好再发：
     - 「今天」必须是**浏览器本地时区**的 00:00 起。服务端时区未必与浏览器一致
       （容器常挂 TZ=Asia/Shanghai，而浏览器可能在任何时区），让服务端算"今天"
       会在跨时区时切错日子。
     - 「自定义」本来就是用户挑的具体时刻，没有任何服务端推导空间。

   滚动预设（近 N 小时/天）则保留 hours 参数：服务端按整点对齐的滚动窗口与旧
   行为逐位一致，前端自己减 N 小时会多算/少算一个边界桶。 */
const TRANGE_PRESETS = [
  ['today', '今天'],
  ['24', '近 24 小时'],
  ['72', '近 3 天'],
  ['168', '近 7 天'],
  ['720', '近 30 天'],
  ['0', '全部历史'],
  ['custom', '自定义…'],
];
const TRANGE_DEFAULT = '72';
const trangeStates = new Map(); // hostId → { preset, from: Date|null, to: Date|null }

// dtLocalValue / dtLocalParse 与 <input type=datetime-local> 的取值格式互转
// （YYYY-MM-DDTHH:mm，本地时区；ES 里"带时间的日期串"按本地解析，正是我们要的）。
function dtLocalValue(d) {
  const p = n => String(n).padStart(2, '0');
  return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + 'T' +
    p(d.getHours()) + ':' + p(d.getMinutes());
}
function dtLocalParse(s) {
  if (!s) return null;
  const d = new Date(s);
  return isNaN(d.getTime()) ? null : d;
}

// trangeMidnight 今天 00:00（本地时区）。
function trangeMidnight() {
  const d = new Date();
  d.setHours(0, 0, 0, 0);
  return d;
}

function trangeState(id) {
  if (!trangeStates.has(id)) {
    // 「自定义」的初始值给一段有意义的默认：今天 00:00 → 现在。
    trangeStates.set(id, { preset: TRANGE_DEFAULT, from: trangeMidnight(), to: new Date() });
  }
  return trangeStates.get(id);
}

// trangeRender 画出控件骨架（幂等：重复调用会保留当前状态）。
function trangeRender(id) {
  const host = $(id);
  if (!host) return;
  const st = trangeState(id);
  const custom = st.preset === 'custom';
  host.innerHTML =
    '<select class="tr-preset" aria-label="时间范围">' +
    TRANGE_PRESETS.map(([v, label]) =>
      '<option value="' + v + '"' + (v === st.preset ? ' selected' : '') + '>' + esc(label) + '</option>').join('') +
    '</select>' +
    '<span class="tr-custom"' + (custom ? '' : ' hidden') + '>' +
    '<input type="datetime-local" class="tr-from" value="' + esc(st.from ? dtLocalValue(st.from) : '') + '" aria-label="起始时间">' +
    '<span class="tr-sep">→</span>' +
    '<input type="datetime-local" class="tr-to" value="' + esc(st.to ? dtLocalValue(st.to) : '') + '" aria-label="结束时间">' +
    '</span>';
  const preset = host.querySelector('.tr-preset');
  if (preset) preset.onchange = () => {
    st.preset = preset.value;
    // 从别的预设切到自定义时，把区间重置为"今天 00:00 → 现在"，
    // 免得用户上次留下的半年区间被无声沿用。
    if (st.preset === 'custom' && (!st.from || !st.to)) { st.from = trangeMidnight(); st.to = new Date(); }
    trangeRender(id);
    trangeEmit(id);
  };
  const fromEl = host.querySelector('.tr-from');
  const toEl = host.querySelector('.tr-to');
  const readCustom = () => {
    st.from = dtLocalParse(fromEl.value);
    st.to = dtLocalParse(toEl.value);
    // 起止颠倒就地标红（不静默纠正：用户可能正输到一半）。
    const bad = st.from && st.to && st.from > st.to;
    fromEl.classList.toggle('tr-bad', !!bad);
    toEl.classList.toggle('tr-bad', !!bad);
    if (bad) return;
    trangeEmit(id);
  };
  if (fromEl) fromEl.onchange = readCustom;
  if (toEl) toEl.onchange = readCustom;
}

const trangeHandlers = new Map();
// trangeBind 渲染控件并登记变化回调。**不**在绑定时触发回调：各视图的首次加载
// 由 go() 统一驱动，这里再触发一次会让打开页面时打两遍接口。
function trangeBind(id, onChange, preset) {
  trangeHandlers.set(id, onChange);
  if (preset) trangeState(id).preset = preset;
  trangeRender(id);
}
function trangeEmit(id) {
  const fn = trangeHandlers.get(id);
  if (fn) fn();
}

// trangeQuery 把当前选择翻译成查询参数。
//   rolling=true  → 滚动预设发 hours（服务端整点对齐），今天/自定义发 from/to
//   rolling=false → 一律发 from/to（归档是线性日志，前端算区间更直观）
// 「全部历史」两者都不发。
function trangeQuery(id, rolling) {
  const st = trangeState(id);
  const q = new URLSearchParams();
  const sec = d => Math.floor(d.getTime() / 1000);
  if (st.preset === 'custom') {
    if (st.from) q.set('from', sec(st.from));
    if (st.to) q.set('to', sec(st.to));
    return q;
  }
  if (st.preset === 'today') {
    q.set('from', sec(trangeMidnight()));
    return q;
  }
  if (st.preset === '0') return q;
  if (rolling) { q.set('hours', st.preset); return q; }
  q.set('from', sec(new Date(Date.now() - Number(st.preset) * 3600 * 1000)));
  return q;
}

// trangeLabel 人读口径，用于「用量总览」右上角这类需要回显区间的位置。
function trangeLabel(id) {
  const st = trangeState(id);
  const found = TRANGE_PRESETS.find(p => p[0] === st.preset);
  if (st.preset !== 'custom') return found ? found[1] : '';
  if (!st.from && !st.to) return '自定义';
  const f = d => d ? (d.getMonth() + 1) + '-' + String(d.getDate()).padStart(2, '0') + ' ' +
    String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0') : '…';
  return f(st.from) + ' → ' + f(st.to);
}
function rateLimitMeta(row, now) {
  const model = String(row && row.model || '未知模型');
  const kind = String(row && row.kind || 'rate_limit');
  const resetAt = parseAPITime(row && row.reset_at);
  const until = parseAPITime(row && row.until);
  const deadline = resetAt || until;
  const remaining = deadline > now ? Math.round((deadline - now) / 1000) : 0;
  if (kind === 'model_unavailable') {
    return {
      model,
      kind,
      detail: remaining ? '预计 ' + dur(remaining) + ' 后重试' : '等待重新探测',
      title: model + '\n模型当前不可用' + (deadline ? '\n最早重试：' + fmtLocalDateTime(deadline) : ''),
    };
  }
  let detail = resetAt
    ? '预计 ' + fmtLocalDateTime(resetAt) + ' 解封' + (remaining ? '（剩余 ' + dur(remaining) + '）' : '')
    : (until ? '预计 ' + fmtLocalDateTime(until) + ' 恢复（剩余 ' + dur(remaining) + '）' : '预计解封时间未知');
  const title = [model, resetAt ? '上游重置：' + fmtLocalDateTime(resetAt) : '上游重置：时间未知'];
  if (until && resetAt && until < resetAt) {
    detail += ' · 网关最快 ' + dur(Math.max(0, Math.round((until - now) / 1000))) + ' 后重试';
    title.push('网关最早重试：' + fmtLocalDateTime(until));
  }
  return { model, kind, detail, title: title.join('\n') };
}
function rateLimitRowsHtml(rows, now) {
  const list = Array.isArray(rows) ? rows.filter(row => row && row.model) : [];
  if (!list.length) return '';
  return '<div class="rate-limits">' + list.map(row => {
    const m = rateLimitMeta(row, now);
    return '<div class="rate-limit ' + (m.kind === 'model_unavailable' ? 'model-unavailable' : '') +
      '" title="' + esc(m.title) + '"><b>' + esc(m.model) + '</b><span>' + esc(m.detail) + '</span></div>';
  }).join('') + '</div>';
}

function formatTokenCount(tokens) {
  if (tokens == null || tokens === '') return '—';
  const n = Number(tokens);
  if (!Number.isFinite(n) || n < 0) return '—';
  if (n < 1000) return String(Math.round(n));
  const units = [['k', 1e3], ['m', 1e6], ['b', 1e9]];
  let unit = units[0];
  for (const candidate of units) {
    if (n >= candidate[1]) unit = candidate;
  }
  let value = n / unit[1];
  let rounded = Number(value.toFixed(1));
  // 999999 → 1m，而不是 1000k；四舍五入后自动升级单位。
  const next = units[units.indexOf(unit) + 1];
  if (next && rounded >= 1000) {
    unit = next;
    value = n / unit[1];
    rounded = Number(value.toFixed(1));
  }
  return rounded + unit[0];
}

function formatLatency(ms) {
  if (ms == null || ms === '') return '—';
  const n = Number(ms);
  if (!Number.isFinite(n) || n <= 0) return '—';
  return n < 1000 ? Math.round(n) + 'ms' : (n / 1000).toFixed(1).replace(/\.0$/, '') + 's';
}
function formatRate(rate) {
  if (rate == null || rate === '') return '—';
  const n = Number(rate);
  if (!Number.isFinite(n) || n < 0) return '—';
  return n.toFixed(1) + 'tok/s';
}

/* ── 密钥门 ───────────────────────────────────────────────────────── */
function openKey() { showVeil('keyVeil'); setTimeout(() => $('keyInput').focus(), 60); }
$('btnKey').onclick = async () => {
  const v = $('keyInput').value.trim();
  if (!v) return;
  lsSet(LS_KEY, v);
  try {
    await api('overview');
    $('keyErr').hidden = true;
    hideVeil('keyVeil');
    start();
  } catch (e) { $('keyErr').hidden = false; }
};
$('keyInput').addEventListener('keydown', e => { if (e.key === 'Enter') $('btnKey').click(); });

/* ── 路由 ─────────────────────────────────────────────────────────── */
/* 积分包明细共享缓存：「积分构成」视图与首页「积分到期提醒」卡片共用同一份
   /panel/api/packages 数据（逐账号实时查上游，能省一次是一次）。声明在路由区
   是因为 go() 的初始调用就会触发首页卡片的渲染，必须先于它就位。 */
let lastPackages = null;
let lastPackagesAt = 0;
let expFetching = false;                       // 到期卡片在途标记（防重复打上游）
const EXP_FRESH_MS = 2 * 60 * 1000;            // 缓存新鲜窗口：2 分钟内复用

const TITLES = { accounts: '账号池', usage: '用量', packages: '积分构成', taskscenter: '任务中心', models: '模型与档位', config: '配置', logs: '运行日志' };
function go(v) {
  view = v;
  document.querySelectorAll('.view').forEach(s => s.hidden = s.id !== 'view-' + v);
  document.querySelectorAll('.nav a').forEach(a => a.classList.toggle('on', a.dataset.view === v));
  $('ttl').textContent = TITLES[v];
  if (v === 'models' && !$('mdBody').children.length) loadModels();
  if (v === 'config') loadConfig();
  if (v === 'logs') loadLogs();
  if (v === 'usage') loadUsage();
  if (v === 'packages') loadPackages();
  // 趋势卡默认折叠且已移到表后：进入视图时不预取（省一次上游查询），
  // 展开时由 #btnTrend 触发。到期 chip 仍需要数据，故 loadExpiry 保留。
  if (v === 'accounts') loadExpiry();
  if (v === 'taskscenter') reattachQueueView();
}
document.querySelectorAll('.nav a').forEach(a => a.onclick = e => { e.preventDefault(); go(a.dataset.view); history.replaceState(null, '', '#' + a.dataset.view); });
/* 首次进入延到本轮脚本求值之后再 go()。
   原因：go() 会同步触发视图的数据加载（loadUsage/loadLogs/loadPackages…），而这些
   函数读到的模块级 let/const（usageRateWarmAt、PK_* 等）在文件后半段才初始化——
   直接深链 #usage / #packages 打开页面时会踩 TDZ（"Cannot access 'x' before
   initialization"），表现为该页永远显示"读取失败"，而点导航进去一切正常。
   延迟 0ms 让整份脚本先求值完，是修这一类问题最省事也最不容易再犯的办法。 */
setTimeout(() => {
  const hash = (location.hash || '#accounts').slice(1);
  go(hash in TITLES ? hash : 'accounts');
}, 0);

/* ── 账号池 ───────────────────────────────────────────────────────── */
/* accFilter 账号列表筛选（仿 mdFilter 模式）：q 匹配昵称/uid 子串，tag 精确命中，
   st 状态维度（pending = accNeed 为真，dead = dead_kind 非空的失效号，
   ok = 非 dead 的其余账号）。sort 见 accSortRank 旁的说明。 */
const accFilter = { q: '', tag: '', st: '', sort: 'risk' };
function accApply(list) {
  const tagsMap = (overviewData && overviewData.tags) || {};
  const q = accFilter.q.trim().toLowerCase();
  const floor = (overviewData && overviewData.credit_floor) || 0;
  const out = (list || []).filter(s => {
    if (q && !(String(s.nickname || '').toLowerCase().includes(q) || String(s.uid || '').toLowerCase().includes(q))) return false;
    if (accFilter.tag && !((tagsMap[s.uid] || []).includes(accFilter.tag))) return false;
    // 「需处理」必须与 KPI 同源（accNeed），两处各写一遍判据数字必然对不上。
    if (accFilter.st === 'pending' && !accNeed(s, floor)) return false;
    if (accFilter.st === 'dead' && !s.dead_kind) return false;
    if (accFilter.st === 'ok' && s.dead_kind) return false;
    return true;
  });
  // 排序：默认「风险优先」——需处理的最前，其次按状态严重度，最后按积分升序。
  // 每一级都落到 uid，保证同一份数据每次渲染顺序完全一致（否则行会随轮询跳动）。
  out.sort((a, b) => {
    if (accFilter.sort === 'credits') {
      return (a.credits || 0) - (b.credits || 0) || String(a.uid).localeCompare(String(b.uid));
    }
    if (accFilter.sort === 'last') {
      // parseAPITime 对空值返回 0，未成功过的号自然排最前（最该看）。
      return parseAPITime(a.last_success) - parseAPITime(b.last_success) || String(a.uid).localeCompare(String(b.uid));
    }
    if (accFilter.sort === 'errors') {
      return (b.err_total || 0) - (a.err_total || 0) || String(a.uid).localeCompare(String(b.uid));
    }
    return accRank(a, floor) - accRank(b, floor)
      || (a.credits || 0) - (b.credits || 0)
      || String(a.uid).localeCompare(String(b.uid));
  });
  return out;
}

/* sanitizeAccReason 把上游英文错误压成行内可读的短词。
   原始 error 只进 title 与详情抽屉——行内塞整段 401/12153 会把行撑高且没人看得懂。 */
function sanitizeAccReason(s) {
  if (!s.reason) return '';
  const r = String(s.reason);
  if (s.dead_kind === 'session_dead') return '会话失效';
  if (s.dead_kind === 'banned') return '上游封禁';
  if (/12153|invalid_grant|Session doesn't have required client/i.test(r)) return '会话失效';
  if (/11140|risk|风控/i.test(r)) return '风控拦截';
  if (/\b401\b/.test(r)) return '鉴权失败';
  if (/\b429\b|rate limit/i.test(r)) return '限流中';
  if (/\b5\d\d\b/.test(r)) return '上游错误';
  return r.length > 14 ? r.slice(0, 14) + '…' : r;
}

/* 状态徽章形状：形状 + 文字 + 颜色三重编码，不只靠颜色（色弱可辨）。
   circle 可用 / triangle 冷却 / square 暂停与禁用 / diamond 待重登与封号。 */
function accStateIcon(k) {
  const o = '<svg class="st-ico" viewBox="0 0 12 12" width="10" height="10" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">';
  if (k === 'cooling') return o + '<path d="M6 1.6 11 10H1z"/></svg>';
  if (k === 'paused' || k === 'disabled') return o + '<rect x="2.2" y="2.2" width="7.6" height="7.6" rx="1.2"/></svg>';
  if (k === 'relogin' || k === 'banned') return o + '<path d="M6 1.4 10.6 6 6 10.6 1.4 6z"/></svg>';
  return o + '<circle cx="6" cy="6" r="4.2"/></svg>';
}

/* renewDeadTip 已下沉到 logic.js（纯计算，须能被 node 断言覆盖），此处直接使用解构值。 */
/* setStat 只在值真正变化时触发一次脉冲高亮。首帧（初始 '-'）不触发——那是页面
   加载，不是"数据变了"，给所有数字都闪一下反而没有信息量。
   去掉类再强制回流才能重启动画：直接 add 不会让已播过的 animation 重播。 */
function setStat(id, val) {
  const el = $(id);
  if (!el) return;
  const next = String(val);
  const prev = el.textContent;
  el.textContent = next;
  if (prev === next || prev === '-') return;
  el.classList.remove('changed');
  void el.offsetWidth;          // 强制回流，让同名 animation 重新开始
  el.classList.add('changed');
}

/* accRowsShown 记录账号表是否已经在屏上渲染过一轮。用途只有一个：决定本次
   renderAccounts 要不要播放入场 stagger。
   5 秒轮询（refreshVisible → loadOverview）与筛选走同一条 innerHTML 重绘路径，
   quiet 参数只控制错误提示与 pollPaused 闸门、不区分"首次"，所以不能拿它判断。
   无差别挂动画会让整张表每 5 秒重播一遍入场——这是最典型的"动效帮倒忙"。 */
let accRowsShown = false;
function renderAccounts(list, filtered) {
  const tb = $('accBody');
  // 首次渲染（或从空表变为有数据）才入场；轮询与筛选重绘不入场。
  const enter = !accRowsShown;
  if (!list.length) {
    const msg = filtered
      ? '<div class="big">没有匹配筛选条件的账号</div>调整关键字或标签筛选，或点击右上角「添加账号」'
      : '<div class="big">账号池是空的</div>点击右上角「添加账号」，用浏览器登录一个 WorkBuddy 账号';
    tb.classList.remove('enter');
    tb.innerHTML = '<tr><td colspan="8"><div class="empty">' + msg + '</div></td></tr>';
    // 空表不算"渲染过一轮"：之后首次出现账号时仍应播放入场。
    return;
  }
  accRowsShown = true;
  // 有总额度（credits_total）→ 进度条按自身 剩余/总额 百分比；旧数据无总额 → 退回池内最高=100%
  const maxCred = Math.max(1, ...list.map(s => s.credits || 0));
  // 重绘前抓一份焦点/勾选/滚动快照：5s 轮询会整表重建，不恢复的话
  // 用户正在键盘操作时焦点会掉回 BODY（旧实现实测 6.5s 掉一次）。
  const snap = accSnap();
  tb.innerHTML = list.map((s, idx) => {
    // 状态一律来自 accState()——本函数不再自己算冷却/禁用判据，
    // 否则会与 KPI「需处理」、批量跳过判定三处漂移。
    const st = accState(s);
    const isBad = st.tone === 'bad';
    const isCool = st.tone === 'warn';
    const rowCls = 'acc-row state-' + st.k + (isBad ? ' is-bad' : (isCool ? ' is-cool' : ''));
    // 亚健康计数（连续 session 判死进度）只进 title，不占行内空间。
    const sdTip = (!s.disabled && s.session_dead_fails > 0)
      ? '连续 session 判死 ' + s.session_dead_fails + '/3，满 3 次自动禁用；保活或请求成功即清零' : '';
    // 不可续期提示（renew_dead）：上游已吊销 refresh token，但 access token 仍未过期，
    // 账号还能接流量到 AT 自然到期，之后必然断服，只能人工重登。倒计时是**上界**
    // ——实测有号在 exp 前 15 天就被边缘直接 401，不能当成"能用到那天"的承诺。
    const rdTip = renewDeadTip(s);
    // 标签（overview.tags 透出，落盘 account.tags；随导出/导入往返）。
    const myTags = ((overviewData && overviewData.tags) || {})[s.uid] || [];
    const short = s.uid.length > 12 ? s.uid.slice(0, 12) + '…' : s.uid;
    const reason = sanitizeAccReason(s);
    // 会员档位与原「国际版」标记合并成一个中性 chip（不与状态徽章同形）。
    const tierChip = s.realm === 'global' ? '<span class="chip-meta">国际版</span>'
      : (s.member_tier === 'paid' ? '<span class="chip-meta" title="会员档位（' + esc(ago(s.member_tier_fetched_at)) + ' 读取）">' + esc(s.member_pkg || '付费') + '</span>'
      : (s.member_tier === 'free' ? '<span class="chip-meta" title="会员档位（' + esc(ago(s.member_tier_fetched_at)) + ' 读取）">Free</span>' : ''));
    const tagChips = myTags.slice(0, 2).map(t => '<span class="chip-meta">' + esc(t) + '</span>').join('') +
      (myTags.length > 2 ? '<span class="chip-meta">+' + (myTags.length - 2) + '</span>' : '');
    const cred = s.credits == null ? '—' : String(s.credits);
    const pct = s.credits_total > 0
      ? Math.min(100, Math.round((s.credits || 0) / s.credits_total * 100))
      : Math.round((s.credits || 0) / maxCred * 100);
    // 成本台账 tooltip（model_costs）：每模型实测单价（≤0 = 实测免费），运维据此
    // 看「为什么总选它」——免费号垄断 / 单价排序一眼可见。
    let credTip = s.credits_total > 0 ? '剩余 ' + s.credits + ' / 总额 ' + s.credits_total + '（' + pct + '%）' : '积分（相对池内最高）';
    const costs = (s.model_costs || []).filter(c => c.model);
    if (costs.length) {
      credTip += '\n实测单价（credits/1K）：\n' + costs.map(c =>
        '  ' + c.model + '：' + (c.cost_per_1k <= 0 ? '免费' : c.cost_per_1k)).join('\n');
    }
    const tu = s.token_usage || {};
    const req = tu.request_count || 0;
    const totalTok = formatTokenCount(tu.total_tokens);
    const latency = formatLatency(tu.last_latency_ms);
    const rate = formatRate(tu.last_tokens_per_second);
    const usageTitle = '最近一次：' + req + ' 次 / ' + totalTok + ' / 延迟 ' + latency + ' / ' + rate;
    const lastTip = s.last_success && !String(s.last_success).startsWith('0001-')
      ? '最近成功：' + fmtLocalDateTime(parseAPITime(s.last_success)) : '最近没有成功记录';
    // 行级 a11y：读屏用完整信息，行内只放短摘要。
    const rowLabel = '第 ' + (idx + 1) + ' 行，账号 ' + (s.nickname || short) +
      '，状态 ' + st.label + '，回车执行' + st.text;
    const limTip = rateLimitRowsHtml(s.rate_limited_models, Date.now());
    return '<tr class="' + rowCls + '" data-uid="' + esc(s.uid) + '" tabindex="0" aria-label="' + esc(rowLabel) + '"' +
        ' style="--row-i:' + idx + '" title="uid: ' + esc(s.uid) + '">' +
      '<td class="c-sel"><input type="checkbox" class="rowck" data-u="' + esc(s.uid) + '" tabindex="-1" aria-label="选择 ' + esc(s.nickname || short) + '"></td>' +
      '<td class="who c-who"><div class="nm">' + (s.nickname ? esc(s.nickname) : '<span style="color:var(--ink-3)">未命名</span>') + '</div>' +
        '<div class="meta-line"><span class="uid">' + esc(short) + '</span>' + tierChip + tagChips +
          (reason ? '<span class="reason">' + esc(reason) + '</span>' : '') +
        '</div>' +
        '<div class="card-meta"><span class="st-badge ' + st.tone + '">' + accStateIcon(st.k) + esc(st.label) + '</span>' +
          '<span>' + esc(cred) + ' 分</span><span>' + esc(ago(s.last_success)) + '</span></div></td>' +
      '<td class="c-st"><span class="st-badge ' + st.tone + '"' + (limTip || sdTip ? ' title="' + esc([sdTip, s.reason || ''].filter(Boolean).join('\n')) + '"' : '') + '>' +
        accStateIcon(st.k) + esc(st.label) + '</span>' +
        (rdTip ? '<div class="renew-dead" title="' + esc(rdTip) + '">' + esc(rdTip) + '</div>' : '') + '</td>' +
      '<td class="c-cred cred-cell" title="' + esc(credTip) + '"><span class="n">' + esc(cred) + '</span>' +
        '<span class="bar" aria-hidden="true"><i style="width:' + pct + '%"></i></span></td>' +
      '<td class="c-sf num">' + (s.success_count || 0) + ' <span style="color:var(--ink-3)">/</span> <span style="color:var(--bad)">' + (s.err_total || 0) + '</span></td>' +
      '<td class="c-last num" style="color:var(--ink-3)" title="' + esc(lastTip) + '">' + esc(ago(s.last_success)) + '</td>' +
      '<td class="c-usage num" title="' + esc(usageTitle) + '">' + req + ' 次 · ' + esc(totalTok) + '</td>' +
      '<td class="c-acts">' +
        '<button class="xs ghost row-primary" data-a="' + st.act + '" data-u="' + esc(s.uid) + '" tabindex="-1">' + esc(st.text) + '</button>' +
        '<button class="xs ghost row-menu" data-a="menu" data-u="' + esc(s.uid) + '" tabindex="-1" aria-haspopup="menu" aria-expanded="false" aria-label="更多操作">⋯</button>' +
      '</td></tr>';
  }).join('');
  accRestore(snap);
  // 入场类必须在 innerHTML 之后切换：类在重绘前就存在的话，新插入的行不会重新
  // 触发动画（浏览器只在元素首次生成时应用 animation）。
  if (enter) tb.classList.add('enter'); else tb.classList.remove('enter');
}

/* accSnap / accRestore 轮询重绘的焦点保持。
   快照只记「哪一个 uid 的哪一个动作」，不记节点——重绘后节点必然是新实例，
   按 uid+data-a 重新定位才稳。勾选与滚动位置一并保存，否则每次轮询都会
   把用户勾好的选择清空、把表格滚回顶部。 */
function accSnap() {
  const a = document.activeElement;
  const tr = a && a.closest && a.closest('#accBody tr.acc-row');
  const wrap = document.querySelector('#view-accounts .tbl-wrap');
  return {
    uid: (tr && tr.dataset.uid) || '',
    act: (a && a.dataset && a.dataset.a) || '',
    onRow: !!(a && a.classList && a.classList.contains('acc-row')),
    checked: [...document.querySelectorAll('#accBody .rowck:checked')].map(c => c.dataset.u),
    scroll: wrap ? wrap.scrollTop : 0,
  };
}

function accRestore(s) {
  const wrap = document.querySelector('#view-accounts .tbl-wrap');
  if (wrap) wrap.scrollTop = s.scroll;
  document.querySelectorAll('#accBody .rowck').forEach(c => {
    c.checked = s.checked.includes(c.dataset.u);
  });
  if (!s.uid) { syncAccSelection(); return; }
  // CSS.escape 兜底：uid 理论上都是 uuid，但万一含特殊字符也不会让选择器抛错。
  let tr = null;
  try { tr = document.querySelector('#accBody tr[data-uid="' + CSS.escape(s.uid) + '"]'); }
  catch (e) { tr = null; }
  if (tr) {
    const el = (s.act && tr.querySelector('[data-a="' + s.act + '"]')) || (s.onRow ? tr : null);
    if (el) el.focus({ preventScroll: true });
  } else if (document.activeElement === document.body) {
    // 该账号被筛掉了：焦点回落到表格本身，而不是丢在 BODY 上。
    const t = $('accTable');
    if (t) t.focus({ preventScroll: true });
  }
  syncAccSelection();
}

/* pollPaused 轮询闸门：这些状态下 5s 轮询必须停——
   - 行菜单打开（重绘会把菜单定位的锚点节点换掉）
   - 批量执行中（重绘会清掉进度与勾选）
   - 任何 veil 弹窗打开（用户在读详情）
   - 焦点在账号卡内（用户正在键盘操作表格）
   只聚焦空搜索框不算暂停（那是无操作状态，不该拦住刷新）。 */
function pollPaused() {
  if (openMenuUid || document.querySelector('.veil.on')) return true;
  if (window.batchRunning) return true;
  const a = document.activeElement;
  if (a && a.closest && a.closest('#accCard, #view-accounts')) {
    // 搜索框有值时说明用户在筛，暂停；空搜索框只是路过，放行。
    if (a.id === 'accFilterQ') return !!a.value;
    return true;
  }
  return false;
}

async function loadOverview(quiet) {
  // 静默轮询遇闸门直接跳过：比「重绘后恢复焦点」更稳——不重绘就不会丢焦点、
  // 丢勾选、丢滚动。主动刷新（quiet=false）不受闸门限制。
  if (quiet && pollPaused()) return;
  const reqSeq = ++overviewReqSeq;
  try {
    const d = await api('overview');
    if (reqSeq !== overviewReqSeq) return; // 已有更新的请求发出，丢弃这份旧响应
    markPoll(true);
    overviewData = d;
    setStat('sTotal', d.total);
    setStat('sHealthy', d.healthy);
    // 「需处理」= 失效态 ∪ 低积分，与状态筛选里的同名选项共用 accNeed()。
    // 两处各写一遍判据，数字必然对不上；这里只算、不另立规则。
    const floor = d.credit_floor || 0;
    const pending = (d.accounts || []).filter(a => accNeed(a, floor)).length;
    setStat('sPending', pending);
    $('statPending').classList.toggle('bad', pending > 0);
    // 积分 KPI 只显示剩余（原来的「剩余 / 总额」在小格子里挤成两行），
    // 总额放进 title——需要精确值时悬停即可。
    const remSum = (d.accounts || []).reduce((a, s) => a + (s.credits || 0), 0);
    const totSum = (d.accounts || []).reduce((a, s) => a + (s.credits_total || 0), 0);
    setStat('sCredits', fmtCreditWan(remSum));
    $('sCredits').title = totSum > 0
      ? '剩余 ' + remSum + ' / 总额 ' + totSum
      : '剩余 ' + remSum + '（旧数据无总额，或余额尚未查询）';
    $('navSub').textContent = 'v' + d.version;
    $('navVer').textContent = 'v' + d.version;
    $('navRedis').textContent = d.redis_mode === 'upstash' ? 'Redis 镜像' : '本地内存';
    checkUpdateAvailable(d.version); // 后台静默检查新版本（每天最多一次）
    $('navState').textContent = d.healthy > 0 ? '服务正常' : (d.total ? '无可用账号' : '待添加账号');
    const p = $('navPulse');
    p.className = 'pulse' + (d.healthy > 0 ? '' : (d.total ? ' warn' : ' bad'));
    $('accNote').textContent = d.in_flight_full ? d.in_flight_full + ' 个账号在途占满' : '';
    const up = Math.floor(d.uptime_sec);
    $('subMeta').textContent = '运行 ' + (up >= 86400 ? Math.floor(up / 86400) + ' 天 ' : '') + Math.floor(up % 86400 / 3600) + ' 时 ' + Math.floor(up % 3600 / 60) + ' 分';
    refreshTagOptions(d);
    renderQueueBox(d);
    renderAlertBox(d);
    renderKillBox(d);
    // M8：仅存在「待重登」类死号时显示「探测死号」按钮。
    const hasDead = (d.accounts || []).some(x => x.dead_kind === 'session_dead');
    $('btnProbeDead').hidden = !hasDead;
    const raw = d.accounts || [];
    renderAccountView(raw);
  } catch (e) { markPoll(false); if (!quiet) toast(e.message, 'err'); }
}

/* renderAccountView 筛选 → 渲染的统一入口。
   所有触发重绘的路径（筛选变化、排序、轮询、单账号动作后）都走这里，
   不要再单独调 renderAccounts——那样会漏掉摘要/caption/清空按钮的同步。 */
function renderAccountView(raw) {
  const list = raw || ((overviewData && overviewData.accounts) || []);
  const shown = accApply(list);
  renderAccounts(shown, shown.length !== list.length);
  updateAccSummary(list, shown);
}

function updateAccSummary(raw, shown) {
  const floor = (overviewData && overviewData.credit_floor) || 0;
  const pending = raw.filter(a => accNeed(a, floor)).length;
  const p = $('sPending');
  if (p) p.textContent = String(pending);
  const spi = $('statPending');
  if (spi) spi.classList.toggle('bad', pending > 0);
  const sum = $('accFilterSummary');
  if (sum) sum.textContent = shown.length + '/' + raw.length + (shown.length !== raw.length ? ' · 已筛' : '');
  const cap = $('accCapN');
  if (cap) cap.textContent = String(shown.length);
  const clr = $('btnClearFilters');
  if (clr) clr.hidden = !(accFilter.q || accFilter.tag || accFilter.st || accFilter.sort !== 'risk');
  syncAccSelection();
}

/* 标签筛选下拉选项：从 overview.tags 汇总去重（保序），保留当前选中项。 */
function refreshTagOptions(d) {
  const sel = $('accFilterTag');
  const cur = accFilter.tag;
  const tags = Object.values((d && d.tags) || {}).flat();
  const uniq = [...new Set(tags)].sort((a, b) => a.localeCompare(b, 'zh-Hans-CN'));
  sel.innerHTML = '<option value="">全部标签</option>' +
    uniq.map(t => '<option value="' + esc(t) + '">' + esc(t) + '</option>').join('');
  if (cur && uniq.includes(cur)) sel.value = cur;
  else { sel.value = ''; accFilter.tag = ''; }
}

/* 上游队列忙横幅：overview.upstream_queue（网关排队门控快照，未激活为 null）。
 * 上游 6020/6021 免费档排队是**服务端队列水位**，与账号无关——换号/换模型都不绕过。
 * 界面上必须与「账号限流」分开显示，否则会被读成"号全废了"（2026-10-15 实案）。 */
function renderQueueBox(d) {
  const box = $('queueBox');
  const q = d && d.upstream_queue;
  if (!q || !q.active) { box.hidden = true; return; }
  const parts = [];
  if (q.code) parts.push('<span class="tag warn">上游码 ' + esc(q.code) + '</span>');
  if (q.position) parts.push('队前 ' + q.position + ' 人');
  if (q.size) parts.push('队列 ' + esc(q.size));
  if (q.retry_after) parts.push('建议 ' + q.retry_after + 's 后重试');
  $('queueNote').textContent = q.until ? '预计解除 ' + fmtClock(q.until) : '';
  $('queueList').innerHTML =
    '<div style="padding:3px 0;font-size:var(--fs-base)">' + parts.join(' · ') + '</div>' +
    '<div class="hint" style="margin-top:6px">这不是账号问题：上游免费档排队积压，所有账号与模型同样受影响。' +
    '网关已暂停轮转（不再拿健康号去撞队列），任一请求成功后自动恢复；无需手动解冻账号。</div>';
  box.hidden = false;
}

/* fmtClock ISO 串 → 本地 HH:MM:SS（解析失败原样返回，不抛）。 */
function fmtClock(iso) {
  const t = Date.parse(iso);
  // 解析失败返回占位符：此前原样返回 iso，拼入 killList.innerHTML 时未转义
  // （后端字段注入面）；'—' 同时避免把长错误串当时刻展示。
  if (isNaN(t)) return '—';
  const dt = new Date(t);
  return String(dt.getHours()).padStart(2, '0') + ':' +
    String(dt.getMinutes()).padStart(2, '0') + ':' + String(dt.getSeconds()).padStart(2, '0');
}

/* 余额预警横幅：overview 现算的 low_credit（credits 低于积分保底线）。 */
function renderAlertBox(d) {
  const box = $('alertBox');
  const low = (d && d.low_credit) || [];
  if (!low.length) { box.hidden = true; return; }
  const floor = (d && d.credit_floor) || 0;
  $('alertNote').textContent = '保底线 ' + floor + ' · 触底 ' + low.length + ' 个';
  $('alertList').innerHTML = low.map(a =>
    '<div style="padding:3px 0;font-size:var(--fs-base)">' +
    '<span class="tag warn">' + (a.credits == null ? '?' : a.credits) + ' 分</span> ' +
    esc(a.nickname || '未命名') + ' <span class="hint">uid ' + esc(a.uid) + '</span></div>'
  ).join('') +
  '<div class="hint" style="margin-top:6px">签到回血 / 手动「刷新」余额后自动解除；调整阈值见配置页「积分保底」。</div>';
  box.hidden = false;
}

/* ── 余额趋势（v1.17.0 ③）────────────────────────────────────────── */
/* 全池积分总和按小时采样（30 天），SVG 单曲线；数据 5 分钟缓存——5s 轮询
   不重复拉取（趋势是小时级观测，无需高频）。 */
let trendData = null, trendFetchedAt = 0;
async function loadTrend(force) {
  const now = Date.now();
  if (!force && trendData && now - trendFetchedAt < 300000) return;
  try {
    trendData = await api('credits_trend');
    trendFetchedAt = now;
    renderTrend();
  } catch (e) { /* 趋势是观测增强，失败静默（box 显示空） */ }
}
function renderTrend() {
  const box = $('trendChart'), note = $('trendNote');
  const d = trendData;
  if (!d || !d.total || d.total.length < 2) {
    box.innerHTML = '<div class="hint" style="padding:8px 0">暂无趋势数据——余额刷新任务运行一段时间后（≥2 个小时桶）出现曲线。</div>';
    note.textContent = '';
    return;
  }
  const pts = d.total;
  const W = 800, H = 160, PAD = 6;
  const t0 = pts[0].t, t1 = pts[pts.length - 1].t;
  let vMin = Infinity, vMax = -Infinity;
  for (const p of pts) { if (p.c < vMin) vMin = p.c; if (p.c > vMax) vMax = p.c; }
  if (vMax === vMin) { vMax = vMin + 1; }
  const X = t => PAD + (t - t0) / Math.max(1, t1 - t0) * (W - PAD * 2);
  const Y = v => H - PAD - (v - vMin) / (vMax - vMin) * (H - PAD * 2);
  const path = pts.map((p, i) => (i ? 'L' : 'M') + X(p.t).toFixed(1) + ',' + Y(p.c).toFixed(1)).join(' ');
  const area = path + ' L' + X(t1).toFixed(1) + ',' + (H - PAD) + ' L' + X(t0).toFixed(1) + ',' + (H - PAD) + ' Z';
  const fmtT = t => { const dt = new Date(t * 1000); return (dt.getMonth() + 1) + '-' + dt.getDate() + ' ' + String(dt.getHours()).padStart(2, '0') + '时'; };
  const fmtV = v => v >= 10000 ? (v / 10000).toFixed(1) + 'w' : String(v);
  box.innerHTML =
    '<svg viewBox="0 0 ' + W + ' ' + H + '" style="width:100%;height:auto;display:block" role="img" aria-label="余额趋势">' +
    '<path d="' + area + '" fill="var(--chart-line)" opacity="0.08"/>' +
    '<path d="' + path + '" fill="none" stroke="var(--chart-line)" stroke-width="1.6"/>' +
    pts.map((p, i) => {
      // 稀疏采样 hover 点：最多 30 个（隔点抽稀）
      if (pts.length > 30 && i % Math.ceil(pts.length / 30) !== 0) return '';
      const v = fmtV(p.c);
      return '<circle cx="' + X(p.t).toFixed(1) + '" cy="' + Y(p.c).toFixed(1) + '" r="2.2" fill="var(--chart-line)"><title>' + fmtT(p.t) + ' | 全池 ' + v + ' 分</title></circle>';
    }).join('') +
    '</svg>' +
    '<div class="hint" style="margin-top:4px;display:flex;justify-content:space-between;font-variant-numeric:tabular-nums">' +
    '<span>' + fmtT(t0) + '</span><span>区间 ' + fmtV(vMin) + ' ~ ' + fmtV(vMax) + ' 分 · ' + pts.length + ' 个小时点</span><span>' + fmtT(t1) + '</span></div>';
  note.textContent = d.days + ' 天窗口 · ' + (d.series || []).length + ' 号';
}

/* 批量会话判死横幅（M2）：overview.mass_kill（窗口内 ≥ 阈值个账号被自动禁用）。
 * 横幅无冷却——事件老化后自然消失；webhook 外发与冷却在后端 alert.Manager。 */
function renderKillBox(d) {
  const box = $('killBox');
  const k = d && d.mass_kill;
  const ext = d && d.external_rotations;
  if (!k && !ext) { box.hidden = true; return; }
  let html = '';
  let notes = [];
  if (k) {
    notes.push(k.window_minutes + ' 分钟内 ' + k.count + ' 个');
    html += (k.uids || []).map((u, i) =>
      '<div style="padding:3px 0;font-size:var(--fs-base)">' +
      '<span class="tag bad">待重登</span> ' + esc((k.nicknames || [])[i] || '未命名') +
      ' <span class="hint">uid ' + esc(u) + '</span></div>').join('');
    html += '<div class="hint" style="margin-top:6px">一键重登：账号池筛选「待重登 / 封号」→ 行内「重登」→ 完成一次 OAuth 授权即可覆盖凭证并复活。</div>';
  }
  if (ext) {
    // 外部 RT 轮换（M6）：本进程之外有执行体在消费该账号的 RT——正是 RT 链
    // 连坐吊销的成因。任意数量即显示，不凑阈值。
    notes.push('外部轮换 ' + ext.count + ' 个');
    html += '<div style="margin-top:8px;padding-top:6px;border-top:1px dashed var(--line)">' +
      (ext.uids || []).map(u =>
        '<div style="padding:3px 0;font-size:var(--fs-base)">' +
        '<span class="tag warn">凭证双活</span> <span class="hint">uid ' + esc(u) + ' · 最近 ' + (ext.last_at ? fmtClock(ext.last_at) : '—') + '</span></div>').join('') +
      '<div class="hint" style="margin-top:4px">检测到本进程之外的执行体在刷新这些账号的 token（另一台机器的部署副本 / signin.sh 等独立进程）。双花同一 RT 会触发上游 rotation 检测、连坐吊销整条令牌链——请立即下线多余实例或按账号拆分 auths。</div></div>';
  }
  $('killNote').textContent = notes.join(' · ') + (notes.length && (k && k.last_at) ? ' · 最近 ' + fmtClock(k.last_at) : '');
  $('killList').innerHTML = html;
  box.hidden = false;
}

$('accFilterQ').addEventListener('input', () => {
  accFilter.q = $('accFilterQ').value || '';
  renderAccountView();
});
$('accFilterTag').addEventListener('change', () => {
  accFilter.tag = $('accFilterTag').value || '';
  renderAccountView();
});
$('accFilterSt').addEventListener('change', () => {
  accFilter.st = $('accFilterSt').value || '';
  renderAccountView();
});
if ($('accSort')) {
  $('accSort').addEventListener('change', () => {
    accFilter.sort = $('accSort').value || 'risk';
    renderAccountView();
  });
}
if ($('btnClearFilters')) {
  $('btnClearFilters').addEventListener('click', () => {
    accFilter.q = ''; accFilter.tag = ''; accFilter.st = ''; accFilter.sort = 'risk';
    $('accFilterQ').value = ''; $('accFilterSt').value = ''; $('accSort').value = 'risk';
    $('accFilterTag').value = '';
    renderAccountView();
    $('accFilterQ').focus();
  });
}

$('accBody').addEventListener('click', async ev => {
  const b = ev.target.closest('button[data-a]');
  if (!b) return;
  const u = b.dataset.u, a = b.dataset.a;
  // 详情与菜单是纯前端动作，不走 busyBtn 流程（不会禁用按钮再重载）。
  if (a === 'menu') { openAccMenu(u, b); return; }
  if (a === 'detail') { openAccDetail(u); return; }
  if (a === 'remove' && !await askConfirm('移除后账号退出账号池，凭证文件移入回收站（默认保留 30 天，可随时恢复或彻底删除）。',
    { title: '移入回收站', okText: '移入回收站' })) return;
  if (a === 'disable' && !await askConfirm('禁用后该账号不再参与选号（保号任务默认也跳过），需手动解冻才能恢复。若只是想临时让位、仍要保号，请改用「暂停选号」。',
    { title: '禁用账号', okText: '禁用账号' })) return;
  b.disabled = true;
  try { await runAccAction(a, u); }
  finally { b.disabled = false; loadOverview(true); }
});

/* runAccAction 单账号动作的**唯一**执行入口：行内按钮与 ⋯ 菜单都走这里，
   避免两套实现各自漏一个分支（旧实现菜单项全塞在一个 click 委托里）。 */
async function runAccAction(a, u) {
  try {
    if (a === 'checkin') {
      const r = await api('accounts/' + encodeURIComponent(u) + '/checkin', { method: 'POST' });
      toast('签到完成' + (r.credits != null ? '，积分 ' + r.credits + (r.credits_total > 0 ? '/' + r.credits_total : '') : '') + (r.checkin_message ? '（' + r.checkin_message + '）' : ''), 'ok');
    } else if (a === 'balance') {
      const r = await api('accounts/' + encodeURIComponent(u) + '/balance', { method: 'POST' });
      toast('余额已更新：' + r.credits + (r.credits_total > 0 ? ' / ' + r.credits_total : ''), 'ok');
    } else if (a === 'revive') {
      await api('accounts/' + encodeURIComponent(u) + '/revive', { method: 'POST' });
      toast('已解冻', 'ok');
    } else if (a === 'disable') {
      await api('accounts/' + encodeURIComponent(u) + '/disable', { method: 'POST' });
      toast('已禁用', 'ok');
    } else if (a === 'pause') {
      await api('accounts/' + encodeURIComponent(u) + '/pause', { method: 'POST' });
      toast('已暂停选号（签到 / 保活照常）', 'ok');
    } else if (a === 'resume') {
      await api('accounts/' + encodeURIComponent(u) + '/resume', { method: 'POST' });
      toast('已恢复选号', 'ok');
    } else if (a === 'tasks') {
      openTasks(u);
    } else if (a === 'tags') {
      openTagModal(u);
    } else if (a === 'relogin') {
      openRelogin(u);
    } else if (a === 'remove') {
      const r = await api('accounts/' + encodeURIComponent(u) + '/remove', { method: 'POST' });
      if (r.file_error) {
        // 凭证没进回收站就没有撤销可言——如实说失败，不给假按钮。
        toast('已移除，但凭证移入回收站失败：' + r.file_error, 'err');
      } else if (r.trashed) {
        // trashed 是文件名，必须编码：含中文/空格的名字直接拼进 URL 会 404。
        const name = r.trashed;
        toastAction('已移除 · ' + name, '撤销', async () => {
          await api('trash/' + encodeURIComponent(name) + '/restore', { method: 'POST' });
          toast('已恢复', 'ok');
          loadOverview(true);
        }, 8000);
      } else {
        toast('已移除', 'ok');
      }
    }
  } catch (e) { toast(e.message, 'err'); }
}

/* ── 行操作菜单（body 级单例）────────────────────────────────────────
   菜单按状态给出不同项：banned 不给重登入口（业务语义，别「统一」掉）。 */
let openMenuUid = '';
const ACC_MENU = {
  ok: [['balance', '刷新余额'], ['tasks', '成长任务'], ['tags', '管理标签'], ['pause', '暂停选号'], ['-'], ['disable', '禁用账号'], ['remove', '移入回收站']],
  cooling: [['balance', '刷新余额'], ['tasks', '成长任务'], ['tags', '管理标签'], ['pause', '暂停选号'], ['-'], ['disable', '禁用账号'], ['remove', '移入回收站']],
  paused: [['balance', '刷新余额'], ['tasks', '成长任务'], ['tags', '管理标签'], ['-'], ['disable', '禁用账号'], ['remove', '移入回收站']],
  relogin: [['balance', '刷新余额'], ['tasks', '成长任务'], ['tags', '管理标签'], ['-'], ['remove', '移入回收站']],
  // banned：只留详情与移除——上游风控封号，重登只会再失败一次。
  banned: [['detail', '查看详情'], ['-'], ['remove', '移入回收站']],
  disabled: [['detail', '查看详情'], ['revive', '解冻'], ['-'], ['remove', '移入回收站']],
};
const ACC_MENU_DANGER = new Set(['disable', 'remove']);

function openAccMenu(uid, anchorBtn) {
  const menu = $('accRowMenu');
  const acc = ((overviewData && overviewData.accounts) || []).find(a => a.uid === uid);
  if (!menu || !acc || !anchorBtn) return;
  if (openMenuUid === uid && !menu.hidden) { closeAccMenu(); return; }
  closeAccMenu();
  const st = accState(acc);
  const items = ACC_MENU[st.k] || ACC_MENU.ok;
  menu.innerHTML = items.map(([a, label]) =>
    a === '-' ? '<hr>'
      : '<button role="menuitem" data-a="' + a + '" data-u="' + esc(uid) + '"' +
        '"' + (ACC_MENU_DANGER.has(a) ? ' class="danger"' : '') + ' tabindex="-1">' + label + '</button>'
  ).join('');
  menu.hidden = false;
  openMenuUid = uid;
  anchorBtn.setAttribute('aria-expanded', 'true');
  // 定位：默认在按钮下方左对齐；下方空间不足翻到上方，右侧越界则向右收。
  const r = anchorBtn.getBoundingClientRect();
  const mw = menu.offsetWidth, mh = menu.offsetHeight;
  let top = r.bottom + 4;
  if (top + mh > innerHeight - 8) top = Math.max(8, r.top - mh - 4);
  let left = r.left;
  if (left + mw > innerWidth - 8) left = Math.max(8, innerWidth - 8 - mw);
  menu.style.top = Math.round(top) + 'px';
  menu.style.left = Math.round(left) + 'px';
  const first = menu.querySelector('button');
  if (first) first.focus();
}

function closeAccMenu(refocus) {
  const menu = $('accRowMenu');
  if (!menu || menu.hidden) { openMenuUid = ''; return; }
  const uid = openMenuUid;
  const kind = menu.dataset.kind;
  menu.hidden = true;
  menu.innerHTML = '';
  menu.dataset.kind = '';
  openMenuUid = '';
  if (kind === 'global') {
    const g = $('btnBulkAll');
    if (g) { g.setAttribute('aria-expanded', 'false'); if (refocus) g.focus(); }
    return;
  }
  // uid 为空或 __global__ 时不做行按钮回焦（全局菜单没有对应行）。
  const btn = uid && uid !== '__global__'
    ? document.querySelector('#accBody tr[data-uid="' + CSS.escape(uid) + '"] .row-menu')
    : null;
  if (btn) {
    btn.setAttribute('aria-expanded', 'false');
    if (refocus) btn.focus();
  }
}

/* 菜单项点击：复用行内同一套动作处理（不发重复请求逻辑）。 */
$('accRowMenu').addEventListener('click', async ev => {
  const g = ev.target.closest('button[data-glb]');
  if (g) {
    // 全局操作项：直接触发工具栏上那个原按钮，动作逻辑只有一份。
    const id = g.dataset.glb;
    closeAccMenu(false);
    const src = $(id);
    if (src) src.click();
    return;
  }
  const b = ev.target.closest('button[data-a]');
  if (!b) return;
  const u = b.dataset.u, a = b.dataset.a;
  closeAccMenu(true);
  if (a === 'detail') { openAccDetail(u); return; }
  if (a === 'remove' && !await askConfirm('移除后账号退出账号池，凭证文件移入回收站（默认保留 30 天，可随时恢复或彻底删除）。',
    { title: '移入回收站', okText: '移入回收站' })) return;
  if (a === 'disable' && !await askConfirm('禁用后该账号不再参与选号（保号任务默认也跳过），需手动解冻才能恢复。若只是想临时让位、仍要保号，请改用「暂停选号」。',
    { title: '禁用账号', okText: '禁用账号' })) return;
  runAccAction(a, u);
});
/* 菜单键盘：↑↓ 循环、Home/End、Esc 关闭回焦、Tab 离开即关；Enter 不冒泡到行。 */
$('accRowMenu').addEventListener('keydown', ev => {
  const items = [...$('accRowMenu').querySelectorAll('button')];
  if (!items.length) return;
  const i = items.indexOf(document.activeElement);
  if (ev.key === 'ArrowDown') { ev.preventDefault(); items[(i + 1) % items.length].focus(); }
  else if (ev.key === 'ArrowUp') { ev.preventDefault(); items[(i - 1 + items.length) % items.length].focus(); }
  else if (ev.key === 'Home') { ev.preventDefault(); items[0].focus(); }
  else if (ev.key === 'End') { ev.preventDefault(); items[items.length - 1].focus(); }
  else if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); closeAccMenu(true); }
  else if (ev.key === 'Tab') { closeAccMenu(false); }
  else if (ev.key === 'Enter' || ev.key === ' ') {
    // 菜单内回车只作用于菜单项，绝不冒泡到行的「执行主操作」。
    ev.stopPropagation();
  }
});
/* 滚动 / resize / 外点一律关闭：菜单是 fixed 定位，不跟着行滚会错位。 */
addEventListener('scroll', () => { if (openMenuUid) closeAccMenu(false); }, true);
addEventListener('resize', () => { if (openMenuUid) closeAccMenu(false); });
document.addEventListener('click', ev => {
  if (!openMenuUid) return;
  if (ev.target.closest('#accRowMenu')) return;
  if (ev.target.closest('.row-menu')) return;
  closeAccMenu(false);
}, true);

/* ── 账号详情抽屉 ────────────────────────────────────────────────────
   数据取自 overviewData，不额外发请求；原始英文 error 只在这里完整展示。 */
function openAccDetail(uid) {
  const acc = ((overviewData && overviewData.accounts) || []).find(a => a.uid === uid);
  if (!acc) return;
  const st = accState(acc);
  const tu = acc.token_usage || {};
  const myTags = ((overviewData && overviewData.tags) || {})[uid] || [];
  const rows = [
    ['完整 UID', '<code>' + esc(acc.uid) + '</code> <button class="xs ghost" id="btnCopyUid" data-u="' + esc(uid) + '">复制</button>'],
    ['状态', '<span class="st-badge ' + st.tone + '">' + accStateIcon(st.k) + esc(st.label) + '</span>'],
    ['积分', esc(acc.credits == null ? '未知' : String(acc.credits)) +
      (acc.credits_total > 0 ? ' <span class="hint">/ 总额 ' + esc(String(acc.credits_total)) + '</span>' : ' <span class="hint">（总额未知）</span>')],
    ['成功 / 失败', esc(String(acc.success_count || 0)) + ' / ' + esc(String(acc.err_total || 0))],
    ['用量', esc(String(tu.request_count || 0)) + ' 次 · ' + esc(formatTokenCount(tu.total_tokens)) +
      ' · 延迟 ' + esc(formatLatency(tu.last_latency_ms)) + ' · ' + esc(formatRate(tu.last_tokens_per_second))],
    ['最近成功', acc.last_success && !String(acc.last_success).startsWith('0001-')
      ? esc(fmtLocalDateTime(parseAPITime(acc.last_success))) : '—'],
    ['标签', myTags.length ? myTags.map(t => '<span class="chip-meta">' + esc(t) + '</span>').join('') : '—'],
  ];
  const lims = rateLimitRowsHtml(acc.rate_limited_models, Date.now());
  if (lims) rows.push(['限流模型', lims]);
  if (acc.reason) rows.push(['原始错误', '<code style="white-space:pre-wrap;word-break:break-all">' + esc(acc.reason) + '</code>']);
  if (!acc.disabled && acc.session_dead_fails > 0) {
    rows.push(['会话判死计数', esc(String(acc.session_dead_fails)) + ' / 3（满 3 次自动禁用）']);
  }
  $('accDetailTitle').textContent = acc.nickname || ('账号 ' + acc.uid.slice(0, 8));
  $('accDetailSub').textContent = st.label;
  $('accDetailBody').innerHTML = '<dl class="kv">' + rows.map(([k, v]) =>
    '<dt>' + esc(k) + '</dt><dd>' + v + '</dd>').join('') + '</dl>';
  showVeil('accDetailVeil');
  const copy = $('btnCopyUid');
  if (copy) copy.onclick = async () => {
    try {
      await navigator.clipboard.writeText(uid);
      toast('UID 已复制', 'ok');
    } catch (e) { toast('复制失败：' + e.message, 'err'); }
  };
}
if ($('btnCloseAccDetail')) $('btnCloseAccDetail').onclick = () => hideVeil('accDetailVeil');
registerVeilCloser('accDetailVeil', () => hideVeil('accDetailVeil'));

/* ── 站内确认弹窗（替代原生 confirm）─────────────────────────────────
   askConfirm 返回 Promise<boolean>。原生 confirm 同步阻塞、样式不可控、移动端
   体验差，且部分读屏读不出按钮语义；这里复用 showVeil 拿到 role=dialog +
   aria-modal + inert + 焦点陷阱。Esc 关闭按「取消」处理，不能默认成确认。 */
let confirmResolve = null;
function askConfirm(msg, opts) {
  const o = opts || {};
  const ok = $('btnConfirmOK');
  if (ok) ok.textContent = o.okText || '确认';
  const t = $('confirmTitle');
  if (t) t.textContent = o.title || '确认操作';
  const m = $('confirmMsg');
  if (m) m.textContent = msg;
  showVeil('confirmVeil');
  return new Promise(res => { confirmResolve = res; });
}
function settleConfirm(v) {
  const fn = confirmResolve;
  confirmResolve = null;
  hideVeil('confirmVeil');
  if (fn) fn(v);
}
if ($('btnConfirmOK')) $('btnConfirmOK').onclick = () => settleConfirm(true);
if ($('btnConfirmCancel')) $('btnConfirmCancel').onclick = () => settleConfirm(false);
registerVeilCloser('confirmVeil', () => settleConfirm(false));


/* syncAccSelection 复选状态 → 批量条 + 全选框的中间态。 */
function syncAccSelection() {
  const all = [...document.querySelectorAll('#accBody .rowck')];
  const sel = all.filter(c => c.checked);
  const selAll = $('accSelAll');
  if (selAll) {
    selAll.checked = all.length > 0 && sel.length === all.length;
    // indeterminate 表达「部分选中」——只有布尔 checked 会让全选框看起来是未选。
    selAll.indeterminate = sel.length > 0 && sel.length < all.length;
  }
  const bulk = $('accBulk');
  if (bulk) {
    bulk.hidden = sel.length === 0;
    const n = $('accBulkN');
    if (n) n.textContent = String(sel.length);
  }
}
$('accBody').addEventListener('change', ev => {
  if (ev.target.classList.contains('rowck')) syncAccSelection();
});
if ($('accSelAll')) {
  $('accSelAll').onchange = () => {
    const on = $('accSelAll').checked;
    document.querySelectorAll('#accBody .rowck').forEach(c => { c.checked = on; });
    syncAccSelection();
  };
}

/* ── 批量执行（选中账号，并发 2）──────────────────────────────────────
   并发上限 2 是刻意的：上游对同一批账号的并发请求敏感，全并发会把健康号
   一起烧进冷却。改成 forEach 直接发起等于放弃这个保护。 */
async function runBatch(act, uids) {
  const bulk = $('accBulk');
  // 入口清零：不清的话第二次批量会读到上次的 done/issued/peak，进度与断言都假绿。
  if (bulk) {
    bulk.dataset.peak = bulk.dataset.done = bulk.dataset.issued = '0';
    bulk.dataset.inflight = '0';
  }
  const queue = uids.slice();
  if (bulk) bulk.dataset.order = queue.join(',');
  let issued = 0, done = 0, inflight = 0, ok = 0, fail = 0, skip = 0;
  const total = uids.length;
  // 取消：只停「尚未出队」的账号。已发出的请求不 abort——半完成的账号会停在
  // 中间状态（例如签到成功但余额没刷），而并发断言仍会全绿，是最难查的一类 bug。
  let stopRequested = false;
  const ctl = new AbortController();
  // 外部（#btnBulkStop）通过这个钩子置标记：闭包变量不能从外面改。
  window.__bulkStop = () => { stopRequested = true; };
  const prog = $('accBulkProg'), progText = $('accBulkProgText'), stopBtn = $('btnBulkStop');
  const updateProg = () => {
    if (!prog) return;
    const pct = total ? Math.round(done / total * 100) : 0;
    prog.setAttribute('aria-valuenow', String(done));
    prog.setAttribute('aria-valuemax', String(total));
    const txt = '进度 ' + done + '/' + total + '（成功 ' + ok + ' / 失败 ' + fail +
      (skip ? ' / 跳过 ' + skip : '') + '）';
    prog.setAttribute('aria-valuetext', txt);
    prog.style.setProperty('--bulk-pct', pct + '%');
    if (progText) progText.textContent = txt;
  };
  if (prog) { prog.hidden = false; prog.setAttribute('aria-valuemax', String(total)); }
  if (stopBtn) stopBtn.hidden = false;
  updateProg();
  const setInflight = n => {
    inflight = n;
    if (!bulk) return;
    bulk.dataset.inflight = String(n);
    // NaN → 0 保护必须留着：字符串参与 Math.max 会变 NaN，峰值恒假红。
    bulk.dataset.peak = String(Math.max(+bulk.dataset.peak || 0, n));
  };
  window.batchRunning = true;
  const worker = async () => {
    for (;;) {
      // 取消落在出队前：这些账号完全未被触碰，状态与快照全等。
      if (stopRequested) return;
      const uid = queue.shift();
      if (!uid) return;
      // issued 在**出队时** +1（不是发请求时）：worker pool 下两者差一次微任务，
      // 取消落在窗口里会漏检「已出队未发请求」的账号。
      if (bulk) bulk.dataset.issued = String(++issued); else issued++;
      const acc = ((overviewData && overviewData.accounts) || []).find(a => a.uid === uid);
      // relogin 账号跳过并计数：OAuth 一次只能开一个，混在批量里会互相踩。
      if (acc && accState(acc).k === 'relogin') {
        skip++; done++;
        if (bulk) bulk.dataset.done = String(done);
        updateProg();
        continue;
      }
      setInflight(++inflight);
      try {
        await api('accounts/' + encodeURIComponent(uid) + '/' + act, { method: 'POST', signal: ctl.signal });
        ok++;
      } catch (e) { fail++; }
      finally {
        done++;
        if (bulk) bulk.dataset.done = String(done);
        setInflight(--inflight);
        // finally 必须在：漏执行会让 inflight 永久停在 1，污染后续批量。
        updateProg();
      }
    }
  };
  try {
    await Promise.all([worker(), worker()]);
  } finally {
    window.batchRunning = false;
    if (prog) prog.hidden = true;
    if (stopBtn) stopBtn.hidden = true;
  }
  const cancelled = stopRequested && queue.length > 0;
  toast('批量' + (cancelled ? '已停止' : '完成') + '：成功 ' + ok + ' / 失败 ' + fail +
    (skip ? ' / 跳过 ' + skip + '（需重登）' : '') +
    (cancelled ? ' / 未执行 ' + queue.length : ''),
    fail ? 'err' : 'ok');
  loadOverview(true);
}

/* 批量停止按钮：只置标记，worker 在下次出队时退出。 */
if ($('btnBulkStop')) {
  $('btnBulkStop').onclick = () => {
    $('btnBulkStop').disabled = true;
    $('btnBulkStop').textContent = '停止中…';
    // 通过 globalThis 传标记：runBatch 的闭包变量不能被外部直接改。
    if (window.__bulkStop) window.__bulkStop();
  };
}

if ($('accBulk')) {
  $('accBulk').addEventListener('click', async ev => {
    const b = ev.target.closest('button[data-bulk]');
    if (!b) return;
    const act = b.dataset.bulk;
    const uids = [...document.querySelectorAll('#accBody .rowck:checked')].map(c => c.dataset.u);
    if (!uids.length) return;
    b.disabled = true;
    try { await runBatch(act, uids); }
    finally { b.disabled = false; }
  });
}
if ($('btnBulkCancel')) {
  $('btnBulkCancel').onclick = () => {
    document.querySelectorAll('#accBody .rowck').forEach(c => { c.checked = false; });
    syncAccSelection();
  };
}

/* 全部操作菜单（390 才有入口）：复用工具栏上那 5 个全局按钮的点击。 */
if ($('btnBulkAll')) {
  $('btnBulkAll').onclick = ev => {
    ev.stopPropagation();
    const m = $('accRowMenu');
    if (!m.hidden && m.dataset.kind === 'global') { closeAccMenu(true); return; }
    const items = [
      ['btnCheckinAll', '全部签到', false],
      ['btnTravelAll', '旅行巡检', false],
      ['btnActivityAll', '活跃上报', false],
      ['btnKeepaliveAll', '全部保活', false],
      ['btnProbeDead', '探测死号', true],
    ].filter(([id]) => $(id) && !$(id).hidden);
    closeAccMenu(false);
    m.dataset.kind = 'global';
    m.innerHTML = items.map(([id, label, danger]) =>
      '<button role="menuitem" data-glb="' + id + '"' + (danger ? ' class="danger"' : '') + ' tabindex="-1">' + label + '</button>'
    ).join('');
    m.hidden = false;
    openMenuUid = '__global__';
    $('btnBulkAll').setAttribute('aria-expanded', 'true');
    const r = $('btnBulkAll').getBoundingClientRect();
    const mw = m.offsetWidth, mh = m.offsetHeight;
    let top = r.bottom + 4;
    if (top + mh > innerHeight - 8) top = Math.max(8, r.top - mh - 4);
    let left = r.left;
    if (left + mw > innerWidth - 8) left = Math.max(8, innerWidth - 8 - mw);
    m.style.top = Math.round(top) + 'px';
    m.style.left = Math.round(left) + 'px';
    const first = m.querySelector('button');
    if (first) first.focus();
  };
}

$('accBody').addEventListener('keydown', ev => {
  const tr = ev.target.closest && ev.target.closest('tr.acc-row');
  if (!tr) return;
  // 焦点在行内按钮时，键盘事件交给按钮自己处理，不要冒泡成「执行主操作」。
  if (ev.target !== tr) return;
  const uid = tr.dataset.uid;
  if (ev.key === 'Enter') {
    ev.preventDefault();
    const btn = tr.querySelector('.row-primary');
    if (btn) btn.click();
  } else if (ev.key === ' ') {
    ev.preventDefault();
    const ck = tr.querySelector('.rowck');
    if (ck) { ck.checked = !ck.checked; syncAccSelection(); }
  } else if (ev.key === 'F10' && ev.shiftKey) {
    ev.preventDefault();
    openAccMenu(uid, tr.querySelector('.row-menu'));
  } else if (ev.key === 'ContextMenu') {
    ev.preventDefault();
    openAccMenu(uid, tr.querySelector('.row-menu'));
  } else if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
    // 行间移动：跳过被筛掉/隐藏的行，只落在可见行上。
    ev.preventDefault();
    const rows = [...document.querySelectorAll('#accBody tr.acc-row')];
    const i = rows.indexOf(tr);
    const next = rows[i + (ev.key === 'ArrowDown' ? 1 : -1)];
    if (next) next.focus();
  }
});

$('btnCheckinAll').onclick = () => busyBtn($('btnCheckinAll'), '签到中…', async () => {
  await api('checkin_all', { method: 'POST' });
  return '全部签到已开始，结果见日志';
});
$('btnKeepaliveAll').onclick = () => busyBtn($('btnKeepaliveAll'), '保活中…', async () => {
  await api('keepalive_all', { method: 'POST' });
  return '全部保活已开始，结果见日志';
});
$('btnTravelAll').onclick = () => busyBtn($('btnTravelAll'), '巡检中…', async () => {
  await api('travel_all', { method: 'POST' });
  return '旅行巡检已开始（含领养链路），结果见日志';
});
$('btnActivityAll').onclick = () => busyBtn($('btnActivityAll'), '上报中…', async () => {
  await api('activity_all', { method: 'POST' });
  return '活跃上报已开始，结果见日志';
});
$('btnProbeDead').onclick = () => busyBtn($('btnProbeDead'), '探测中…', async () => {
  await api('probe_dead_all', { method: 'POST' });
  return '死号探活已开始，结果见日志';
});

/* ── 模型 ─────────────────────────────────────────────────────────── */
/* 实测上限标注：scripts/probe_max_tokens.py --panel-out 写入探测结果，
   /panel/api/model_probes 只读透传。探测键带域前缀（cn:glm-5.2），模型表
   显示裸名，按「精确命中或 :后缀」关联。无数据时本列退回上游声称值。 */
function probeDays(ts) {
  if (!ts) return null;
  const t = new Date(String(ts).replace(' ', 'T'));
  const d = (Date.now() - t.getTime()) / 86400000;
  return isNaN(d) ? null : Math.floor(d);
}
function outCell(m, pr) {
  if (!pr) return '<td class="num">' + (m.max_output_tokens ? fmtK(m.max_output_tokens) : '—') + '</td>';
  const tip = '声称 ' + (pr.claimed ? fmtK(pr.claimed) : '?') + ' · 实测 ' + (pr.measured ? fmtK(pr.measured) : '?') +
    (pr.note ? ' · ' + pr.note : '') + (pr.tested_at ? ' · 探测于 ' + pr.tested_at : '');
  const days = probeDays(pr.tested_at);
  const stale = days !== null && days > 30 ? ' · ' + days + ' 天前' : '';
  if (pr.verdict === 'clamped' && pr.measured) {
    if (pr.claimed && pr.measured < pr.claimed) {
      const x = pr.claimed / pr.measured;
      const xs = (x >= 10 ? Math.round(x) : Math.round(x * 10) / 10) + '×';
      return '<td class="num" title="' + esc(tip) + '"><span style="color:var(--warn);font-weight:600">' +
        fmtK(pr.measured) + ' ⚠</span><div class="note">钳制 ' + xs + stale + '</div></td>';
    }
    return '<td class="num" title="' + esc(tip) + '"><span style="color:var(--ok)">' + fmtK(pr.measured) +
      (pr.claimed && pr.measured > pr.claimed ? ' ↑' : ' ✓') + '</span></td>';
  }
  if (pr.verdict === 'at_least' && pr.measured)
    return '<td class="num" title="' + esc(tip) + '"><span style="color:var(--ink-3)">≥' + fmtK(pr.measured) + '</span></td>';
  return '<td class="num" title="' + esc(tip) + '"><span style="color:var(--ink-3)">?</span><div class="note">未测出' + stale + '</div></td>';
}

/* rateCell 倍率列：牌价 vs 生效价。上游 credits 是牌价（转正后基准倍率），
   modelPromotions 给当前生效折扣（限时免费 factor=0 / 夜间五折 0.5 等）——
   WorkBuddy 客户端显示的正是生效价。有折扣：生效价大字 + 标签 + 划线牌价，
   悬停带时段说明；无 factor 只有标签（错峰类）：牌价 + 标签。 */
function rateCell(m) {
  const tip = m.promo_note ? ' title="' + esc(m.promo_note) + '"' : '';
  if (m.promo_factor != null && m.promo_credits) {
    const base = m.credits ? ' <s style="color:var(--ink-3);font-size:var(--fs-sm)">' + esc(m.credits) + '</s>' : '';
    const label = m.promo_label ? ' <span class="tag ok">' + esc(m.promo_label) + '</span>' : '';
    return '<span' + tip + ' style="cursor:help"><b>' + esc(m.promo_credits) + '</b>' + label + base + '</span>';
  }
  if (m.promo_label) {
    return '<span' + tip + ' style="cursor:help">' + (m.credits ? esc(m.credits) : '—') +
      ' <span class="tag warn">' + esc(m.promo_label) + '</span></span>';
  }
  return m.credits ? esc(m.credits) : '—';
}

async function loadModels() {
  const tb = $('mdBody');
  tb.innerHTML = '<tr><td colspan="7"><div class="empty">正在向上游查询…</div></td></tr>';
  try {
    // 探测数据是可选增强：拉取失败不影响模型列表本身
    const [d, pr] = await Promise.all([api('models'), api('model_probes').catch(() => ({}))]);
    mdAll = d.models || [];
    mdProbes = pr.probes || {};
    if (!mdAll.length) {
      tb.innerHTML = '<tr><td colspan="7"><div class="empty">上游未返回模型</div></td></tr>';
      $('mdCount').textContent = '';
      $('mdNote').textContent = '上游未返回模型';
      return;
    }
    // 探测键带域前缀（cn:glm-5.2），模型表显示裸名，按「精确命中或 :后缀」关联。
    const probeKeys = Object.keys(mdProbes);
    mdProbeOf = id => mdProbes[id] || mdProbes[probeKeys.find(k => k.endsWith(':' + id))];
    const hit = mdAll.filter(m => mdProbeOf(m.id)).length;
    $('mdNote').textContent = mdAll.length + ' 个模型 · 已刷新降级缓存' + (hit ? ' · ' + hit + ' 个有实测上限' : '');
    renderModels();
  } catch (e) {
    mdAll = [];
    tb.innerHTML = '<tr><td colspan="7"><div class="empty">' + esc(e.message) + '</div></td></tr>';
    $('mdCount').textContent = '';
  }
}

/* ── 模型筛选（按条件查询）───────────────────────────────────────────
   模型目录一次拉全（几十条），筛选与排序全部在前端完成：改条件零延迟，且不会
   因为调一次筛选就打一次上游——/panel/api/models 是直连上游的实时查询，很贵。
   条件之间是 AND；每个条件为空即不参与判定。 */
// mdRateValue 当前生效的积分倍率数值：优先促销价（限时免费 = 0），无倍率记为
// Infinity 排到最后（排序时"没有价格"不该冒充最便宜）。
function mdRateValue(m) {
  const raw = (m.promo_credits != null && m.promo_credits !== '') ? m.promo_credits : m.credits;
  const n = parseFloat(String(raw == null ? '' : raw).replace(/[^\d.]/g, ''));
  return Number.isFinite(n) ? n : Infinity;
}

// mdSearchText 参与关键字搜索的字段（ID / 展示名 / 厂商 / 描述 / 标签）。
function mdSearchText(m) {
  return [m.id, m.name, m.vendor, m.description, (m.tags || []).join(' ')]
    .filter(Boolean).join(' ').toLowerCase();
}

// mdMatch 单个模型是否满足全部筛选条件。
function mdMatch(m, f) {
  f = f || mdFilter;
  if (f.q) {
    const text = mdSearchText(m);
    // 空格分词后逐个匹配：多关键词是 AND，便于"cn 视觉"这类组合查询。
    for (const kw of f.q.toLowerCase().split(/\s+/).filter(Boolean)) {
      if (!text.includes(kw)) return false;
    }
  }
  if (f.realm && !String(m.id || '').startsWith(f.realm + ':')) return false;
  if (f.cap === 'tool' && !m.supports_tool_call) return false;
  if (f.cap === 'vision' && !m.supports_images) return false;
  if (f.cap === 'reasoning' && !m.supports_reasoning) return false;
  if (f.cap === 'default' && !m.is_default) return false;
  if (f.effort === 'off') {
    if (!m.can_disable_thinking) return false;
  } else if (f.effort && !(m.supported_efforts || []).includes(f.effort)) {
    return false;
  }
  const factor = m.promo_factor == null ? null : Number(m.promo_factor);
  if (f.promo === 'promo' && factor == null && !m.promo_label) return false;
  if (f.promo === 'free' && !(factor === 0)) return false;
  if (f.promo === 'discount' && !(factor != null && factor > 0)) return false;
  return true;
}

// mdSortList 按当前排序条件返回新数组（不改动入参，保持上游原始顺序可回溯）。
function mdSortList(list, f) {
  f = f || mdFilter;
  const out = list.slice();
  const num = v => { const n = Number(v || 0); return Number.isFinite(n) ? n : 0; };
  if (f.sort === 'rate') out.sort((a, b) => mdRateValue(a) - mdRateValue(b));
  else if (f.sort === 'context') out.sort((a, b) => num(b.context_length) - num(a.context_length));
  else if (f.sort === 'output') out.sort((a, b) => num(b.max_output_tokens) - num(a.max_output_tokens));
  else if (f.sort === 'name') out.sort((a, b) => String(a.id || '').localeCompare(String(b.id || '')));
  return out;
}

// mdRowHtml 单个模型行（纯渲染，便于独立测试）。
function mdRowHtml(m, pr) {
  const eff = (m.supported_efforts || []).slice();
  if (m.can_disable_thinking && eff.length && !eff.includes('off')) eff.push('off（可关）');
  const effs = eff.length ? eff.map(e => '<span class="tag warn">' + esc(e) + '</span>').join(' ')
    : '<span style="color:var(--ink-3);font-size:var(--fs-base)">' + (m.supports_reasoning ? '固定档 · 默认 ' + esc(m.default_effort || '?') : '不支持思考') + '</span>';
  // 能力徽标：默认模型 / 工具调用 / 视觉 / 纯推理（上游目录全字段透出，缺失不显示）
  const caps = [];
  if (m.is_default) caps.push('<span class="tag ok">默认</span>');
  if (m.supports_tool_call) caps.push('<span class="tag warn">工具</span>');
  if (m.supports_images) caps.push('<span class="tag warn">视觉</span>');
  if (m.supports_reasoning && !m.can_disable_thinking) caps.push('<span class="tag warn">思考常开</span>');
  const capHtml = caps.length ? '<div class="id" style="margin-top:2px">' + caps.join(' ') + '</div>' : '';
  const tip = m.description ? ' title="' + esc(m.description) + '"' : '';
  return '<tr><td class="mark" aria-hidden="true"><i></i></td><td class="who"' + tip + '><div class="nm">' + esc(m.id) + '</div><div class="id">' + esc(m.name || '') + '</div>' + capHtml + '</td>' +
    '<td class="num">' + rateCell(m) + '</td>' +
    '<td>' + (m.default_effort ? '<span class="tag ok">' + esc(m.default_effort) + '</span>' : '<span style="color:var(--ink-3)">—</span>') + '</td>' +
    '<td class="efs" style="white-space:normal">' + effs + '</td>' +
    '<td class="num">' + (m.context_length ? Math.round(m.context_length / 1000) + 'K' : '—') + '</td>' +
    outCell(m, pr) + '</tr>';
}

function renderModels() {
  const tb = $('mdBody');
  const list = mdSortList(mdAll.filter(m => mdMatch(m)));
  if (!list.length) {
    tb.innerHTML = '<tr><td colspan="7"><div class="empty">没有符合当前筛选条件的模型</div></td></tr>';
  } else {
    tb.innerHTML = list.map(m => mdRowHtml(m, mdProbeOf(m.id))).join('');
  }
  const filtered = list.length !== mdAll.length;
  $('mdCount').textContent = !mdAll.length ? ''
    : filtered ? '命中 ' + list.length + ' / ' + mdAll.length + ' 个模型'
    : mdAll.length + ' 个模型';
  $('mdCount').className = filtered ? 'note src-off' : 'note';
}

function resetModelFilter() {
  mdFilter = { q: '', realm: '', cap: '', effort: '', promo: '', sort: 'default' };
  $('mdQ').value = ''; $('mdRealm').value = ''; $('mdCap').value = '';
  $('mdEffort').value = ''; $('mdPromo').value = ''; $('mdSort').value = 'default';
  renderModels();
}

// 筛选控件：输入框防抖 120ms（长列表逐字符重排不必每键一次），下拉即时。
let mdQTimer = null;
$('mdQ').oninput = () => {
  clearTimeout(mdQTimer);
  mdQTimer = setTimeout(() => { mdFilter.q = $('mdQ').value.trim(); renderModels(); }, 120);
};
for (const [id, key] of [['mdRealm', 'realm'], ['mdCap', 'cap'], ['mdEffort', 'effort'], ['mdPromo', 'promo'], ['mdSort', 'sort']]) {
  const el = $(id);
  if (!el) continue;
  el.onchange = () => { mdFilter[key] = el.value; renderModels(); };
}
$('mdReset').onclick = resetModelFilter;
$('btnModels').onclick = loadModels;

/* ── 日志（频道：全部/任务/对话/系统） ─────────────────────────────── */
let logCh = 'all';
/* logRenderedKey 已渲染日志的指纹（首条 ts+text / 条数 / 末条 ts+text）：
   5s 轮询整段 innerHTML 重建会清空用户选中的文本、打断阅读；指纹一致时跳过重绘。
   日志是 append-only 的环形缓冲，这三元组相同 ⇒ 内容相同（同容量下新条目必然
   改变末条；清缓冲/换频道时条数与首条同时变）。 */
let logRenderedKey = '';
$('logChips').addEventListener('click', ev => {
  const b = ev.target.closest('button[data-ch]');
  if (!b) return;
  logCh = b.dataset.ch;
  document.querySelectorAll('#logChips .chip').forEach(c => c.classList.toggle('on', c === b));
  loadLogs();
});
async function loadLogs() {
  const box = $('logBox');
  const atEnd = box.scrollTop + box.clientHeight >= box.scrollHeight - 24;
  const limit = ($('reqLimit') && $('reqLimit').value) || 100;
  // 时间范围由归档侧过滤（不是前端筛已拉取的条目）：区间落在更早的时间段时，
  // 「最近 N 条」里根本不会有那些记录，必须让服务端按时间取。
  const rq = trangeQuery('reqRange', false);
  rq.set('limit', limit);
  try {
    const [d, metrics, requestRows] = await Promise.all([
      api('logs'),
      api('request_metrics').catch(() => ({})),
      api('request_logs?' + rq.toString()).catch(() => ({ entries: [] })),
    ]);
    // 停在本视图时 loadOverview 不跑，连通性只能由这里回报（与 loadOverview 对齐）。
    markPoll(true);
    // 归档开启时以归档为准——「区间内没有记录」是一个真实结果，不能回落成内存里
    // 的最近 100 条（那会把筛选条件之外、时间范围之外的请求显示出来）。
    // 只有归档关闭时才回落到内存指标，保证没有归档的部署仍能看到最近请求。
    const archiveOn = !!(metrics && metrics.archive && metrics.archive.enabled);
    const recent = archiveOn ? (requestRows.entries || []) : (metrics.recent || []);
    renderRequestMetrics(metrics, recent);
    const entries = (d.entries || []).filter(e => logCh === 'all' || e.ch === logCh);
    // 增量渲染：内容指纹一致时跳过 innerHTML 重建（5s 轮询下大多数时候日志没变），
    // 保留用户的文本选区与滚动位置；变化时才整段重绘并维持吸底。
    const fk = entries.length + '|' + (entries[0] ? entries[0].ts + entries[0].text : '') +
      '|' + (entries[entries.length - 1] ? entries[entries.length - 1].ts + entries[entries.length - 1].text : '');
    if (fk !== logRenderedKey) {
      logRenderedKey = fk;
      box.innerHTML = entries.length
        ? entries.map(e => {
          const lvl = /error|失败|错误/.test(e.text) ? ' e' : /warn|冷却|熔断/.test(e.text) ? ' w' : '';
          const t = e.ts ? new Date(e.ts).toLocaleTimeString('zh-CN', { hour12: false }) : '';
          const ch = logCh === 'all' ? '<i class="lch c-' + esc(e.ch) + '">' + ({ task: '任务', chat: '对话', sys: '系统' }[e.ch] || esc(e.ch)) + '</i>' : '';
          return '<span class="ln' + lvl + '">' + ch + esc(t + ' ' + e.text) + '</span>';
        }).join('')
        : '<span style="color:var(--ink-3)">暂无日志</span>';
      if (logPin && atEnd) box.scrollTop = box.scrollHeight;
    }
    const counts = {};
    for (const e of (d.entries || [])) counts[e.ch] = (counts[e.ch] || 0) + 1;
    $('logNote').textContent = logCh === 'all'
      ? '任务 ' + (counts.task || 0) + ' · 对话 ' + (counts.chat || 0) + ' · 系统 ' + (counts.sys || 0)
      : (logCh === 'task' ? '任务' : logCh === 'chat' ? '对话' : '系统') + ' ' + entries.length + ' 行';
  } catch (e) { markPoll(false); /* 概览已提示 */ }
}

function renderRequestMetrics(m, entries) {
  m = m || {};
  const a = m.archive || {};
  $('reqSummary').textContent =
    '已完成 ' + fmtTok(m.completed) +
    ' · 成功 ' + (m.success_rate == null ? '—' : Number(m.success_rate).toFixed(1) + '%') +
    ' · HTTP ' + (m.http_success_rate == null ? '—' : Number(m.http_success_rate).toFixed(1) + '%') +
    ' · 平均 ' + fmtMs(m.avg_duration_ms) +
    ' · 进行中 ' + String(m.in_flight || 0);
  $('reqNote').textContent = a.enabled
    ? 'JSONL 归档 ' + fmtBytes(a.bytes) + (a.dropped_writes ? ' · 丢弃 ' + a.dropped_writes + ' 条' : '') +
      (a.last_error ? ' · 错误：' + a.last_error : '')
    : '仅内存指标，JSONL 归档已关闭';

  reqEntries = entries || [];
  renderRequestTable();
}

/* reqMatch 请求记录筛选：q 对 IP/UA/模型/账号/请求 ID 做空格分词的 AND 包含匹配，
   outcome 精确匹配。两者都在已拉取的条目上做（最多 1000 条），不发新请求。 */
function reqMatch(e, f) {
  f = f || reqFilter;
  if (f.outcome && String(e && e.outcome || '') !== f.outcome) return false;
  if (f.q) {
    const text = [e && e.client_ip, e && e.user_agent, e && e.model, e && e.account, e && e.request_id]
      .filter(Boolean).join(' ').toLowerCase();
    for (const kw of f.q.toLowerCase().split(/\s+/).filter(Boolean)) {
      if (!text.includes(kw)) return false;
    }
  }
  return true;
}

function reqOutcomeTag(e) {
  const outcome = String(e && e.outcome || '');
  const label = { success: '成功', http_error: 'HTTP 错误', stream_error: '流错误', interrupted: '中断' }[outcome] || outcome || '—';
  const cls = outcome === 'success' ? 'ok'
    : outcome === 'interrupted' ? 'warn'
    : outcome ? 'bad' : 'mute';
  return '<span class="tag ' + cls + '">' + esc(String(e && e.status || '—') + ' ' + label) + '</span>';
}

function reqTokenCell(e) {
  const total = Number(e && e.total_tokens || 0) ||
    (Number(e && e.prompt_tokens || 0) + Number(e && e.completion_tokens || 0));
  return total ? fmtTok(total) : '—';
}

function reqCreditCell(e) {
  if (!e || !e.credit_known) return '<span class="muted">—</span>';
  const v = Number(e.credit);
  return Number.isFinite(v) ? trimFixed(v.toFixed(2)) : '<span class="muted">—</span>';
}

/* renderRequestTable 渲染请求记录表。来源列是这一版的重点：IP 用等宽字体方便扫，
   UA 单行截断（完整值在 title 里，行本身用 requestLogText 作 tooltip）。 */
function renderRequestTable() {
  const list = reqEntries.filter(e => reqMatch(e));
  const tb = $('reqBody');
  if (!tb) return;
  tb.innerHTML = list.map(e => {
    const when = e && e.time ? new Date(e.time).toLocaleTimeString('zh-CN', { hour12: false }) : '—';
    const ip = e && e.client_ip ? e.client_ip : '';
    const ua = e && e.user_agent ? e.user_agent : '';
    const rid = e && e.request_id ? e.request_id : '';
    return '<tr title="' + esc(requestLogText(e)) + '">' +
      '<td class="num">' + esc(when) + '</td>' +
      '<td>' + reqOutcomeTag(e) + '</td>' +
      '<td>' + esc(e && e.model || '—') + '</td>' +
      '<td>' + esc(e && e.account || '—') + '</td>' +
      '<td>' + (ip ? '<span class="clip ip" title="' + esc(ip) + '">' + esc(ip) + '</span>' : '<span class="muted">—</span>') + '</td>' +
      '<td>' + (ua ? '<span class="clip" title="' + esc(ua) + '">' + esc(ua) + '</span>' : '<span class="muted">—</span>') + '</td>' +
      '<td class="num">' + fmtMs(e && e.duration_ms) + '</td>' +
      '<td class="num">' + reqTokenCell(e) + '</td>' +
      '<td class="num">' + reqCreditCell(e) + '</td>' +
      '<td>' + (rid ? '<span class="clip rid" title="' + esc(rid) + '">' + esc(rid) + '</span>' : '<span class="muted">—</span>') + '</td>' +
      '</tr>';
  }).join('') || '<tr><td colspan="10" class="empty">' +
      (reqEntries.length ? '没有符合当前筛选条件的请求记录' : '暂无请求记录') + '</td></tr>';

  const filtered = list.length !== reqEntries.length;
  // 归档里的旧条目没有来源字段（该功能上线前写入）：这时提示开关/历史原因，
  // 而不是让人以为筛选坏了。
  const hasSource = reqEntries.some(e => e && (e.client_ip || e.user_agent));
  $('reqCount').textContent = !reqEntries.length ? ''
    : (filtered ? '命中 ' + list.length + ' / ' + reqEntries.length + ' 条' : reqEntries.length + ' 条') +
      (hasSource ? '' : ' · 来源未记录');
  $('reqCount').className = (filtered || !hasSource) ? 'note src-off' : 'note';
}

/* 请求记录筛选控件。搜索框防抖 150ms：最多 1000 行重渲染，不必每键一次。
   这段顶层绑定放在 requestLogText 之前，是为了让"纯函数切片"式前端测试
   （slice requestLogText → fmtBytes）只拿到无副作用的格式化函数。 */
let reqQTimer = null;
if ($('reqQ')) $('reqQ').oninput = () => {
  clearTimeout(reqQTimer);
  reqQTimer = setTimeout(() => { reqFilter.q = $('reqQ').value.trim(); renderRequestTable(); }, 150);
};
if ($('reqOutcome')) $('reqOutcome').onchange = () => {
  reqFilter.outcome = $('reqOutcome').value;
  renderRequestTable();
};
if ($('reqLimit')) $('reqLimit').onchange = loadLogs;
if ($('btnReqReload')) $('btnReqReload').onclick = loadLogs;
// 时间范围：默认「全部历史」——请求记录页的历史行为就是"取最近 N 条"，
// 加一个默认收窄的区间会让打开页面时看到的条数凭空变少。
if ($('reqRange')) trangeBind('reqRange', loadLogs, '0');

function requestLogText(e) {
  const when = e && e.time ? new Date(e.time).toLocaleTimeString('zh-CN', { hour12: false }) : '—';
  const outcomeLabel = { success: '成功', http_error: 'HTTP 错误', stream_error: '流错误', interrupted: '中断' };
  const token = Number(e && e.total_tokens || 0) ||
    (Number(e && e.prompt_tokens || 0) + Number(e && e.completion_tokens || 0));
  let credit = 'credit —';
  if (e && e.credit_known) {
    const value = Number(e.credit);
    if (Number.isFinite(value)) credit = String(Number(value.toFixed(2))) + ' credit';
  }
  return [
    when,
    String(e && e.status || '—') + ' ' + (outcomeLabel[e && e.outcome] || (e && e.outcome) || '—'),
    e && e.model || '—',
    e && e.account || '—',
    e && e.client_ip || '—',
    e && e.user_agent || '—',
    fmtMs(e && e.duration_ms),
    fmtTok(token) + ' tok',
    credit,
    cacheRateText(e && e.cache_hit_tokens, e && e.cache_miss_tokens) === '—' ? '' : '命中 ' + cacheRateText(e && e.cache_hit_tokens, e && e.cache_miss_tokens),
    e && e.request_id || '—',
  ].filter(Boolean).join(' | ');
}

/* 缓存命中率纯文本（issue #92）：requestLogText 与积分表/kpi 卡共用。
   自包含（不依赖 trimFixed）：前端纯函数切片测试只截取本段。 */
function cacheRateText(hit, miss) {
  const h = Number(hit || 0), m = Number(miss || 0), total = h + m;
  if (!total) return '—';
  return String(Math.round(h / total * 1000) / 10) + '%';
}

$('btnLogPin').onclick = () => {
  logPin = !logPin;
  $('btnLogPin').textContent = '自动滚动：' + (logPin ? '开' : '关');
};

/* ── 配置 ─────────────────────────────────────────────────────────── */
const CFG_MAP = {
  listen: ['listen'], api_key: ['api_key'],
  package_detail_limit: ['panel', 'package_detail_limit'],
  checkin_hours: ['schedule', 'checkin_hours'], checkin_enabled: ['schedule', 'checkin_enabled'], growth_hours: ['schedule', 'growth_hours'], growth_enabled: ['schedule', 'growth_enabled'],
  travel_hours: ['schedule', 'travel_hours'], travel_enabled: ['schedule', 'travel_enabled'],
  activity_hours: ['schedule', 'activity_hours'], activity_enabled: ['schedule', 'activity_enabled'],
  keepalive_hours: ['schedule', 'keepalive_hours'], keepalive_enabled: ['schedule', 'keepalive_enabled'],
  balance_refresh_enabled: ['schedule', 'balance_refresh_enabled'], balance_refresh_minutes: ['schedule', 'balance_refresh_minutes'],
  include_disabled_in_tasks: ['schedule', 'include_disabled_in_tasks'],
  jitter_minutes: ['schedule', 'jitter_minutes'],
  keepalive_mode: ['schedule', 'keepalive_mode'],
  smart_keepalive_days: ['schedule', 'smart_keepalive_days'],
  probe_dead_hours: ['schedule', 'probe_dead_hours'],
  notify_webhook_url: ['notify', 'webhook_url'],
  notify_mass_kill_accounts: ['notify', 'mass_kill_accounts'],
  notify_mass_kill_window_minutes: ['notify', 'mass_kill_window_minutes'],
  notify_cooldown_minutes: ['notify', 'cooldown_minutes'],
  trash_retention_days: ['trash', 'retention_days'],
  backup_enabled: ['backup', 'enabled'], backup_hour: ['backup', 'hour'], backup_keep: ['backup', 'keep'],
  max_in_flight: ['pool', 'max_in_flight'], max_in_flight_global: ['pool', 'max_in_flight_global'],
  breaker_threshold: ['pool', 'breaker_threshold'],
  degrade_threshold: ['pool', 'degrade_threshold'], degrade_cooldown: ['pool', 'degrade_cooldown'],
  degrade_cooldown_max: ['pool', 'degrade_cooldown_max'],
  cost_explore_interval: ['pool', 'cost_explore_interval'],
  credit_floor: ['pool', 'credit_floor'],
  daily_token_limit: ['pool', 'daily_token_limit'],
  daily_credit_limit: ['pool', 'daily_credit_limit'],
  model_daily_token_limit: ['pool', 'model_daily_token_limit'],
  prefer_expiring: ['pool', 'prefer_expiring'], expiring_soon: ['pool', 'expiring_soon'],
  soft_rate: ['cooldown', 'soft_rate'], soft_rate_max: ['cooldown', 'soft_rate_max'],
  breaker_cooldown: ['pool', 'breaker_cooldown'], breaker_cooldown_max: ['pool', 'breaker_cooldown_max'],
  idle_weight_per_hour: ['pool', 'idle_weight_per_hour'], idle_weight_max: ['pool', 'idle_weight_max'],
  ttl: ['session_sticky', 'ttl'],
  timeout_seconds: ['upstream', 'timeout_seconds'], header_timeout_seconds: ['upstream', 'header_timeout_seconds'],
  idle_timeout_seconds: ['upstream', 'idle_timeout_seconds'], user_agent: ['upstream', 'user_agent'],
  prompt_mode: ['prompt', 'mode'], prompt_file: ['prompt', 'file'],
  sanitize_blacklist_fingerprints: ['features', 'sanitize_blacklist_fingerprints'],
  models_hidden: ['models', 'hidden'],
  models_aliases: ['models', 'aliases'],
  session_sticky_enabled: ['session_sticky', 'enabled'],
  request_client_info: ['logging', 'request_client_info'],
};
/* 「覆盖型」文本字段：空串本身是有意义的取值（= 回落到内置默认），必须照发。
 *
 * 其余文本字段保持「空 = 不下发」的既有语义——那是防误清空的保护，不是 bug：
 * 表单里某个框没填，通常意味着"没改"，把它当成"请清空"会静默抹掉配置。
 *
 * 但覆盖型字段正好相反：清空 = 明确要求回到默认。漏发它们会让面板显示"已保存"
 * 而值其实没变（issue #102 附带发现 2：user_agent 清空后 config.json 里仍是旧值）。
 *
 * 刻意不含 api_key：清空它 = 关闭整个鉴权，误触代价是网关变成无鉴权公开服务。
 * 该字段（以及提示文案"留空 = 不鉴权"与现状不符的问题）单独处理。
 */
const CLEARABLE_CFG = new Set(['user_agent', 'prompt_file']);

function dig(obj, path) { return path.reduce((o, k) => (o == null ? undefined : o[k]), obj); }
function put(obj, path, val) {
  let o = obj;
  for (let i = 0; i < path.length - 1; i++) { if (typeof o[path[i]] !== 'object' || o[path[i]] === null) o[path[i]] = {}; o = o[path[i]]; }
  o[path[path.length - 1]] = val;
}

async function loadConfig() {
  try {
    const d = await api('config');
    cfgLoaded = d.config;
    $('cfgPath').textContent = d.path || '';
    const f = $('cfgForm');
    for (const [name, path] of Object.entries(CFG_MAP)) {
      const el = f.elements[name];
      if (!el) continue;
      const v = dig(cfgLoaded, path);
      if (el.type === 'checkbox') el.checked = !!v;
      else if (Array.isArray(v)) el.value = v.join(', ');
      else el.value = v == null ? '' : v;
    }
    markDurationFields(); // 回填后重置校验态（清掉残留红框；现值来自后端必然合法）
    $('cfgNote').textContent = '';
  } catch (e) { toast('读取配置失败：' + e.message, 'err'); }
}
function collectConfig() {
  const f = $('cfgForm'), out = {};
  for (const [name, path] of Object.entries(CFG_MAP)) {
    const el = f.elements[name];
    if (!el) continue;
    let v;
    if (el.type === 'checkbox') v = el.checked;
    else if (el.type === 'number') { v = el.value.trim() === '' ? undefined : Number(el.value); }
    else {
      const raw = el.value.trim();
      // 逗号/空白分隔的列表字段：空 = 显式清空黑名单（空数组照发，否则删不掉条目）。
      if (name === 'models_hidden') v = raw.split(/[,，\s]+/).filter(Boolean);
      // 模型映射：'客户端名=真实名' 条目数组，同列表语义；空数组照发 = 清空。
      // 只在逗号处切分（别名值里可能带空格，按空白切会把一条拆成两条）。
      else if (name === 'models_aliases') v = raw.split(/[,，]+/).map(s => s.trim()).filter(Boolean);
      // 覆盖型字段空串照发（见 CLEARABLE_CFG）；其余空 = 不下发。
      else if (raw === '') v = CLEARABLE_CFG.has(name) ? '' : undefined;
      else if (name.endsWith('_hours')) v = raw.split(/[,，\s]+/).filter(Boolean).map(Number);
      else v = raw;
    }
    if (v !== undefined) put(out, path, v);
  }
  return out;
}
/* Go 时长字段即时校验：空 = 沿用现值（collectConfig 跳过发送）；非空必须是
   ParseDuration 语法（30m / 2h / 600s / 1h30m，可组合可带小数）。与后端
   config.go normalize() 的 time.ParseDuration 同口径，脏值在前端就地标红，
   不再等到保存被拒。 */
const DURATION_RE = /^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$/;
const DURATION_FIELDS = ['soft_rate', 'soft_rate_max', 'breaker_cooldown', 'breaker_cooldown_max',
  'degrade_cooldown', 'degrade_cooldown_max', 'cost_explore_interval', 'expiring_soon', 'ttl'];
const DURATION_TIP = '格式应为 Go 时长：30m / 2h / 600s / 1h30m';
function durationBad(name) {
  const el = $('cfgForm').elements[name];
  if (!el) return false;
  const v = el.value.trim();
  return v !== '' && !DURATION_RE.test(v);
}
function markDurationFields() {
  for (const name of DURATION_FIELDS) {
    const el = $('cfgForm').elements[name];
    if (!el) continue;
    const bad = durationBad(name);
    el.classList.toggle('invalid', bad);
    el.title = bad ? DURATION_TIP : '';
  }
}
$('cfgForm').addEventListener('input', ev => {
  if (DURATION_FIELDS.includes(ev.target.name)) markDurationFields();
});
$('btnEye').onclick = () => {
  const el = $('cfgKey');
  const show = el.type === 'password';
  el.type = show ? 'text' : 'password';
  $('btnEye').textContent = show ? '隐藏' : '显示';
};
$('btnCfgReload').onclick = loadConfig;
$('cfgForm').onsubmit = async ev => {
  ev.preventDefault();
  // 时长字段脏值拦截：标红 + toast 点名，不发保存请求（后端同样会拒，这里前置）。
  markDurationFields();
  const firstBad = DURATION_FIELDS.find(durationBad);
  if (firstBad) {
    const el = $('cfgForm').elements[firstBad];
    el.focus();
    toast('「' + (el.closest('.fld')?.querySelector('.lb')?.textContent || firstBad) + '」' + DURATION_TIP, 'err');
    return;
  }
  const btn = $('btnCfgSave');
  btn.disabled = true; btn.textContent = '保存中…';
  try {
    const r = await api('config', { method: 'POST', body: JSON.stringify(collectConfig()) });
    const n = (r.restart_required || []).length;
    toast(n ? '配置已保存，其中 ' + n + ' 项需重启进程生效' : '配置已保存并立即生效', 'ok');
    // 密钥可能已改：本次会话沿用新值，避免下一次轮询被 401。
    const k = $('cfgKey').value.trim();
    if (k) lsSet(LS_KEY, k);
    loadConfig();
    loadOverview(true);
  } catch (e) { toast('保存失败：' + e.message, 'err'); }
  finally { btn.disabled = false; btn.textContent = '保存配置'; }
};

/* ── 添加账号 ─────────────────────────────────────────────────────── */
function openAdd() {
  showVeil('addVeil');
  // 重置到登录标签
  switchAddTab('login');
  $('addPick').hidden = false;
  $('addLoad').hidden = true; $('addReady').hidden = true;
  $('addDone').hidden = true; $('addErr').hidden = true;
  $('importDone').hidden = true; $('importErr').hidden = true;
  $('btnCopyUrl').hidden = true; $('btnOpenUrl').hidden = true;
  $('btnStartLogin').hidden = false; $('btnStartLogin').disabled = false;
  stopPoll();
}
function switchAddTab(tab) {
  document.querySelectorAll('#addTabs .tab').forEach(b => b.classList.toggle('on', b.dataset.tab === tab));
  $('addTabLogin').hidden = tab !== 'login';
  $('addTabImport').hidden = tab !== 'import';
}
document.querySelectorAll('#addTabs .tab').forEach(b => {
  b.onclick = () => switchAddTab(b.dataset.tab);
});
function startAddLogin() {
  const realm = (document.querySelector('input[name="addRealm"]:checked') || {}).value || 'cn';
  $('btnStartLogin').disabled = true;
  $('addLoad').hidden = false; $('addErr').hidden = true;
  api('login/start', { method: 'POST', body: JSON.stringify({ realm }) }).then(r => {
    loginState = r.state;
    $('addUrl').textContent = r.url;
    $('addPick').hidden = true; // 选域锁定（会话已按该域发起）
    $('addLoad').hidden = true; $('addReady').hidden = false;
    $('btnStartLogin').hidden = true;
    $('btnCopyUrl').hidden = false; $('btnOpenUrl').hidden = false;
    loginTimer = setInterval(pollLogin, 3000);
  }).catch(e => {
    $('addLoad').hidden = true;
    $('btnStartLogin').disabled = false;
    $('addErr').hidden = false;
    $('addErr').textContent = e.message;
  });
}
function stopPoll() { if (loginTimer) { clearInterval(loginTimer); loginTimer = null; } }
async function pollLogin() {
  if (!loginState) return;
  if (document.hidden) return; // 后台标签页跳过，省无效请求（主轮询同口径）
  try {
    const r = await api('login/poll?state=' + encodeURIComponent(loginState));
    if (r.done) {
      stopPoll();
      $('addReady').hidden = true;
      $('addDone').hidden = false;
      $('addDone').textContent = '已添加 ' + (r.nickname || r.uid) + (r.realm === 'global' ? '（国际版）' : '') + (r.credits >= 0 ? ' · 积分 ' + r.credits + (r.credits_total > 0 ? '/' + r.credits_total : '') : '') + '，账号已载入池中';
      loginCloseTimer = setTimeout(() => { loginCloseTimer = null; closeAdd(); loadOverview(true); }, 1600);
    }
  } catch (e) {
    stopPoll();
    $('addReady').hidden = true;
    $('addErr').hidden = false;
    $('addErr').textContent = e.message + '（关闭后重新添加）';
  }
}
function closeAdd() {
  stopPoll();
  stopBatchPoll();
  if (loginCloseTimer) { clearTimeout(loginCloseTimer); loginCloseTimer = null; } // 手动关闭清定时器：防旧定时器误关下一次打开的弹窗
  loginState = null;
  hideVeil('addVeil');
}

/* ── 一键更新（minisign 验签） ─────────────────────────────────────── */
let updateCheckedAt = 0;
// checkUpdateAvailable 静默检查新版本：24h 内只查一次（overview 每次刷新都调
// 这里，节流靠时间戳），有新版本时显示顶栏「更新」按钮。
function checkUpdateAvailable(curVer) {
  if (Date.now() - updateCheckedAt < 24 * 3600 * 1000) return;
  updateCheckedAt = Date.now();
  api('update/check').then(r => {
    const btn = $('btnUpdate');
    if (!btn) return;
    if (r.newer) {
      btn.hidden = false;
      btn.textContent = 'v' + r.latest + ' 可用';
      btn.classList.add('warn');
      btn.onclick = () => applyUpdate(r.tag);
    } else {
      btn.hidden = true;
    }
  }).catch(() => { /* 静默失败：不影响主面板 */ });
}
async function applyUpdate(tag) {
  if (!await askConfirm('更新到 ' + tag + ' 并自动重启？旧版本会备份为 .bak 可回滚。', { title: '一键更新', okText: '更新并重启' })) return;
  const btn = $('btnUpdate');
  btn.disabled = true; btn.textContent = '更新中…';
  try {
    const r = await api('update/apply', { method: 'POST' });
    if (r.updated) {
      toast('已替换为 ' + r.to + '，服务约 2 秒后自动重启', 'ok');
      // 重启后旧页面失效：提示用户稍后手动刷新。
      setTimeout(() => { btn.textContent = '重启中…'; }, 2500);
      setTimeout(() => location.reload(), 12000); // 12s 后自动刷新（新版本已起）
    } else {
      toast(r.message || '已是最新版本', 'ok');
      btn.disabled = false; btn.textContent = '更新';
    }
  } catch (e) {
    toast('更新失败：' + e.message, 'err');
    btn.disabled = false; btn.textContent = '更新';
  }
}

let batchId = null, batchTimer = null, batchDoneCount = 0;
function stopBatchPoll() { if (batchTimer) { clearInterval(batchTimer); batchTimer = null; } }
$('btnBatchStart').onclick = async () => {
  const realm = (document.querySelector('input[name="addRealm"]:checked') || {}).value || 'cn';
  const count = Math.max(1, Math.min(10, parseInt($('batchCount').value, 10) || 3));
  $('btnBatchStart').disabled = true;
  try {
    const r = await api('login/batch/start', { method: 'POST', body: JSON.stringify({ realm, count }) });
    batchId = r.batch;
    batchDoneCount = 0;
    renderBatchList((r.sessions || []).map(s => ({ state: s.state, url: s.url, status: 'pending', message: '等待扫码授权' })));
    if (r.errors && r.errors.length) toast('部分会话发起失败：' + r.errors.length + ' 个（详见列表）', 'err');
    stopBatchPoll();
    batchTimer = setInterval(pollBatch, 3000);
  } catch (e) {
    toast('批量发起失败：' + e.message, 'err');
  } finally {
    $('btnBatchStart').disabled = false;
  }
};
function renderBatchList(items) {
  const box = $('batchList');
  box.innerHTML = items.map((it, i) => {
    const cls = it.status === 'done' ? 'ok' : it.status === 'error' ? 'err' : '';
    const label = it.status === 'done' ? '✓ 已添加 ' + esc(it.nickname || it.uid || '')
      : it.status === 'error' ? '✗ ' + esc(it.message || '失败')
      : '<span class="dots">等待授权</span>';
    return '<div class="state ' + cls + '" style="display:flex;gap:8px;align-items:center;padding:4px 0" data-state="' + esc(it.state) + '">' +
      '<span>#' + (i + 1) + '</span>' +
      (it.url && it.status === 'pending'
        ? ' <a href="' + esc(it.url) + '" target="_blank" rel="noopener">授权链接</a>'
        : '') +
      '<span class="grow"></span><span>' + label + '</span></div>';
  }).join('');
}
async function pollBatch() {
  if (!batchId) return;
  if (document.hidden) return; // 与登录轮询同口径：后台标签页跳过
  try {
    const r = await api('login/batch/poll?batch=' + encodeURIComponent(batchId));
    markPoll(true);
    const items = (r.items || []).map(it => ({
      state: it.state,
      url: it.status === 'pending' ? ($('batchList').querySelector('[data-state="' + it.state + '"] a') || {}).href : '',
      status: it.status, uid: it.uid, nickname: it.nickname, message: it.message,
    }));
    renderBatchList(items);
    const done = items.filter(i => i.status === 'done').length;
    if (done > batchDoneCount) {
      batchDoneCount = done;
      loadOverview(true); // 有账号落盘即刷新概览（不清空本批量列表）
    }
    if (r.finished || (items.length && items.every(i => i.status !== 'pending'))) {
      stopBatchPoll();
      if (done > 0) toast('批量纳管完成：成功 ' + done + ' 个', 'ok');
    }
  } catch (e) { markPoll(false); }
}

$('btnCloseAdd').onclick = closeAdd;
registerVeilCloser('addVeil', closeAdd);
$('btnStartLogin').onclick = startAddLogin;
$('btnOpenUrl').onclick = () => open($('addUrl').textContent, '_blank', 'noopener');
$('btnCopyUrl').onclick = () => navigator.clipboard.writeText($('addUrl').textContent)
  .then(() => toast('链接已复制', 'ok'), () => toast('复制失败，请手动选择复制', 'err'));

/* ── 死号一键重登（复用「添加账号」的设备授权流）───────────────────── */
/* loginPoll 完成后 SaveAtomic 覆盖 auths/workbuddy-<uid>.json + Pool.Add(upsert)
   + Pool.Revive（全清禁用/冷却/计数），对死号重登同 uid 即「覆盖凭证 + 复活」。 */
let reloginUid = null, reloginState = null, reloginTimer = null, reloginCloseTimer = null;
function openRelogin(uid) {
  const acc = ((overviewData && overviewData.accounts) || []).find(s => s.uid === uid) || {};
  reloginUid = uid;
  $('reloginTarget').textContent = acc.nickname ? '· ' + acc.nickname : '';
  // 预选该账号现有域（global 账号默认 global），可手动改。
  const realm = acc.realm === 'global' ? 'global' : 'cn';
  document.querySelectorAll('input[name="reloginRealm"]').forEach(r => { r.checked = r.value === realm; });
  $('reloginLoad').hidden = true; $('reloginReady').hidden = true;
  $('reloginDone').hidden = true; $('reloginErr').hidden = true;
  $('btnStartRelogin').hidden = false; $('btnStartRelogin').disabled = false;
  $('btnCopyReloginUrl').hidden = true; $('btnOpenReloginUrl').hidden = true;
  stopReloginPoll();
  showVeil('reloginVeil');
}
function startRelogin() {
  if (!reloginUid) return;
  const realm = (document.querySelector('input[name="reloginRealm"]:checked') || {}).value || 'cn';
  $('btnStartRelogin').disabled = true;
  $('reloginLoad').hidden = false; $('reloginErr').hidden = true;
  api('login/start', { method: 'POST', body: JSON.stringify({ realm }) }).then(r => {
    reloginState = r.state;
    $('reloginUrl').textContent = r.url;
    $('reloginLoad').hidden = true; $('reloginReady').hidden = false;
    $('btnStartRelogin').hidden = true;
    $('btnCopyReloginUrl').hidden = false; $('btnOpenReloginUrl').hidden = false;
    reloginTimer = setInterval(pollRelogin, 3000);
  }).catch(e => {
    $('reloginLoad').hidden = true;
    $('btnStartRelogin').disabled = false;
    $('reloginErr').hidden = false;
    $('reloginErr').textContent = e.message;
  });
}
function stopReloginPoll() { if (reloginTimer) { clearInterval(reloginTimer); reloginTimer = null; } }
async function pollRelogin() {
  if (!reloginState) return;
  if (document.hidden) return; // 后台标签页跳过（与 pollLogin 同口径）
  try {
    const r = await api('login/poll?state=' + encodeURIComponent(reloginState));
    if (!r.done) return;
    stopReloginPoll();
    $('reloginReady').hidden = true;
    if (reloginUid && r.uid === reloginUid) {
      $('reloginDone').hidden = false;
      $('reloginDone').textContent = '重登成功：' + (r.nickname || r.uid) + ' 已覆盖新凭证并复活（账号已可用）';
      reloginCloseTimer = setTimeout(() => { reloginCloseTimer = null; closeRelogin(); loadOverview(true); }, 1600);
    } else {
      // 登成了另一个账号：凭证已作为新账号入池（后端 upsert + Revive），但目标死号仍待重登。
      $('reloginErr').hidden = false;
      $('reloginErr').textContent = '本次登录的是另一个账号「' + (r.nickname || r.uid) + '」，已作为新账号加入账号池；目标账号仍待重登，请重新发起并用目标账号授权。';
      $('btnStartRelogin').hidden = false; $('btnStartRelogin').disabled = false;
    }
  } catch (e) {
    // 后端 loginTTL 15 分钟过期返回 404：提示重新发起。
    stopReloginPoll();
    $('reloginReady').hidden = true;
    $('reloginErr').hidden = false;
    $('reloginErr').textContent = e.message + '（重新点「获取授权链接」再试）';
    $('btnStartRelogin').hidden = false; $('btnStartRelogin').disabled = false;
  }
}
function closeRelogin() {
  stopReloginPoll();
  reloginState = null; reloginUid = null;
  if (reloginCloseTimer) { clearTimeout(reloginCloseTimer); reloginCloseTimer = null; } // 同 closeAdd
  hideVeil('reloginVeil');
}
$('btnCloseRelogin').onclick = closeRelogin;
registerVeilCloser('reloginVeil', closeRelogin);
$('btnStartRelogin').onclick = startRelogin;
$('btnOpenReloginUrl').onclick = () => open($('reloginUrl').textContent, '_blank', 'noopener');
$('btnCopyReloginUrl').onclick = () => navigator.clipboard.writeText($('reloginUrl').textContent)
  .then(() => toast('链接已复制', 'ok'), () => toast('复制失败，请手动选择复制', 'err'));
$('importFile').onchange = async () => {
  const files = Array.from($('importFile').files);
  if (!files.length) return;
  $('importDone').hidden = true; $('importErr').hidden = true;
  const fd = new FormData();
  for (const f of files) fd.append('file', f);
  try {
    // 走 api() 统一封装：401 自动弹密钥框、错误归一（FormData 时 api() 不设 Content-Type）。
    const d = await api('import/cockpit', { method: 'POST', body: fd });
    $('importDone').hidden = false;
    $('importDone').textContent = '导入完成：成功 ' + d.imported + ' 个' + (d.skipped ? '，跳过 ' + d.skipped + ' 个' : '');
    if (d.errors && d.errors.length) {
      $('importErr').hidden = false;
      $('importErr').textContent = d.errors.slice(0, 3).join('；') + (d.errors.length > 3 ? '（等 ' + d.errors.length + ' 条，详见控制台）' : '');
      console.warn('import errors:', d.errors);
    }
    loadOverview(true);
  } catch (e) {
    $('importErr').hidden = false;
    $('importErr').textContent = '导入失败：' + e.message;
  }
  $('importFile').value = '';
};

/* ── 顶部动作 ─────────────────────────────────────────────────────── */
$('btnAdd').onclick = openAdd;
$('btnExport').onclick = openExport;

/* ── 导出账号（弹窗：单选 / 多选 / 全选）──────────────────────────── */
async function openExport() {
  showVeil('exportVeil');
  $('expErr').hidden = true;
  const listEl = $('expAccList');
  listEl.innerHTML = '<div class="exp-loading">正在获取账号列表…</div>';
  $('btnDoExport').disabled = true;
  let list;
  try {
    list = (await api('overview')).accounts || [];
  } catch (e) {
    listEl.innerHTML = '<div class="exp-loading">获取账号列表失败：' + esc(String(e.message || e)) + '（可关闭后重试）</div>';
    return;
  }
  if (!list.length) {
    listEl.innerHTML = '<div class="exp-loading">账号池是空的，没有可导出的账号</div>';
    expSync();
    return;
  }
  try {
    // 用 DOM API 逐元素创建 + 关键样式内联：不依赖全局 CSS 解析与 innerHTML
    // 字符串拼接（用户环境曾出现"行在 DOM 但整体不可见"的渲染错乱，内联样式
    // 优先级最高，任何全局规则/插件改写都无法覆盖）；账号文本走 textContent，
    // 无注入面。tag 为固定枚举字符串，是唯一的 innerHTML。
    const frag = document.createDocumentFragment();
    list.forEach(s => {
      const uid = String(s.uid || '');
      const short = uid.length > 16 ? uid.slice(0, 16) + '…' : uid;
      const name = String(s.nickname || '') || short || '（无昵称）';
      const cred = s.credits == null ? '' : ' · 积分 ' + s.credits + (s.credits_total > 0 ? '/' + s.credits_total : '');
      const tag = s.disabled ? '<span class="tag bad">已禁用</span>'
        : s.paused ? '<span class="tag warn">已暂停</span>'
        : (s.cool_remaining_sec || 0) > 0 ? '<span class="tag warn">冷却中</span>'
        : '<span class="tag ok">可用</span>';

      const row = document.createElement('label');
      row.className = 'exp-row';
      row.style.cssText = 'display:flex;align-items:center;gap:8px;min-height:14px;padding:7px 8px;border-radius:6px;cursor:pointer';

      const cb = document.createElement('input');
      cb.type = 'checkbox';
      cb.className = 'exp-check';
      cb.value = uid;
      cb.style.cssText = 'width:14px;height:14px;flex-shrink:0;accent-color:#3b66f5;cursor:pointer;margin:0';

      const nameEl = document.createElement('span');
      nameEl.className = 'exp-name';
      nameEl.style.cssText = 'font-size:var(--fs-base);color:var(--ink);overflow:hidden;text-overflow:ellipsis;white-space:nowrap;max-width:150px';
      nameEl.textContent = name;

      const meta = document.createElement('span');
      meta.className = 'exp-meta hint';
      meta.style.cssText = 'font-size:var(--fs-sm);overflow:hidden;text-overflow:ellipsis;white-space:nowrap;margin-left:auto';
      meta.textContent = short + cred;

      const tagEl = document.createElement('span');
      tagEl.style.cssText = 'flex-shrink:0';
      tagEl.innerHTML = tag;

      row.appendChild(cb);
      row.appendChild(nameEl);
      row.appendChild(meta);
      row.appendChild(tagEl);
      frag.appendChild(row);
    });
    listEl.innerHTML = '';
    listEl.appendChild(frag);
  } catch (e) {
    listEl.innerHTML = '<div class="exp-loading">账号列表渲染失败：' + esc(String(e.message || e)) + '</div>';
    return;
  }
  listEl.querySelectorAll('input[type=checkbox]').forEach(b => b.onchange = expSync);
  expSetAll(true);
  expSync();
  $('btnDoExport').disabled = false;
}

/* 行勾选状态 → 头部全选框 / 计数 / 标签 的联动 */
function expSync() {
  const boxes = [...$('expAccList').querySelectorAll('input[type=checkbox]')];
  const sel = boxes.filter(b => b.checked).length;
  $('expCount').textContent = '已选 ' + sel + ' / ' + boxes.length;
  const all = boxes.length > 0 && sel === boxes.length;
  $('expAll').checked = all;
  $('expAllLabel').textContent = all ? '全不选' : '全选';
}
function expSetAll(on) {
  $('expAccList').querySelectorAll('input[type=checkbox]').forEach(b => b.checked = on);
}
$('expAll').onchange = () => { expSetAll($('expAll').checked); expSync(); };
$('btnCloseExport').onclick = () => { hideVeil('exportVeil'); };
$('btnDoExport').onclick = async () => {
  const boxes = [...$('expAccList').querySelectorAll('input[type=checkbox]')];
  const sel = boxes.filter(b => b.checked).map(b => b.value);
  if (!sel.length) {
    $('expErr').hidden = false; $('expErr').textContent = '请至少勾选一个账号';
    return;
  }
  $('expErr').hidden = true;
  const b = $('btnDoExport');
  b.disabled = true; b.textContent = '导出中…';
  try {
    // 全选 = 不带 uids 全量导出；部分选中 = 按 uid 过滤（后端对未命中 uid 返回空数组）
    const qs = sel.length === boxes.length ? '' : '?uids=' + encodeURIComponent(sel.join(','));
    const data = await fetchExportJson(qs);
    downloadAccounts(data);
    hideVeil('exportVeil');
    toast('已导出 ' + data.length + ' 个账号（cockpit tools 兼容格式）', 'ok');
  } catch (e) {
    $('expErr').hidden = false; $('expErr').textContent = '导出失败：' + e.message;
  } finally { b.disabled = false; b.textContent = '导出选中'; }
};
async function fetchExportJson(qs) {
  const r = await api('export/cockpit' + qs, { raw: true });
  const d = await r.json();
  if (!Array.isArray(d)) throw new Error('响应不是账号数组');
  return d;
}
function downloadAccounts(data) {
  const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = 'workbuddy_accounts_' + new Date().toISOString().slice(0, 10).replaceAll('-', '') + '.json';
  document.body.appendChild(a); a.click(); a.remove();
  URL.revokeObjectURL(url);
};
/* ── 标签编辑（单账号） ───────────────────────────────────────────── */
let tagUid = '';
function openTagModal(uid) {
  tagUid = uid;
  const st = ((overviewData && overviewData.accounts) || []).find(s => s.uid === uid);
  const tags = ((overviewData && overviewData.tags) || {})[uid] || [];
  $('tagTarget').textContent = '账号：' + ((st && st.nickname) || '未命名') + '（uid ' + uid + '）';
  $('tagInput').value = tags.join(', ');
  $('tagErr').hidden = true;
  showVeil('tagVeil');
  setTimeout(() => $('tagInput').focus(), 60);
}
$('btnCloseTag').onclick = () => hideVeil('tagVeil');
$('btnTagSave').onclick = async () => {
  if (!tagUid) return;
  const tags = $('tagInput').value.split(/[,，]/).map(s => s.trim()).filter(Boolean);
  try {
    const r = await api('accounts/' + encodeURIComponent(tagUid) + '/tags', {
      method: 'POST', body: JSON.stringify({ tags })
    });
    toast(r.changed ? '标签已保存' : '标签未变化', 'ok');
    hideVeil('tagVeil');
    loadOverview(true);
  } catch (e) {
    $('tagErr').textContent = e.message;
    $('tagErr').hidden = false;
  }
};

/* ── 回收站 + 定时备份 ────────────────────────────────────────────── */
function openTrash() {
  showVeil('trashVeil');
  $('trashErr').hidden = true;
  loadTrash();
  loadBackups();
}
$('btnTrash').onclick = openTrash;
$('btnCloseTrash').onclick = () => hideVeil('trashVeil');

async function loadTrash() {
  const wrap = $('trashList');
  try {
    const d = await api('trash');
    const items = d.items || [];
    $('trashEmpty').hidden = items.length > 0;
    $('btnTrashPurgeAll').disabled = items.length === 0;
    wrap.innerHTML = items.map(it => {
      const days = it.purge_at ? Math.max(0, Math.ceil((it.purge_at * 1000 - Date.now()) / 86400000)) : null;
      return '<div class="exp-row" style="display:flex;align-items:center;gap:8px;padding:5px 0;border-bottom:1px solid var(--line-soft)">' +
        '<div style="min-width:0;flex:1">' +
          '<div style="font-size:var(--fs-base)">' + esc(it.nickname || '未命名') + ' <span class="hint">uid ' + esc(it.uid || '?') + '</span></div>' +
          '<div class="hint" style="font-size:var(--fs-xs)">' + esc(it.name) + ' · 删除于 ' + (it.deleted_at ? new Date(it.deleted_at * 1000).toLocaleString() : '?') +
          (days == null ? ' · 永久保留' : ' · ' + days + ' 天后自动清理') + '</div>' +
        '</div>' +
        '<button class="xs" data-ta="restore" data-name="' + esc(it.name) + '">恢复</button>' +
        '<button class="xs ghost danger" data-ta="purge" data-name="' + esc(it.name) + '">彻底删除</button>' +
      '</div>';
    }).join('');
  } catch (e) {
    wrap.innerHTML = '';
    $('trashEmpty').hidden = true;
    $('trashErr').textContent = e.message;
    $('trashErr').hidden = false;
  }
}

$('trashList').addEventListener('click', async ev => {
  const b = ev.target.closest('button[data-ta]');
  if (!b) return;
  const name = b.dataset.name, act = b.dataset.ta;
  if (act === 'purge' && !await askConfirm('彻底删除「' + name + '」？该操作不可恢复。',
    { title: '彻底删除账号', okText: '彻底删除' })) return;
  b.disabled = true;
  try {
    if (act === 'restore') {
      const r = await api('trash/' + encodeURIComponent(name) + '/restore', { method: 'POST' });
      toast('已恢复账号 ' + (r.uid || name) + '（已热加载进账号池）', 'ok');
      loadOverview(true);
    } else {
      await api('trash/' + encodeURIComponent(name) + '/purge', { method: 'POST' });
      toast('已彻底删除', 'ok');
    }
  } catch (e) {
    $('trashErr').textContent = e.message;
    $('trashErr').hidden = false;
  } finally {
    b.disabled = false;
    loadTrash();
  }
});

$('btnTrashPurgeAll').onclick = async () => {
  if (!await askConfirm('清空回收站将彻底删除全部已移除账号的凭证文件，不可恢复。',
    { title: '清空回收站', okText: '清空回收站' })) return;
  try {
    const r = await api('trash/purge_all', { method: 'POST' });
    toast('已清空回收站（删除 ' + r.removed + ' 个文件）', 'ok');
  } catch (e) { toast(e.message, 'err'); }
  loadTrash();
};

async function loadBackups() {
  const wrap = $('backupList');
  try {
    const d = await api('backup/list');
    const items = d.items || [];
    $('backupEmpty').hidden = items.length > 0;
    wrap.innerHTML = items.map(it =>
      '<div style="display:flex;align-items:center;gap:8px;padding:4px 0;border-bottom:1px solid var(--line-soft);font-size:var(--fs-sm)">' +
        '<span style="flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">' + esc(it.name) + '</span>' +
        '<span class="hint" style="white-space:nowrap">' + (it.size / 1024).toFixed(1) + ' KB · ' + new Date(it.mtime * 1000).toLocaleString() + '</span>' +
        '<button class="xs" data-ba="' + esc(it.name) + '">下载</button>' +
      '</div>').join('');
  } catch (e) {
    wrap.innerHTML = '';
    $('backupEmpty').hidden = true;
  }
}

$('btnBackupRun').onclick = async () => {
  const b = $('btnBackupRun');
  b.disabled = true;
  try {
    const r = await api('backup/run', { method: 'POST' });
    toast('备份完成：' + r.name, 'ok');
    loadBackups();
  } catch (e) { toast('备份失败：' + e.message, 'err'); }
  finally { b.disabled = false; }
};

$('backupList').addEventListener('click', async ev => {
  const b = ev.target.closest('button[data-ba]');
  if (!b) return;
  try {
    const r = await api('backup/' + encodeURIComponent(b.dataset.ba) + '/download', { raw: true });
    const blob = await r.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url; a.download = b.dataset.ba;
    document.body.appendChild(a); a.click(); a.remove();
    URL.revokeObjectURL(url);
  } catch (e) { toast('下载失败：' + e.message, 'err'); }
});

$('btnRefresh').onclick = async () => {
  const b = $('btnRefresh');
  b.disabled = true; b.textContent = '刷新中…';
  try {
    await api('balance_all', { method: 'POST' });
    await loadOverview(true);
    toast('余额已从上游刷新', 'ok');
  } catch (e) { toast('刷新失败：' + e.message, 'err'); await loadOverview(true); }
  finally { b.disabled = false; b.textContent = '刷新'; }
  if (view === 'logs') loadLogs();
};

/* busyBtn：批量按钮防双击包装——点击期间禁用并显示进行中文案，结束恢复。
   此前五个批量按钮无任何在途防护，双击即重复 POST（packages 还是逐账号实时
   查上游的昂贵调用）。 */
function busyBtn(btn, doing, fn) {
  if (btn.disabled) return;
  const orig = btn.textContent;
  btn.disabled = true;
  btn.textContent = doing;
  Promise.resolve()
    .then(fn)
    .then(msg => { if (msg) toast(msg, 'ok'); })
    .catch(e => toast(e.message, 'err'))
    .finally(() => { btn.disabled = false; btn.textContent = orig; });
}

/* ── 轮询 ─────────────────────────────────────────────────────────── */
function refreshVisible() {
  // 后台标签页直接跳过：隐藏态下 setInterval 仍会触发（浏览器只节流到 ≥1s，
  // 5s 周期基本不受影响），请求照发——后台挂着面板就会持续打 /api/overview。
  if (document.hidden) return;
  // 用 Promise.race 包装：loadXxx 内部 catch 吞错（quiet 轮询），但网络层 fetch
  // 失败会让函数 reject 吗？——不会（内部 catch）。改为探活式：直接打一个最轻
  // 请求判定连通性成本高；务实方案——loadOverview 成功路径里调 markPoll(true)
  // （见 loadOverview 的 overviewData 赋值处），这里只兜 logs/taskscenter 视图。
  if (view === 'accounts') loadOverview(true);
  else if (view === 'logs') loadLogs();
  else if (view === 'taskscenter') reattachQueueView();
}
/* 连续失败计数（离线指示）：后端不可达时轮询静默失败，界面仍显示上次的
   「服务正常」——加离线态与「上次成功 Ns 前」，网关挂掉一眼可见。 */
let pollFails = 0;
function markPoll(ok) {
  if (ok) { pollFails = 0; pollLastOKAt = Date.now(); return; }
  pollFails++;
  if (pollFails >= 2) {
    const ns = pollLastOKAt ? Math.round((Date.now() - pollLastOKAt) / 1000) : '?';
    $('navState').textContent = '连接断开（上次成功 ' + ns + ' 秒前）';
    const p = $('navPulse');
    if (p) p.className = 'pulse bad';
  }
}
function start() {
  loadOverview(true);
  if (refTimer) clearInterval(refTimer);
  refTimer = setInterval(refreshVisible, 5000);
  checkAuthGate();
}
async function checkAuthGate() {
  try { await api('overview'); }
  catch (e) { if (String(e.message).includes('密钥') || String(e.message).includes('api_key')) return; }
}
start();

/* ── 积分任务 ─────────────────────────────────────────────────────── */
let taskUID = null;

// 可自动完成的任务（与后端 autoActions 表一致）：判据为行为事件、可经网关复现。
// 其余任务需在官方客户端内交互，面板只展示指引（行 title 提示）。
// 注意：键含点号（Model_chat_GLM5.2）必须加引号，否则会被解析成属性访问 + 数字字面量。
const AUTO_TASKS = {
  'chat_5': '上报 5 条对话活跃事件（自动补足差额）',
  'first_buddy': '上报解锁 → 同意协议 → 领取第一只 Buddy',
  'Model_chat_GLM5.2': '接受任务 → glm-5.2 真实对话一次 → 对齐模型上报',
  'RichMeow_Chat': '桌面指纹事件链上报（已验证可点亮）',
  'Buddy_App': '上报「进入 Buddy 应用」事件链（已验证可点亮）',
  'Buddy_App_QQ': '上报「进入企鹅教师助手」事件链（已验证可点亮）',
  'automation_1': '上报「定时任务创建」事件（已验证可点亮）',
  'Library_read': '上报「读资料库介绍」事件（已验证可点亮）',
  'template_5': '上报「使用模板创建任务」事件组 ×5（三账号实测点亮）',
  'playbook_prompt': '上报「灵感案例做同款发送 Prompt」事件组（三账号实测点亮）',
  'create_canvas': '上报「设计创意画布创建」事件组（三账号实测点亮，+300 分）',
  'expert_5': '真实专家召唤+使用链 ×5（专家市场+真实 chat，三账号实测点亮）',
  'Expert_team_use_3': '真实专家团召唤+使用链 ×3（三账号实测点亮）',
  'Hp_Appearance': '设置主题 API + 皮肤生效事件（两账号实测点亮）',
  'black_cat': '夜猫子：23:00–08:00 窗口内 glm-5.2 对话补足（窗口外提示等 23 点排程）',
  'Expert_lighthouse': '真实轻量云专家召唤+使用链（真实对话 requestId，两账号实测点亮）',
  'skill_1': '真实对话 + skill_info 技能加载事件（实测点亮）',
  'school_season': '校园日（小程序口径）：accept → mini 对话+activityId 上报 → 领奖（+100c+5e）',
  'Sequential_Tasks_1': '小程序首对话（小程序口径）：accept → mini 对话上报 → 领奖（+100c+5e）',
  'Sequential_Tasks_2': '小程序选专家对话（小程序口径）：市场专家 id → accept → expert_actual_use 上报 → 领奖（+200c+5e）',
  'Sequential_Tasks_3': '小程序五次对话（小程序口径）：accept → mini 对话上报 ×5（自动补差额）→ 领奖（+300c+5e）',
  'Sequential_Tasks_4': '小程序定时任务（预留，每日零点解锁一环）：accept → 定时任务创建事件 → 领奖（判据待解锁验证）',
  'Sequential_Tasks_5': '小程序使用 GLM5.2（预留）：accept → 带模型字段的 mini 对话上报 → 领奖（判据待解锁验证）',
  'Sequential_Tasks_6': '小程序十次对话（预留）：accept → mini 对话上报 ×target（自动补差额）→ 领奖',
  'Sequential_Tasks_7': '体验灵感功能（预留，疑 PC 口径）：accept → 灵感事件组（PC+mp 双形态）→ 领奖（判据待解锁验证）'
};

function openTasks(uid) {
  taskUID = uid;
  $('taskWho').textContent = uid.slice(0, 16);
  showVeil('taskVeil');
  $('btnTaskReload').hidden = false;
  loadTasks();
}
function closeTasks() { hideVeil('taskVeil'); taskUID = null; }
$('btnCloseTask').onclick = closeTasks;
registerVeilCloser('taskVeil', closeTasks);
$('btnTaskReload').onclick = loadTasks;

// 全部接受：把该账号未接受的任务一次性报名（幂等，跳过已接受/已领取）。
$('btnTaskAcceptAll').onclick = async () => {
  if (!taskUID) return;
  const btn = $('btnTaskAcceptAll');
  btn.disabled = true; btn.textContent = '接受中…';
  try {
    const r = await api('accounts/' + encodeURIComponent(taskUID) + '/tasks/accept_all', { method: 'POST' });
    const n = r.accepted || 0;
    if (r.failed && r.failed.length) {
      toast(`已接受 ${n} 个，${r.failed.length} 个被上游拒绝（可重试）`, 'err');
    } else {
      toast(n ? `已接受 ${n} 个任务` : (r.message || '所有任务均已接受'), 'ok');
    }
  } catch (e) { toast(e.message, 'err'); }
  finally { btn.disabled = false; btn.textContent = '全部接受'; loadTasks(); }
};

// 一键完成全部可自动任务（耗时较长：含真实对话，逐项回读验证）。
$('btnTaskAutoAll').onclick = async () => {
  if (!taskUID) return;
  const btn = $('btnTaskAutoAll');
  if (!await askConfirm('将依次执行：补报对话事件、领取 Buddy、glm-5.2 对话、尝试上报。过程约 1-2 分钟（含真实对话）。',
    { title: '一键完成可自动任务', okText: '开始执行' })) return;
  btn.disabled = true; btn.textContent = '执行中…';
  try {
    const r = await api('accounts/' + encodeURIComponent(taskUID) + '/tasks/auto_all', { method: 'POST' });
    const okN = (r.results || []).filter(x => x.status === 'done').length;
    const skipN = (r.results || []).filter(x => x.status === 'skipped').length;
    const errN = (r.results || []).filter(x => x.status === 'error').length;
    toast(`执行完成：成功 ${okN} 项，跳过 ${skipN} 项${errN ? '，失败 ' + errN + ' 项' : ''}`, errN ? 'err' : 'ok');
    console.log('auto_all results:', r.results);
  } catch (e) { toast(e.message, 'err'); }
  finally { btn.disabled = false; btn.textContent = '一键完成可自动任务'; loadTasks(); }
};

async function loadTasks() {
  if (!taskUID) return;
  const st = $('taskState'), tb = $('taskTable');
  st.hidden = false;
  st.className = 'state';
  st.innerHTML = '<span class="dots">查询中</span>';
  tb.hidden = true;
  try {
    const d = await api('accounts/' + encodeURIComponent(taskUID) + '/tasks');
    const list = d.tasks || [];
    if (!list.length) {
      st.className = 'state';
      st.textContent = '该账号暂无任务';
      return;
    }
    // 有进度或可领取的排前面，已领取沉底——一眼看到"现在该做什么"。
    list.sort((a, b) => (a.claimed - b.claimed) || (b.claimable - a.claimable) || String(a.task_code).localeCompare(String(b.task_code)));
    $('taskBody').innerHTML = list.map(t => {
      // 进度：current 可能缺失（0 或被上游省略）——用 ?? 兜底，避免渲染成 "undefined / N"
      const cur = t.current ?? 0, tgt = t.target ?? 0;
      const prog = tgt ? cur + ' / ' + tgt : (tgt === 0 && cur > 0 ? String(cur) : '—');
      const parts = [];
      if (t.credit) parts.push('+' + t.credit + ' 分');
      if (t.energy) parts.push('+' + t.energy + ' 能');
      if (t.reward_buddy) parts.push('Buddy');
      const reward = parts.length ? parts.join(' ') : '—';
      const badge = t.claimed ? '<span class="tag ok">已领取</span>'
        : t.claimable ? '<span class="tag warn">可领取</span>'
        : t.locked ? '<span class="tag mute">未解锁</span>'
        : t.accept_status === 'accepted' ? '<span class="tag mute">进行中</span>'
        : '<span class="tag mute">未接受</span>';
      const acted = t.claimed || t.locked ? ''
        : t.claimable ? '<button class="xs primary" data-t="claim" data-c="' + esc(t.task_code) + '">领取</button>'
        : AUTO_TASKS[t.task_code] ? '<button class="xs primary" data-t="auto" data-c="' + esc(t.task_code) + '" title="' + esc(AUTO_TASKS[t.task_code]) + '">一键完成</button>'
        : t.accept_status === 'accepted' ? ''
        : '<button class="xs" data-t="accept" data-c="' + esc(t.task_code) + '">接受</button>';
      // 操作指引（description/task_desc）挂 title 提示：如何完成交给用户看
      const tip = [t.title, t.task_desc || t.description, t.jump_url ? '跳转：' + t.jump_url : ''].filter(Boolean).join('\n');
      return '<tr title="' + esc(tip) + '"><td class="mark" aria-hidden="true"><i></i></td>' +
        '<td class="who"><div class="nm">' + esc(t.title || t.task_code) + '</div><div class="id">' + esc(t.task_code) + (t.tag ? ' · ' + esc(t.tag) : '') + '</div></td>' +
        '<td class="num">' + esc(prog) + '</td>' +
        '<td class="num">' + esc(reward) + '</td>' +
        '<td>' + badge + '</td>' +
        '<td class="acts">' + acted + '</td></tr>';
    }).join('');
    st.hidden = true;
    tb.hidden = false;
  } catch (e) {
    st.className = 'state err';
    st.textContent = e.message;
  }
}

$('taskBody').addEventListener('click', async ev => {
  const b = ev.target.closest('button[data-t]');
  if (!b || !taskUID) return;
  const kind = b.dataset.t, code = b.dataset.c;
  b.disabled = true;
  try {
    if (kind === 'auto') {
      // 一键完成：后端执行动作 → 回读进度 → 汇报（耗时可到分钟级，含真实对话）
      b.textContent = '执行中…';
      const r = await api('accounts/' + encodeURIComponent(taskUID) + '/tasks/auto', {
        method: 'POST', body: JSON.stringify({ task_code: code })
      });
      if (r.skipped) {
        toast(r.message || '已跳过', 'ok');
      } else {
        const advanced = r.progress_before !== r.progress_after;
        let msg = r.message || '已执行';
        if (r.progress_after) msg += `（进度 ${r.progress_before} → ${r.progress_after}）`;
        if (r.claimed) msg += '，奖励已自动到账';
        else if (r.claimable) msg += r.claim_error ? '，可点「领取」重试' : '';
        else if (r.attempt && !advanced) msg += '；进度未动，该任务可能需要官方客户端';
        toast(msg, (r.claimed || advanced) ? 'ok' : 'err');
      }
      loadOverview(true);
    } else {
      const path = 'accounts/' + encodeURIComponent(taskUID) + '/tasks/' + (kind === 'claim' ? 'claim' : 'accept');
      const body = kind === 'claim' ? { task_code: code } : { task_codes: [code] };
      await api(path, { method: 'POST', body: JSON.stringify(body) });
      toast(kind === 'claim' ? '已领取奖励' : '已接受任务', 'ok');
      if (kind === 'claim') loadOverview(true);
    }
  } catch (e) { toast(e.message, 'err'); }
  finally { loadTasks(); }
});

/* ── 任务中心：开学季 + 全账号扫描/队列 ──────────────────────────── */
// 开学季任务单元：✓ 已领（绿）｜◐ x/y 进行中（琥珀）｜○ 未做（灰）
function staskHTML(t) {
  if (!t) return '<span class="stask todo"><span class="mark">·</span>—</span>';
  if (t.status === 'claimed') return '<span class="stask ok"><span class="mark">✓</span>已领</span>';
  if (t.status === 'completed') return '<span class="stask warn"><span class="mark">◆</span>可领</span>';
  if (t.status === 'in_progress') {
    const fr = t.target_count ? '<span class="fr">' + t.progress + '/' + t.target_count + '</span>' : '';
    return '<span class="stask warn"><span class="mark">◐</span>' + fr + '</span>';
  }
  return '<span class="stask todo"><span class="mark">○</span>未做</span>';
}
const LUCK_SVG = '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4"><path d="M3.2 5.2 5 1.8l3 2.4 3-2.4 1.8 3.4-1.4 2.6 1.4 2.6-3.4 2.2H6l-3.4-2.2 1.4-2.6z" opacity=".9"/><circle cx="8" cy="9" r="1.1" fill="currentColor" stroke="none"/></svg>';
const SCHOOL_TITLES = {
  share_invite: '分享活动 +100c', desktop_chat_1_time: '桌面端体验 +100c（单次）',
  chat_3_times: '和 AI 对话 3 次 +50c', expert_use: '召唤开学季专家 +50c',
  task_student_verify: '学生认证 +100c（需真实认证，不做）',
};

/* ── 精简 QR 编码器（券码二维码用）────────────────────────────────────
   规格子集：byte 模式、ECC L、版本 1-5（全部单纠错块，免块交织）、固定掩码 0。
   完整性：规范允许任选掩码（解码器按格式信息位自行去掩码），固定掩码不影响
   可扫描性；已用 python qrcode 库对多输入多版本做逐像素交叉验证（强制 byte
   模式 + mask 0，5/5 全部 diff=0）。面板 CSP 只允许 self，外链 QR 服务不可用。 */
// qr_gen.js —— 精简 QR 编码器（浏览器用 + node 可跑交叉验证）
// 规格子集：byte 模式、ECC L、版本 1-5（全部单纠错块，免块交织）、固定掩码 0。
// 完整性说明：规范允许编码器任选掩码（解码器按格式信息位自行去掩码），
// 固定掩码不影响可扫描性；券码为短文本，v1-5（26 字节起）绰绰有余。

// GF(256) 对数/指数表（本原多项式 0x11d）
const QR_EXP = new Array(512), QR_LOG = new Array(256);
(() => {
  let x = 1;
  for (let i = 0; i < 255; i++) { QR_EXP[i] = x; QR_LOG[x] = i; x <<= 1; if (x & 0x100) x ^= 0x11d; }
  for (let i = 255; i < 512; i++) QR_EXP[i] = QR_EXP[i - 255];
})();
const gmul = (a, b) => (a && b) ? QR_EXP[QR_LOG[a] + QR_LOG[b]] : 0;

// 各版本参数（下标 = 版本-1）：[数据码字数, 纠错码字数]，ECC L 单块
const QR_V = [[19, 7], [34, 10], [55, 15], [80, 20], [108, 26]];
// 对齐图案中心坐标（v2+；与定位图案重叠的位置在放置时跳过）
const QR_ALIGN = [[], [6, 18], [6, 22], [6, 26], [6, 30]];
const QR_MASK = (r, c) => (r + c) % 2 === 0; // 掩码模式 0

// 生成多项式（最高次系数在前，g[0] 恒为 1）
function qrGenPoly(deg) {
  let g = [1];
  for (let i = 0; i < deg; i++) {
    const a = QR_EXP[i], ng = new Array(g.length + 1).fill(0);
    ng[0] = g[0];
    for (let j = 1; j < g.length; j++) ng[j] = g[j] ^ gmul(a, g[j - 1]);
    ng[g.length] = gmul(a, g[g.length - 1]);
    g = ng;
  }
  return g;
}

// Reed-Solomon 求余（综合除法），返回 deg 个纠错码字
function rsRem(data, deg) {
  const g = qrGenPoly(deg);
  const res = data.concat(new Array(deg).fill(0));
  for (let i = 0; i < data.length; i++) {
    const f = res[i];
    if (f) for (let j = 0; j < g.length; j++) res[i + j] ^= gmul(g[j], f);
  }
  return res.slice(data.length);
}

// 文本 → 码字流（byte 模式：0100 + 8 位计数 + 数据 + 终止符 + 0xEC/0x11 填充）
function qrDataCodewords(text, dataCap) {
  const bytes = Array.from(new TextEncoder().encode(text));
  const bits = [];
  const push = (val, n) => { for (let i = n - 1; i >= 0; i--) bits.push((val >> i) & 1); };
  push(4, 4);            // byte 模式
  push(bytes.length, 8); // v1-9 计数 8 位
  for (const b of bytes) push(b, 8);
  const cap = dataCap * 8;
  push(0, Math.min(4, cap - bits.length));   // 终止符
  while (bits.length % 8) bits.push(0);
  const out = [];
  for (let i = 0; i < bits.length; i += 8) {
    let v = 0; for (const b of bits.slice(i, i + 8)) v = (v << 1) | b;
    out.push(v);
  }
  for (let p = 0; out.length < dataCap; p ^= 1) out.push(p ? 0x11 : 0xEC);
  return out;
}

// 主入口：text → 布尔矩阵（true=深色模块）
function qrMatrix(text) {
  const bytes = Array.from(new TextEncoder().encode(text));
  // 版本选择：需求 ≈ 2 码字头 + 文本长度，取首个放得下的版本
  let ver = 0;
  for (let v = 0; v < QR_V.length; v++) { if (bytes.length + 2 <= QR_V[v][0]) { ver = v + 1; break; } }
  if (!ver) throw new Error('QR: text too long (>' + QR_V[4][0] + ' bytes)');
  const [dataCap, ecCap] = QR_V[ver - 1];
  const n = 17 + 4 * ver;

  const M = Array.from({ length: n }, () => new Array(n).fill(false));
  const F = Array.from({ length: n }, () => new Array(n).fill(false)); // 功能模块占位

  const setF = (r, c, v) => { M[r][c] = v; F[r][c] = true; };
  // 定位图案 + 分隔带
  const finder = (r0, c0) => {
    for (let r = -1; r <= 7; r++) for (let c = -1; c <= 7; c++) {
      const rr = r0 + r, cc = c0 + c;
      if (rr < 0 || cc < 0 || rr >= n || cc >= n) continue;
      const dark = r >= 0 && r <= 6 && c >= 0 && c <= 6 && (r === 0 || r === 6 || c === 0 || c === 6 || (r >= 2 && r <= 4 && c >= 2 && c <= 4));
      setF(rr, cc, dark);
    }
  };
  finder(0, 0); finder(0, n - 7); finder(n - 7, 0);
  // 校正图形（仅贯穿两定位图案之间：8..n-9，不得覆盖定位图案本体）
  for (let r = 8; r <= n - 9; r++) setF(r, 6, r % 2 === 0);
  for (let c = 8; c <= n - 9; c++) setF(6, c, c % 2 === 0);
  // 对齐图案（v2+，跳过与定位重叠处）
  const align = QR_ALIGN[ver - 1] || [];
  for (const ar of align) for (const ac of align) {
    if (F[ar][ac]) continue;
    for (let r = -2; r <= 2; r++) for (let c = -2; c <= 2; c++)
      setF(ar + r, ac + c, Math.max(Math.abs(r), Math.abs(c)) !== 1);
  }
  // 暗模块 + 格式信息（ECC L=01，掩码 0）——BCH(15,5) + 0x5412 异或。
  // 位序遵循规范（与 python qrcode 逐位对齐验证）：bit i 从 LSB 起数，
  // 副本一走左上角 L 形、副本二走右下 L 形。
  let fmt = (1 << 3) | 0; // L<<3 | mask
  let rem = fmt << 10;
  for (let i = 14; i >= 10; i--) if ((rem >> i) & 1) rem ^= 0x537 << (i - 10);
  fmt = ((fmt << 10) | rem) ^ 0x5412; // 15 位
  const fb = i => (fmt >> i) & 1;
  // 副本一（左上）：位 0..5 → (i,8)；6 → (7,8)；7 → (8,8)
  for (let i = 0; i <= 5; i++) setF(i, 8, !!fb(i));
  setF(7, 8, !!fb(6)); setF(8, 8, !!fb(7));
  // 副本一续 + 副本二（右下）：位 8..14 → (n-15+i, 8)；位 0..7 → (8, n-1-i)；8 → (8,7)；9..14 → (8,14-i)
  for (let i = 8; i <= 14; i++) setF(n - 15 + i, 8, !!fb(i));
  for (let i = 0; i <= 7; i++) setF(8, n - 1 - i, !!fb(i));
  setF(8, 7, !!fb(8));
  for (let i = 9; i <= 14; i++) setF(8, 14 - i, !!fb(i));
  // 暗模块（恒为深色，位于副本一垂直段末端）
  setF(n - 8, 8, true);


  // 数据码字 + 纠错码字 → 位流
  const dcw = qrDataCodewords(text, dataCap);
  const cw = dcw.concat(rsRem(dcw, ecCap));
  const bits = [];
  for (const b of cw) for (let i = 7; i >= 0; i--) bits.push((b >> i) & 1);

  // 蛇形放置（成对列，从右向左，跳过第 6 列），写数据时直接异或掩码
  let bi = 0, up = true;
  for (let x = n - 1; x > 0; x -= 2) {
    if (x === 6) x--;
    for (let i = 0; i < n; i++) {
      const r = up ? n - 1 - i : i;
      for (const c of [x, x - 1]) {
        if (F[r][c]) continue;
        const bit = bi < bits.length ? bits[bi++] : 0;
        M[r][c] = bit ? !QR_MASK(r, c) : QR_MASK(r, c);
      }
    }
    up = !up;
  }
  return M;
}

// 矩阵 → SVG（quiet zone 4 模块）
function qrSVG(M, px) {
  const n = M.length, q = 4, total = n + q * 2;
  let s = '<svg viewBox="0 0 ' + total + ' ' + total + '" width="' + px + '" height="' + px + '" shape-rendering="crispEdges" role="img" style="background:#fff">';
  for (let r = 0; r < n; r++) for (let c = 0; c < n; c++)
    if (M[r][c]) s += '<rect x="' + (c + q) + '" y="' + (r + q) + '" width="1" height="1"/>';
  return s + '</svg>';
}

/* ── 开学季券码查询（弹窗，仿活动页 #/prizes?tab=vouchers）──────────── */
/* copyText：clipboard API 只在 secure context（https/localhost）可用，
   远程 http 面板会拿不到 navigator.clipboard → 降级 execCommand。 */
function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) return navigator.clipboard.writeText(text);
  return new Promise((resolve, reject) => {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.cssText = 'position:fixed;opacity:0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy') ? resolve() : reject(new Error('copy failed')); }
    catch (e) { reject(e); }
    finally { ta.remove(); }
  });
}

function vcCard(v) {
  const expired = v.valid_to && new Date(v.valid_to) < new Date();
  return '<div class="vc' + (expired ? ' expired' : '') + '">' +
    '<div class="hd"><span class="nm">' + esc(v.prize_name || v.sku_code || '券') + '</span>' +
    (expired ? '<span class="tag bad">已过期</span>' : '<span class="tag ok">可使用</span>') + '</div>' +
    '<div class="meta">' +
      (v.valid_to ? '有效期至 ' + esc(v.valid_to) : '长期有效') +
      (v.granted_at ? ' · ' + esc(v.granted_at.slice(0, 10)) + ' 抽中' : '') +
    '</div>' +
    '<div class="sep"></div>' +
    '<div class="ft"><span class="lab">券码</span><code>' + esc(v.code || '-') + '</code>' +
    '<span class="acts">' +
      (v.code ? '<button class="xs ghost" data-qr="' + esc(v.code) + '">二维码</button>' : '') +
      '<button class="xs ghost" data-copy="' + esc(v.code || '') + '">复制</button>' +
    '</span></div>' +
    '</div>';
}

async function loadSchoolVouchers() {
  const body = $('vcBody');
  showVeil('vcVeil');
  body.innerHTML = '<div class="state"><span class="dots">查询中</span></div>';
  $('vcNote').textContent = '';
  try {
    const d = await api('school/vouchers');
    const arr = d.accounts || [];
    const ok = arr.filter(a => !a.error);
    const total = ok.reduce((n, a) => n + (a.vouchers || []).length, 0);
    body.innerHTML = ok.filter(a => (a.vouchers || []).length).map(a =>
      '<div class="vc-acct"><span class="nm">' + esc(a.nickname || a.uid) + '</span>' +
      '<span>' + a.vouchers.length + ' 张</span></div>' +
      a.vouchers.map(vcCard).join('')
    ).join('') || '<div class="empty"><div class="big">🎟️</div>还没有抽到券</div>';
    $('vcNote').textContent = total ? total + ' 张券 · ' + ok.filter(a => !(a.vouchers || []).length).length + ' 个账号未抽中' : '';
    const errs = arr.filter(a => a.error);
    if (errs.length) {
      body.insertAdjacentHTML('beforeend', '<div class="note" style="color:var(--warn);margin-top:8px">查询失败：' +
        errs.map(a => esc(a.nickname || a.uid.slice(0, 8)) + '（' + esc(a.error) + '）').join('、') + '</div>');
    }
    body.querySelectorAll('button[data-copy]').forEach(b => b.onclick = async () => {
      try { await copyText(b.dataset.copy); toast('券码已复制', 'ok'); }
      catch (e) { toast('复制失败，请手动选择券码', 'err'); }
    });
    // 二维码：券码本体编码为 QR（到店出示扫描），点击切换显示/隐藏
    body.querySelectorAll('button[data-qr]').forEach(b => b.onclick = () => {
      const card = b.closest('.vc');
      const old = card.querySelector('.vc-qr');
      if (old) { old.remove(); return; }
      const box = document.createElement('div');
      box.className = 'vc-qr';
      try { box.innerHTML = qrSVG(qrMatrix(b.dataset.qr), 148); }
      catch (e) { box.innerHTML = '<span class="note">二维码生成失败：' + esc(e.message) + '</span>'; }
      card.appendChild(box);
    });
  } catch (e) {
    body.innerHTML = '<div class="state err">' + esc(e.message) + '</div>';
  }
}
$('btnSchoolVouchers').onclick = loadSchoolVouchers;
$('btnVcClose').onclick = () => hideVeil('vcVeil');
$('btnVcRefresh').onclick = loadSchoolVouchers;

/* 成长任务队列。lastQueueSeq 记录本页启动过的队列代次：执行结束后的残留 items
   （running=false 但 seq 停在旧值）不再回写视图——否则扫描结果 3 秒后被上一轮
   队列状态覆盖。 */
let queueTimer = null, lastQueueSeq = 0;
const GROWTH_TITLES = {}; // code → 展示名（扫描时从任务列表带出）
$('btnScanAll').onclick = async () => {
  const b = $('btnScanAll');
  // 停掉队列轮询：显式扫描 = 切到待办视图。否则在途队列的下一 tick 会把扫描
  // 结果冲掉重渲染回队列视图（服务端执行不受影响，只是不再实时回写本视图）。
  if (queueTimer) { clearInterval(queueTimer); queueTimer = null; }
  b.disabled = true; b.textContent = '扫描中…';
  try {
    const d = await api('tasks/scan_all', { method: 'POST' });
    renderQueue(groupItems(d), null, '没有待办任务 🎉', '全部账号的成长任务与开学季活动都已完成，明日再来。');
  } catch (e) { toast(e.message, 'err'); }
  finally { b.disabled = false; b.textContent = '扫描待办'; }
};
$('btnRunQueue').onclick = async () => {
  const conc = Number($('qcConc').value) || 1;
  if (!await askConfirm('扫描全部账号待办并排队执行（账号并发 ' + conc + '，账号内串行）。含真实对话的任务耗时较长。',
    { title: '执行全部待办', okText: '启动队列' })) return;
  const b = $('btnRunQueue');
  b.disabled = true; b.textContent = '启动中…';
  try {
    const r = await api('tasks/run_queue', { method: 'POST', body: JSON.stringify({ concurrency: conc }) });
    if (!r.started) { toast(r.message || '没有待办任务', 'ok'); return; }
    lastQueueSeq = r.seq || 0;
    toast('队列已启动：' + r.total + ' 项（并发 ' + conc + '）', 'ok');
    startQueuePolling();
  } catch (e) { toast(e.message, 'err'); }
  finally { b.disabled = false; b.textContent = '执行全部待办'; }
};
// 扫描结果 → 分组条目（无执行状态）
function groupItems(d) {
  const groups = [];
  for (const a of (d.accounts || [])) {
    const rows = [];
    for (const t of (a.growth || [])) {
      GROWTH_TITLES[t.task_code] = t.title || t.task_code;
      rows.push({ kind: 'growth', code: t.task_code, prog: t.target ? t.current + '/' + t.target : '—', status: 'scan' });
    }
    if (rows.length) groups.push({ uid: a.uid, nick: a.nickname, rows });
  }
  return groups;
}
const ST_WORDS = { done: '完成', running: '执行中', error: '失败', skipped: '跳过', pending: '排队', scan: '待执行' };
function qrowHTML(it) {
  const isSchool = it.kind === 'school';
  const title = isSchool ? '开学季闭环' : (GROWTH_TITLES[it.code] || it.code);
  const dotCls = it.status === 'scan' ? 'wait' : it.status === 'running' ? 'run' : it.status === 'error' ? 'err' : it.status === 'skipped' ? 'skip' : it.status === 'done' ? 'done' : 'wait';
  // 回落值包 esc：it.status 是后端字段，此前未映射值直接拼进 innerHTML。
  const stWord = it.status === 'scan' ? '待执行' : (ST_WORDS[it.status] || esc(it.status));
  return '<div class="qrow" title="' + esc(it.message || '') + '">' +
    '<span class="code">' + esc(it.code) + '</span>' +
    '<span class="name"><span class="t">' + esc(title) + '</span>' + (isSchool ? '<span class="tag mute">开学季</span>' : '') + '</span>' +
    '<span class="prog">' + esc(it.prog || '') + '</span>' +
    '<span class="st"><span class="qdot ' + dotCls + '"></span>' + stWord + '</span>' +
    '<span class="msg">' + esc(it.message || '') + '</span>' +
    '</div>';
}
function renderQueue(groups, progress, emptyTitle, emptyDesc) {
  const empty = $('tcEmpty'), list = $('qcList');
  if (!groups.length) {
    empty.style.display = '';
    if (emptyTitle) empty.querySelector('.t').textContent = emptyTitle;
    if (emptyDesc) empty.querySelector('.d').textContent = emptyDesc;
    list.innerHTML = '';
    $('qProg').hidden = true; $('qcSummary').textContent = '';
    return;
  }
  empty.style.display = 'none';
  empty.style.display = 'none';
  let total = 0;
  list.innerHTML = groups.map(g => {
    total += g.rows.length;
    return '<div class="qgroup"><header><span class="nm">' + esc(g.nick || g.uid.slice(0, 12)) + '</span><span class="cnt">' + g.rows.length + ' 项待办</span></header>' +
      g.rows.map(qrowHTML).join('') + '</div>';
  }).join('');
  $('qcSummary').textContent = total + ' 项';
  updateProgress(progress);
}
function updateProgress(q) {
  if (!q || !q.items) { $('qProg').hidden = true; return; }
  const total = q.items.length;
  const done = q.items.filter(it => it.status === 'done' || it.status === 'error' || it.status === 'skipped').length;
  $('qProg').hidden = false;
  $('qBarFill').style.width = (total ? Math.round(done / total * 100) : 0) + '%';
  $('qProgText').textContent = (q.running ? '执行中 ' : '已结束 ') + done + ' / ' + total;
}
// 队列状态 → 分组（执行时轮询）
function groupsFromQueue(items) {
  const by = new Map();
  for (const it of items) {
    if (!by.has(it.uid)) by.set(it.uid, { uid: it.uid, nick: it.nickname, rows: [] });
    by.get(it.uid).rows.push({
      kind: it.kind, code: it.code,
      prog: it.kind === 'school' ? '—' : '',
      status: it.status, message: it.message,
    });
  }
  return Array.from(by.values());
}
function startQueuePolling() {
  if (queueTimer) clearInterval(queueTimer);
  queueTimer = setInterval(async () => {
    let q;
    try { q = await api('tasks/queue'); markPoll(true); } catch (e) { markPoll(false); return; }
    if (!q.started) { clearInterval(queueTimer); queueTimer = null; renderQueue([]); return; }
    // 只渲染本页启动过的那轮队列（刷新页面后不再接管旧队列）。
    if (lastQueueSeq && q.seq !== lastQueueSeq) return;
    if (q.running) {
      renderQueue(groupsFromQueue(q.items || []), q);
      return;
    }
    // 结束：终态只渲染这一次，随即停表。此后残留的 items（running=false）不再
    // 回写视图——曾把用户刚点开的「扫描待办」结果在下一个 tick 冲掉。
    renderQueue(groupsFromQueue(q.items || []), q);
    clearInterval(queueTimer); queueTimer = null;
    toast('任务队列执行结束', 'ok');
  }, 3000);
}
// reattachQueueView 切回任务中心视图时恢复队列进度：仅当本页启动的队列仍在
// 执行才重新开轮询（残留态/别页队列不接管——视图不被旧结果冲掉）。
function reattachQueueView() {
  // 全程异步：go() 在顶层（app.js ~143 行）被调用时，本文件下方 let/const
  //（queueTimer/lastQueueSeq 等）尚未初始化——同步读取即 TDZ ReferenceError
  // 使整个脚本中断。await 之后才碰它们（旧 pollQueueOnce 正是靠开头的 await
  // 侥幸安全）。queueTimer 的"已在跑"判定也挪到 await 后，语义不变。
  (async () => {
    try {
      const q = await api('tasks/queue');
      // 队列视图里 loadOverview 不跑，连通性由这里回报（与 loadOverview 对齐）。
      markPoll(true);
      if (queueTimer) return; // 轮询已在跑（跨视图不中断）
      if (q.started && q.running && (!lastQueueSeq || q.seq === lastQueueSeq)) startQueuePolling();
    } catch (e) { markPoll(false); /* 静默 */ }
  })();
}

/* ── 用量 ─────────────────────────────────────────────────────────── */
/* 图表用原生 SVG 手绘：面板是 go:embed 单文件、无构建步骤，引入图表库
   就得带上打包器，得不偿失。这里只需要堆叠柱状图，二十行足够。 */

function usStat(v, k, cls) {
  return '<div class="stat ' + (cls || '') + '"><div class="v">' + esc(v) +
         '</div><div class="k">' + esc(k) + '</div></div>';
}

/* usKpi 用量页的指标卡。比账号池的 .stat 多两样：语义色轨（cls）与副标题（sub，
   放"占比 / 均速率"这类解释性数字）；bar 是卡片内的构成条 HTML，只有需要时才传。 */
function usKpi(v, k, cls, sub, bar) {
  return '<div class="kpi ' + (cls || '') + '">' +
    '<div class="k">' + esc(k) + '</div>' +
    '<div class="v">' + esc(v) + '</div>' +
    (bar || '') +
    (sub ? '<div class="s">' + esc(sub) + '</div>' : '') +
    '</div>';
}

/* usMixBar 输入/输出占比条。宽度按百分比而不是固定像素：表列宽随窗口变化，
   像素宽度在窄屏会溢出、宽屏又显得没信息。 */
function usMixBar(prompt, completion, total) {
  const t = Number(total || 0);
  if (!t) return '';
  const pp = Math.max(0, Math.min(100, Number(prompt || 0) / t * 100));
  const pc = Math.max(0, Math.min(100, Number(completion || 0) / t * 100));
  return '<span class="us-mix" title="输入 ' + pp.toFixed(1) + '% · 输出 ' + pc.toFixed(1) + '%">' +
    '<i class="p" style="width:' + pp.toFixed(2) + '%"></i>' +
    '<i class="c" style="width:' + pc.toFixed(2) + '%"></i>' +
    '</span>';
}

/* usPct 占比文案（0 值不显示 "0.0%"，直接 —，避免一行全是零）。 */
function usPct(part, total) {
  const t = Number(total || 0);
  if (!t) return '—';
  return (Number(part || 0) / t * 100).toFixed(1) + '%';
}

/* usRow 生成一行。mid 是插在「名称」之后、请求数之前的额外单元格（如「域」列）。
   withPerf 控制延迟/速率两列；列开关显式传入，避免调用方改动后与表头错列。 */
function usRow(name, sub, a, mid, withPerf) {
  return '<tr>' +
    '<td class="mark" aria-hidden="true"></td>' +
    '<td>' + esc(name) + (sub ? '<div class="note">' + esc(sub) + '</div>' : '') + '</td>' +
    (mid || '') +
    '<td class="num">' + fmtTok(a.requests) + '</td>' +
    '<td class="num">' + (a.errors ? '<span style="color:var(--warn)">' + fmtTok(a.errors) + '</span>' : '—') + '</td>' +
    '<td class="num">' + fmtTok(a.prompt_tokens) + '</td>' +
    '<td class="num">' + fmtTok(a.completion_tokens) + '</td>' +
    '<td class="num">' + fmtTok(a.total_tokens) +
      usMixBar(a.prompt_tokens, a.completion_tokens, a.total_tokens) + '</td>' +
    (withPerf
      ? '<td class="num">' + fmtMs(a.avg_latency_ms) + '</td>' +
        '<td class="num">' + fmtRate(a.avg_tokens_per_second) + '</td>'
      : '') +
    '</tr>';
}

/* ── 用量明细：三个维度共用一张表 + 页内切换 ──────────────────────────
   账号 / 模型 / 域三张表此前各自占一个 box，页面纵向拉得很长且表头结构几乎一样。
   现在合成一个 box：表头由维度定义生成，行渲染复用 usRow，切换零请求。 */
const US_DIMS = {
  account: { key: 'by_account', title: '账号', withRealm: true, withPerf: true, span: 10 },
  model: { key: 'by_model', title: '模型', withRealm: false, withPerf: false, span: 7 },
  realm: { key: 'by_realm', title: 'realm', withRealm: false, withPerf: false, span: 7 },
};

// usSortRows 按当前排序字段降序（默认合计 Token，最大者最相关）。
function usSortRows(rows, sort) {
  const out = rows.slice();
  const num = v => { const n = Number(v || 0); return Number.isFinite(n) ? n : 0; };
  const val = a => sort === 'requests' ? num(a.requests)
    : sort === 'errors' ? num(a.errors)
    : sort === 'latency' ? num(a.avg_latency_ms)
    : num(a.total_tokens);
  out.sort((a, b) => val(b) - val(a));
  return out;
}

function usDimHead(dim) {
  const m = US_DIMS[dim] || US_DIMS.account;
  return '<tr><th class="mark" aria-hidden="true"></th><th scope="col">' + esc(m.title) + '</th>' +
    (m.withRealm ? '<th scope="col">域</th>' : '') +
    '<th scope="col" class="num">请求</th><th scope="col" class="num">失败</th>' +
    '<th scope="col" class="num">输入</th><th scope="col" class="num">输出</th><th scope="col" class="num">合计</th>' +
    (m.withPerf ? '<th scope="col" class="num">均延迟</th><th scope="col" class="num">均速率</th>' : '') +
    '</tr>';
}

/* usTabsHtml 维度切换按钮（带条数徽标）。整段 innerHTML 重写而不是逐个改 class：
   容器的 click 监听是委托式的，换掉子节点不会丢事件，代码也更短。 */
function usTabsHtml(dims, active, counts) {
  return dims.map(([k, label]) => {
    const n = counts ? counts[k] : null;
    return '<button data-dim="' + k + '"' + (k === active ? ' class="on"' : '') + '>' +
      esc(label) + (n == null ? '' : '<span class="cnt">' + n + '</span>') + '</button>';
  }).join('');
}

const US_DIM_TABS = [['account', '按账号'], ['model', '按模型'], ['realm', '按域']];

function renderUsageDim() {
  const d = usageData || {};
  const m = US_DIMS[usDim] || US_DIMS.account;
  const rows = usSortRows(d[m.key] || [], usSort);
  $('usDimTabs').innerHTML = usTabsHtml(US_DIM_TABS, usDim, {
    account: (d.by_account || []).length,
    model: (d.by_model || []).length,
    realm: (d.by_realm || []).length,
  });
  $('usDimHead').innerHTML = usDimHead(usDim);
  $('usDimBody').innerHTML = rows.map(x =>
    usRow(usDim === 'account' ? String(x.key || '').slice(0, 8) : x.key,
      usDim === 'account' ? (x.extra || '') : '',
      x,
      usDim === 'account' ? '<td class="num">' + esc(x.realm || '') + '</td>' : '',
      m.withPerf)
  ).join('') || '<tr><td colspan="' + m.span + '" class="empty">暂无数据</td></tr>';
  $('usDimNote').textContent = rows.length + ' 行 · 请求数含失败尝试';
}

/* 积分扣除：按账号 / 按模型两个维度共用一张表（同上，两个 box 合成一个）。 */
function usCreditHead(dim) {
  return dim === 'model'
    ? '<tr><th class="mark" aria-hidden="true"></th><th scope="col">模型</th><th scope="col">积分倍率</th>' +
      '<th scope="col" class="num">请求</th><th scope="col" class="num">扣除积分</th>' +
      '<th scope="col" class="num">有效样本 Token</th><th scope="col" class="num">积分 / 1M Token</th><th scope="col" class="num">缓存命中率</th></tr>'
    : '<tr><th class="mark" aria-hidden="true"></th><th scope="col">账号</th>' +
      '<th scope="col" class="num">请求</th><th scope="col" class="num">扣除积分</th>' +
      '<th scope="col" class="num">有效样本 Token</th><th scope="col" class="num">积分 / 1M Token</th><th scope="col" class="num">缓存命中率</th></tr>';
}

/* 缓存命中率（issue #92）：颜色即健康度——≥90% 绿 / 80–90% 黄 / <80% 红，
   样本不足灰。title 带命中/未命中绝对量，供逐项核对。 */
function cacheRateCell(hit, miss) {
  const h = Number(hit || 0), m = Number(miss || 0), total = h + m;
  if (!total) return '<span class="muted">—</span>';
  const pct = h / total * 100;
  const color = pct >= 90 ? 'var(--ok)' : (pct >= 80 ? 'var(--warn)' : 'var(--bad)');
  const txt = trimFixed(pct.toFixed(1)) + '%';
  return '<span style="color:' + color + '" title="命中 ' + fmtTok(h) + ' / 未命中 ' + fmtTok(m) + ' tok">' + txt + '</span>';
}

function renderCreditDim() {
  const d = usageData || {};
  $('usCreditHead').innerHTML = usCreditHead(usCreditDim);
  const empty = '暂无积分扣除记录；升级前仅含 Token 的历史不会伪造积分。';
  if (usCreditDim === 'model') {
    const models = d.credit_by_model || [];
    $('usCreditBody').innerHTML = models.map(row =>
      '<tr>' +
        '<td class="mark" aria-hidden="true"></td>' +
        '<td>' + esc(row.key || '—') + '</td>' +
        '<td>' + esc(fmtModelRate(row.rate)) + '</td>' +
        '<td class="num">' + fmtTok(row.requests) + '</td>' +
        '<td class="num">' + fmtCredit(row.credits) + '</td>' +
        '<td class="num">' + fmtTok(row.credit_tokens) + '</td>' +
        '<td class="num">' + fmtCreditRatio(row.credits_per_1m_tokens, row.credit_samples, row.credit_tokens) + '</td>' +
        '<td class="num">' + cacheRateCell(row.cache_hit_tokens, row.cache_miss_tokens) + '</td>' +
      '</tr>'
    ).join('') || '<tr><td colspan="8" class="empty">' + empty + '</td></tr>';
  } else {
    const accounts = d.credit_by_account || [];
    $('usCreditBody').innerHTML = accounts.map(row => {
      const uid = String(row.key || '');
      const account = row.nickname || uid.slice(0, 8) || '—';
      return '<tr>' +
        '<td class="mark" aria-hidden="true"></td>' +
        '<td>' + esc(account) + '<div class="note">' + esc(row.realm || '') + ' · ' + esc(uid.slice(0, 8)) + '</div></td>' +
        '<td class="num">' + fmtTok(row.requests) + '</td>' +
        '<td class="num">' + fmtCredit(row.credits) + '</td>' +
        '<td class="num">' + fmtTok(row.credit_tokens) + '</td>' +
        '<td class="num">' + fmtCreditRatio(row.credits_per_1m_tokens, row.credit_samples, row.credit_tokens) + '</td>' +
        '<td class="num">' + cacheRateCell(row.cache_hit_tokens, row.cache_miss_tokens) + '</td>' +
        '</tr>';
    }).join('') || '<tr><td colspan="7" class="empty">' + empty + '</td></tr>';
  }
  $('usCreditTabs').innerHTML = usTabsHtml([['account', '按账号'], ['model', '按模型']], usCreditDim, {
    account: (d.credit_by_account || []).length,
    model: (d.credit_by_model || []).length,
  });
}

function renderUsage(d) {
  usageData = d || {};
  const t = usageData.totals || {};
  const total = Number(t.total_tokens || 0);
  const pt = Number(t.prompt_tokens || 0);
  const ct = Number(t.completion_tokens || 0);
  const reqs = Number(t.requests || 0);
  const errs = Number(t.errors || 0);
  const okRate = reqs ? (reqs - errs) / reqs * 100 : null;
  // 构成条要的是合法 CSS 宽度，usPct 在无样本时返回 "—"，不能直接拼进 style。
  const pctW = (part) => total ? Math.max(0, Math.min(100, Number(part || 0) / total * 100)).toFixed(2) + '%' : '0%';
  // 六张卡：主指标用强调色，completion 用成功色（与图表里的绿柱呼应），
  // 失败/延迟只在有值时上语义色——全绿全黄的仪表盘等于没有重点。
  $('usStats').innerHTML =
    usKpi(fmtTok(reqs), '请求数', 'c-accent',
      errs ? '其中失败 ' + errs + ' 次' : '全部成功') +
    usKpi(fmtTok(total), '总 token', 'c-accent',
      '输入 ' + usPct(pt, total) + ' · 输出 ' + usPct(ct, total),
      '<div class="kbar"><i style="width:' + pctW(pt) + ';background:var(--accent)"></i>' +
      '<i style="width:' + pctW(ct) + ';background:var(--ok)"></i></div>') +
    usKpi(fmtTok(pt), '输入 token', 'c-soft', '占比 ' + usPct(pt, total)) +
    usKpi(fmtTok(ct), '输出 token', 'c-ok', '占比 ' + usPct(ct, total)) +
    usKpi(String(errs), '失败尝试', errs ? 'c-warn' : 'c-mute',
      okRate == null ? '—' : (errs ? '成功率 ' + okRate.toFixed(1) + '%' : '成功率 100%')) +
    usKpi(fmtMs(t.avg_latency_ms), '平均延迟', 'c-soft',
      t.avg_tokens_per_second ? '吐字 ' + fmtRate(t.avg_tokens_per_second) : '无速率样本');

  // 卡片、明细表与时序图全部按所选窗口统计（切窗口数字随之变化）；
  // 「全部历史」含 90 天前折叠出的日桶。这里标注当前口径与数据起点。
  const winLabel = trangeLabel('usRange');
  // 服务端回显的实际区间优先（自定义区间下它就是权威口径）；滚动窗口没有回显，
  // 用控件自己的标签。
  const rangeEcho = usageData.window_from
    ? String(usageData.window_from).replace('T', ' ').slice(0, 16) +
      (usageData.window_to ? ' → ' + String(usageData.window_to).replace('T', ' ').slice(0, 16) : ' → 现在')
    : '';
  const note = (rangeEcho || winLabel ? (rangeEcho || winLabel) + ' · ' : '') +
    (usageData.buckets || 0) + ' 个分桶' +
    (usageData.since ? ' · 数据自 ' + usageData.since.replace('T', ' ') : '') +
    (usageData.file_bytes ? ' · 文件 ' + (usageData.file_bytes / 1024).toFixed(1) + ' KB' : '');
  $('usNote').textContent = note;
  $('usNote').title = note; // 窄屏单行截断时靠悬停看全

  // 积分扣除的四张卡片与说明。
  $('usCreditStats').innerHTML =
    usKpi(fmtCredit(t.credits), '扣除积分', 'c-accent', '按上游 usage.credit 累计') +
    usKpi(fmtTok(t.credit_tokens), '匹配 Token', 'c-mute', '与积分同时观测到的 Token') +
    usKpi(fmtCreditRatio(t.credits_per_1m_tokens, t.credit_samples, t.credit_tokens),
      '平均积分 / 1M Token', 'c-ok', '越低越划算') +
    usKpi(String(t.credit_samples || 0), '有效积分样本', 'c-mute', '缺字段的历史不参与折算') +
    usKpi(cacheRateText(t.cache_hit_tokens, t.cache_miss_tokens), '缓存命中率', 'c-mute',
      '上游前缀缓存命中 / (命中+未命中)；低命中意味着费用数倍放大');
  $('usCreditNote').textContent =
    (usageData.credit_by_account || []).length + ' 个账号 · ' +
    (usageData.credit_by_model || []).length + ' 个模型倍率分组 · 仅统计与积分同时观测到的 Token';

  renderUsageDim();
  renderCreditDim();
  renderUsageChart(usageData.series || []);
}

// 维度切换 / 排序控件。
if ($('usDimTabs')) $('usDimTabs').addEventListener('click', ev => {
  const b = ev.target.closest('button[data-dim]');
  if (!b) return;
  usDim = b.dataset.dim;
  renderUsageDim();
});
if ($('usCreditTabs')) $('usCreditTabs').addEventListener('click', ev => {
  const b = ev.target.closest('button[data-dim]');
  if (!b) return;
  usCreditDim = b.dataset.dim;
  renderCreditDim();
});
if ($('usSort')) $('usSort').onchange = () => {
  usSort = $('usSort').value;
  renderUsageDim();
};

/* renderUsageChart 画堆叠柱状图。
 *
 * x 轴是**真实时间轴**，不是按序号等距。这一点很重要：数据里存在 1 小时的
 * 间隔，也存在 6~8 小时的断档（没请求的时段不产生桶），等距排布会把 8 小时
 * 画得和 1 小时一样宽，让「什么时候用的」完全失真。
 *
 * 另外不再用 preserveAspectRatio="none"：那会把 viewBox 横向拉伸到容器宽度，
 * 柱子和文字都变形。改为固定比例、按容器宽度自适应高度。
 *
 * viewBox 取 1200×200（原 760×180）：SVG 以 width:100% 渲染，高宽比决定实际
 * 高度——旧比例在 1500px 宽的主区里会撑到 ~355px，只有一两根柱子时整块几乎是
 * 空白。宽 viewBox 把同宽度下的高度压到 ~250px，与下方表格的视觉重量相当。
 *
 * 时间轴用本地时间解析（后端返回的就是本地时区），day 点按当天 00:00 参与定位，
 * 与 hour 点在同一个连续轴上——日桶本来就是他那天所有小时的聚合。
 */

/* parsePointTime 把后端的 t 解析成毫秒时间戳。 */
function parsePointTime(p) {
  // hour: "2026-09-16T13"  day: "2026-09-16"
  const s = p.t.length === 13 ? p.t + ':00:00' : p.t + 'T00:00:00';
  const d = new Date(s);
  return isNaN(d.getTime()) ? null : d.getTime();
}

/* fmtTokDateLabel 时间点的 "M-DD" 短日期（月不补零、日补零）。日桶标签与
   小时桶的跨天消歧前缀共用这一口径。 */
function fmtTokDateLabel(p) {
  const d = new Date(p.t);
  return (d.getMonth() + 1) + '-' + String(d.getDate()).padStart(2, '0');
}

/* fmtTokTimeLabel 时间桶的短标签，与 x 轴刻度同一口径（日桶 MM-DD，小时桶 HH:00）。 */
function fmtTokTimeLabel(p) {
  const d = new Date(p.t);
  return p.scope === 'day'
    ? fmtTokDateLabel(p)
    : String(d.getHours()).padStart(2, '0') + ':00';
}

/* fmtTokTimeRange 柱状图 tooltip 里的「时间段」描述：说清这根柱子覆盖了哪一段，
   而不是像轴刻度那样只给一个点。小时桶 = "MM-DD HH:00–HH+1:00"（23 点收尾写
   24:00，避免回绕成次日 00:00 生歧义）；日桶 = "MM-DD 全天"。
   与 fmtTokTimeLabel 刻意分开：轴刻度求短，tooltip 求无歧义。 */
function fmtTokTimeRange(p) {
  const d = new Date(p.t);
  const md = (d.getMonth() + 1) + '-' + String(d.getDate()).padStart(2, '0');
  if (p.scope === 'day') return md + ' 全天';
  const pad = n => String(n).padStart(2, '0');
  const h = d.getHours();
  return md + ' ' + pad(h) + ':00–' + pad(h + 1) + ':00';
}

/* usXAxisLabels 用量图 x 轴刻度的选点与避让（纯函数，node vm 可测）。
 *
 * 输入 pts（{t, scope}，按 t 升序）、xOf（时间 → x 坐标）、layout（W/PL/PR/y/fs）；
 * 返回 [{x, y, anchor, text}]。三步：
 *   1. 候选：按真实时间均匀取 ≤6 个目标位、各吸附最近的实际柱子，按索引去重
 *      （target 取 t0/t1 时最近点必是首末点，所以首末候选必入选）；
 *   2. 消歧：候选里出现重复文本（跨天窗口里两天的 "22:00"）时，这几个点统一加
 *      "M-DD " 日期前缀——只给后者加，宽度估算就会和最终文本不一致；
 *   3. 防重叠：首点必放；中间候选按 x 升序贪心，与前一个已放标签的中心距小于
 *      两侧半宽和 + 呼吸空隙则跳过；末点必放，冲突时挤掉最后放的非首标签。
 *
 * 标签宽度按 mono 等宽估算（字符 ≈ 0.62 × fs，.tk 用 var(--fs-xs)=11px）：
 * 不依赖 DOM 测量，node 单测可直接断言间距。旧实现（≤1.20.0）直接输出吸附
 * 结果，数据断档两侧相邻柱子的标签会叠字、跨天同名小时分不清是哪天
 * （2026-11-10 实案：近 3 天窗口 7 个点，轴上出现两个挤在一起的 "22:00"）。
 */
function usXAxisLabels(pts, xOf, layout) {
  const { W, PL, PR, y, fs } = layout;
  const n = pts.length;
  const t0 = pts[0].t, t1 = pts[n - 1].t;
  const span = Math.max(1, t1 - t0);
  const TICKS = Math.min(6, n);

  // 1. 均匀目标吸附，索引去重
  const cand = new Map();
  for (let k = 0; k < TICKS; k++) {
    const target = t0 + span * (TICKS === 1 ? 0.5 : k / (TICKS - 1));
    let bi = 0, best = Infinity;
    for (let i = 0; i < n; i++) {
      const d = Math.abs(pts[i].t - target);
      if (d < best) { best = d; bi = i; }
    }
    if (!cand.has(bi)) cand.set(bi, true);
  }
  const idxs = [...cand.keys()].sort((a, b) => a - b);

  // 2. 文本消歧：重复文本统一带日期前缀
  const byText = {};
  for (const i of idxs) {
    const label = fmtTokTimeLabel(pts[i]);
    (byText[label] = byText[label] || []).push(i);
  }
  const text = {};
  for (const label in byText) {
    for (const i of byText[label]) {
      text[i] = byText[label].length > 1 ? fmtTokDateLabel(pts[i]) + ' ' + label : label;
    }
  }

  // 3. 防重叠放置。halfW 是半宽 + 两侧各 3 用户单位呼吸空隙。
  const halfW = i => text[i].length * fs * 0.62 / 2 + 3;
  const out = [];
  const place = i => {
    const cx = Math.max(PL, Math.min(W - PR, xOf(pts[i].t)));
    // 首尾标签靠边对齐，避免被裁掉
    const anchor = cx < PL + 14 ? 'start' : (cx > W - PR - 14 ? 'end' : 'middle');
    out.push({ x: cx, y, anchor, text: text[i], hw: halfW(i) });
  };
  place(idxs[0]);
  for (let j = 1; j < idxs.length - 1; j++) {
    const i = idxs[j], last = out[out.length - 1];
    if (xOf(pts[i].t) - last.x < halfW(i) + last.hw) continue;
    place(i);
  }
  const lastIdx = idxs[idxs.length - 1];
  if (lastIdx !== idxs[0]) {
    const last = out[out.length - 1];
    // 末点优先：与最后放的非首标签贴得太近时，挤掉它（首点永不被挤）
    if (out.length > 1 && xOf(pts[lastIdx].t) - last.x < halfW(lastIdx) + last.hw) out.pop();
    place(lastIdx);
  }
  return out;
}

/* usAvgLabelPlacement 均值线标签的落点选择（纯函数，node vm 可测）。
 *
 * 输入 avgText（标签文本）、lineY（均值线 y）、bars（柱体矩形数组）、
 * occupied（其他已放标注的矩形，如峰值标注）、PL/PR/W（绘图区几何）；
 * 返回 {x, ty, anchor}。
 *
 * 候选按「线上左 → 线上右 → 线下左 → 线下右」顺序取第一个与 bars/occupied
 * 都不相交的；全冲突时取最后一个兜底（有标签总比没有强）。标签矩形按基线
 * ty-11 ~ ty+3、宽度按 mono 等宽估算（字符 ≈ 0.62 × fs，.tk-avg 用
 * var(--fs-xs)=11px）——与 usXAxisLabels 的估算口径一致，不依赖 DOM。
 *
 * 背景：旧实现固定画左侧（x=PL+5），而首柱恰好从 PL 起画——首柱高度过均值
 * 线时柱子后绘制、直接盖住文字前缀（2026-11-11 实案："均值 55.22M" 被
 * 22:30 的 66M 首柱盖成 "值 55.22M"）。旧的"同行避让"分支只处理均值标签
 * vs 峰值标注，处理不了标签 vs 柱体。
 */
function usAvgLabelPlacement(avgText, lineY, bars, occupied, PL, PR, W) {
  const w = avgText.length * 11 * 0.62;
  const est = (x, anchor, dy) => {
    const ty = lineY + dy;
    const x0 = anchor === 'start' ? x : x - w;
    return { x, ty, anchor, x0, x1: x0 + w, y0: ty - 11, y1: ty + 3 };
  };
  const cands = [
    est(PL + 5, 'start', -4),
    est(W - PR - 5, 'end', -4),
    est(PL + 5, 'start', 16),
    est(W - PR - 5, 'end', 16),
  ];
  const hit = r =>
    bars.some(b => r.x0 < b.x1 && b.x0 < r.x1 && r.y0 < b.y1 && b.y0 < r.y1) ||
    occupied.some(o => r.x0 < o.x1 && o.x0 < r.x1 && r.y0 < o.y1 && o.y0 < r.y1);
  let last = cands[cands.length - 1];
  for (const c of cands) {
    if (!hit(c)) return { x: c.x, ty: c.ty, anchor: c.anchor };
    last = c;
  }
  return { x: last.x, ty: last.ty, anchor: last.anchor };
}

function renderUsageChart(series) {
  const host = $('usChart');

  // 丢掉时间解析不出来的点，而不是让 NaN 传染整张图。
  const pts = [];
  for (const p of series) {
    const t = parsePointTime(p);
    if (t === null) continue;
    const pt = Number(p.prompt_tokens || 0);
    const ct = Number(p.completion_tokens || 0);
    pts.push({ t, scope: p.scope, raw: p.t, pt, ct, tt: Number(p.total_tokens || 0) || (pt + ct),
               req: p.requests || 0 });
  }
  if (!pts.length) {
    host.innerHTML = '<div class="us-empty">暂无用量数据。发起一次对话后再刷新。</div>';
    $('usChartNote').textContent = '—';
    return;
  }

  const W = 1200, H = 200, PL = 58, PR = 14, PT = 18, PB = 30;
  const iw = W - PL - PR, ih = H - PT - PB;

  const t0 = pts[0].t;
  const t1 = pts[pts.length - 1].t;
  const span = Math.max(1, t1 - t0);

  const max = Math.max(1, ...pts.map(p => p.tt));
  const peak = pts.reduce((a, b) => (b.tt > a.tt ? b : a), pts[0]);
  const avg = pts.reduce((s, p) => s + p.tt, 0) / pts.length;
  $('usChartNote').textContent =
    pts.length + ' 个点 · 峰值 ' + fmtTok(peak.tt) + ' @ ' + fmtTokTimeLabel(peak) +
    ' · 均值 ' + fmtTok(avg);

  // 柱宽取「最小真实间隔」的 70%，并夹在合理区间内——窗口拉到 30 天时柱子会
  // 变细，但不会细到看不见。
  let minGap = Infinity;
  for (let i = 1; i < pts.length; i++) minGap = Math.min(minGap, pts[i].t - pts[i - 1].t);
  if (!isFinite(minGap) || minGap <= 0) minGap = span;
  const slot = iw * (minGap / span);
  const bw = Math.max(2, Math.min(30, slot * 0.7));

  // 首尾各让出半个柱宽：否则第一个点和最后一个点的柱子会各有一半跑到绘图区外
  // （末点柱子贴着卡片右边缘被切掉），刻度仍用同一个 xOf，标签与柱子始终对齐。
  const xOf = t => PL + bw / 2 + (t - t0) / span * Math.max(1, iw - bw);
  const yOf = v => PT + ih - ih * (v / max);
  const yBase = PT + ih;

  // 柱体矩形提前收集：均值标签的避让要用（首柱会盖住固定在左侧的标签，见
  // usAvgLabelPlacement 注释）；绘制段自行现算几何，不共用这份矩形。
  const barRects = [];
  for (const p of pts) {
    const hTot = ih * (p.tt / max);
    if (hTot > 0) barRects.push({
      x0: xOf(p.t) - bw / 2, x1: xOf(p.t) + bw / 2,
      y0: yBase - hTot, y1: yBase,
    });
  }

  let out = '<svg viewBox="0 0 ' + W + ' ' + H + '" role="img" ' +
            'preserveAspectRatio="xMidYMid meet">';

  // 柱体渐变：顶部实、底部略透，堆叠时两段仍能一眼分清（纯色块并排会糊成一片）。
  // 注意 stop-color 必须走 style 而不是 presentation 属性——Blink/WebKit 不解析
  // 属性里的 var()，写成 stop-color="var(--accent)" 会整条渐变失效（柱子全透明）。
  out += '<defs>' +
    '<linearGradient id="usGradP" x1="0" y1="0" x2="0" y2="1">' +
    '<stop offset="0" style="stop-color:var(--accent);stop-opacity:1"/>' +
    '<stop offset="1" style="stop-color:var(--accent);stop-opacity:.6"/></linearGradient>' +
    '<linearGradient id="usGradC" x1="0" y1="0" x2="0" y2="1">' +
    '<stop offset="0" style="stop-color:var(--ok);stop-opacity:1"/>' +
    '<stop offset="1" style="stop-color:var(--ok);stop-opacity:.6"/></linearGradient>' +
    '</defs>';

  // y 轴网格 + 刻度
  for (let i = 0; i <= 4; i++) {
    const y = PT + ih - (ih * i / 4);
    out += '<line class="gl" x1="' + PL + '" y1="' + y.toFixed(1) + '" x2="' + (W - PR) +
           '" y2="' + y.toFixed(1) + '"/>';
    out += '<text class="tk" x="' + (PL - 6) + '" y="' + (y + 3.5).toFixed(1) +
           '" text-anchor="end">' + fmtTok(max * i / 4) + '</text>';
  }

  // 峰值标注的几何提前算好：均值标签的避让要用，峰值段直接复用。
  // estW 按 mono 等宽估文本宽（.tk-avg/.tk-peak 都是 var(--fs-xs)=11px）。
  const peakPx = Math.max(PL, Math.min(W - PR, xOf(peak.t)));
  const peakPy = Math.max(10, yOf(peak.tt) - 5);
  const peakAnchor = xOf(peak.t) > W - PR - 90 ? 'end' : 'middle';
  const peakText = '峰值 ' + fmtTok(peak.tt);
  const estW = s => s.length * 11 * 0.62;
  const peakLeft = peakAnchor === 'end' ? peakPx - estW(peakText) : peakPx - estW(peakText) / 2;
  const peakRight = peakAnchor === 'end' ? peakPx : peakPx + estW(peakText) / 2;

  // 均值参考线：一眼看出"这根是不是异常高"，比只给刻度省心。
  // 标签落点交给 usAvgLabelPlacement：候选「线上左→线上右→线下左→线下右」
  // 按与柱体/峰值标注的矩形相交检测取第一个不冲突的——旧实现固定画左侧，
  // 会被从 PL 起画的高首柱盖住文字前缀（2026-11-11 实案），旧"同行避让"
  // 分支只处理峰值标注、处理不了柱体。
  if (avg > 0 && avg < max) {
    const y = yOf(avg);
    const avgText = '均值 ' + fmtTok(avg);
    const occ = [{ x0: peakLeft, x1: peakRight, y0: peakPy - 11, y1: peakPy + 3 }];
    const pos = usAvgLabelPlacement(avgText, y, barRects, occ, PL, PR, W);
    out += '<line class="avg" x1="' + PL + '" y1="' + y.toFixed(1) + '" x2="' + (W - PR) +
           '" y2="' + y.toFixed(1) + '"/>';
    out += '<text class="tk-avg" x="' + pos.x.toFixed(1) + '" y="' + pos.ty.toFixed(1) +
           '" text-anchor="' + pos.anchor + '">' + esc(avgText) + '</text>';
  }

  // 柱子：每个点用 <g> 包住「输入柱 + 输出柱 + <title>」。
  // 关键：<title> 只描述它的**父元素**。此前把它与 <rect> 平级挂在 <svg> 下，
  // 浏览器就把它当成整张图的说明且只取第一个——于是不管悬停哪根柱子，提示都
  // 显示第一个桶的数字（实测：14:00 的 24.29M 峰值柱上悬停显示 09:00 的 4.62M）。
  for (const p of pts) {
    const x = xOf(p.t) - bw / 2;
    const hTot = ih * (p.tt / max);
    const hP = p.tt ? hTot * (p.pt / p.tt) : 0;
    const hC = Math.max(p.tt && p.ct ? 1 : 0, hTot - hP);
    // 圆角只给堆叠顶端（贴轴的底边保持方角，柱子才像"立"在基线上）。
    // 类名用 usbar 而不是 bar：账号池的积分条是 .bar{height:3px}，而 SVG2 里
    // height 是 rect 的 CSS 几何属性，同名类会把每根柱子压成 3px 高（踩过）。
    out += '<g>';
    if (hP > 0) out += '<rect class="usbar" x="' + x.toFixed(2) + '" y="' + (yBase - hP).toFixed(2) +
      '" width="' + bw.toFixed(2) + '" height="' + hP.toFixed(2) +
      '" fill="url(#usGradP)"' + (hC > 0 ? '' : ' rx="1.5"') + '/>';
    if (hC > 0) out += '<rect class="usbar" x="' + x.toFixed(2) + '" y="' + (yBase - hP - hC).toFixed(2) +
      '" width="' + bw.toFixed(2) + '" height="' + hC.toFixed(2) +
      '" fill="url(#usGradC)" rx="1.5"/>';
    // tooltip 三段式：时间段 · token 量（输入 + 输出 = 合计）· 请求次数。
    // 旧文案 "prompt / completion" 是 API 术语，中文界面里靠猜；补「合计」是因为
    // 柱高就是合计，用户最直观看到的总量反而在提示里没直给（实测 11.00M/22.9k 那条）。
    out += '<title>' + esc(fmtTokTimeRange(p)) + ' · 输入 ' + fmtTok(p.pt) +
           ' + 输出 ' + fmtTok(p.ct) + ' = 合计 ' + fmtTok(p.tt) + ' · ' + p.req + ' 次</title>' +
           '</g>';
  }

  // 峰值标注：柱子够窄时文字压在柱顶，够宽时贴右侧避免和柱体重叠。
  // 几何在均值段之前算好（peakPx/peakPy/peakAnchor），那里要用它判避让。
  out += '<text class="tk-peak" x="' + peakPx.toFixed(1) +
         '" y="' + peakPy.toFixed(1) + '" text-anchor="' + peakAnchor + '">' +
         esc(peakText) + '</text>';

  // x 轴基线画在柱子之后，避免压在柱底
  out += '<line class="ax" x1="' + PL + '" y1="' + yBase + '" x2="' + (W - PR) +
         '" y2="' + yBase + '"/>';

  // x 轴刻度：按真实时间等距取 6 个目标位、吸附最近的实际柱子（标签永远落在
  // 有数据的点上，不会指到空档里）；防重叠与跨天文本消歧交给 usXAxisLabels——
  // 旧实现直接输出，断档两侧相邻柱子的标签会叠字，跨天的两个 "22:00" 分不清
  // 是哪天（2026-11-10 实案）。
  for (const tk of usXAxisLabels(pts, xOf, { W, PL, PR, y: PT + ih + 15, fs: 11 })) {
    out += '<text class="tk" x="' + tk.x.toFixed(1) + '" y="' + tk.y +
           '" text-anchor="' + tk.anchor + '">' + esc(tk.text) + '</text>';
  }

  // 跨天时补一条日期分隔线，让「日界」在长窗口里可见
  let prevDay = null;
  for (const p of pts) {
    const d = new Date(p.t).getDate();
    if (prevDay !== null && d !== prevDay) {
      const x = xOf(p.t).toFixed(1);
      out += '<line class="gl" x1="' + x + '" y1="' + PT + '" x2="' + x + '" y2="' +
             (PT + ih) + '" style="opacity:.45"/>';
    }
    prevDay = d;
  }

  out += '</svg>';
  host.innerHTML = out;
}

function fmtTokTip(v) { return fmtTok(v); }

let usageRateWarmAt = 0;
async function warmUsageModelRates() {
  if (Date.now() - usageRateWarmAt < 10 * 60 * 1000) return;
  try {
    await api('models');
  } catch (e) {
    // 倍率回填是可选增强；失败不阻塞用量统计，10 分钟后再试。
  }
  usageRateWarmAt = Date.now();
}

async function loadUsage() {
  const q = trangeQuery('usRange', true);
  try {
    await warmUsageModelRates();
    const d = await api('usage?' + q.toString());
    renderUsage(d);
  } catch (e) {
    // 失败时三块都要清干净：只改图表会留下上一次窗口的数字，看起来像"刷新成功"。
    usageData = null;
    $('usChart').innerHTML = '<div class="us-empty">读取用量失败：' + esc(e.message) + '</div>';
    $('usChartNote').textContent = '—';
    $('usStats').innerHTML = '';
    $('usCreditStats').innerHTML = '';
    $('usNote').textContent = '—';
    $('usCreditNote').textContent = '—';
    $('usDimNote').textContent = '—';
    $('usDimHead').innerHTML = '';
    $('usCreditHead').innerHTML = '';
    $('usDimTabs').innerHTML = usTabsHtml(US_DIM_TABS, usDim, null);
    $('usCreditTabs').innerHTML = usTabsHtml([['account', '按账号'], ['model', '按模型']], usCreditDim, null);
    $('usDimBody').innerHTML = '<tr><td colspan="10" class="empty">读取用量失败</td></tr>';
    $('usCreditBody').innerHTML = '<tr><td colspan="7" class="empty">读取用量失败</td></tr>';
  }
}

if ($('btnUsage')) $('btnUsage').onclick = loadUsage;
// 时间范围控件绑定：任何改动（预设切换 / 自定义起止）都重新拉一次用量。
if ($('usRange')) trangeBind('usRange', loadUsage);

/* ── 积分构成 ─────────────────────────────────────────────────────── */
/* 一个账号的余额是若干积分包之和。包按来源命名（「国内运营裂变包」「拉新权益包」
   「个人体验版」…），面额从 6 到 1500 不等，且**按次发放**。所以两个任务完成度
   完全一致的账号，余额可能差上千——差别只在包里。这里把逐包明细摊开，并给每个
   包名一个稳定配色，跨账号对比时同色即同类。 */

const PK_COLORS = ['#4f8cff', '#25b08b', '#e8a33d', '#c96bd6', '#e2607a',
                   '#5aa9e6', '#8fbf3f', '#b58b5a', '#7d8fa8', '#d4785c'];
const PK_ACCOUNT_COLORS = ['#4f8cff', '#25b08b', '#e8a33d', '#c96bd6',
                           '#e2607a', '#20a4a4', '#8fbf3f', '#d4785c',
                           '#7c83db', '#c48a2f', '#b45f8c', '#5aa9e6'];

function pkColor(i) { return PK_COLORS[i % PK_COLORS.length]; }

// pkAccountColorMap 按 UID 稳定分配颜色：排序后分配，账号刷新/重排不会换色。
function pkAccountColorMap(list) {
  const uids = (list || [])
    .filter(a => a && !a.error && a.uid)
    .map(a => String(a.uid))
    .sort();
  const colors = new Map();
  uids.forEach((uid, i) => colors.set(uid, PK_ACCOUNT_COLORS[i % PK_ACCOUNT_COLORS.length]));
  return colors;
}

/* pkBySource 把包按名称归并，得到「来源 → 面额/余额/个数」。这是对比的关键视图：
   两个号的差异一定体现在某几个来源的面额上。 */
function pkBySource(packs) {
  const m = new Map();
  for (const p of packs) {
    // 分组键用 code + name，而不是只 name：上游给「首登赠送」和普通活动包用了
    // **同一个 PackageName 和同一个 PackageCode**，只按 name 会把两类混成一类，
    // 那正是当初「两个号为何差 1500」看不出来的原因。这里至少把 code 带进键里，
    // 并在卡片上显示最早的发放时间。
    const k = (p.package_code || '') + '|' + (p.name || '(未命名)');
    const e = m.get(k) || {
      key: k, name: p.name || '(未命名)', code: p.package_code || '',
      n: 0, remain: 0, size: 0, used: 0, minEnd: '', minCreated: '',
    };
    e.n += 1;
    e.remain += Number(p.remain || 0);
    e.size += Number(p.size || 0);
    e.used += Number(p.used || 0);
    const t = (p.end_time || '').slice(0, 10);
    if (t && (!e.minEnd || t < e.minEnd)) e.minEnd = t;
    const c = (p.created_at || '').slice(0, 10);
    if (c && (!e.minCreated || c < e.minCreated)) e.minCreated = c;
    m.set(k, e);
  }
  return [...m.values()].sort((a, b) => b.size - a.size);
}

const PK_DEFAULT_DETAIL_LIMIT = 5;

function pkDetailLimitValue(raw) {
  const n = Number(raw);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : PK_DEFAULT_DETAIL_LIMIT;
}

function pkDetailLimit(cfg) {
  return pkDetailLimitValue(cfg && cfg.panel && cfg.panel.package_detail_limit);
}

const PK_DAY_MS = 24 * 3600 * 1000;

function pkExpiryMs(p) {
  const raw = Number(p && p.expires_at);
  if (Number.isFinite(raw) && raw > 0) return raw;
  const text = String((p && p.end_time) || '').trim();
  if (!text) return null;
  let iso = text.includes('T') ? text : text.replace(' ', 'T');
  if (!/(?:Z|[+-]\d\d:\d\d)$/.test(iso)) iso += '+08:00';
  const parsed = Date.parse(iso);
  return Number.isFinite(parsed) ? parsed : null;
}

// pkDetailCompare 只服务单账号逐包明细：正余额包先按到期时间挑选默认展示项，
// 其余正余额包与已用完包分别折叠；同一到期时间按面额降序。主键跟随视图排序
// 模式（pkSortMode，声明在本区块末尾的绑定块）：end_asc 到期升序、size_desc
// 面额降序（同面额按到期升序）。typeof 守卫：前端 harness 的区域切片求值里
// 没有该全局，回落 end_asc（= 上游原有语义，切片测试的期望序不受影响）。
function pkDetailCompare(a, b) {
  const sizeOf = p => {
    const n = Number(p && p.size);
    return Number.isFinite(n) ? n : 0;
  };
  const mode = (typeof pkSortMode === 'string' && pkSortMode) || 'end_asc';
  if (mode === 'size_desc') {
    const d = sizeOf(b) - sizeOf(a);
    if (d !== 0) return d;
  }
  const ea = pkExpiryMs(a), eb = pkExpiryMs(b);
  if (ea == null && eb != null) return 1;
  if (ea != null && eb == null) return -1;
  if (ea != null && eb != null && ea !== eb) return ea - eb;
  return sizeOf(b) - sizeOf(a);
}

function pkDetailGroups(packs, limit) {
  const active = [], used = [];
  let usedSize = 0, restSize = 0, restRemain = 0;
  for (const p of packs || []) {
    const remain = Number(p && p.remain);
    if (remain > 0) {
      active.push(p);
      continue;
    }
    used.push(p);
    const size = Number(p && p.size);
    if (Number.isFinite(size)) usedSize += size;
  }
  active.sort(pkDetailCompare);
  used.sort(pkDetailCompare);
  const visible = active.slice(0, pkDetailLimitValue(limit));
  const rest = active.slice(visible.length);
  for (const p of rest) {
    const size = Number(p && p.size);
    if (Number.isFinite(size)) restSize += size;
    const remain = Number(p && p.remain);
    if (Number.isFinite(remain)) restRemain += remain;
  }
  return { visible, rest, used, restSize, restRemain, usedSize };
}

function pkCreditOpacity(days) {
  if (days == null || !Number.isFinite(Number(days))) return 1;
  return 0.25 + 0.75 * Math.max(0, Math.min(29, Number(days) - 1)) / 29;
}

function pkExpiryText(expiresAt) {
  if (!expiresAt) return '无到期时间';
  const diff = expiresAt - Date.now();
  if (diff <= 0) return '已到期';
  const minutes = Math.max(1, Math.ceil(diff / 60000));
  if (minutes < 60) return '剩余 ' + minutes + ' 分钟';
  const hours = Math.ceil(diff / 3600000);
  if (hours < 24) return '剩余 ' + hours + ' 小时';
  return '剩余 ' + Math.ceil(diff / PK_DAY_MS) + ' 天';
}

function pkExpiryDateTime(expiresAt) {
  if (!expiresAt) return '—';
  return new Date(expiresAt).toLocaleString('zh-CN', {
    timeZone: 'Asia/Shanghai', hour12: false,
    year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit',
  });
}

function pkAccountSegments(a, now) {
  let balance = Math.max(0, Number(a.remain || 0));
  const out = [];
  for (const p of a.packages || []) {
    const remain = Number(p.remain || 0);
    if (!Number.isFinite(remain) || remain <= 0 || balance <= 0) continue;
    const amount = Math.min(balance, remain);
    const expiresAt = pkExpiryMs(p);
    out.push({
      amount,
      expiresAt,
      days: expiresAt == null ? null : Math.max(0, Math.ceil((expiresAt - now) / PK_DAY_MS)),
      source: p.name || '积分',
      uid: String(a.uid || ''),
      accountName: a.nickname || String(a.uid || '').slice(0, 8) || '未命名账号',
    });
    balance -= amount;
  }
  return out.sort((x, y) => {
    if (x.expiresAt == null && y.expiresAt != null) return 1;
    if (x.expiresAt != null && y.expiresAt == null) return -1;
    return (x.expiresAt || 0) - (y.expiresAt || 0);
  });
}

// summarizeCreditDays 对齐 WorkDaddy：按精确剩余天数逐行聚合，无有效到期时间的余额
// 不进入图表，也不猜测到期日。账号内先按总余额约束逐包金额，避免上游重复记录膨胀。
function summarizeCreditDays(list, now) {
  const buckets = new Map();
  let unavailable = 0;
  for (const a of list || []) {
    if (a.error || !Number.isFinite(Number(a.remain))) {
      unavailable++;
      continue;
    }
    for (const segment of pkAccountSegments(a, now)) {
      if (segment.days == null) continue;
      let row = buckets.get(segment.days);
      if (!row) {
        row = { days: segment.days, credits: 0, segments: [] };
        buckets.set(segment.days, row);
      }
      row.credits += segment.amount;
      row.segments.push(segment);
    }
  }
  const rows = [...buckets.values()].sort((a, b) => a.days - b.days);
  for (const row of rows) {
    row.segments.sort((a, b) =>
      (a.expiresAt || Infinity) - (b.expiresAt || Infinity) ||
      a.accountName.localeCompare(b.accountName) ||
      a.source.localeCompare(b.source));
  }
  return { rows, accountCount: (list || []).length, unavailable };
}

// summarizeExpiryKpi 汇总积分到期 KPI：7/14/30 天与总量；并按账号聚合列出
// 「7 天内到期积分」最多的 TOP3 账号（即高危账号——再不花就浪费了）。
// 返回字段均为纯数字，调用方负责格式化与染色。空列表/全失败时返回全零。
function summarizeExpiryKpi(list, now) {
  const summary = summarizeCreditDays(list, now);
  let sum7 = 0, sum14 = 0, sum30 = 0, total = 0;
  const riskByAccount = new Map(); // uid → { name, credits }
  for (const row of summary.rows) {
    total += row.credits;
    if (row.days <= 7) sum7 += row.credits;
    if (row.days <= 14) sum14 += row.credits;
    if (row.days <= 30) sum30 += row.credits;
    if (row.days <= 7) {
      for (const seg of row.segments) {
        const key = String(seg.uid || '');
        let ent = riskByAccount.get(key);
        if (!ent) { ent = { uid: key, name: seg.accountName, credits: 0 }; riskByAccount.set(key, ent); }
        ent.credits += seg.amount;
      }
    }
  }
  const topRisk = [...riskByAccount.values()]
    .sort((a, b) => b.credits - a.credits)
    .slice(0, 3);
  return { sum7, sum14, sum30, total, topRisk,
    accountCount: summary.accountCount, unavailable: summary.unavailable };
}

/* ── 积分到期分布：自定义 tooltip 与图例过滤 ────────────────────────── */
/* pkFilterUids: null = 全部显示；Set<uid> = 只显示集合内账号（solo/多选）。
   过滤只切换 segment 的 display，不重渲染——滚动位置与 hover 状态都保留。 */
let pkFilterUids = null;
let pkTipTimer = 0;

/* 行排序与 ≤7 天视图（PR-3）。排序偏好进 localStorage（与 pkSort 同模式），
   ≤7 天开关只影响本次会话——它对应「今天要不要处理」，不构成持久偏好。
   pkExpSort 惰性初始化（pkExpirySortPref）：顶层直接调 lsGet 会让
   TestAppJSDetailGroups / TestAppJSExpirySummary 的 vm 切片抛 ReferenceError。 */
const LS_PK_EXP_SORT = 'pkExpirySort';
let pkExpSort = null;   // 'days' 天数升序 | 'credits' 金额降序
let pkExpWeek = false;

function pkExpirySortPref() {
  if (pkExpSort == null) pkExpSort = lsGet(LS_PK_EXP_SORT) || 'days';
  return pkExpSort;
}

// bindPkExpiryEvents 一次性把事件委托绑到 #pkExpiry 上（dataset 幂等标记）。
// tooltip 用 mouseover/out 委托（621 个 segment 逐个 addEventListener 不可取）；
// Escape 绑在 document 上，过滤态存在时恢复全部。
function bindPkExpiryEvents() {
  const root = $('pkExpiry');
  if (!root || root.dataset.pkBound) return;
  root.dataset.pkBound = '1';
  root.addEventListener('mouseover', e => {
    const seg = e.target.closest('.pk-expiry-seg');
    if (seg) pkTipShow(seg);
  });
  root.addEventListener('mouseout', e => {
    if (e.target.closest('.pk-expiry-seg')) pkTipHide();
  });
  const toggle = (uid, shift) => {
    pkFilterUids = pkToggleFilter(pkFilterUids, uid, shift);
    applyPkFilter();
  };
  root.addEventListener('click', e => {
    const item = e.target.closest('.pk-expiry-legend [role="button"][data-uid]');
    if (item) toggle(item.dataset.uid, e.shiftKey);
  });
  root.addEventListener('keydown', e => {
    const item = e.target.closest('.pk-expiry-legend [role="button"][data-uid]');
    if (!item) return;
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      toggle(item.dataset.uid, e.shiftKey);
    }
  });
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && pkFilterUids) {
      pkFilterUids = null;
      applyPkFilter();
    }
  });
  // PR-3：排序选择器 + ≤7 天开关（header 控件，同一幂等标记）
  const sortSel = $('pkExpSort');
  if (sortSel && !sortSel.dataset.pkBound) {
    sortSel.dataset.pkBound = '1';
    sortSel.value = pkExpirySortPref();
    sortSel.onchange = () => {
      pkExpSort = sortSel.value;
      lsSet(LS_PK_EXP_SORT, pkExpSort);
      if (lastPackages) renderPackages(lastPackages, lastDetailLimit);
    };
  }
  const weekChk = $('pkExpWeek');
  if (weekChk && !weekChk.dataset.pkBound) {
    weekChk.dataset.pkBound = '1';
    weekChk.onchange = () => {
      pkExpWeek = weekChk.checked;
      if (lastPackages) renderPackages(lastPackages, lastDetailLimit);
    };
  }
}

// pkTipShow 填充并延时 80ms 显示 tooltip（原生 title 弹出 ~1.5s 且无法控制样式，
// 这是 PR-2A 的核心痛点）；数据源 = aria-label（pkParseSegLabel 解析）+ data-pct。
function pkTipShow(seg) {
  clearTimeout(pkTipTimer);
  const tip = $('pkTooltip');
  if (!tip) return;
  const parsed = pkParseSegLabel(seg.getAttribute('aria-label') || '');
  const parts = [];
  if (parsed.account) parts.push('<div class="pk-tip-hd">' + esc(parsed.account) + '</div>');
  if (parsed.source) parts.push('<div>' + esc(parsed.source) + '</div>');
  const amountLine = [];
  if (parsed.amount) amountLine.push('<span class="pk-tip-num">' + esc(parsed.amount) + '</span>');
  if (seg.dataset.pct) amountLine.push('占本行 ' + esc(seg.dataset.pct) + '%');
  if (amountLine.length) parts.push('<div>' + amountLine.join(' · ') + '</div>');
  if (parsed.expiry) {
    parts.push('<div class="pk-tip-sub">到期 ' + esc(parsed.expiry) +
      (parsed.relative ? '（' + esc(parsed.relative) + '）' : '') + '</div>');
  }
  if (!parts.length) return;
  tip.innerHTML = parts.join('');
  tip.hidden = false;
  pkTipTimer = setTimeout(() => pkTipPlace(seg), 80);
}

// pkTipPlace 定位：segment 上方居中，越上界翻到下方，左右夹紧到视口 8px。
function pkTipPlace(seg) {
  const tip = $('pkTooltip');
  if (!tip || tip.hidden) return;
  const r = seg.getBoundingClientRect();
  if (!r.width && !r.height) return;          // 过滤隐藏后不再定位
  const tw = tip.offsetWidth, th = tip.offsetHeight;
  let x = r.left + r.width / 2 - tw / 2;
  x = Math.max(8, Math.min(x, innerWidth - tw - 8));
  let y = r.top - th - 8;
  if (y < 8) y = r.bottom + 8;
  tip.style.left = Math.round(x) + 'px';
  tip.style.top = Math.round(y) + 'px';
}

function pkTipHide() {
  clearTimeout(pkTipTimer);
  const tip = $('pkTooltip');
  if (tip) tip.hidden = true;
}

// applyPkFilter 同步过滤态到 DOM：segment display + 图例 on/off/aria-pressed。
// KPI 卡不受过滤影响（反映全池），与图例语义解耦。
function applyPkFilter() {
  const root = $('pkExpiry');
  if (!root) return;
  root.querySelectorAll('.pk-expiry-legend [data-uid]').forEach(item => {
    const on = !!pkFilterUids && pkFilterUids.has(item.dataset.uid);
    item.classList.toggle('on', on);
    item.classList.toggle('off', !!pkFilterUids && !on);
    item.setAttribute('aria-pressed', on ? 'true' : 'false');
  });
  root.querySelectorAll('.pk-expiry-seg').forEach(seg => {
    seg.style.display = (!pkFilterUids || pkFilterUids.has(seg.dataset.uid || '')) ? '' : 'none';
  });
}

function renderExpiryDistribution(list, now) {
  const summary = summarizeCreditDays(list, now);
  const kpi = summarizeExpiryKpi(list, now);
  const colors = pkAccountColorMap(list);

  // 视图行集：≤7 天开关过滤 + 排序（PR-3）。days 升序是 summarizeCreditDays
  // 的既定顺序；credits 模式金额降序、同额按天数升序兜底。过滤后的空态单独给文案。
  let viewRows = summary.rows;
  if (pkExpWeek) viewRows = viewRows.filter(row => row.days <= 7);
  if (pkExpirySortPref() === 'credits') {
    viewRows = [...viewRows].sort((a, b) => b.credits - a.credits || a.days - b.days);
  }

  // ── KPI 卡 ────────────────────────────────────────────────────────
  // 五张卡：7/14/30 天到期、总未用、高危账号 TOP3。颜色含义对齐既有语义：
  // c-bad = 高危急迫；c-warn = 接近窗口；c-accent = 中性汇总；c-ok = 无压力。
  const kpiEl = $('pkKpi');
  if (kpiEl) {
    const total = Math.max(0, kpi.total);
    const pct = v => total > 0 ? (v / total * 100).toFixed(1) + '%' : '—';
    // 7 天档位：>10% 总量视为「再不花就浪费」红线；>3% 黄；其余绿
    const ratio7 = total > 0 ? kpi.sum7 / total : 0;
    const cls7 = ratio7 > 0.10 ? 'c-bad' : (ratio7 > 0.03 ? 'c-warn' : 'c-ok');
    // 14 / 30 天给中性提醒色，由用户自行判断节奏
    const cls14 = kpi.sum14 > 0 ? 'c-warn' : 'c-ok';
    const cls30 = kpi.sum30 > 0 ? 'c-accent' : 'c-ok';
    const top = kpi.topRisk;
    const topNames = top.length
      ? top.map(r => esc(r.name)).join(' · ')
      : '—';
    kpiEl.innerHTML =
      '<div class="kpi ' + cls7 + '"><div class="k">7 天内到期</div>' +
        '<div class="v">' + esc(fmtTok(kpi.sum7)) + '</div>' +
        '<div class="s">占未用 ' + pct(kpi.sum7) + '</div></div>' +
      '<div class="kpi ' + cls14 + '"><div class="k">14 天内到期</div>' +
        '<div class="v">' + esc(fmtTok(kpi.sum14)) + '</div>' +
        '<div class="s">占未用 ' + pct(kpi.sum14) + '</div></div>' +
      '<div class="kpi ' + cls30 + '"><div class="k">30 天内到期</div>' +
        '<div class="v">' + esc(fmtTok(kpi.sum30)) + '</div>' +
        '<div class="s">占未用 ' + pct(kpi.sum30) + '</div></div>' +
      '<div class="kpi c-accent"><div class="k">未用总量</div>' +
        '<div class="v">' + esc(fmtTok(kpi.total)) + '</div>' +
        '<div class="s">' + esc(String(kpi.accountCount)) + ' 个账号</div></div>' +
      '<div class="kpi ' + (top.length ? 'c-bad' : 'c-ok') + '"><div class="k">7 天高危账号</div>' +
        '<div class="v">' + esc(String(top.length)) + '</div>' +
        '<div class="s" title="' + topNames + '">' + (topNames === '—' ? '无' : topNames) + '</div></div>';
    kpiEl.hidden = false;
  }

  // ── 到期分布行 ────────────────────────────────────────────────────
  // segment 不再挂原生 title（弹出慢且样式不可控），信息保留在 aria-label
  //（屏幕阅读器可用），hover 走 #pkTooltip 自定义提示；data-uid 供图例过滤，
  // data-pct 供 tooltip 显示「占本行百分比」。行集 = viewRows（≤7 天过滤 + 排序）。
  const rows = viewRows.map(row => {
    const total = row.credits || 1;
    const nodes = row.segments.map(segment => {
      const color = colors.get(segment.uid) || 'var(--accent)';
      const label = segment.source + '\n' + fmtTok(segment.amount) + ' 积分\n到期时间 ' +
        pkExpiryDateTime(segment.expiresAt) + '（' + pkExpiryText(segment.expiresAt) + '）\n' +
        segment.accountName;
      return '<span class="pk-expiry-seg" style="--seg-color:' + color +
        ';opacity:' + pkCreditOpacity(segment.days).toFixed(5) +
        ';flex:' + Math.max(0.008, segment.amount / total).toFixed(4) +
        ' 1 0" aria-label="' + esc(label) + '" data-uid="' + esc(segment.uid) +
        '" data-pct="' + (segment.amount / total * 100).toFixed(1) + '"></span>';
    }).join('');
    // Y 轴双行：上行日历日（MM/DD），下行「剩 N 天」。剩余 <=3 天染红色（pk-day-urgent）。
    const expiryMs = now + row.days * PK_DAY_MS;
    const dateLabel = new Date(expiryMs).toLocaleDateString('zh-CN', {
      timeZone: 'Asia/Shanghai', month: '2-digit', day: '2-digit',
    }).replace('/', '/');
    const dayLabel = row.days === 0 ? '已到期' : '剩 ' + row.days + ' 天';
    const urgentCls = row.days <= 3 ? ' pk-day-urgent' : '';
    const dayHtml = '<span class="pk-expiry-day' + urgentCls + '">' +
      '<b>' + esc(dateLabel) + '</b><i>' + esc(dayLabel) + '</i></span>';
    // 合计列按金额分级染色
    const creditCls = pkCreditLevel(row.credits);
    const creditHtml = '<b' + (creditCls ? ' class="pk-credit-' + creditCls + '"' : '') + '>' +
      esc(fmtTok(row.credits)) + '</b>';
    return '<div class="pk-expiry-row">' + dayHtml +
      '<div class="pk-expiry-track">' + nodes + '</div>' + creditHtml + '</div>';
  }).join('');
  const foot = summary.accountCount + ' 个账号' +
    (summary.unavailable ? ' · ' + summary.unavailable + ' 个未获取余额' : '');
  // 图例可交互（role=button + 键盘）：单击 solo 该账号、Shift+点击多选、Esc 重置。
  // 过滤态经 applyPkFilter 只切换 display，不重渲染、不丢滚动位置。
  const legend = (list || []).filter(a =>
    a && !a.error && a.uid && pkAccountSegments(a, now).some(s => s.days != null)
  ).map(a => {
    const uid = String(a.uid);
    const on = !!pkFilterUids && pkFilterUids.has(uid);
    const off = !!pkFilterUids && !on;
    return '<span role="button" tabindex="0" data-uid="' + esc(uid) +
      '" aria-pressed="' + (on ? 'true' : 'false') +
      '" title="点击只看该账号，Shift+点击多选，Esc 恢复全部"' +
      (on ? ' class="on"' : (off ? ' class="off"' : '')) +
      '><i style="background:' + (colors.get(uid) || 'var(--accent)') +
      '"></i>' + esc(a.nickname || uid.slice(0, 8)) + '</span>';
  }).join('');
  const hdr = '<div class="pk-expiry-hdr"><span>到期日 / 剩余</span><span style="text-align:center">各账号该批剩余</span><b>剩余积分</b></div>';
  // 重渲染前记住图表滚动位置（排序/≤7 天切换会重写 innerHTML），渲染后恢复
  const prevChart = document.querySelector('.pk-expiry-chart');
  const prevScroll = prevChart ? prevChart.scrollTop : 0;
  const emptyText = pkExpWeek && summary.rows.length
    ? '≤7 天内无到期积分（切换「仅看 ≤7 天」可恢复全量）'
    : '暂无可汇总积分';
  $('pkExpiry').innerHTML = (rows
    ? hdr + '<div class="pk-expiry-chart">' + rows + '</div>'
    : '<div class="pk-expiry-empty">' + esc(emptyText) + '</div>') +
    (legend ? '<div class="pk-expiry-legend">' + legend + '</div>' : '') +
    '<div class="pk-expiry-foot">' + esc(foot) + '</div>';
  bindPkExpiryEvents();
  applyPkFilter();
  const newChart = document.querySelector('.pk-expiry-chart');
  if (newChart && prevScroll > 0) newChart.scrollTop = prevScroll;

  // ── 数据更新时间戳 ────────────────────────────────────────────────
  const updatedEl = $('pkExpiryUpdated');
  if (updatedEl) {
    updatedEl.textContent = '更新于 ' + new Date(now).toLocaleTimeString('zh-CN', {
      timeZone: 'Asia/Shanghai', hour12: false,
    });
  }
}

function renderPackages(d, detailLimit) {
  const list = (d.accounts || []);
  const now = Date.now();
  const expiryColors = pkAccountColorMap(list);
  renderExpiryDistribution(list, now);
  if (!list.length) {
    $('pkSummary').innerHTML = '<div class="empty">没有账号</div>';
    return;
  }

  // 包名 → 稳定色号（跨账号一致，方便肉眼对齐）
  const names = [];
  for (const a of list) for (const s of pkBySource(a.packages || [])) {
    if (!names.includes(s.key)) names.push(s.key);
  }
  names.sort((x, y) => {
    const sz = n => Math.max(...list.map(a => {
      const f = pkBySource(a.packages || []).find(s => s.key === n);
      return f ? f.size : 0;
    }));
    return sz(y) - sz(x);
  });
  const colorOf = n => pkColor(names.indexOf(n));
  // 键 → 展示名，供卡片与明细表共用（同一来源必然同色同名）。
  const labelOf = {};
  for (const a of list) for (const s of pkBySource(a.packages || [])) labelOf[s.key] = s;

  const maxRemain = Math.max(1, ...list.map(a => Number(a.remain || 0)));

  $('pkSummary').innerHTML = list.map(a => {
    if (a.error) {
      return '<div class="pk-card"><div class="who"><span class="nm">' +
        esc((a.nickname || a.uid.slice(0, 8))) + '</span>' +
        '<span class="realm">' + esc(a.realm || '') + '</span></div>' +
        '<div class="err">查询失败：' + esc(a.error) + '</div></div>';
    }
    const srcs = pkBySource(a.packages || []);
    const total = Math.max(1, Number(a.size || 0));
    const bar = srcs.map(s =>
      '<i style="width:' + (s.size / total * 100).toFixed(2) + '%;background:' +
      colorOf(s.key) + '" title="' + esc(s.name) + ' ' + fmtTok(s.size) + '"></i>'
    ).join('');
    const legend = srcs.map(s =>
      '<span><i style="background:' + colorOf(s.key) + '"></i>' +
      esc(s.name.replace(/^CodeBuddy/, '')) + ' x' + s.n + ' · ' + fmtTok(s.size) +
      (s.minCreated ? ' · 首发 ' + esc(s.minCreated.slice(5)) : '') + '</span>'
    ).join('');
    const expiry = pkAccountSegments(a, now);
    const expiryTotal = Math.max(1, expiry.reduce((sum, s) => sum + s.amount, 0));
    const expiryColor = expiryColors.get(String(a.uid)) || 'var(--accent)';
    const expiryBar = expiry.length ? '<div class="expirybar" role="img" aria-label="积分到期分布">' +
      expiry.map(s => {
        const title = s.source + '\n' + fmtTok(s.amount) + ' 积分\n到期时间 ' +
          pkExpiryDateTime(s.expiresAt) + '（' + pkExpiryText(s.expiresAt) + '）';
        return '<i style="background:' + expiryColor +
          ';opacity:' + pkCreditOpacity(s.days).toFixed(5) +
          ';flex:' + Math.max(0.008, s.amount / expiryTotal).toFixed(4) +
          ' 1 0" title="' + esc(title) + '"></i>';
      }).join('') + '</div>' : '';
    return '<div class="pk-card">' +
      '<div class="who"><span class="nm">' + esc(a.nickname || a.uid.slice(0, 8)) + '</span>' +
      '<span class="realm">' + esc(a.realm || '') + '</span></div>' +
      '<div class="big">' + fmtTok(a.remain) + '</div>' +
      '<div class="sub">共 ' + fmtTok(a.size) + ' · ' + (a.packages || []).length +
      ' 个包 · 占最高 ' + (Number(a.remain || 0) / maxRemain * 100).toFixed(0) + '%</div>' +
      '<div class="mixbar">' + bar + '</div>' +
      expiryBar +
      '<div class="pk-legend">' + legend + '</div>' +
      '</div>';
  }).join('');

  $('pkNote').textContent = list.length + ' 个账号 · 实时查询上游';

  // 逐包明细：每个账号一个表，排序规则由视图顶部的选择器决定（默认到期近的在前）
  $('pkDetail').innerHTML = list.map(a => {
    if (a.error) return '';
    const groups = pkDetailGroups(a.packages || [], detailLimit);
    const rowOf = (p, rowGroup) => {
      const k = (p.package_code || '') + '|' + (p.name || '(未命名)');
      const sub = (p.sub_product_code || '').replace(/^sp_tcaca_codebuddyide_?/, '') ||
                  (p.package_code || '').replace(/^TCACA_/, '');
      return '<tr' + (rowGroup ? ' class="pk-hidden-row pk-' + rowGroup +
        '-row" data-pk-row="' + rowGroup + '" hidden' : '') +
        '><td class="mark" aria-hidden="true"><i style="background:' +
        colorOf(k) + '"></i></td>' +
      '<td>' + esc(p.name || '(未命名)') +
        (sub ? '<div class="note">' + esc(sub) + '</div>' : '') + '</td>' +
      '<td class="num">' + fmtTok(p.size) + '</td>' +
      '<td class="num">' + fmtTok(p.remain) + '</td>' +
      '<td class="num">' + fmtTok(p.used) + '</td>' +
      '<td class="num">' + esc((p.created_at || '').slice(0, 16).replace('T', ' ') || '—') + '</td>' +
      '<td class="num">' + esc((p.end_time || '').slice(0, 10) || '—') + '</td>' +
      '</tr>';
    };
    const groupSummary = (group, label, count, size, remain) =>
      '<tr class="pk-group-summary"><td colspan="7"><button type="button" class="pk-group-toggle"' +
      ' data-pk-group="' + group + '" data-count="' + count + '" data-size="' + size +
      '" data-remain="' + remain + '" aria-expanded="false">' + label + '，展开</button></td></tr>';
    const rows = groups.visible.map(p => rowOf(p, '')).join('');
    const restSummary = groups.rest.length
      ? groupSummary('rest', '其余未用完 ' + groups.rest.length + ' 个包（面额合计 ' +
          fmtTok(groups.restSize) + ' · 剩余 ' + fmtTok(groups.restRemain) + '）',
          groups.rest.length, groups.restSize, groups.restRemain) +
        groups.rest.map(p => rowOf(p, 'rest')).join('')
      : '';
    const usedSummary = groups.used.length
      ? groupSummary('used', '已用完 ' + groups.used.length + ' 个包（面额合计 ' +
          fmtTok(groups.usedSize) + '）', groups.used.length, groups.usedSize, 0) +
        groups.used.map(p => rowOf(p, 'used')).join('')
      : '';
    return '<div class="box"><header><h3>' +
      esc(a.nickname || a.uid.slice(0, 8)) + ' · ' + esc(a.realm || '') +
      '</h3><span class="grow"></span><span class="note">余额 ' + fmtTok(a.remain) +
      ' / 总额 ' + fmtTok(a.size) + ' · 可用 ' + (groups.visible.length + groups.rest.length) + ' 个包' +
      (groups.used.length ? ' / 已用完 ' + groups.used.length + ' 个' : '') +
      ' · 默认展示最早到期 ' + pkDetailLimitValue(detailLimit) + ' 条（' +
      esc(PK_SORT_LABELS[pkSortMode] || '') + '）</span>' +
      '</header><div class="tbl-wrap"><table class="acc"><thead><tr>' +
      '<th class="mark" aria-hidden="true"></th><th scope="col">包名 / 来源</th>' +
      '<th scope="col" class="num">面额</th><th scope="col" class="num">剩余</th><th scope="col" class="num">已用</th>' +
      '<th scope="col" class="num">发放</th><th scope="col" class="num">到期</th>' +
      '</tr></thead><tbody>' + rows + restSummary + usedSummary + '</tbody></table></div></div>';
  }).join('');
}

if ($('pkDetail')) $('pkDetail').addEventListener('click', ev => {
  const btn = ev.target.closest('button[data-pk-group]');
  if (!btn) return;
  const body = btn.closest('tbody');
  if (!body) return;
  const group = btn.dataset.pkGroup;
  const expanded = btn.getAttribute('aria-expanded') === 'true';
  body.querySelectorAll('tr[data-pk-row="' + group + '"]').forEach(row => { row.hidden = expanded; });
  const count = btn.dataset.count || '0';
  const size = btn.dataset.size || '0';
  const remain = btn.dataset.remain || '0';
  btn.setAttribute('aria-expanded', String(!expanded));
  if (group === 'rest') {
    btn.textContent = expanded
      ? '其余未用完 ' + count + ' 个包（面额合计 ' + fmtTok(size) + ' · 剩余 ' +
        fmtTok(remain) + '），展开'
      : '收起其余未用完 ' + count + ' 个包';
  } else {
    btn.textContent = expanded
      ? '已用完 ' + count + ' 个包（面额合计 ' + fmtTok(size) + '），展开'
      : '收起已用完 ' + count + ' 个包';
  }
});

/* ── 逐包明细排序模式 ─────────────────────────────────────────────── */
/* 逐包明细的排序规则（选择持久化在 localStorage，跨会话记住）：
   end_asc   到期升序（默认）——快过期的包排最前，提醒优先消耗；无到期时间的
             包（上游没下发 end_time）没有可比的日期，统一垫底，不掺进日期序里；
   size_desc 面额降序——原来的展示口径，看「钱从哪来」。
   行序统一由 pkDetailCompare 实现（明细折叠分组共用同一比较器，切换模式时
   折叠组内行序同步跟随）。本块整体放在 renderPackages / renderExpiryDistribution
   之后：前端 harness 按区域切片求值（[PK_ACCOUNT_COLORS, renderExpiryDistribution)
   与 [PK_DEFAULT_DETAIL_LIMIT, renderPackages)），顶层 localStorage/$ 语句落进
   切片区会让无 DOM 桩的求值环境 ReferenceError——上游测试的切片边界不动。 */
const LS_PK_SORT = 'pkSortMode';
let pkSortMode = lsGet(LS_PK_SORT) || 'end_asc';
const PK_SORT_LABELS = { end_asc: '按到期升序 · 近的在前', size_desc: '按面额降序' };
// 排序切换时重排明细需要 detailLimit（上游折叠配置），loadPackages 拉到后缓存。
let lastDetailLimit = PK_DEFAULT_DETAIL_LIMIT;

// 排序规则控件：恢复上次选择并绑定切换。
if ($('pkSort')) {
  $('pkSort').value = pkSortMode;
  if ($('pkSort').value !== pkSortMode) {        // localStorage 里存了废弃值：回落默认
    pkSortMode = 'end_asc';
    lsSet(LS_PK_SORT, pkSortMode);   // 不用 removeItem：harness 桩无此方法
  }
  $('pkSort').onchange = () => {
    pkSortMode = $('pkSort').value;
    lsSet(LS_PK_SORT, pkSortMode);
    if (lastPackages) renderPackages(lastPackages, lastDetailLimit);   // 数据在内存，直接重排
  };
}

async function loadPackages() {
  $('pkSummary').innerHTML = '<div class="empty">查询中…（逐账号向上游实时查询）</div>';
  $('pkDetail').innerHTML = '';
  $('pkExpiry').innerHTML = '<div class="pk-expiry-empty">查询中…</div>';
  if ($('pkKpi')) { $('pkKpi').innerHTML = ''; $('pkKpi').hidden = true; }
  if ($('pkExpiryUpdated')) $('pkExpiryUpdated').textContent = '';
  try {
    const [d, c] = await Promise.all([
      api('packages'),
      api('config').catch(() => null),
    ]);
    lastPackages = d;                            // 缓存供首页到期卡片与排序切换复用
    lastPackagesAt = Date.now();
    lastDetailLimit = pkDetailLimit(c && c.config);
    renderPackages(d, lastDetailLimit);
  } catch (e) {
    $('pkSummary').innerHTML = '<div class="empty">读取失败：' + esc(e.message) + '</div>';
    $('pkExpiry').innerHTML = '<div class="pk-expiry-empty">读取失败：' + esc(e.message) + '</div>';
    if ($('pkKpi')) { $('pkKpi').innerHTML = ''; $('pkKpi').hidden = true; }
    if ($('pkExpiryUpdated')) $('pkExpiryUpdated').textContent = '';
  }
}

/* ── 积分到期提醒（首页卡片）────────────────────────────────────────── */
/* 积分不是永久的：签到/任务发的裂变包约一个月失效。只看「剩余积分 ÷ 日消耗」
   会系统性偏乐观——用不完的部分到期直接蒸发。这里把「最近要过期的是哪批、
   有多少、到期前每天要至少消耗多少」顶到首页，数据源与「积分构成」共用
   （lastPackages 缓存，EXP_FRESH_MS 内复用，不重复打上游）。 */

// expBatches 把某账号的包聚合成「到期日 → 该日作废积分」升序列表。
// 只统计 remain>0 且有到期时间的包——没余额/长期包到期没有任何影响。
function expBatches(packs) {
  const byDay = new Map();
  for (const p of packs || []) {
    const r = Number(p.remain || 0);
    const t = (p.end_time || '').slice(0, 10);
    if (r <= 0 || !t) continue;
    byDay.set(t, (byDay.get(t) || 0) + r);
  }
  return [...byDay.entries()]
    .map(([date, remain]) => ({ date, remain }))
    .sort((a, b) => (a.date < b.date ? -1 : 1));
}

function expDaysLeft(dateStr, today) {
  return Math.round((new Date(dateStr + 'T00:00:00') - today) / 86400000);
}

function renderExpiry(d) {
  const list = (d.accounts || []);
  const today = new Date(); today.setHours(0, 0, 0, 0);
  const rows = list.map(a => {
    if (a.error) {
      return '<div class="exp-row"><span class="exp-dot" style="background:var(--ink-3)"></span>' +
        '<span class="exp-nm">' + esc(a.nickname || a.uid.slice(0, 8)) + '</span>' +
        '<span class="exp-main err">查询失败：' + esc(a.error) + '</span></div>';
    }
    const bs = expBatches(a.packages).filter(b => expDaysLeft(b.date, today) >= 0);
    if (!bs.length) {
      return '<div class="exp-row"><span class="exp-dot" style="background:var(--ok)"></span>' +
        '<span class="exp-nm">' + esc(a.nickname || a.uid.slice(0, 8)) + '</span>' +
        '<span class="exp-main">7 天内无到期积分</span></div>';
    }
    const first = bs[0];
    const days = expDaysLeft(first.date, today);
    const daily = Math.ceil(first.remain / Math.max(1, days));
    const week = bs.filter(b => expDaysLeft(b.date, today) <= 7)
      .reduce((s, b) => s + b.remain, 0);
    // 危险度：≤3 天红（不抓紧就真没了）、≤7 天琥珀、更远绿。
    // 上游扣包是 FEFO（按失效时刻升序，实测两号口径一致）：这些快过期批次正是
    // 被消耗得最快的，日均需耗给的是「哪怕单靠这个账号的自然流量也能对齐」的参照。
    const cls = days <= 3 ? 'var(--bad)' : days <= 7 ? 'var(--warn)' : 'var(--ok)';
    const dayWord = days === 0 ? '今天到期' : days === 1 ? '明天到期' : days + ' 天后到期';
    const more = bs.length > 4 ? '　等 ' + bs.length + ' 批' : '';
    const rest = bs.slice(1, 4).map(b =>
      '随后 ' + esc(b.date.slice(5)) + ' · ' + fmtTok(b.remain)).join('　') + more;
    return '<div class="exp-row"><span class="exp-dot" style="background:' + cls + '"></span>' +
      '<span class="exp-nm">' + esc(a.nickname || a.uid.slice(0, 8)) + '</span>' +
      '<span class="exp-main">最近到期 <b>' + esc(first.date) + '</b>（' + dayWord +
      '）· 该批 <b>' + fmtTok(first.remain) + '</b> 积分 · 到期前日均需耗 ≥<b>' +
      fmtTok(daily) + '</b>' +
      (week > first.remain ? ' · 7 天内合计 ' + fmtTok(week) : '') +
      (rest ? '<div class="note">' + rest + '</div>' : '') +
      '</span></div>';
  }).join('');
  $('expList').innerHTML = rows || '<div class="empty">没有账号</div>';
  // 数据新鲜度透明化：走缓存时标注年龄，免得把旧数据误当实时。
  const ageMin = lastPackages ? Math.floor((Date.now() - lastPackagesAt) / 60000) : 0;
  $('expNote').textContent = (lastPackagesAt && ageMin > 0)
    ? list.length + ' 个账号 · ' + ageMin + ' 分钟前的数据，可点「检查」刷新'
    : list.length + ' 个账号 · 实时查询上游';
}

/* expiryRiskText 到期风险 chip 的文案与色调。
   返回 { text, tone }：tone 决定 chip 的描边/文字色（mute 无风险、warn 7 天内、
   bad 3 天内）。恒返回文案——chip 一直占位，读屏与布局都不因数据缺失而跳变。 */
function expiryRiskText(d) {
  const today = new Date(); today.setHours(0, 0, 0, 0);
  let batches = 0, credits = 0, worst = Infinity, failed = 0;
  for (const a of (d && d.accounts) || []) {
    if (a.error) { failed++; continue; }
    const soon = expBatches(a.packages).filter(b => {
      const left = expDaysLeft(b.date, today);
      return left >= 0 && left <= 7;
    });
    if (!soon.length) continue;
    batches += soon.length;
    credits += soon.reduce((n, b) => n + b.remain, 0);
    worst = Math.min(worst, expDaysLeft(soon[0].date, today));
  }
  // 全部账号都查询失败时不能说「无到期」——那是在掩盖失败。
  if (failed && !batches && failed === ((d && d.accounts) || []).length) {
    return { text: '到期数据读取失败 · 重试', tone: 'mute' };
  }
  if (!batches) return { text: '7 天内无到期', tone: 'mute' };
  return {
    text: '7 天内到期 ' + batches + ' 批 · ' + fmtTok(credits) + ' 分',
    tone: worst <= 3 ? 'bad' : 'warn',
  };
}

/* renderExpRisk 刷新 chip。数据来自 packages 缓存，不额外发请求。 */
function renderExpRisk(d) {
  const chip = $('expRisk');
  if (!chip) return;
  const r = expiryRiskText(d);
  chip.textContent = r.text;
  chip.dataset.tone = r.tone;
  chip.hidden = false;
}

async function loadExpiry(force) {
  if (!$('expRisk')) return;
  if (expFetching) return;
  const fresh = lastPackages && (Date.now() - lastPackagesAt) < EXP_FRESH_MS;
  if (fresh && !force) { renderExpRisk(lastPackages); return; }
  expFetching = true;
  if (!$('expList').children.length) $('expList').innerHTML = '<div class="empty">查询中…（逐账号向上游实时查询）</div>';
  $('expNote').textContent = '查询中…';
  try {
    const d = await api('packages');
    lastPackages = d;                            // 与「积分构成」视图共用同一份缓存
    lastPackagesAt = Date.now();
    renderExpiry(d);
    renderExpRisk(d);
  } catch (e) {
    // 失败时 chip 自己说失败，抽屉里也只留错误——原实现会在抽屉里同时留下
    // 「查询中…」的占位与错误提示，看的人分不清到底在查还是查挂了。
    $('expNote').textContent = '查询失败：' + esc(e.message);
    $('expList').innerHTML = '<div class="state err">查询失败：' + esc(e.message) + '</div>';
    const chip = $('expRisk');
    if (chip) { chip.textContent = '到期数据读取失败 · 重试'; chip.dataset.tone = 'mute'; chip.hidden = false; }
  }
  expFetching = false;
}

if ($('btnExp')) $('btnExp').onclick = () => loadExpiry(true);

/* 到期 chip 打开抽屉：chip 本身就是入口，不再需要卡片标题。 */
if ($('expRisk')) {
  $('expRisk').onclick = () => {
    showVeil('expVeil');
    loadExpiry();     // 已缓存则秒开，过期才真查
  };
}
if ($('btnCloseExp')) $('btnCloseExp').onclick = () => hideVeil('expVeil');
registerVeilCloser('expVeil', () => hideVeil('expVeil'));

/* 趋势默认折叠：首次展开才拉数据——它不影响账号管理，不该在进入页面时
   就为一个未必看的曲线发请求。 */
if ($('btnTrend')) {
  $('btnTrend').onclick = () => {
    const body = $('trendBody');
    const open = body.hidden;
    body.hidden = !open;
    $('btnTrend').textContent = open ? '收起' : '展开';
    $('btnTrend').setAttribute('aria-expanded', String(open));
    if (open && !trendData) loadTrend(true);
  };
}

if ($('btnPk')) $('btnPk').onclick = loadPackages;

/* ── 一键接入 Agent ──────────────────────────────────────────────────
   把网关模型目录接到本机 AI Agent 的配置文件里（对标 yetone/magpie 的 Agents 页）。
   两档能力由后端按请求来源裁决：
     · 片段（snippet）—— 任何访问方式可用，纯文本复制；
     · 写入（apply）  —— 仅本机回环可用，远程访问时后端 403，这里自动降级为片段。
   前端不自己判断"是否本机"，一律以 /panel/api/agents 的 can_write 为准——
   判断逻辑只该有一份，在后端。 */
let awAgents = [], awCanWrite = false, awLastSnippet = '', awLastBackup = '';

function awSetErr(msg) {
  const el = $('awErr');
  if (!el) return;
  el.textContent = msg || '';
  el.hidden = !msg;
}

/* awBody 组装请求体：默认模型 + 全部模型目录（写入时把清单一并写进 agent）。 */
function awBody() {
  return {
    agent: $('awAgent').value,
    model: $('awModel').value,
    effort: $('awEffort').value,
    models: mdAll.map(m => ({
      id: m.id,
      name: m.name,
      vendor: m.vendor,
      supports_tool_call: m.supports_tool_call,
      supports_images: m.supports_images,
      supports_reasoning: m.supports_reasoning,
      supported_efforts: m.supported_efforts,
      context_length: m.context_length,
      max_output_tokens: m.max_output_tokens,
    })),
  };
}

/* awRenderAgents 填充 agent 下拉与状态说明。
   选项只在首次填充（选项列表是固定的 5 个，重建会把用户刚选中的值冲掉——
   走查时「选 Codex 后片段没更新」就是这个原因）。之后每次调用只刷新说明与按钮状态。 */
function awRenderAgents() {
  const sel = $('awAgent');
  if (!sel.options.length) {
    for (const a of awAgents) {
      sel.appendChild(mk('option', { value: a.id }, a.name + (a.installed ? '' : '（未检测到）')));
    }
  }
  const cur = awAgents.find(a => a.id === sel.value) || awAgents[0];
  if (!cur) return;
  const note = $('awNote');
  note.textContent = awCanWrite
    ? '当前为本机访问：可直接写入 ' + cur.name + ' 的配置（' + cur.files.join(' 或 ') + '）。'
    : '当前为远程访问：出于安全考虑不开放写入，请复制下方片段手动粘贴到 ' + cur.name + ' 的配置里。';
  // 写入类按钮在远程访问时隐藏（模型目录为空的禁用由 awRenderModels 负责）。
  $('btnAwApply').hidden = !awCanWrite;
  $('btnAwPreview').hidden = !awCanWrite;
}

/* awRenderModels 填充模型下拉与已选清单。 */
function awRenderModels() {
  const sel = $('awModel');
  const prev = sel.value;
  sel.textContent = '';
  for (const m of mdAll) {
    sel.appendChild(mk('option', { value: m.id }, m.id + (m.name && m.name !== m.id ? ' · ' + m.name : '')));
  }
  if (prev && mdAll.some(m => m.id === prev)) sel.value = prev;
  const list = $('awModelList');
  list.textContent = '';
  // 模型目录为空时（没账号 / 上游没返回），写入与预览都没有意义：
  // 直接禁用按钮并说明原因，而不是让用户点了才看到后端 400。
  const empty = !mdAll.length;
  for (const id of ['btnAwPreview', 'btnAwApply']) {
    $(id).disabled = empty || !awCanWrite;
    $(id).title = empty ? '模型目录为空：请先在「模型能力」页重新获取' : '';
  }
  if (empty) {
    $('awSnippet').textContent = '';
    awLastSnippet = '';
    list.appendChild(mk('div', 'exp-loading', '模型目录为空：请先在「模型能力」页点「重新获取」（需要至少一个可用账号）'));
    awSetErr('模型目录为空，无法生成接入配置');
    return;
  }
  awSetErr('');
  list.appendChild(mk('div', 'exp-loading', '共 ' + mdAll.length + ' 个模型会一并写入（默认模型：' + sel.value + '）'));
}

async function awLoadSnippet() {
  awSetErr('');
  try {
    const d = await api('agents/snippet', { method: 'POST', body: JSON.stringify(awBody()) });
    awLastSnippet = d.snippet || '';
    $('awSnippet').textContent = awLastSnippet;
  } catch (e) {
    $('awSnippet').textContent = '';
    awSetErr(e.message);
  }
}

/* awDiffLines 生成极简逐行 diff（只标增删，不做行内对比），
   让用户看清"到底改了哪几行"，而不是对着两份全文自己找。 */
function awDiffLines(before, after) {
  const a = String(before || '').split('\n'), b = String(after || '').split('\n');
  const setA = new Set(a), setB = new Set(b);
  const out = [];
  for (const l of a) if (!setB.has(l)) out.push(mk('div', 'aw-del', '- ' + l));
  for (const l of b) if (!setA.has(l)) out.push(mk('div', 'aw-add', '+ ' + l));
  return out;
}

function awRenderPlan(plan, done) {
  const wrap = $('awFiles');
  wrap.textContent = '';
  $('awPreviewNote').textContent = done ? '已写入以下文件（写前已自动留备份）：' : '以下改动尚未写入：';
  for (const f of plan.files || []) {
    const row = mk('div', 'aw-file');
    row.appendChild(mk('b', '', (f.changed ? '修改 ' : '未改动 ') + (f.exists ? '' : '（新建）')));
    row.appendChild(mk('div', 'aw-path', f.path));
    if (f.changed) {
      const diff = mk('div', 'aw-diff');
      for (const l of awDiffLines(f.before, f.after)) diff.appendChild(l);
      row.appendChild(diff);
    }
    wrap.appendChild(row);
  }
}

async function awLoadBackups() {
  const wrap = $('awBackups');
  wrap.textContent = '';
  const note = $('awBackupsNote');
  if (!awCanWrite) { note.textContent = ''; return; }
  try {
    const d = await api('agents/backups?agent=' + encodeURIComponent($('awAgent').value));
    const list = d.backups || [];
    note.textContent = list.length ? '可还原的备份（点击还原）：' : '暂无备份';
    $('btnAwRestore').hidden = !list.length;
    awLastBackup = list.length ? list[0].path : '';
    for (const b of list) {
      const row = mk('div', 'exp-row');
      row.appendChild(mk('span', 'exp-name', b.path.split(/[\/]/).pop()));
      row.appendChild(mk('span', 'exp-meta', fmtLocalDateTime ? fmtLocalDateTime(b.at) : b.at));
      row.onclick = async () => {
        const ok = await askConfirm('确认用该备份覆盖当前配置？当前内容会先另存一份备份。',
          { title: '还原配置', okText: '还原' });
        if (!ok) return;
        try {
          await api('agents/restore', { method: 'POST', body: JSON.stringify({ agent: $('awAgent').value, backup: b.path }) });
          toast('已还原');
          await awLoadBackups();
          $('awFiles').textContent = '';
          $('awPreviewNote').textContent = '';
        } catch (e) { awSetErr(e.message); }
      };
      wrap.appendChild(row);
    }
  } catch (e) {
    note.textContent = '';
  }
}

async function openAgentWire() {
  awSetErr('');
  $('awFiles').textContent = '';
  $('awPreviewNote').textContent = '';
  try {
    const d = await api('agents');
    awAgents = d.agents || [];
    awCanWrite = !!d.can_write;
  } catch (e) {
    awSetErr(e.message);
    return;
  }
  awRenderAgents();
  awRenderModels();
  showVeil('awVeil');
  await awLoadSnippet();
  await awLoadBackups();
}

if ($('btnAwOpen')) $('btnAwOpen').onclick = openAgentWire;
if ($('btnAwClose')) $('btnAwClose').onclick = () => hideVeil('awVeil');
registerVeilCloser('awVeil', () => hideVeil('awVeil'));
if ($('awAgent')) {
  $('awAgent').onchange = async () => {
    awRenderAgents();
    $('awFiles').textContent = '';
    $('awPreviewNote').textContent = '';
    await awLoadSnippet();
    await awLoadBackups();
  };
}
if ($('awModel')) $('awModel').onchange = async () => { awRenderModels(); await awLoadSnippet(); };
if ($('awEffort')) $('awEffort').onchange = awLoadSnippet;

if ($('btnAwCopy')) {
  $('btnAwCopy').onclick = async () => {
    if (!awLastSnippet) { awSetErr('没有可复制的片段'); return; }
    try {
      await copyText(awLastSnippet);
      toast('已复制到剪贴板');
    } catch (e) { awSetErr('复制失败：' + e.message); }
  };
}

if ($('btnAwPreview')) {
  $('btnAwPreview').onclick = async () => {
    awSetErr('');
    try {
      const d = await api('agents/preview', { method: 'POST', body: JSON.stringify(awBody()) });
      awRenderPlan(d.plan, false);
    } catch (e) { awSetErr(e.message); }
  };
}

if ($('btnAwApply')) {
  $('btnAwApply').onclick = async () => {
    awSetErr('');
    const name = (awAgents.find(a => a.id === $('awAgent').value) || {}).name || $('awAgent').value;
    const ok = await askConfirm('确认写入 ' + name + ' 的配置文件？写前会自动留备份，可用「还原上一版」回退。',
      { title: '写入配置', okText: '写入' });
    if (!ok) return;
    try {
      const d = await api('agents/apply', { method: 'POST', body: JSON.stringify(awBody()) });
      awRenderPlan(d.plan, true);
      toast('已写入 ' + name + ' 配置');
      await awLoadBackups();
    } catch (e) { awSetErr(e.message); }
  };
}

if ($('btnAwRestore')) {
  $('btnAwRestore').onclick = async () => {
    if (!awLastBackup) { awSetErr('没有可还原的备份'); return; }
    const ok = await askConfirm('确认还原到最近一次备份？当前内容会先另存一份备份。',
      { title: '还原配置', okText: '还原' });
    if (!ok) return;
    try {
      await api('agents/restore', { method: 'POST', body: JSON.stringify({ agent: $('awAgent').value, backup: awLastBackup }) });
      toast('已还原');
      $('awFiles').textContent = '';
      $('awPreviewNote').textContent = '';
      await awLoadBackups();
    } catch (e) { awSetErr(e.message); }
  };
}
