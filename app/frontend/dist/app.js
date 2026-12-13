'use strict';

const api = () => window.go.main.App;
const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

const state = {
  status: null,
  view: 'changes',
  unsaved: [],
  history: [],
  selected: null,
  mode: 'changed',
  selStrips: new Set(),   // "strip:ch/03", "file:presets/X.chn"
  selSections: new Set(), // "EQ", "Fader & mute", ...
  dsel: { strips: new Set(), sections: new Set() }, // picks in a backup's details
  typeTab: {},            // strip type shown in each tag bar
  pendingNote: '',
};

// ---------- X32 colours ----------
const COLORS = { OFF: '#5b5f66', RD: '#ef5350', GN: '#4caf50', YE: '#fdd835', BL: '#42a5f5', MG: '#e040fb', CY: '#26c6da', WH: '#eceff1' };
function stripColor(code) {
  const base = (code || 'WH').replace(/i$/, '');
  return COLORS[base] || COLORS.WH;
}
function scribble(g) {
  const inverted = /i$/.test(g.color || '');
  const c = stripColor(g.color);
  const style = inverted ? `color:${c};background:#0c0d0f;border-color:${c}` : `background:${c};color:#111;border-color:${c}`;
  const num = [g.kind, g.number].filter(Boolean).join(' ');
  return `<div class="scribble" style="${style}">
      <div class="scribble-num">${esc(num)}</div>
      <div class="scribble-name">${esc(g.name || '—')}</div>
    </div>`;
}

// ---------- formatting ----------
function when(iso) {
  const d = new Date(iso);
  return {
    date: d.toLocaleDateString(undefined, { weekday: 'short', year: 'numeric', month: 'short', day: 'numeric' }),
    time: d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' }),
    rel: relative(d),
  };
}
function relative(d) {
  const s = (Date.now() - d.getTime()) / 1000;
  if (s < 90) return 'just now';
  if (s < 3600) return `${Math.round(s / 60)} min ago`;
  if (s < 86400) return `${Math.round(s / 3600)} h ago`;
  const days = Math.round(s / 86400);
  if (days < 14) return `${days} day${days === 1 ? '' : 's'} ago`;
  if (days < 60) return `${Math.round(days / 7)} weeks ago`;
  if (days < 365) return `${Math.round(days / 30)} months ago`;
  return `${(days / 365).toFixed(1)} years ago`;
}
function plural(n, word) { return `${n} ${word}${n === 1 ? '' : 's'}`; }
function errText(e) { return typeof e === 'string' ? e : (e && e.message) || String(e); }

// ---------- toasts, progress, dialogs ----------
function toast(msg, kind = 'ok', ms = 5000) {
  const el = document.createElement('div');
  el.className = `toast ${kind}`;
  el.textContent = msg;
  $('#toasts').append(el);
  setTimeout(() => el.remove(), ms);
}

let busyCount = 0;
async function busy(label, fn) {
  busyCount++;
  const p = $('#progress');
  p.hidden = false;
  $('.progress-label', p).textContent = label;
  $('.progress-fill', p).style.width = '';
  p.classList.add('indeterminate');
  document.body.classList.add('busy');
  try {
    return await fn();
  } finally {
    if (--busyCount === 0) {
      p.hidden = true;
      document.body.classList.remove('busy');
    }
  }
}

function dialog(html, { onOpen } = {}) {
  const d = $('#dialog');
  d.innerHTML = html;
  return new Promise((resolve) => {
    d.onclose = () => resolve(d.returnValue || '');
    $$('[data-close]', d).forEach((b) => b.addEventListener('click', (ev) => {
      ev.preventDefault();
      d.close(b.dataset.close);
    }));
    d.showModal();
    if (onOpen) onOpen(d);
  });
}

async function confirmBox(title, body, okLabel = 'OK', danger = false) {
  const r = await dialog(`
    <form method="dialog" class="dlg">
      <h2>${esc(title)}</h2>
      <div class="dlg-body">${body}</div>
      <div class="dlg-actions">
        <button data-close="cancel" class="ghost">Cancel</button>
        <button data-close="ok" class="${danger ? 'danger' : 'primary'}">${esc(okLabel)}</button>
      </div>
    </form>`);
  return r === 'ok';
}

// ---------- status bar ----------
async function refreshStatus() {
  state.status = await api().Status();
  renderStatus();
}

function renderStatus(net) {
  const s = state.status;
  const badge = $('#badge');
  badge.hidden = !s.unsaved;
  badge.textContent = s.unsaved;
  const el = $('#sync');
  if (s.repoError) {
    el.className = 'sync bad';
    el.innerHTML = esc(s.repoError);
    return;
  }
  const sync = net || s.sync;
  const parts = [];
  let cls = 'good';
  if (sync.branch && sync.branch !== 'main') {
    cls = 'bad';
    parts.push(`<span>On branch “${esc(sync.branch)}”, not main. Ask for help.</span>`);
  }
  if (sync.ahead > 0) {
    cls = 'warn';
    parts.push(`<span>${plural(sync.ahead, 'backup')} not uploaded yet</span><button class="small" id="btn-upload">Upload now</button>`);
  }
  if (sync.behind > 0) {
    cls = 'warn';
    parts.push(`<span>${plural(sync.behind, 'newer backup')} on GitHub</span><button class="small" id="btn-pull">Get them</button>`);
  }
  if (sync.error) {
    cls = 'bad';
    parts.push(`<span>${esc(sync.error)}</span>`);
  }
  if (!parts.length) parts.push(`<span>✓ Up to date with GitHub</span>`);
  parts.push(`<button class="small ghost" id="btn-check" title="Check GitHub for newer backups">↻</button>`);
  el.className = `sync ${cls}`;
  el.innerHTML = parts.join('');
  $('#btn-upload')?.addEventListener('click', upload);
  $('#btn-pull')?.addEventListener('click', getLatest);
  $('#btn-check')?.addEventListener('click', checkGitHub);
}

