'use strict';

// ================= util =================
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const rupiah = new Intl.NumberFormat('id-ID', { style: 'currency', currency: 'IDR', maximumFractionDigits: 0 });
const fmt = (v) => rupiah.format(v);
const fmtSigned = (v) => (v > 0 ? '+' : v < 0 ? '−' : '') + rupiah.format(Math.abs(v));
const compact = (v) => {
  const a = Math.abs(v);
  if (a >= 1e9) return (v / 1e9).toLocaleString('id-ID', { maximumFractionDigits: 1 }) + ' M';
  if (a >= 1e6) return (v / 1e6).toLocaleString('id-ID', { maximumFractionDigits: 1 }) + ' jt';
  if (a >= 1e3) return (v / 1e3).toLocaleString('id-ID', { maximumFractionDigits: 0 }) + ' rb';
  return String(v);
};
const BULAN = ['Januari', 'Februari', 'Maret', 'April', 'Mei', 'Juni', 'Juli', 'Agustus', 'September', 'Oktober', 'November', 'Desember'];
const monthLabel = (m) => { const [y, mo] = m.split('-'); return `${BULAN[+mo - 1]} ${y}`; };
const monthShort = (m) => { const [y, mo] = m.split('-'); return `${BULAN[+mo - 1].slice(0, 3)} ${y.slice(2)}`; };
const TZ = 'Asia/Jakarta';
const dayKey = (iso) => new Date(iso).toLocaleDateString('sv-SE', { timeZone: TZ });
const dayLabel = (iso) => new Date(iso).toLocaleDateString('id-ID', { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric', timeZone: TZ });
const dateShort = (iso) => new Date(iso).toLocaleDateString('id-ID', { day: 'numeric', month: 'short', timeZone: TZ });
const timeID = (iso) => new Date(iso).toLocaleTimeString('id-ID', { hour: '2-digit', minute: '2-digit', timeZone: TZ });
const localInput = (d) => new Date(d).toLocaleString('sv-SE', { timeZone: TZ }).slice(0, 16).replace(' ', 'T');

async function api(path, opts = {}) {
  const res = await fetch(path, opts);
  if (res.status === 401) { location.href = '/login'; throw new Error('Sesi berakhir, silakan login lagi'); }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}
const send = (method, path, body) => api(path, { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

function toast(msg) {
  const t = $('#toast');
  // Dialog modal berada di "top layer"; toast harus ikut masuk ke dialog agar terlihat.
  const host = $('dialog[open]') || document.body;
  if (t.parentElement !== host) host.appendChild(t);
  t.textContent = msg;
  t.classList.remove('hidden');
  clearTimeout(toast.t);
  toast.t = setTimeout(() => t.classList.add('hidden'), 3500);
}
const fail = (e) => toast('⚠️ ' + e.message);

const state = {
  tab: 'ringkasan', month: '', months: [], categories: [],
  filter: '', catFilter: null, selected: new Set(), txs: [],
};

// ================= navigasi =================
const TABS = ['ringkasan', 'transaksi', 'upload', 'pengaturan'];
$('#bottombar').innerHTML = $('#nav').innerHTML;

function setTab(tab) {
  if (!TABS.includes(tab)) tab = 'ringkasan';
  state.tab = tab;
  $$('#nav a, #bottombar a').forEach((a) => a.classList.toggle('active', a.dataset.tab === tab));
  $$('.tab').forEach((s) => s.classList.toggle('active', s.id === 'tab-' + tab));
  if (location.hash !== '#' + tab) history.replaceState(null, '', '#' + tab);
  window.scrollTo(0, 0);
  render();
}
addEventListener('hashchange', () => setTab(location.hash.slice(1)));

function render() {
  const fn = { ringkasan: renderDashboard, transaksi: renderTransactions, upload: renderStatements, pengaturan: renderSettings }[state.tab];
  fn().catch(fail);
}

$$('.logout').forEach((b) => b.addEventListener('click', async () => {
  await fetch('/api/logout', { method: 'POST' });
  location.href = '/login';
}));

// ================= periode =================
// state.period: {label, from, to, anchor} dari /api/periods, atau null = semua periode.
const rangeQS = () => (state.period ? { from: state.period.from, ...(state.period.to ? { to: state.period.to } : {}) } : {});
const periodIdx = () => (state.period ? String(state.periods.indexOf(state.period)) : 'all');

async function loadPeriods() {
  const r = await api('/api/periods');
  const prev = state.period?.from;
  state.periods = r.periods;
  state.settings = r.settings;
  if (!loadPeriods.done) {
    state.period = state.periods[0] || null;
    loadPeriods.done = true;
  } else if (state.period) {
    state.period = state.periods.find((p) => p.from === prev) || state.periods[0] || null;
  }
  const html = state.periods.map((p, i) => `<option value="${i}">${esc(p.label)}</option>`).join('') + '<option value="all">Semua periode</option>';
  $$('select.month').forEach((s) => { s.innerHTML = html; s.value = periodIdx(); });
}
function setPeriod(v) {
  state.period = v === 'all' ? null : state.periods[+v] || null;
  $$('select.month').forEach((s) => { s.value = periodIdx(); });
  render();
}
$$('select.month').forEach((s) => s.addEventListener('change', () => setPeriod(s.value)));
$$('[data-month-step]').forEach((b) => b.addEventListener('click', () => {
  const opts = [...state.periods.map((_, i) => String(i)), 'all'];
  const i = Math.min(opts.length - 1, Math.max(0, opts.indexOf(periodIdx()) + +b.dataset.monthStep));
  setPeriod(opts[i]);
}));

async function loadCategories() {
  state.categories = await api('/api/categories');
  const opts = state.categories.map((c) => `<option value="${c.id}">${esc(c.name)}</option>`).join('');
  $$('.cat-select').forEach((s) => { s.innerHTML = opts; });
  $$('.cat-select-opt').forEach((s) => { s.innerHTML = '<option value="">— Belum ada kategori —</option>' + opts; });
}

// ================= ringkasan =================
const UNCAT = '#f47230';
const catColor = (c) => (c.category_id == null ? UNCAT : c.color || '#8a8f98');
const catIcon = (c) => (c.category_id == null ? '❓' : c.icon || '🏷️');

let lastTrend = [];
async function renderDashboard() {
  const qs = new URLSearchParams(rangeQS());
  const [sum, trend] = await Promise.all([api('/api/summary?' + qs), api('/api/trend')]);
  lastTrend = trend;
  const empty = state.periods.length === 0;
  $('#empty').classList.toggle('hidden', !empty);
  $('#dash').classList.toggle('hidden', empty);
  $('#period-info').innerHTML = '';
  if (empty) return;

  const p = state.period;
  if (p?.anchor) $('#period-info').innerHTML = `🚩 Dimulai dari <b>${esc(p.anchor)}</b> · ${dayLabel(p.from)} ${timeID(p.from)}`;
  else if (state.settings.period_mode === 'anchor') {
    const hasAnchor = state.periods.some((x) => x.anchor);
    $('#period-info').innerHTML = !hasAnchor
      ? '🚩 Belum ada transaksi penanda gaji — sementara memakai bulan kalender. Tandai lewat Transaksi → <i>Beri keterangan</i> → "Mulai periode baru".'
      : p ? 'Periode sebelum penanda gaji pertama.' : '';
  }

  const net = sum.total_in - sum.total_out;
  $('#s-in').textContent = fmt(sum.total_in);
  $('#s-out').textContent = fmt(sum.total_out);
  $('#s-net').textContent = fmtSigned(net);
  $('#s-net').className = net >= 0 ? 'pos' : 'neg';
  $('#s-net-card').classList.toggle('good', net >= 0);
  $('#s-net-card').classList.toggle('bad', net < 0);
  $('#s-net-icon').textContent = net >= 0 ? '▲' : '▼';

  // Kalimat ringkas + meter: berapa bagian pemasukan yang terpakai.
  let sentence;
  if (!sum.total_in && !sum.total_out) sentence = 'Belum ada transaksi di periode ini.';
  else if (!sum.total_in) sentence = `Belum ada uang masuk, tapi sudah keluar <b>${fmt(sum.total_out)}</b>.`;
  else if (net >= 0) sentence = `👍 Kamu menyisakan <b class="pos">${Math.round((net / sum.total_in) * 100)}%</b> dari uang masuk (${fmt(net)}).`;
  else sentence = `⚠️ Uang keluar <b class="neg">${fmt(-net)} lebih besar</b> dari uang masuk — terpakai ${Math.round((sum.total_out / sum.total_in) * 100)}% dari pemasukan.`;
  const used = sum.total_in ? Math.min(100, (sum.total_out / sum.total_in) * 100) : (sum.total_out ? 100 : 0);
  const meterColor = net >= 0 ? 'var(--series-2)' : 'var(--bad)';
  $('#insight').innerHTML = `<div>${sentence}</div>
    <div class="meter" role="img" aria-label="Uang keluar dibanding uang masuk"><i style="width:${used}%;background:${meterColor}"></i></div>
    <div class="meter-legend"><span>Terpakai ${fmt(sum.total_out)}</span><span>dari ${fmt(sum.total_in)}</span></div>
    ${sum.bank_balance != null ? `<div class="muted small">🏦 Saldo rekening ${state.period ? 'di akhir periode' : 'terakhir'}: <b>${fmt(sum.bank_balance)}</b></div>` : ''}`;

  let notices = '';
  if (sum.uncategorized) notices += `<div class="notice"><span>📝 <b>${sum.uncategorized} transaksi</b> belum jelas untuk apa.</span>
    <button data-go-filter="none">Beri keterangan</button></div>`;
  if (sum.ignored_count) notices += `<div class="notice info"><span>🚫 <b>${sum.ignored_count} transaksi diabaikan</b> (masuk ${fmt(sum.ignored_in)}, keluar ${fmt(sum.ignored_out)}) dan tidak dihitung.</span>
    <button data-go-filter="ignored">Lihat</button></div>`;
  $('#notices').innerHTML = notices;
  $$('[data-go-filter]').forEach((b) => b.addEventListener('click', () => goTransactions(b.dataset.goFilter)));

  renderCats($('#out-cats'), $('#out-pie'), sum.expense_by_category, sum.total_out, 'out');
  renderCats($('#in-cats'), $('#in-pie'), sum.income_by_category, sum.total_in, 'in');
  drawTrend();
}

function goTransactions(filter = '', cat = null) {
  state.filter = filter;
  state.catFilter = cat;
  $('#f-q').value = '';
  location.hash = 'transaksi';
}

const pctText = (v, total) => {
  const x = total ? (v / total) * 100 : 0;
  return x > 0 && x < 1 ? '<1%' : Math.round(x) + '%';
};

// ---------- Donut chart ----------
// Maksimal 6 potongan berwarna (warna milik kategorinya); sisanya digabung jadi "Lainnya" abu-abu.
const PIE_MAX = 6, PIE_MIN_SHARE = 0.03, OTHER_COLOR = '#c2c2c2';
let pieSeq = 0;

function pieSlices(cats, total) {
  const slices = [];
  let other = null;
  cats.forEach((c, i) => {
    const big = slices.length < PIE_MAX && (total ? c.total / total : 0) >= PIE_MIN_SHARE;
    if (big || cats.length <= PIE_MAX) slices.push({ ...c, idx: i, color: catColor(c), icon: catIcon(c) });
    else {
      other ??= { name: 'Lainnya', icon: '🗂️', color: OTHER_COLOR, total: 0, count: 0, members: [], idx: null };
      other.total += c.total; other.count += c.count; other.members.push(c);
    }
  });
  if (other?.members.length === 1) {
    const c = other.members[0];
    slices.push({ ...c, idx: cats.indexOf(c), color: catColor(c), icon: catIcon(c) });
  } else if (other) slices.push(other);
  return slices;
}

function arcPath(cx, cy, R, r, a0, a1) {
  const p = (rad, a) => [cx + rad * Math.cos(a), cy + rad * Math.sin(a)];
  const large = a1 - a0 > Math.PI ? 1 : 0;
  const [x0, y0] = p(R, a0), [x1, y1] = p(R, a1), [x2, y2] = p(r, a1), [x3, y3] = p(r, a0);
  return `M${x0},${y0} A${R},${R} 0 ${large} 1 ${x1},${y1} L${x2},${y2} A${r},${r} 0 ${large} 0 ${x3},${y3} Z`;
}

function drawPie(wrap, cats, total, dir, onPick) {
  if (!cats.length || !total) { wrap.innerHTML = ''; return; }
  const slices = pieSlices(cats, total);
  const S = 200, cx = S / 2, cy = S / 2, R = 96, r = 62, id = 'pie' + ++pieSeq;
  let a = -Math.PI / 2, paths = '';
  slices.forEach((sl, i) => {
    const share = sl.total / total;
    // Satu potongan penuh digambar sebagai dua setengah lingkaran agar arc tidak degenerate.
    const a1 = a + share * Math.PI * 2;
    const fill = sl.category_id === null && sl.idx !== null ? `url(#${id}-hatch)` : sl.color;
    const d = share >= 0.9999
      ? arcPath(cx, cy, R, r, a, a + Math.PI) + arcPath(cx, cy, R, r, a + Math.PI, a + 2 * Math.PI - 0.0001)
      : arcPath(cx, cy, R, r, a, a1);
    paths += `<path class="slice" data-s="${i}" d="${d}" fill="${fill}" stroke="var(--surface)" stroke-width="2"/>`;
    a = a1;
  });
  const center = dir === 'out' ? 'uang keluar' : 'uang masuk';
  wrap.innerHTML = `
    <div class="pie">
      <svg viewBox="0 0 ${S} ${S}" role="img" aria-label="Porsi ${center} per kategori">
        <defs><pattern id="${id}-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
          <rect width="6" height="6" fill="${UNCAT}" opacity=".35"/><rect width="3" height="6" fill="${UNCAT}"/></pattern></defs>
        ${paths}
      </svg>
      <div class="pie-center"><b>${compactRp(total)}</b><span>${center}</span></div>
    </div>
    <ul class="pie-legend">${slices.map((sl, i) => `
      <li data-s="${i}" style="--c:${sl.color}">
        <i class="dot ${sl.category_id === null && sl.idx !== null ? 'hatch' : ''}"></i>
        <span class="nm">${sl.icon} ${esc(sl.name)}</span>
        <b>${pctText(sl.total, total)}</b>
      </li>`).join('')}</ul>`;

  const svg = $('svg', wrap);
  const focus = (i) => {
    $$('.slice', wrap).forEach((p) => p.classList.toggle('dim', i !== null && +p.dataset.s !== i));
    $$('.pie-legend li', wrap).forEach((li) => li.classList.toggle('dim', i !== null && +li.dataset.s !== i));
  };
  const tipFor = (sl) => {
    let html = `<b>${sl.icon} ${esc(sl.name)}</b><div class="r"><span>${fmt(sl.total)}</span><span>${pctText(sl.total, total)}</span></div>`;
    if (sl.members) html += `<div class="muted">${sl.members.map((m) => esc(m.name)).join(', ')}</div>`;
    return html;
  };
  $$('.slice, .pie-legend li', wrap).forEach((node) => {
    const i = +node.dataset.s, sl = slices[i];
    node.addEventListener('mousemove', (e) => { focus(i); showTip(e, tipFor(sl)); });
    node.addEventListener('mouseleave', () => { focus(null); hideTip(); });
    node.addEventListener('click', () => { hideTip(); if (sl.idx !== null) onPick(sl.idx); });
  });
  svg.addEventListener('mouseleave', () => focus(null));
}

const compactRp = (v) => 'Rp ' + compact(v);

function renderCats(el, strip, cats, total, dir) {
  if (!cats.length) {
    strip.innerHTML = '';
    el.innerHTML = `<p class="muted">Tidak ada transaksi ${dir === 'out' ? 'keluar' : 'masuk'}.</p>`;
    return;
  }
  drawPie(strip, cats, total, dir, (i) => {
    const row = $(`.cat[data-i="${i}"]`, el);
    if (!row) return;
    if ($('.cat-detail', row).classList.contains('hidden')) $('.cat-row', row).click();
    row.scrollIntoView({ behavior: 'smooth', block: 'center' });
  });

  const max = Math.max(...cats.map((c) => c.total));
  el.innerHTML = cats.map((c, i) => `<div class="cat" data-i="${i}" style="--c:${catColor(c)}">
      <div class="cat-row">
        <span class="ico" aria-hidden="true">${catIcon(c)}</span>
        <div class="name">${esc(c.name)}<small>${c.count} transaksi</small></div>
        <div class="val">${fmt(c.total)}<br><span class="pct">${pctText(c.total, total)}</span></div>
        <div class="bar"><i class="${c.category_id == null ? 'hatch' : ''}" style="width:${(c.total / max) * 100}%"></i></div>
      </div>
      <div class="cat-detail hidden"></div></div>`).join('');
  $$('.cat', el).forEach((node) => {
    const c = cats[+node.dataset.i];
    $('.cat-row', node).addEventListener('click', async () => {
      const det = $('.cat-detail', node);
      if (!det.classList.contains('hidden')) { det.classList.add('hidden'); return; }
      det.classList.remove('hidden');
      det.innerHTML = '<p class="muted">Memuat…</p>';
      const p = new URLSearchParams({ ...rangeQS(), category: c.category_id ?? 'none', dir, status: 'counted' });
      const list = await api('/api/lines?' + p).catch((e) => (fail(e), []));
      const top = list.slice(0, 8);
      det.innerHTML = top.map((l, i) => {
        const title = l.split_id ? l.line_note || l.note || l.description : l.note || l.description || l.type;
        const meta = l.split_id ? `✂️ rincian dari ${esc(l.note || l.description || l.type)}` : (l.note ? esc(l.description) : '');
        return `<div class="tx" data-i="${i}">
          <div class="main"><div class="title">${esc(title)}</div>
          <div class="meta">${dateShort(l.time)}${meta ? ' · ' + meta : ''}</div></div>
          <div class="amt">${fmt(Math.abs(l.amount))}</div></div>`;
      }).join('') + `<button class="link more">Lihat semua (${list.length}) di Transaksi →</button>`;
      $$('.tx', det).forEach((r) => r.addEventListener('click', async () => {
        const [t] = await api('/api/transactions?id=' + top[+r.dataset.i].id).catch((e) => (fail(e), []));
        if (t) openEdit(t);
      }));
      $('.more', det).addEventListener('click', () => goTransactions(dir, { id: c.category_id ?? 'none', name: c.name }));
    });
  });
}

// Tooltip bersama.
function showTip(e, html) {
  const tip = $('#tooltip');
  tip.innerHTML = html;
  tip.classList.remove('hidden');
  const w = tip.offsetWidth, h = tip.offsetHeight;
  tip.style.left = Math.max(8, Math.min(e.clientX + 12, innerWidth - w - 8)) + 'px';
  tip.style.top = (e.clientY + h + 20 > innerHeight ? e.clientY - h - 12 : e.clientY + 12) + 'px';
}
const hideTip = () => $('#tooltip').classList.add('hidden');

// Label sumbu-x pendek untuk periode.
function shortPeriod(t) {
  if (/^[A-Z][a-z]+ \d{4}$/.test(t.label)) { const [m, y] = t.label.split(' '); return `${m.slice(0, 3)} ${y.slice(2)}`; }
  return dateShort(t.from);
}

// Grafik kolom berkelompok (SVG), dengan tooltip saat hover/tap.
function niceMax(v, ticks = 4) {
  if (v <= 0) return ticks;
  const raw = v / ticks, p = Math.pow(10, Math.floor(Math.log10(raw)));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= raw) return m * p * ticks;
  return 10 * p * ticks;
}
function drawTrend() {
  const el = $('#trend-chart');
  const trend = lastTrend;
  if (!trend.length || !el.offsetParent) return;
  const series = [
    { name: 'Masuk', color: 'var(--series-1)', values: trend.map((t) => t.in) },
    { name: 'Keluar', color: 'var(--series-2)', values: trend.map((t) => t.out) },
  ];
  const W = Math.max(el.clientWidth, 280), H = 200;
  const m = { t: 8, r: 4, b: 24, l: 46 };
  const iw = W - m.l - m.r, ih = H - m.t - m.b;
  const max = niceMax(Math.max(...series.flatMap((s) => s.values)));
  const y = (v) => m.t + ih - (v / max) * ih;
  const band = iw / trend.length, groupW = Math.min(band * 0.7, 72), gap = 2, barW = (groupW - gap) / 2;
  let svg = `<svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Uang masuk dan keluar per periode">`;
  for (let i = 0; i <= 4; i++) {
    const v = (max / 4) * i, yy = y(v);
    svg += `<line class="${i ? 'gridline' : 'baseline'}" x1="${m.l}" x2="${W - m.r}" y1="${yy}" y2="${yy}"/><text x="${m.l - 6}" y="${yy + 4}" text-anchor="end">${compact(v)}</text>`;
  }
  trend.forEach((t, i) => {
    const gx = m.l + band * i + (band - groupW) / 2;
    series.forEach((s, j) => {
      const v = s.values[i];
      if (v <= 0) return;
      const x = gx + j * (barW + gap), top = y(v), r = Math.min(4, barW / 2, m.t + ih - top);
      svg += `<path fill="${s.color}" d="M${x},${m.t + ih} V${top + r} Q${x},${top} ${x + r},${top} H${x + barW - r} Q${x + barW},${top} ${x + barW},${top + r} V${m.t + ih} Z"/>`;
    });
    const sel = state.period && t.from === state.period.from;
    svg += `<text x="${m.l + band * i + band / 2}" y="${H - 6}" text-anchor="middle" style="${sel ? 'font-weight:700;fill:var(--text)' : ''}">${esc(shortPeriod(t))}</text>`;
    svg += `<rect class="hit" data-i="${i}" x="${m.l + band * i}" y="${m.t}" width="${band}" height="${ih}" fill="transparent" style="cursor:pointer"/>`;
  });
  el.innerHTML = `<div class="legend">${series.map((s) => `<span><i style="background:${s.color}"></i>${s.name}</span>`).join('')}</div>${svg}</svg>`;
  $$('.hit', el).forEach((r) => {
    const t = trend[+r.dataset.i], n = t.in - t.out;
    r.addEventListener('mousemove', (e) => {
      r.setAttribute('fill', 'var(--wash)');
      showTip(e, `<b>${esc(t.label)}</b><div class="r"><span>Masuk</span><span>${fmt(t.in)}</span></div>
        <div class="r"><span>Keluar</span><span>${fmt(t.out)}</span></div><div class="r"><span>Selisih</span><span class="${n >= 0 ? 'pos' : 'neg'}">${fmtSigned(n)}</span></div>`);
    });
    r.addEventListener('mouseleave', () => { r.setAttribute('fill', 'transparent'); hideTip(); });
    r.addEventListener('click', () => {
      hideTip();
      const i = state.periods.findIndex((p) => p.from === t.from);
      if (i >= 0) setPeriod(String(i));
    });
  });
}
let resizeT;
addEventListener('resize', () => { clearTimeout(resizeT); resizeT = setTimeout(() => state.tab === 'ringkasan' && drawTrend(), 150); });

// ================= transaksi =================
const FILTERS = { '': {}, out: { dir: 'out' }, in: { dir: 'in' }, none: { category: 'none' }, ignored: { status: 'ignored' }, deleted: { status: 'deleted' } };

async function renderTransactions() {
  $$('#f-chips button').forEach((b) => b.classList.toggle('active', b.dataset.f === state.filter));
  $('#f-cat-chip').innerHTML = state.catFilter
    ? `<span class="chip-x">Kategori: <b>${esc(state.catFilter.name)}</b><button aria-label="Hapus filter kategori">✕</button></span>` : '';
  $('#f-cat-chip button')?.addEventListener('click', () => { state.catFilter = null; renderTransactions(); });

  const p = new URLSearchParams({ ...rangeQS(), q: $('#f-q').value, ...FILTERS[state.filter] });
  if (state.catFilter) p.set('category', state.catFilter.id);
  const list = await api('/api/transactions?' + p);
  state.txs = list;
  state.selected.clear();
  updateBulk();

  const counted = list.filter((t) => t.status === 'active');
  const tin = counted.filter((t) => t.amount > 0).reduce((a, t) => a + t.amount, 0);
  const tout = counted.filter((t) => t.amount < 0).reduce((a, t) => a - t.amount, 0);
  $('#tx-sum').textContent = `${list.length} transaksi · masuk ${fmt(tin)} · keluar ${fmt(tout)}`;

  if (!list.length) { $('#tx-list').innerHTML = '<div class="empty-list">Tidak ada transaksi.</div>'; return; }
  let html = '', curDay = '';
  for (const t of list) {
    const d = dayKey(t.time);
    if (d !== curDay) {
      curDay = d;
      const dayOut = list.filter((x) => dayKey(x.time) === d && x.status === 'active' && x.amount < 0).reduce((a, x) => a - x.amount, 0);
      html += `<div class="day-h"><span>${dayLabel(t.time)}</span><span>${dayOut ? '−' + fmt(dayOut) : ''}</span></div>`;
    }
    html += txRow(t);
  }
  $('#tx-list').innerHTML = html;
  $$('#tx-list .tx').forEach((row) => {
    const t = list.find((x) => x.id === +row.dataset.id);
    row.addEventListener('click', (e) => { if (!e.target.classList.contains('sel')) openEdit(t); });
    $('.sel', row).addEventListener('change', (e) => {
      e.target.checked ? state.selected.add(t.id) : state.selected.delete(t.id);
      updateBulk();
    });
  });
}

function txRow(t) {
  const flags = [];
  if (t.period_start) flags.push('<span class="pill anchor">🚩 Awal periode</span>');
  if (t.status === 'ignored') flags.push('<span class="pill flag">🚫 Diabaikan</span>');
  if (t.status === 'deleted') flags.push('<span class="pill flag">🗑 Terhapus</span>');
  if (t.source === 'manual') flags.push('<span class="pill manual">✍️ Manual</span>');
  if (t.split_count) flags.push(`<span class="pill split">✂️ ${t.split_count} rincian${Math.abs(t.amount) - t.split_total > 0.5 ? ' · sisa ' + fmt(Math.abs(t.amount) - t.split_total) : ''}</span>`);
  const title = t.note || t.description || t.type;
  const sub = t.note ? t.description || t.type : t.type;
  const color = t.category_id ? t.category_color || '#8a8f98' : UNCAT;
  return `<div class="tx ${t.status}" data-id="${t.id}" style="--c:${color}">
    <input type="checkbox" class="sel" aria-label="Pilih">
    <span class="ico" aria-hidden="true">${t.category_id ? t.category_icon || '🏷️' : '❓'}</span>
    <div class="main">
      <div class="title">${esc(title)}</div>
      <div class="meta"><span>${timeID(t.time)} · ${esc(sub)}</span>
        <span class="pill cat ${t.category_id ? '' : 'none'}">${esc(t.category_name || 'Belum ada kategori')}</span>${flags.join('')}</div>
    </div>
    <div class="amt ${t.amount > 0 ? 'pos' : ''}">${fmtSigned(t.amount)}${t.balance != null ? `<small>saldo ${fmt(t.balance)}</small>` : ''}</div>
  </div>`;
}

function updateBulk() {
  const n = state.selected.size;
  $('#bulkbar').classList.toggle('hidden', n === 0);
  $('#bulk-count').textContent = `${n} dipilih`;
}
$$('#bulkbar button').forEach((b) => b.addEventListener('click', async () => {
  const action = b.dataset.bulk;
  if (action === 'cancel') { $$('#tx-list .sel').forEach((c) => { c.checked = false; }); state.selected.clear(); updateBulk(); return; }
  if (action === 'deleted' && !confirm(`Hapus ${state.selected.size} transaksi? Transaksi tidak dihitung lagi dan bisa dipulihkan dari filter "Terhapus".`)) return;
  try {
    const r = await send('POST', '/api/transactions/status', { ids: [...state.selected], status: action });
    toast({ ignored: 'Diabaikan', active: 'Dihitung lagi', deleted: 'Dihapus' }[action] + `: ${r.affected} transaksi`);
    await loadPeriods();
    renderTransactions();
  } catch (e) { fail(e); }
}));

$$('#f-chips button').forEach((b) => b.addEventListener('click', () => { state.filter = b.dataset.f; state.catFilter = null; renderTransactions().catch(fail); }));
let qT;
$('#f-q').addEventListener('input', () => { clearTimeout(qT); qT = setTimeout(() => renderTransactions().catch(fail), 250); });

// ================= dialog transaksi =================
const dlg = $('#edit-dlg');
let editing = null; // null = tambah baru
// Toast yang sedang tampil di dalam dialog dipindah kembali ke halaman saat dialog ditutup.
dlg.addEventListener('close', () => document.body.appendChild($('#toast')));

function openEdit(t) {
  editing = t || null;
  const isNew = !t, manual = isNew || t.source === 'manual';
  $('#edit-title').textContent = isNew ? 'Tambah transaksi' : 'Transaksi';
  $('#edit-info').classList.toggle('hidden', manual);
  $('#manual-fields').classList.toggle('hidden', !manual);
  $('#similar-wrap').classList.toggle('hidden', manual);
  $('#status-box').classList.toggle('hidden', isNew);
  $('#edit-delete').classList.toggle('hidden', isNew);

  if (!manual) {
    $('#edit-info').innerHTML = `<div class="big ${t.amount > 0 ? 'pos' : ''}">${fmtSigned(t.amount)}</div>
      <div>${esc(t.description || t.type)}</div>
      <div class="muted small">${esc(t.type)} · ${dayLabel(t.time)} ${timeID(t.time)}</div>`;
    $('#edit-desc').textContent = `"${t.description || t.type}"`;
    $('#edit-similar').checked = false;
  }
  if (manual) {
    const amt = t ? t.amount : -0;
    $(`#edit-dir input[value="${amt > 0 ? 'in' : 'out'}"]`).checked = true;
    $('#m-amount').value = t ? Math.abs(t.amount).toLocaleString('id-ID') : '';
    $('#m-time').value = localInput(t ? t.time : Date.now());
    $('#m-desc').value = t ? t.description : '';
  }
  $('#edit-cat').value = t?.category_id ?? '';
  $('#edit-note').value = t?.note ?? '';
  $('#anchor-box').classList.toggle('hidden', isNew || t.amount <= 0);
  $('#edit-anchor').checked = !!t?.period_start;
  $('#edit-ignore').checked = t?.status === 'ignored';
  $('#edit-ignore').disabled = t?.status === 'deleted';
  $('#edit-delete').textContent = t?.status === 'deleted' ? 'Pulihkan' : 'Hapus';
  $('#edit-delete').classList.toggle('danger', t?.status !== 'deleted');
  editError('');
  $('#split-box').classList.toggle('hidden', isNew);
  splitRows = [];
  renderSplits();
  if (!isNew) {
    api(`/api/transactions/${t.id}/splits`).then((list) => {
      if (editing !== t) return;
      splitRows = list.map((x) => ({ amount: x.amount, category_id: x.category_id, note: x.note }));
      renderSplits();
    }).catch(fail);
  }
  dlg.returnValue = '';
  dlg.showModal();
  if (isNew) $('#m-amount').focus();
}

// ---------- rincian (pecah transaksi) ----------
let splitRows = [];
const parseRp = (v) => +String(v).replace(/\D/g, '') || 0;
const splitParent = () => (editing ? Math.abs(editing.amount) : 0);
const splitTotal = () => splitRows.reduce((a, r) => a + (r.amount || 0), 0);

function renderSplits() {
  const opts = '<option value="">— Pilih kategori —</option>' +
    state.categories.map((c) => `<option value="${c.id}">${esc(c.icon || '')} ${esc(c.name)}</option>`).join('');
  $('#split-rows').innerHTML = splitRows.map((r, i) => `<div class="split-row" data-i="${i}">
      <input class="sp-amt" inputmode="numeric" placeholder="Nominal" value="${r.amount ? r.amount.toLocaleString('id-ID') : ''}" aria-label="Nominal rincian ${i + 1}">
      <select class="sp-cat" aria-label="Kategori rincian ${i + 1}">${opts}</select>
      <input class="sp-note" placeholder="Untuk apa? (opsional)" value="${esc(r.note || '')}" aria-label="Catatan rincian ${i + 1}">
      <button type="button" class="ghost danger sp-del" aria-label="Hapus rincian ${i + 1}">✕</button>
    </div>`).join('');
  $$('#split-rows .split-row').forEach((row) => {
    const r = splitRows[+row.dataset.i];
    $('.sp-cat', row).value = r.category_id ?? '';
    $('.sp-amt', row).addEventListener('input', (e) => {
      const n = parseRp(e.target.value);
      e.target.value = n ? n.toLocaleString('id-ID') : '';
      r.amount = n;
      updateSplitSum();
    });
    $('.sp-cat', row).addEventListener('change', (e) => { r.category_id = e.target.value ? +e.target.value : null; });
    $('.sp-note', row).addEventListener('input', (e) => { r.note = e.target.value; });
    $('.sp-del', row).addEventListener('click', () => { splitRows.splice(+row.dataset.i, 1); renderSplits(); });
  });
  updateSplitSum();
}

function updateSplitSum() {
  const el = $('#split-sum'), parent = splitParent(), total = splitTotal(), rest = parent - total;
  $('#edit-cat-label').textContent = splitRows.length ? 'Kategori untuk sisa yang belum dirinci' : 'Kategori';
  el.classList.toggle('hidden', !splitRows.length);
  el.classList.toggle('over', rest < 0);
  const catName = $('#edit-cat').selectedOptions[0]?.textContent || '';
  el.innerHTML = rest < 0
    ? `⚠️ Total rincian <b>${fmt(total)}</b> melebihi nominal transaksi <b>${fmt(parent)}</b> (lebih ${fmt(-rest)}).`
    : `<div class="meter"><i style="width:${parent ? (total / parent) * 100 : 0}%"></i></div>
       <div class="split-legend"><span>Dirinci <b>${fmt(total)}</b> dari ${fmt(parent)}</span>
       <span>${rest > 0 ? `Sisa <b>${fmt(rest)}</b> → ${esc(catName)}` : '✅ Semua sudah dirinci'}</span></div>`;
  // Placeholder baris kosong = sisa yang belum dirinci (memudahkan isi cepat).
  $$('#split-rows .sp-amt').forEach((inp) => { inp.placeholder = rest > 0 ? 'Sisa ' + rest.toLocaleString('id-ID') : 'Nominal'; });
  if (rest >= 0) editError('');
}

$('#split-add').addEventListener('click', () => {
  splitRows.push({ amount: 0, category_id: null, note: '' });
  renderSplits();
  $$('#split-rows .sp-amt').at(-1)?.focus();
});
$('#edit-cat').addEventListener('change', updateSplitSum);
$('#add-btn').addEventListener('click', () => openEdit(null));
$('#m-amount').addEventListener('input', (e) => {
  const digits = e.target.value.replace(/\D/g, '');
  e.target.value = digits ? (+digits).toLocaleString('id-ID') : '';
});

function editError(msg) {
  const el = $('#edit-err');
  el.textContent = msg ? '⚠️ ' + msg : '';
  el.classList.toggle('hidden', !msg);
}

$('#edit-form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  editError('');
  const t = editing, manual = !t || t.source === 'manual';
  const cid = $('#edit-cat').value;
  const body = { category_id: cid ? +cid : null, note: $('#edit-note').value };
  if (manual) {
    const amount = +$('#m-amount').value.replace(/\D/g, '');
    if (!amount) return editError('Isi nominalnya dulu');
    if (!$('#m-desc').value.trim()) return editError('Isi keterangannya dulu');
    body.amount = $('#edit-dir input:checked').value === 'out' ? -amount : amount;
    body.time = new Date($('#m-time').value + ':00+07:00').toISOString();
    body.description = $('#m-desc').value;
  }
  const rows = splitRows.filter((r) => r.amount > 0);
  if (t && splitTotal() > splitParent()) return editError(`Total rincian ${fmt(splitTotal())} melebihi nominal transaksi ${fmt(splitParent())}.`);
  const btn = e.submitter;
  btn.disabled = true;
  try {
    if (!t) {
      await send('POST', '/api/transactions', body);
      toast('Transaksi ditambahkan');
    } else {
      body.apply_similar = !manual && $('#edit-similar').checked;
      if (t.status !== 'deleted') body.status = $('#edit-ignore').checked ? 'ignored' : 'active';
      if (t.amount > 0) body.period_start = $('#edit-anchor').checked;
      const r = await send('PATCH', '/api/transactions/' + t.id, body);
      if (rows.length || t.split_count) await send('PUT', `/api/transactions/${t.id}/splits`, { splits: rows });
      toast(r.affected > 1 ? `Disimpan ke ${r.affected} transaksi serupa` : rows.length ? `Disimpan dengan ${rows.length} rincian` : 'Disimpan');
    }
    dlg.close();
    await loadPeriods();
    render();
  } catch (err) {
    editError(err.message);
  } finally {
    btn.disabled = false;
  }
});

$('#edit-delete').addEventListener('click', async () => {
  const t = editing;
  try {
    if (t.status === 'deleted') {
      await send('POST', '/api/transactions/status', { ids: [t.id], status: 'active' });
      toast('Transaksi dipulihkan');
    } else {
      const msg = t.source === 'manual'
        ? 'Hapus transaksi manual ini secara permanen?'
        : 'Hapus transaksi ini? Tidak akan dihitung dan tidak muncul lagi walau PDF diupload ulang. Bisa dipulihkan dari filter "Terhapus".';
      if (!confirm(msg)) return;
      await api('/api/transactions/' + t.id, { method: 'DELETE' });
      toast('Transaksi dihapus');
    }
    dlg.close();
    await loadPeriods();
    render();
  } catch (e) { fail(e); }
});

// ================= upload =================
const drop = $('#drop'), fileInput = $('#files');
const dropDefault = $('#drop-text').innerHTML;
const updateDropText = () => {
  $('#drop-text').innerHTML = fileInput.files.length ? [...fileInput.files].map((f) => esc(f.name)).join('<br>') : dropDefault;
};
fileInput.addEventListener('change', updateDropText);
['dragenter', 'dragover'].forEach((ev) => drop.addEventListener(ev, (e) => { e.preventDefault(); drop.classList.add('over'); }));
['dragleave', 'drop'].forEach((ev) => drop.addEventListener(ev, (e) => { e.preventDefault(); drop.classList.remove('over'); }));
drop.addEventListener('drop', (e) => { fileInput.files = e.dataTransfer.files; updateDropText(); });

$('#upload-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  if (!fileInput.files.length) return toast('Pilih file PDF dulu');
  const fd = new FormData();
  [...fileInput.files].forEach((f) => fd.append('file', f));
  fd.append('password', $('#pw').value);
  const out = $('#upload-result'), btn = e.submitter;
  btn.disabled = true;
  out.innerHTML = '<p class="muted">Memproses…</p>';
  try {
    const results = await api('/api/upload', { method: 'POST', body: fd });
    out.innerHTML = results.map((r) => r.ok ? `
      <div class="result ok"><b>✓ ${monthLabel(r.result.period_start.slice(0, 7))}</b> · ${esc(r.file)}<br>
        ${r.result.inserted} transaksi disimpan${r.result.duplicates ? `, ${r.result.duplicates} sudah ada` : ''}, ${r.result.categorized} otomatis dikategorikan.</div>` : `
      <div class="result err"><b>✗ ${esc(r.file)}</b><br>${esc(r.error)}${r.problems ? `<ul>${r.problems.map((p) => `<li>${esc(p)}</li>`).join('')}</ul>` : ''}</div>`).join('');
    fileInput.value = '';
    updateDropText();
    await loadPeriods();
    renderStatements();
  } catch (err) {
    out.innerHTML = `<div class="result err">${esc(err.message)}</div>`;
  } finally {
    btn.disabled = false;
  }
});

async function renderStatements() {
  const list = await api('/api/statements');
  $('#statements').innerHTML = list.map((s) => `<div class="li">
      <div class="grow"><div>${monthLabel(s.period_start.slice(0, 7))} · ${esc(s.account_no)}</div>
        <div class="meta">${s.stored} transaksi · masuk ${fmt(s.total_in)} · keluar ${fmt(-s.total_out)} · saldo akhir ${fmt(s.closing_balance)}</div></div>
      <button class="ghost danger" data-del-st="${s.id}">Hapus</button></div>`).join('') || '<p class="muted">Belum ada.</p>';
  $$('[data-del-st]').forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('Hapus mutasi ini beserta semua transaksinya (termasuk catatan yang sudah diberikan)?')) return;
    await api('/api/statements/' + b.dataset.delSt, { method: 'DELETE' }).catch(fail);
    await loadPeriods();
    renderStatements();
  }));
}