async function checkGitHub() {
  try {
    const net = await api().CheckGitHub();
    state.status.sync = net;
    renderStatus(net);
  } catch (e) {
    toast(errText(e), 'bad');
  }
}

async function upload() {
  const r = await busy('Uploading to GitHub…', () => api().Upload());
  if (r.uploaded) toast('Uploaded to GitHub ✓');
  else showUploadProblem(r);
  await refreshStatus();
}

async function getLatest() {
  try {
    await busy('Getting the latest backups…', () => api().GetLatest());
    toast('Up to date ✓');
    await reloadAll();
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
}

function showUploadProblem(r) {
  dialog(`
    <form method="dialog" class="dlg">
      <h2>${r.conflict ? 'Saved, but not uploaded' : 'Saved on this computer only'}</h2>
      <div class="dlg-body"><p>${esc(r.uploadError)}</p>
      ${r.conflict ? '' : '<p>Your backup is safe on this computer. Press <b>Upload now</b> at the top once the problem is fixed.</p>'}</div>
      <div class="dlg-actions"><button data-close="ok" class="primary">OK</button></div>
    </form>`);
}

// ---------- change rendering (shared by Unsaved and History) ----------
const SECTION_ORDER = ['Scene', 'Name & color', 'Input', 'Preamp', 'Delay', 'Gate', 'Compressor', 'Insert', 'EQ', 'Fader & mute', 'Sends', 'Groups', 'Automix', 'Effect', 'Stereo links', 'Outputs', 'Console setup'];
const FOLD_AT = 8;

function changeRow(c) {
  const arrow = c.trend === 'up' ? '▲' : c.trend === 'down' ? '▼' : '';
  const delta = c.delta || '';
  const flag = /MUTED/.test(c.after) ? ' muted' : '';
  return `<tr class="chg${flag}">
    <th scope="row">${esc(c.label)}</th>
    <td class="before">${esc(c.before)}</td>
    <td class="arrow" aria-hidden="true">→</td>
    <td class="after">${esc(c.after)}</td>
    <td class="delta ${c.trend || ''}">${arrow ? `<span>${arrow}</span> ` : ''}${esc(delta)}</td>
  </tr>`;
}

function groupCard(g, opts = {}) {
  const bySection = new Map();
  for (const c of g.changes) {
    if (!bySection.has(c.section)) bySection.set(c.section, []);
    bySection.get(c.section).push(c);
  }
  const sections = [...bySection.keys()].sort((a, b) => {
    const ia = SECTION_ORDER.indexOf(a), ib = SECTION_ORDER.indexOf(b);
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib);
  });
  let rows = 0;
  const body = sections.map((s) => {
    const list = bySection.get(s);
    const secFolded = rows >= FOLD_AT ? ' folded' : '';
    const html = list.map((c) => {
      rows++;
      return changeRow(c).replace('<tr class="chg', `<tr class="chg${rows > FOLD_AT ? ' folded' : ''}`);
    }).join('');
    return `<tbody><tr class="sec${secFolded}"><td colspan="5">${esc(s)}</td></tr>${html}</tbody>`;
  }).join('');
  const more = rows > FOLD_AT ? `<button class="link more">Show all ${rows} changes</button>` : '';
  const eq = (g.eqBefore || g.eqAfter) ? window.eqGraph(g.eqBefore, g.eqAfter, stripColor(g.color)) : '';
  const search = [g.kind, g.number, g.name, ...g.changes.map((c) => c.label)].join(' ').toLowerCase();
  return `<article class="card" data-search="${esc(search)}">
      ${scribble(g)}
      <div class="card-main">
        <table class="changes"><colgroup><col class="c-label"><col class="c-before"><col class="c-arrow"><col class="c-after"><col class="c-delta"></colgroup>${body}</table>
        ${more}
      </div>
      ${eq ? `<div class="card-eq">${eq}</div>` : ''}
    </article>`;
}

function fileBlock(fd, { actions = '' } = {}) {
  const statusText = { added: 'New file', deleted: 'Deleted', renamed: `Renamed from ${fd.oldPath}`, modified: '' }[fd.status] || '';
  const cards = fd.groups.length
    ? fd.groups.map((g) => groupCard(g)).join('')
    : `<p class="muted pad">${fd.kind === 'other' ? 'Not an X32 file.' : 'Only spacing or line order changed. No settings are different.'}</p>`;
  return `<section class="file" data-path="${esc(fd.path)}">
      <header class="file-head">
        <h2>${esc(fd.title)}</h2>
        ${statusText ? `<span class="tag">${esc(statusText)}</span>` : ''}
        <span class="muted">${plural(fd.count, 'setting')} changed</span>
        <span class="spacer"></span>
        ${actions}
      </header>
      ${cards}
    </section>`;
}

function wireCards(root) {
  $$('.more', root).forEach((b) => b.addEventListener('click', () => {
    b.closest('.card').classList.add('unfolded');
    b.remove();
  }));
}

function applyFind(root, q) {
  q = q.trim().toLowerCase();
  $$('.card', root).forEach((c) => { c.hidden = q && !c.dataset.search.includes(q); });
}

// ---------- Unsaved changes view ----------
async function loadUnsaved() {
  const body = $('#changes-body');
  try {
    state.unsaved = await api().UnsavedChanges();
  } catch (e) {
    body.innerHTML = `<div class="notice bad">${esc(errText(e))}</div>`;
    return;
  }
  const has = state.unsaved.length > 0;
  $('#btn-save').disabled = !has;
  $('#btn-discard-all').disabled = !has;
  if (!has) {
    body.innerHTML = `<div class="empty big">
        <div class="empty-icon">✓</div>
        <p>Everything is backed up.</p>
        <p class="muted">Bring in new files from the <a href="#" data-goto="usb">USB stick</a>, or edit the files in the baseline folder, and changes will show up here.</p>
      </div>`;
    $$('[data-goto]', body).forEach((a) => a.addEventListener('click', (e) => { e.preventDefault(); show(a.dataset.goto); }));
    return;
  }
  body.innerHTML = state.unsaved.map((fd) => fileBlock(fd, {
    actions: `<button class="small ghost danger" data-discard="${esc(fd.path)}">Undo changes to this file</button>`,
  })).join('');
  wireCards(body);
  applyFind(body, $('#changes-find').value);
  $$('[data-discard]', body).forEach((b) => b.addEventListener('click', () => discard([b.dataset.discard])));
}

async function discard(paths) {
  const what = paths.length ? `<p>Undo all unsaved changes to <b>${esc(paths.join(', '))}</b>?</p>` : '<p>Undo <b>all</b> unsaved changes?</p>';
  const ok = await confirmBox('Undo changes?', `${what}<p>Files go back to how they were in the last backup. This can't be undone.</p>`, 'Undo changes', true);
  if (!ok) return;
  try {
    await api().DiscardChanges(paths);
    toast('Changes undone');
    state.pendingNote = '';
  } catch (e) {
    toast(errText(e), 'bad');
  }
  await reloadAll();
}

async function saveBackup() {
  const s = state.status;
  const people = s.people || [];
  const last = s.lastPerson || '';
  const total = state.unsaved.reduce((n, f) => n + f.count, 0);
  const files = state.unsaved.map((f) => f.title).join(', ');
  const result = await dialog(`
    <form method="dialog" class="dlg" id="save-form">
      <h2>Save backup</h2>
      <div class="dlg-body">
        <p class="muted">${plural(total, 'setting')} changed in ${esc(files)}.</p>
        <fieldset class="who">
          <legend>Who's saving this?</legend>
          <div class="chips">
            ${people.map((p) => `<label class="chip"><input type="radio" name="who" value="${esc(p)}" ${p === last ? 'checked' : ''}><span>${esc(p)}</span></label>`).join('')}
            <label class="chip"><input type="radio" name="who" value="__new" ${people.length ? '' : 'checked'}><span>Someone new…</span></label>
          </div>
          <input id="who-new" placeholder="Your name" ${people.length ? 'hidden' : ''} autocomplete="off">
        </fieldset>
        <label class="field"><span>What did you change? <span class="muted">(optional)</span></span>
          <textarea id="note" rows="3" autofocus placeholder="e.g. Brighter vocals, new bass preset for David">${esc(state.pendingNote)}</textarea>
        </label>
        <p id="save-err" class="err" hidden></p>
      </div>
      <div class="dlg-actions">
        <button data-close="cancel" class="ghost">Cancel</button>
        <button id="save-go" class="primary">Save &amp; upload</button>
      </div>
    </form>`, {
    onOpen: (d) => {
      const newInput = $('#who-new', d);
      $$('input[name=who]', d).forEach((r) => r.addEventListener('change', () => {
        newInput.hidden = r.value !== '__new';
        if (!newInput.hidden) newInput.focus();
      }));
      $('#save-go', d).addEventListener('click', (ev) => {
        ev.preventDefault();
        const sel = $('input[name=who]:checked', d);
        const who = sel && sel.value !== '__new' ? sel.value : newInput.value.trim();
        if (!who) {
          const err = $('#save-err', d);
          err.hidden = false;
          err.textContent = 'Please pick or type your name.';
          return;
        }
        d.dataset.who = who;
        d.dataset.note = $('#note', d).value;
        d.close('save');
      });
    },
  });
  if (result !== 'save') return;
  const d = $('#dialog');
  try {
    const r = await busy('Saving backup…', () => api().SaveBackup(d.dataset.who, d.dataset.note));
    state.pendingNote = '';
    if (r.uploaded) toast('Backup saved and uploaded to GitHub ✓');
    else showUploadProblem(r);
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
  await reloadAll();
}

// ---------- History view ----------
//
// Tags: one for every strip or preset (“where”) and every setting area
// (“what”) that changed. Picked tags in the same row are alternatives;
// picks in both rows must both match. The bar at the top filters the list
// of backups; the bar in a backup's details narrows what's shown of it.

const STRIP_GROUPS = [
  ['Inputs', ['Ch']], ['Aux in', ['Aux In']], ['FX returns', ['FX Return']], ['Buses', ['Bus']],
  ['Matrices', ['Matrix']], ['Mains', ['Main LR', 'Mono / Center']], ['DCAs', ['DCA']],
  ['Effects', ['FX']], ['Presets', ['Preset']], ['Console', []],
];
const SECTION_GROUPS = [
  ['Processing', ['Input', 'Preamp', 'Delay', 'Gate', 'Compressor', 'Insert', 'EQ']],
  ['Mix', ['Fader & mute', 'Sends', 'Groups', 'Automix']],
  ['Setup', []],
];
// Which group something belongs to; the last group takes everything else.
function groupOf(groups, v) {
  return (groups.find(([, members]) => members.includes(v)) || groups[groups.length - 1])[0];
}

function rgb(hex) { return [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)); }
function tint(hex, a) { return `rgba(${rgb(hex).join(',')},${a})`; }
// Dark text on light strip colours, white on dark ones.
function inkFor(hex) {
  const [r, g, b] = rgb(hex);
  return (0.299 * r + 0.587 * g + 0.114 * b) / 255 > 0.5 ? '#111' : '#fff';
}