// ================= pengaturan =================
const DIR = { any: 'masuk & keluar', in: 'masuk', out: 'keluar' };
const KIND = { expense: 'Pengeluaran', income: 'Pemasukan', transfer: 'Transfer' };
async function renderSettings() {
  await loadCategories();
  // Periode
  const st = state.settings, f = $('#period-form');
  $(`input[name=mode][value="${st.period_mode}"]`, f).checked = true;
  f.day.value = st.period_mode === 'day' ? st.period_day : f.day.value;
  f.category.options[0].textContent = '— Hanya yang ditandai manual —';
  f.category.value = st.period_category_id ?? '';

  const rules = await api('/api/rules');
  const look = Object.fromEntries(state.categories.map((c) => [c.id, c]));
  $('#rules').innerHTML = rules.map((r) => `<div class="li">
      <div class="grow"><div><code>${esc(r.pattern)}</code> → ${look[r.category_id]?.icon || ''} ${esc(r.category_name || '—')}</div>
        <div class="meta">${DIR[r.direction]}${r.note ? ' · catatan: ' + esc(r.note) : ''} · ${r.matches} transaksi</div></div>
      <button class="ghost danger" data-del-rule="${r.id}" aria-label="Hapus aturan">✕</button></div>`).join('');
  $$('[data-del-rule]').forEach((b) => b.addEventListener('click', async () => {
    await api('/api/rules/' + b.dataset.delRule, { method: 'DELETE' }).catch(fail);
    renderSettings().catch(fail);
  }));

  // Kategori: ikon (emoji) & warna bisa diubah langsung.
  $('#cats').innerHTML = state.categories.map((c) => `<div class="cat-edit" data-id="${c.id}">
      <input class="emoji" value="${esc(c.icon)}" maxlength="8" aria-label="Ikon ${esc(c.name)}">
      <input type="color" value="${esc(c.color || '#8a8f98')}" aria-label="Warna ${esc(c.name)}">
      <div><div>${esc(c.name)}</div><div class="meta">${KIND[c.kind]} · ${c.count} transaksi</div></div>
      <button class="ghost danger" data-del-cat="${c.id}" aria-label="Hapus kategori">✕</button></div>`).join('');
  $$('.cat-edit').forEach((row) => {
    const save = (body) => send('PATCH', '/api/categories/' + row.dataset.id, body).then(() => toast('Kategori disimpan')).catch(fail);
    $('.emoji', row).addEventListener('change', (e) => save({ icon: e.target.value }));
    $('input[type=color]', row).addEventListener('change', (e) => save({ color: e.target.value }));
  });
  $$('[data-del-cat]').forEach((b) => b.addEventListener('click', async () => {
    if (!confirm('Hapus kategori ini? Transaksinya jadi "belum ada kategori" dan aturannya ikut terhapus.')) return;
    await api('/api/categories/' + b.dataset.delCat, { method: 'DELETE' }).catch(fail);
    renderSettings().catch(fail);
  }));
}
$('#period-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const f = e.target, mode = $('input[name=mode]:checked', f).value;
  try {
    await send('PUT', '/api/settings', {
      period_mode: mode,
      period_day: mode === 'day' ? +f.day.value : 1,
      period_category_id: f.category.value ? +f.category.value : null,
    });
    loadPeriods.done = false; // pilih periode terbaru dengan aturan baru
    await loadPeriods();
    toast(`Periode disimpan · ${state.periods.length} periode`);
  } catch (err) { fail(err); }
});
$('#cat-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  try { await send('POST', '/api/categories', { name: f.get('name'), kind: f.get('kind') }); e.target.reset(); renderSettings(); } catch (err) { fail(err); }
});
$('#rule-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  try {
    const r = await send('POST', '/api/rules', { pattern: f.get('pattern'), direction: f.get('direction'), category_id: +f.get('category_id'), note: f.get('note') });
    toast(`Aturan disimpan · ${r.categorized} transaksi terkategori`);
    e.target.reset();
    renderSettings();
  } catch (err) { fail(err); }
});
$('#reapply').addEventListener('click', async () => {
  try { const r = await api('/api/rules/reapply', { method: 'POST' }); toast(`${r.categorized} transaksi dikategorikan ulang`); renderSettings(); } catch (e) { fail(e); }
});

// ================= init =================
(async () => {
  try {
    const me = await api('/api/me');
    $('#me').textContent = me.username;
    await Promise.all([loadPeriods(), loadCategories()]);
    setTab(location.hash.slice(1));
  } catch (e) { fail(e); }
})();