function touchTitle(t) {
  if (t.kind === 'Preset') return `Preset ${t.name}`;
  return [t.kind, t.number, t.name].filter(Boolean).join(' ');
}
// Tag text inside its group: ["3", "Keys"], ["Main LR", ""], ["", "Vox - Kirstie"].
function tagText(t) {
  if (t.kind === 'Preset') return ['', t.name];
  if (t.number) return [t.number, t.name];
  return [t.kind, t.name === t.kind ? '' : t.name];
}
const presetName = (path) => path.split('/').pop().replace(/\.[^.]+$/, '');
const numOf = (t) => parseInt(t.number, 10) || 0;
const sectionRank = (s) => { const i = SECTION_ORDER.indexOf(s); return i < 0 ? 99 : i; };

function selLabel(sel, info) {
  const strips = [...sel.strips].map((k) => (info.has(k) ? touchTitle(info.get(k)) : k)).join(' or ');
  const secs = [...sel.sections].join(' or ');
  return strips && secs ? `${strips} (${secs})` : strips || secs;
}

// Draws a tag bar into el. o: {strips: [{key, kind, number, name, color, n}],
// sections: [{sec, n}], sel: {strips, sections}, unit, status, bar, onChange}.
function renderTagBar(el, o) {
  const stripTag = (t) => {
    const on = o.sel.strips.has(t.key);
    const c = stripColor(t.color);
    const [num, name] = tagText(t);
    return `<button class="ftag strip${on ? ' on' : ''}" data-key="${esc(t.key)}" aria-pressed="${on}" ${!t.n && !on ? 'disabled' : ''}
        style="--c:${c};--ink:${inkFor(c)};--tint:${tint(c, 0.22)};--edge:${tint(c, 0.6)}"
        title="${esc(touchTitle(t))}: ${plural(t.n, o.unit)}">${num ? `<b>${esc(num)}</b>` : ''}${name ? `<span>${esc(name)}</span>` : ''}<i>${t.n}</i></button>`;
  };
  const secTag = (s) => {
    const on = o.sel.sections.has(s.sec);
    return `<button class="ftag sec${on ? ' on' : ''}" data-sec="${esc(s.sec)}" aria-pressed="${on}" ${!s.n && !on ? 'disabled' : ''}
        title="${esc(s.sec)}: ${plural(s.n, o.unit)}">${esc(s.sec)}<i>${s.n}</i></button>`;
  };
  // [[group name, sorted items]] for the groups that have any.
  const grouped = (items, groups, which, sort) => {
    const by = new Map(groups.map(([g]) => [g, []]));
    items.forEach((x) => by.get(groupOf(groups, which(x))).push(x));
    return [...by].filter(([, list]) => list.length).map(([g, list]) => [g, list.sort(sort)]);
  };

  // Strips: one type at a time (there can be ~100), chosen with tabs that
  // show how many tags each type has and how many of them are picked.
  const types = grouped(o.strips, STRIP_GROUPS, (t) => t.kind,
    (a, b) => numOf(a) - numOf(b) || touchTitle(a).localeCompare(touchTitle(b)));
  const picks = (list) => list.filter((t) => o.sel.strips.has(t.key)).length;
  let active = state.typeTab[o.bar];
  if (!types.some(([g]) => g === active)) active = (types.find(([, l]) => picks(l)) || types[0] || [])[0];
  const tabs = types.map(([g, list]) => {
    const p = picks(list);
    return `<button class="tb-tab${g === active ? ' active' : ''}" data-type="${esc(g)}" role="tab" aria-selected="${g === active}">${esc(g)}<i>${list.length}</i>${p ? `<b class="pk">✓${p > 1 ? ` ${p}` : ''}</b>` : ''}</button>`;
  }).join('');
  const shown = (types.find(([g]) => g === active) || [, []])[1];

  const sections = grouped(o.sections, SECTION_GROUPS, (s) => s.sec,
    (a, b) => sectionRank(a.sec) - sectionRank(b.sec) || a.sec.localeCompare(b.sec))
    .map(([g, list]) => `<div class="tb-group"><span class="tb-sub">${esc(g)}</span>${list.map(secTag).join('')}</div>`).join('');

  el.innerHTML = `
    <div class="hf-row"><span class="hf-label">Channels</span>
      <div>${types.length ? `<div class="tb-tabs" role="tablist">${tabs}</div><div class="tb-group">${shown.map(stripTag).join('')}</div>` : '<span class="muted">None</span>'}</div></div>
    <div class="hf-row"><span class="hf-label">Settings</span><div class="tb-groups">${sections || '<span class="muted">None</span>'}</div></div>
    <div class="hf-status">${o.status}</div>`;
  $$('.tb-tab', el).forEach((b) => b.addEventListener('click', () => { state.typeTab[o.bar] = b.dataset.type; renderTagBar(el, o); }));

  const toggle = (set, k) => { if (set.has(k)) set.delete(k); else set.add(k); o.onChange(); };
  $$('.ftag.strip', el).forEach((b) => b.addEventListener('click', () => toggle(o.sel.strips, b.dataset.key)));
  $$('.ftag.sec', el).forEach((b) => b.addEventListener('click', () => toggle(o.sel.sections, b.dataset.sec)));
}

// ----- the backup list and its tag bar -----

// The parts of a touched strip that match the picks (none: no match).
function matchedParts(t, strips = state.selStrips, sections = state.selSections) {
  if (strips.size && !strips.has(t.key)) return [];
  return sections.size ? t.parts.filter((p) => sections.has(p.section)) : t.parts;
}
function entryMatches(h, strips, sections) {
  if (!strips.size && !sections.size) return true;
  return h.touched.some((t) => matchedParts(t, strips, sections).length);
}
const filtering = () => state.selStrips.size + state.selSections.size > 0;

async function loadHistory() {
  const list = $('#history-items');
  if (!state.history.length) list.innerHTML = '<li class="muted pad">Loading…</li>';
  try {
    state.history = await api().History('', 300);
  } catch (e) {
    list.innerHTML = `<li class="notice bad">${esc(errText(e))}</li>`;
    return;
  }
  renderHistory();
}

function renderTopBar(shown) {
  const info = new Map();
  const secs = new Set();
  for (const h of state.history) {
    for (const t of h.touched) {
      if (!info.has(t.key)) info.set(t.key, t); // newest name wins
      t.parts.forEach((p) => secs.add(p.section));
    }
  }
  state.stripInfo = info;
  // Forget picks that no longer exist (e.g. after switching folders).
  for (const k of state.selStrips) if (!info.has(k)) state.selStrips.delete(k);
  for (const k of state.selSections) if (!secs.has(k)) state.selSections.delete(k);

  // A tag's count: backups that changed it, given what's picked in the other row.
  const count = (strips, sections) => state.history.filter((h) => entryMatches(h, strips, sections)).length;
  const bar = $('#history-filters');
  renderTagBar(bar, {
    strips: [...info.values()].map((t) => ({ ...t, n: count(new Set([t.key]), state.selSections) })),
    sections: [...secs].map((sec) => ({ sec, n: count(state.selStrips, new Set([sec])) })),
    sel: { strips: state.selStrips, sections: state.selSections },
    unit: 'backup',
    bar: 'top',
    onChange: renderHistory,
    status: filtering()
      ? `<span>Showing <b>${shown}</b> of ${plural(state.history.length, 'backup')}: the ones that changed <b>${esc(selLabel({ strips: state.selStrips, sections: state.selSections }, info))}</b></span><button class="link clear">Clear filters</button>`
      : '<span class="muted">Click channels and settings to show only the backups that changed them.</span>',
  });
  $('.clear', bar)?.addEventListener('click', () => { state.selStrips.clear(); state.selSections.clear(); renderHistory(); });
}

function renderHistory() {
  const shown = state.history.map((h, i) => [h, i]).filter(([h]) => entryMatches(h, state.selStrips, state.selSections));
  renderTopBar(shown.length);
  const list = $('#history-items');
  if (!state.history.length) {
    list.innerHTML = '<li class="muted pad">No backups yet.</li>';
  } else if (!shown.length) {
    list.innerHTML = '<li class="muted pad">No backups changed this.</li>';
  } else {
    list.innerHTML = shown.map(([h, i]) => {
      const t = when(h.when);
      const note = h.subject.replace(/^Backup \d{4}-\d\d-\d\d \d\d:\d\d( — )?/, '');
      const lines = h.touched
        .map((x) => [x, matchedParts(x)])
        .filter(([, parts]) => parts.length)
        .map(([x, parts]) => `${touchTitle(x)}: ${parts.map((p) => p.text).join(', ')}`);
      const hl = lines.length > 4 ? [...lines.slice(0, 3), `…and ${lines.length - 3} more`] : lines;
      return `<li><button class="entry ${state.selected === h.hash ? 'sel' : ''}" data-i="${i}">
          <div class="entry-top"><b>${esc(t.date)}</b><span class="muted">${esc(t.time)}</span>${h.localOnly ? '<span class="tag warn">not uploaded</span>' : ''}</div>
          <div class="entry-who">${esc(h.author)} <span class="muted">· ${esc(t.rel)}</span></div>
          ${note ? `<div class="entry-note">${esc(note)}</div>` : ''}
          <ul class="entry-hl">${hl.map((x) => `<li>${esc(x)}</li>`).join('')}</ul>
        </button></li>`;
    }).join('');
  }
  $$('.entry', list).forEach((b) => b.addEventListener('click', () => selectEntry(state.history[+b.dataset.i])));

  const keep = shown.find(([h]) => h.hash === state.selected);
  if (keep) {
    selectEntry(keep[0], state.mode);
  } else {
    state.selected = null;
    $('#history-detail').innerHTML = '<div class="empty">Pick a backup on the left to see what changed.</div>';
  }
}

// ----- one backup's details and its tag bar -----

// Every changed setting in a diff, with the strip (or preset) it belongs to.
function diffItems(diff) {
  const strips = new Map();
  const items = [];
  for (const fd of diff) {
    for (const g of fd.groups) {
      const t = fd.kind === 'baseline'
        ? { key: `strip:${g.id}`, kind: g.kind, number: g.number, name: g.name, color: g.color }
        : { key: `file:${fd.path}`, kind: 'Preset', number: '', name: presetName(fd.path), color: g.color };
      if (!strips.has(t.key)) strips.set(t.key, t);
      g.changes.forEach((c) => items.push({ key: t.key, section: c.section }));
    }
  }
  return { strips, items };
}

// Narrow a diff to the picked strips and settings.
function narrow(diff, sel) {
  const S = sel.sections;
  return diff
    .map((fd) => {
      const groups = fd.groups
        .filter((g) => !sel.strips.size || sel.strips.has(fd.kind === 'baseline' ? `strip:${g.id}` : `file:${fd.path}`))
        .map((g) => {
          if (!S.size) return g;
          const eq = S.has('EQ');
          return { ...g, changes: g.changes.filter((c) => S.has(c.section)), eqBefore: eq ? g.eqBefore : null, eqAfter: eq ? g.eqAfter : null };
        })
        .filter((g) => g.changes.length);
      return { ...fd, groups, count: groups.reduce((n, g) => n + g.changes.length, 0) };
    })
    .filter((fd) => fd.groups.length);
}

// seed: start the details' picks from the top bar's (only when the backup or
// the top picks changed, so a reload doesn't throw away picks made here).
async function selectEntry(h, mode = 'changed', { seed = true } = {}) {
  state.selected = h.hash;
  state.mode = mode;
  const seedKey = [h.hash, ...state.selStrips, '|', ...state.selSections].join('\n');
  if (seed && seedKey !== state.dseedKey) {
    state.dseedKey = seedKey;
    state.dsel = { strips: new Set(state.selStrips), sections: new Set(state.selSections) };
  }
  $$('.entry').forEach((b) => b.classList.toggle('sel', state.history[+b.dataset.i]?.hash === h.hash));
  const t = when(h.when);
  const box = $('#history-detail');
  const note = h.subject.replace(/^Backup \d{4}-\d\d-\d\d \d\d:\d\d( — )?/, '');
  box.innerHTML = `
    <div class="detail-head">
      <div>
        <h1>${esc(t.date)} <span class="muted">${esc(t.time)}</span></h1>
        <p class="sub">Saved by <b>${esc(h.author)}</b>${h.account && h.account !== h.author ? ` <span class="muted">(${esc(h.account)})</span>` : ''}</p>
        ${note ? `<p class="note">${esc(note)}</p>` : ''}
        ${h.body ? `<p class="note muted">${esc(h.body)}</p>` : ''}
      </div>
      <div class="actions">
        <button id="btn-restore" class="primary">Roll back to this…</button>
      </div>
    </div>
    <div class="tabs" role="tablist">
      <button role="tab" data-mode="changed" class="${mode === 'changed' ? 'active' : ''}">What this backup changed</button>
      <button role="tab" data-mode="now" class="${mode === 'now' ? 'active' : ''}">Difference from now</button>
    </div>
    <div id="detail-tags" class="tagbar detail-tags" hidden></div>
    <div class="toolbar"><input id="detail-find" type="search" placeholder="Find a channel, bus or setting…" aria-label="Filter changes"></div>
    <div id="detail-body" class="muted pad">Loading…</div>`;
  $$('.tabs button', box).forEach((b) => b.addEventListener('click', () => selectEntry(h, b.dataset.mode, { seed: false })));
  $('#btn-restore', box).addEventListener('click', () => restore(h));
  $('#detail-find', box).addEventListener('input', (e) => applyFind($('#detail-body'), e.target.value));

  let diff;
  try {
    diff = mode === 'now' ? await api().CompareToNow(h.hash) : await api().BackupDiff(h.hash);
  } catch (e) {
    $('#detail-body').innerHTML = `<div class="notice bad">${esc(errText(e))}</div>`;
    return;
  }
  if (state.selected !== h.hash || state.mode !== mode) return;
  state.detail = { h, mode, diff };
  renderDetail();
}

function renderDetail() {
  const { mode, diff } = state.detail;
  const sel = state.dsel;
  const body = $('#detail-body');
  const bar = $('#detail-tags');
  body.className = '';
  const { strips, items } = diffItems(diff);
  if (!items.length) {
    bar.hidden = true;
    body.innerHTML = `<div class="empty">${mode === 'now' ? 'The current files are the same as this backup.' : 'No baseline or preset changes in this backup.'}</div>`;
    return;
  }
  // Picks that aren't in this backup keep their tag, so they can be unpicked.
  const info = new Map([...(state.stripInfo || []), ...strips]);
  for (const k of [...sel.strips]) {
    if (!strips.has(k)) { if (info.has(k)) strips.set(k, info.get(k)); else sel.strips.delete(k); }
  }
  const secs = new Set([...items.map((i) => i.section), ...sel.sections]);
  const none = new Set();
  const match = (i, S, X) => (!S.size || S.has(i.key)) && (!X.size || X.has(i.section));
  const shown = items.filter((i) => match(i, sel.strips, sel.sections)).length;
  const picked = sel.strips.size + sel.sections.size > 0;
  const label = selLabel(sel, info);

  bar.hidden = false;
  renderTagBar(bar, {
    strips: [...strips.values()].map((t) => ({ ...t, n: items.filter((i) => i.key === t.key && match(i, none, sel.sections)).length })),
    sections: [...secs].map((sec) => ({ sec, n: items.filter((i) => i.section === sec && match(i, sel.strips, none)).length })),
    sel,
    unit: 'change',
    bar: 'detail',
    onChange: renderDetail,
    status: picked
      ? `<span>Showing <b>${shown}</b> of ${plural(items.length, 'change')}: <b>${esc(label)}</b></span><button class="link clear">Show all</button>`
      : `<span class="muted">${plural(items.length, 'change')}${mode === 'now' ? ' since this backup' : ''}. Click channels and settings to see only those.</span>`,
  });
  $('.clear', bar)?.addEventListener('click', () => { sel.strips.clear(); sel.sections.clear(); renderDetail(); });

  const lead = mode === 'now'
    ? '<p class="muted">“Before” is this backup and “after” is what\'s on this computer now, including unsaved changes. Rolling back would undo these.</p>'
    : '';
  if (!shown) {
    body.innerHTML = `${lead}<div class="empty">${mode === 'now' ? `<b>${esc(label)}</b> is the same now as in this backup.` : `This backup didn't change <b>${esc(label)}</b>.`}</div>`;
    return;
  }
  body.innerHTML = lead + (picked ? narrow(diff, sel) : diff).map((fd) => fileBlock(fd)).join('');
  wireCards(body);
  applyFind(body, $('#detail-find').value);
}

async function restore(h) {
  let diff = [];
  try { diff = await api().BackupDiff(h.hash); } catch (_) { /* fall back to whole restore only */ }
  const t = when(h.when);
  const unsaved = state.status.unsaved;
  const options = diff.map((fd) => `<label class="radio"><input type="radio" name="what" value="${esc(fd.path)}"><span>Only <b>${esc(fd.title)}</b></span></label>`).join('');
  const res = await dialog(`
    <form method="dialog" class="dlg">
      <h2>Roll back to ${esc(t.date)} ${esc(t.time)}?</h2>
      <div class="dlg-body">
        <fieldset>
          <legend>What should go back?</legend>
          <label class="radio"><input type="radio" name="what" value="" checked><span><b>Everything</b>: the baseline and all presets</span></label>
          ${options}
        </fieldset>
        <p>The files on this computer will be put back the way they were. You'll see the changes under <b>Unsaved changes</b> and can check them before saving a backup.</p>
        <p class="muted">Nothing is lost: newer backups stay in the history.</p>
        ${unsaved ? `<div class="notice warn">You have ${plural(unsaved, 'unsaved change')}. Rolling back will overwrite them in the files you restore.</div>` : ''}
      </div>
      <div class="dlg-actions">
        <button data-close="cancel" class="ghost">Cancel</button>
        <button id="restore-go" class="primary">Roll back</button>
      </div>
    </form>`, {
    onOpen: (d) => $('#restore-go', d).addEventListener('click', (ev) => {
      ev.preventDefault();
      d.dataset.what = $('input[name=what]:checked', d).value;
      d.close('go');
    }),
  });
  if (res !== 'go') return;
  const what = $('#dialog').dataset.what;
  try {
    await busy('Rolling back…', () => api().RestoreVersion(h.hash, what ? [what] : []));
    state.pendingNote = `Rolled back ${what ? presetLabel(what) : 'everything'} to the backup from ${t.date} ${t.time}`;
    toast('Rolled back. Check the changes, then save a backup.');
    await reloadAll();
    show('changes');
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
}

function presetLabel(path) {
  if (path === 'scenes/BASELINE.scn') return 'the baseline';
  return `preset “${path.replace(/^presets\//, '').replace(/\.chn$/, '')}”`;
}

// ---------- USB ----------
async function importFiles() {
  let items;
  try { items = await api().PickImport(); } catch (e) { toast(errText(e), 'bad'); return; }
  if (!items || !items.length) return;
  const rows = items.map((it) => `<li><span class="mono">${esc(it.source.split(/[\\/]/).pop())}</span> → <b>${esc(it.target === 'scenes/BASELINE.scn' ? 'Baseline scene' : 'Preset ' + it.target.replace(/^presets\//, ''))}</b>${it.exists ? ' <span class="muted">(replaces current)</span>' : ' <span class="tag">new</span>'}</li>`).join('');
  const ok = await confirmBox('Bring these in?', `<ul class="plain">${rows}</ul><p class="muted">You'll see exactly what changed before anything is backed up.</p>`, 'Bring them in');
  if (!ok) return;
  try {
    await api().ApplyImport(items);
    state.pendingNote = 'Imported from console USB stick';
    await reloadAll();
    show('changes');
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
}

async function exportFiles() {
  try {
    const msg = await api().ExportToFolder();
    if (msg) toast(msg);
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
}

// ---------- Console ----------
async function loadPresetSelect() {
  const list = await api().PresetList();
  const sel = $('#console-preset');
  const prev = sel.value;
  sel.innerHTML = list.map((p) => `<option value="${esc(p)}">${esc(p.replace(/^presets\//, '').replace(/\.chn$/, ''))}</option>`).join('') +
    '<option value="__new">+ New preset…</option>';
  if (prev) sel.value = prev;
  $('#console-newname-wrap').hidden = sel.value !== '__new';
}

async function saveIP() {
  await api().SetConsoleIP($('#console-ip').value);
  state.status.consoleIP = $('#console-ip').value.trim();
}

async function consoleTest() {
  await saveIP();
  const out = $('#console-status');
  out.textContent = 'Connecting…';
  try {
    const info = await api().ConsoleInfo();
    out.innerHTML = `<span class="good-text">✓ Connected to ${esc(info.name)} (${esc(info.model)}, firmware ${esc(info.firmware)})</span>`;
  } catch (e) {
    out.innerHTML = `<span class="bad-text">${esc(errText(e))}. Check the IP address and that this computer is on the console's network.</span>`;
  }
}

function showMismatches(bad, what) {
  if (!bad.length) {
    toast(`${what} sent and verified ✓`);
    return;
  }
  dialog(`
    <form method="dialog" class="dlg wide">
      <h2>Sent, but ${plural(bad.length, 'setting')} read back differently</h2>
      <div class="dlg-body">
        <p class="muted">Usually rounding on the console. Check anything that looks important.</p>
        <table class="mismatch"><tr><th>Setting</th><th>Sent</th><th>Console has</th></tr>
        ${bad.slice(0, 200).map((m) => `<tr><td class="mono">${esc(m.path)}</td><td class="mono">${esc(m.sent)}</td><td class="mono">${esc(m.got)}</td></tr>`).join('')}
        </table>
      </div>
      <div class="dlg-actions"><button data-close="ok" class="primary">OK</button></div>
    </form>`);
}

async function consoleRead() {
  await saveIP();
  if (state.status.unsaved && !(await confirmBox('Replace unsaved baseline changes?', '<p>Reading from the console replaces the baseline file on this computer, including any unsaved changes to it.</p>', 'Read from console'))) return;
  try {
    await busy('Reading from console…', () => api().ConsoleCaptureBaseline());
    state.pendingNote = 'Read from console';
    await reloadAll();
    show('changes');
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
}

async function consoleSend() {
  await saveIP();
  const ok = await confirmBox('Send baseline to the console?', `<p>This changes the <b>live console</b> right now: faders, mutes, EQ, routing, everything in the baseline.</p><p>Only do this when nothing is live.</p>${state.status.unsaved ? '<p class="muted">Unsaved changes on this computer will be included.</p>' : ''}`, 'Send to console', true);
  if (!ok) return;
  try {
    const bad = await busy('Sending to console…', () => api().ConsoleLoadBaseline());
    showMismatches(bad, 'Baseline');
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
}

async function presetRead() {
  await saveIP();
  const sel = $('#console-preset').value;
  const ch = +$('#console-ch').value;
  const name = sel === '__new' ? $('#console-newname').value : sel.replace(/^presets\//, '').replace(/\.chn$/, '');
  if (!name.trim()) { toast('Type a name for the new preset', 'bad'); return; }
  if (sel !== '__new' && !(await confirmBox('Replace preset?', `<p>Replace preset <b>${esc(name)}</b> with channel ${ch}'s current settings?</p><p class="muted">You'll see the changes before saving a backup.</p>`, 'Read channel'))) return;
  try {
    await busy(`Reading channel ${ch}…`, () => api().ConsoleCapturePreset(name, ch));
    state.pendingNote = `Preset ${name} read from console channel ${ch}`;
    await reloadAll();
    show('changes');
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
}

async function presetSend() {
  await saveIP();
  const sel = $('#console-preset').value;
  if (sel === '__new') { toast('Pick an existing preset to send', 'bad'); return; }
  const ch = +$('#console-ch').value;
  const name = sel.replace(/^presets\//, '').replace(/\.chn$/, '');
  const ok = await confirmBox('Send preset to the console?', `<p>Load <b>${esc(name)}</b> onto <b>channel ${ch}</b> of the live console?</p><p class="muted">The preamp gain goes to whichever input currently feeds channel ${ch}.</p>`, `Send to channel ${ch}`, true);
  if (!ok) return;
  try {
    const bad = await busy(`Sending to channel ${ch}…`, () => api().ConsoleLoadPreset(sel, ch));
    showMismatches(bad, 'Preset');
  } catch (e) {
    toast(errText(e), 'bad', 9000);
  }
}

// ---------- Settings ----------
function renderSettings() {
  const s = state.status;
  $('#set-repo').textContent = s.repoPath || '(not found)';
  $('#set-account').textContent = s.account || '(unknown)';
  const ul = $('#set-people');
  ul.innerHTML = (s.people || []).length
    ? s.people.map((p) => `<li><span>${esc(p)}</span><button class="small ghost danger" data-forget="${esc(p)}">Remove</button></li>`).join('')
    : '<li class="muted">Nobody yet.</li>';
  $$('[data-forget]', ul).forEach((b) => b.addEventListener('click', async () => {
    await api().ForgetPerson(b.dataset.forget);
    await refreshStatus();
    renderSettings();
  }));
  $('#console-ip').value = s.consoleIP || '';
}

// ---------- navigation ----------
function show(view) {
  state.view = view;
  $$('.sidenav button').forEach((b) => b.classList.toggle('active', b.dataset.view === view));
  $$('.view').forEach((v) => { v.hidden = v.id !== `view-${view}`; });
  if (view === 'history') loadHistory();
  if (view === 'settings') renderSettings();
  if (view === 'console') loadPresetSelect();
  $('#main').scrollTop = 0;
}

let reloading = null;
let lastReload = 0;
function reloadAll() {
  // Share one reload between callers instead of stacking them up.
  if (!reloading) {
    reloading = (async () => {
      try {
        await refreshStatus();
        await loadUnsaved();
              if (state.view === 'history') await loadHistory();
        if (state.view === 'settings') renderSettings();
      } finally {
        lastReload = Date.now();
        reloading = null;
      }
    })();
  }
  return reloading;
}

function init() {
  $$('.sidenav button').forEach((b) => b.addEventListener('click', () => show(b.dataset.view)));
  $('#btn-save').addEventListener('click', saveBackup);
  $('#btn-discard-all').addEventListener('click', () => discard([]));
  $('#changes-find').addEventListener('input', (e) => applyFind($('#changes-body'), e.target.value));
  $('#btn-import').addEventListener('click', importFiles);
  $('#btn-export').addEventListener('click', exportFiles);
  $('#btn-console-test').addEventListener('click', consoleTest);
  $('#btn-console-read').addEventListener('click', consoleRead);
  $('#btn-console-send').addEventListener('click', consoleSend);
  $('#btn-preset-read').addEventListener('click', presetRead);
  $('#btn-preset-send').addEventListener('click', presetSend);
  $('#console-preset').addEventListener('change', (e) => { $('#console-newname-wrap').hidden = e.target.value !== '__new'; });
  $('#console-ip').addEventListener('change', saveIP);
  $('#btn-choose-repo').addEventListener('click', async () => {
    try {
      state.status = await api().ChooseRepo();
      await reloadAll();
      renderSettings();
    } catch (e) { toast(errText(e), 'bad', 9000); }
  });

  window.runtime?.EventsOn?.('progress', (p) => {
    const el = $('#progress');
    el.classList.remove('indeterminate');
    $('.progress-label', el).textContent = `${p.label}… ${p.done} / ${p.total}`;
    $('.progress-fill', el).style.width = `${(100 * p.done / p.total).toFixed(1)}%`;
  });

  // Pick up edits made outside the app when the window regains focus.
  // Throttled so that anything briefly stealing focus can't cause a reload loop.
  window.addEventListener('focus', () => {
    if (busyCount || reloading || $('#dialog').open || Date.now() - lastReload < 5000) return;
    reloadAll();
  });

  reloadAll().then(checkGitHub);
}

window.addEventListener('DOMContentLoaded', init);
