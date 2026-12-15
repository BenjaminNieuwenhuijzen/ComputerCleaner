'use strict';

const token = document.querySelector('meta[name="cc-token"]').content;
const $ = (id) => document.getElementById(id);

/* Helpers ------------------------------------------------------------ */

async function api(path, body) {
  const opts = { headers: { 'X-Token': token } };
  if (body !== undefined) {
    opts.method = 'POST';
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch(path, opts);
  } catch {
    throw new Error('Geen verbinding met ComputerCleaner. Start de app opnieuw.');
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || 'Er ging iets mis.');
  return data;
}

// h builds a DOM element. Text always goes in as text nodes, never as HTML,
// because file names come straight from disk.
function h(tag, props, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v === false || v === null || v === undefined) continue;
    if (k === 'class') el.className = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, '');
    else el.setAttribute(k, v);
  }
  for (const c of children.flat()) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c.nodeType ? c : document.createTextNode(String(c)));
  }
  return el;
}

const ICONS = {
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7z"/>',
  up: '<path d="M12 19V5M5 12l7-7 7 7"/>',
};

function icon(name) {
  const span = document.createElement('span');
  span.innerHTML = `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true">${ICONS[name]}</svg>`;
  return span.firstChild;
}

const nf = (n, digits = 0) => n.toLocaleString('nl-NL', { maximumFractionDigits: digits });

function fmtSize(bytes) {
  if (bytes < 1024) return `${nf(bytes)} bytes`;
  const units = ['kB', 'MB', 'GB', 'TB'];
  let v = bytes;
  let i = -1;
  do { v /= 1024; i++; } while (v >= 1024 && i < units.length - 1);
  return `${nf(v, v < 10 ? 1 : 0)} ${units[i]}`;
}

function fmtDate(iso) {
  return new Date(iso).toLocaleDateString('nl-NL', { day: 'numeric', month: 'short', year: 'numeric' });
}

const files = (n) => `${nf(n)} ${n === 1 ? 'bestand' : 'bestanden'}`;

let toastTimer = 0;
function toast(msg, isError) {
  const el = $('toast');
  el.textContent = msg;
  el.classList.toggle('error', !!isError);
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.hidden = true; }, isError ? 9000 : 5000);
}

function confirmDialog({ title, paragraphs, warning, okLabel, danger }) {
  const dlg = $('confirm');
  $('confirm-title').textContent = title;
  $('confirm-text').replaceChildren(
    ...paragraphs.map((p) => h('p', null, p)),
    ...(warning ? [h('p', { class: 'warn-text' }, warning)] : []),
  );
  const ok = $('confirm-ok');
  ok.textContent = okLabel;
  ok.className = `btn ${danger ? 'btn-danger' : 'btn-primary'}`;
  return new Promise((resolve) => {
    dlg.returnValue = 'cancel';
    dlg.addEventListener('close', () => resolve(dlg.returnValue === 'ok'), { once: true });
    dlg.showModal();
  });
}

/* Sidebar ------------------------------------------------------------ */

let info = { drives: [], folders: [], home: '', admin: false, windows: false, user: '' };

function renderSidebar() {
  $('drives').replaceChildren(...info.drives.map((d) => {
    const used = d.total > 0 ? (d.total - d.free) / d.total : 0;
    const name = d.label ? `${d.label} (${d.path.replace(/\\$/, '')})` : d.path;
    const bar = h('span');
    bar.style.width = `${Math.round(used * 100)}%`;
    return h('div', { class: 'drive' },
      h('div', { class: 'drive-name', title: name }, name),
      h('div', { class: `meter${used > 0.9 ? ' full' : ''}` }, bar),
      h('div', { class: 'drive-free' }, `${fmtSize(d.free)} vrij van ${fmtSize(d.total)}`),
    );
  }));

  $('account').replaceChildren(
    'Aangemeld als ', h('strong', null, info.user || 'onbekend'),
    info.admin ? ' (administrator)' : '',
  );
  const canElevate = info.windows && !info.admin;
  $('elevate').hidden = !canElevate;
  $('elevate-hint').hidden = !canElevate;
}

async function refreshInfo() {
  try {
    info = await api('/api/info');
    renderSidebar();
  } catch { /* the sidebar keeps its last known state */ }
}

$('elevate').addEventListener('click', async () => {
  try {
    await api('/api/elevate', {});
    document.body.replaceChildren(h('div', { class: 'empty' },
      h('div', null, h('strong', null, 'ComputerCleaner start opnieuw als administrator…'))));
  } catch (e) {
    toast(e.message, true);
  }
});

for (const btn of document.querySelectorAll('.nav-item')) {
  btn.addEventListener('click', () => {
    for (const b of document.querySelectorAll('.nav-item')) {
      if (b === btn) b.setAttribute('aria-current', 'page');
      else b.removeAttribute('aria-current');
    }
    for (const v of document.querySelectorAll('.view')) v.hidden = v.id !== `view-${btn.dataset.view}`;
  });
}

/* Snel opruimen ------------------------------------------------------ */

const junk = { cats: [], usage: new Map(), selected: new Set(), scanning: new Set(), busy: false };

const junkAvailable = (c) => !c.needsAdmin || info.admin;

function renderJunk() {
  const list = $('junk-list');
  if (junk.cats.length === 0) {
    list.replaceChildren(h('li', { class: 'empty' },
      h('div', null, h('strong', null, 'Niets om op te ruimen'), 'Snel opruimen is alleen beschikbaar op Windows.')));
  } else {
    list.replaceChildren(...junk.cats.map((c) => {
      const usable = junkAvailable(c);
      const usage = junk.usage.get(c.id);
      let size;
      if (!usable) size = h('div', { class: 'count' }, 'Niet beschikbaar');
      else if (junk.scanning.has(c.id) || !usage) size = h('div', { class: 'count' }, 'Bezig met scannen…');
      else if (usage.files === 0) size = h('div', { class: 'count' }, 'Al schoon');
      else size = [h('div', { class: 'size' }, fmtSize(usage.bytes)), h('div', { class: 'count' }, files(usage.files))];

      const box = h('input', {
        type: 'checkbox',
        checked: junk.selected.has(c.id),
        disabled: !usable || junk.busy,
        onchange: (e) => {
          if (e.target.checked) junk.selected.add(c.id); else junk.selected.delete(c.id);
          renderJunkSummary();
        },
      });
      return h('li', null, h('label', { class: `card${usable ? '' : ' disabled'}` },
        box,
        h('div', { class: 'card-main' },
          h('div', { class: 'card-title' }, c.name,
            !usable && h('span', { class: 'badge' }, 'Administrator nodig')),
          h('div', { class: 'card-desc' }, c.description)),
        h('div', { class: 'card-size' }, size),
      ));
    }));
  }
  renderJunkSummary();
}

function renderJunkSummary() {
  let bytes = 0;
  let count = 0;
  for (const id of junk.selected) {
    const u = junk.usage.get(id);
    if (u) { bytes += u.bytes; count += u.files; }
  }
  const scanning = junk.scanning.size > 0;
  $('junk-summary').replaceChildren(...(scanning
    ? ['Bezig met scannen…']
    : ['Geselecteerd: ', h('strong', null, fmtSize(bytes)), ` in ${files(count)}`]));
  $('junk-clean').disabled = junk.busy || scanning || count === 0;
  $('junk-rescan').disabled = junk.busy || scanning;
}

async function scanJunk() {
  const todo = junk.cats.filter(junkAvailable);
  for (const c of todo) junk.scanning.add(c.id);
  renderJunk();
  await Promise.all(todo.map(async (c) => {
    try {
      junk.usage.set(c.id, await api('/api/junk/scan', { id: c.id }));
    } catch {
      junk.usage.set(c.id, { bytes: 0, files: 0 });
    }
    junk.scanning.delete(c.id);
    renderJunk();
  }));
}

async function cleanJunk() {
  const ids = [...junk.selected];
  let bytes = 0;
  for (const id of ids) bytes += (junk.usage.get(id) || { bytes: 0 }).bytes;
  const paragraphs = [
    `Je maakt ongeveer ${fmtSize(bytes)} vrij. Deze bestanden worden definitief verwijderd; ze komen niet in de Prullenbak.`,
  ];
  if (ids.includes('browser')) paragraphs.push('Sluit je browser voor het beste resultaat: bestanden die in gebruik zijn worden overgeslagen.');
  const ok = await confirmDialog({
    title: 'Geselecteerde onderdelen opruimen?',
    paragraphs,
    warning: ids.includes('recyclebin') ? 'De Prullenbak wordt geleegd. Wat erin zit kun je daarna niet meer terugzetten.' : '',
    okLabel: 'Opruimen',
  });
  if (!ok) return;

  junk.busy = true;
  $('junk-banner').hidden = true;
  $('junk-clean').textContent = 'Bezig met opruimen…';
  renderJunk();
  try {
    const res = await api('/api/junk/clean', { ids });
    const banner = $('junk-banner');
    let msg = `${fmtSize(res.freed)} vrijgemaakt.`;
    if (res.skipped > 0) {
      msg += ` ${files(res.skipped)} overgeslagen omdat ${res.skipped === 1 ? 'het' : 'ze'} in gebruik ${res.skipped === 1 ? 'is' : 'zijn'} of administratorrechten ${res.skipped === 1 ? 'vraagt' : 'vragen'}.`;
    }
    const failed = Object.values(res.results).some((r) => r.error);
    if (failed) msg += ' De Prullenbak kon niet worden geleegd.';
    banner.textContent = msg;
    banner.classList.toggle('warn', failed);
    banner.hidden = false;
  } catch (e) {
    toast(e.message, true);
  }
  junk.busy = false;
  $('junk-clean').textContent = 'Opruimen';
  await scanJunk();
  refreshInfo();
}

$('junk-clean').addEventListener('click', cleanJunk);
$('junk-rescan').addEventListener('click', () => { $('junk-banner').hidden = true; scanJunk(); });

/* Folder picker ------------------------------------------------------ */

function pickFolder(start) {
  const dlg = $('browse');
  let current = '';
  let chosen = null;

  async function load(path) {
    let res;
    try {
      res = await api(`/api/dirs?path=${encodeURIComponent(path)}`);
    } catch (e) {
      if (path !== '') { toast(e.message, true); if (!dlg.open) await load(''); }
      return;
    }
    current = res.path;
    $('browse-path').replaceChildren(
      res.path !== '' && h('button', {
        type: 'button', class: 'icon-btn', title: 'Eén map omhoog', 'aria-label': 'Eén map omhoog',
        onclick: () => load(res.parent),
      }, icon('up')),
      h('span', null, res.path || 'Kies een beginpunt'),
    );
    $('browse-list').replaceChildren(...(res.dirs.length
      ? res.dirs.map((d) => h('li', null, h('button', { type: 'button', onclick: () => load(d.path) }, icon('folder'), d.name)))
      : [h('li', { class: 'none' }, 'Deze map bevat geen submappen.')]));
    $('browse-list').scrollTop = 0;
    $('browse-ok').disabled = !res.selectable;
  }

  return new Promise((resolve) => {
    const ok = () => { chosen = current; dlg.close(); };
    const cancel = () => dlg.close();
    $('browse-ok').addEventListener('click', ok);
    $('browse-cancel').addEventListener('click', cancel);
    dlg.addEventListener('close', () => {
      $('browse-ok').removeEventListener('click', ok);
      $('browse-cancel').removeEventListener('click', cancel);
      resolve(chosen);
    }, { once: true });
    load(start || '').then(() => dlg.showModal());
  });
}

/* Grote bestanden & dubbele bestanden -------------------------------- */

function scanView(kind) {
  const el = {
    folder: $(`${kind}-folder`),
    chips: $(`${kind}-chips`),
    min: $(`${kind}-min`),
    age: $(`${kind}-age`),
    hidden: $(`${kind}-hidden`),
    scan: $(`${kind}-scan`),
    body: $(`${kind}-body`),
    summary: $(`${kind}-summary`),
    trash: $(`${kind}-trash`),
  };
  const st = {
    root: info.home,
    job: null,
    result: null, // large: {files, matched}; dupes: {groups, found, wasted}
    selected: new Set(),
    byId: new Map(),
    busy: false,
    progress: null,
  };

  const allFiles = () => (kind === 'large' ? st.result.files : st.result.groups.flatMap((g) => g.files));

  function renderFolder() {
    el.folder.replaceChildren(
      icon('folder'),
      h('span', { class: 'path', title: st.root }, h('bdi', null, st.root || 'Kies een map')),
      h('span', { class: 'change' }, 'Wijzigen'),
    );
    const shortcuts = [];
    if (info.home) shortcuts.push({ name: 'Gebruikersmap', path: info.home });
    shortcuts.push(...info.folders);
    for (const d of info.drives) shortcuts.push({ name: `Schijf ${d.path.replace(/\\$/, '')}`, path: d.path });
    el.chips.replaceChildren(...shortcuts.map((s) => h('button', {
      type: 'button', class: 'chip', 'aria-pressed': String(s.path === st.root), title: s.path,
      onclick: () => setRoot(s.path),
    }, s.name)));
  }

  function setRoot(path) {
    st.root = path;
    renderFolder();
  }

  function message(title, text) {
    el.body.replaceChildren(h('div', { class: 'empty' }, h('div', null, h('strong', null, title), text)));
  }

  function renderIdle() {
    st.progress = null;
    message('Nog niet gescand', kind === 'large'
      ? 'Kies een map en klik op Scannen om de grootste bestanden te zien.'
      : 'Kies een map en klik op Scannen om dubbele bestanden te zoeken.');
    updateSummary();
  }

  function renderProgress(p) {
    if (!st.progress) {
      const title = h('strong');
      const bar = h('span');
      const meter = h('div', { class: 'meter indeterminate' }, bar);
      const text = h('div');
      el.body.replaceChildren(h('div', { class: 'empty' }, h('div', { class: 'progress' }, title, meter, text)));
      st.progress = { title, bar, meter, text };
    }
    const ui = st.progress;
    if (p.phase === 'compare') {
      const pct = p.total > 0 ? Math.min(100, Math.floor((p.done / p.total) * 100)) : 100;
      ui.title.textContent = 'Inhoud vergelijken…';
      ui.meter.classList.remove('indeterminate');
      ui.bar.style.width = `${pct}%`;
      ui.text.textContent = `${pct}% · ${fmtSize(p.done)} van ${fmtSize(p.total)}`;
    } else {
      ui.title.textContent = 'Bezig met scannen…';
      ui.text.textContent = `${files(p.files)} bekeken · ${fmtSize(p.bytes)}`;
    }
  }

  function revealButton(f) {
    return h('button', {
      type: 'button', class: 'icon-btn', title: 'Tonen in Verkenner', 'aria-label': `${f.name} tonen in Verkenner`,
      onclick: async (e) => {
        e.preventDefault();
        e.stopPropagation();
        try { await api('/api/reveal', { id: f.id }); } catch (err) { toast(err.message, true); }
      },
    }, icon('folder'));
  }

  function checkbox(f) {
    const box = h('input', {
      type: 'checkbox',
      checked: st.selected.has(f.id),
      'aria-label': f.name,
      onchange: () => {
        if (box.checked) st.selected.add(f.id); else st.selected.delete(f.id);
        updateSummary();
      },
    });
    st.byId.get(f.id).box = box;
    return box;
  }

  function fileCell(f) {
    return h('div', null,
      h('div', { class: 'file-name', title: f.path }, f.name),
      h('div', { class: 'file-dir', title: f.path }, f.dir));
  }

  function select(ids) {
    st.selected = new Set(ids);
    for (const [id, entry] of st.byId) if (entry.box) entry.box.checked = st.selected.has(id);
    updateSummary();
  }

  function link(label, onclick) {
    return h('button', { type: 'button', class: 'btn-link', onclick }, label);
  }

  function renderResult() {
    st.progress = null;
    st.byId = new Map();
    if (kind === 'large') renderLarge(); else renderDupes();
    updateSummary();
  }

  function renderLarge() {
    const list = st.result.files;
    if (list.length === 0) {
      message('Geen grote bestanden gevonden', 'Probeer een andere map of een kleinere minimale grootte.');
      return;
    }
    for (const f of list) st.byId.set(f.id, { file: f });
    const total = list.reduce((sum, f) => sum + f.size, 0);
    const shown = st.result.matched > list.length
      ? `De ${nf(list.length)} grootste van ${files(st.result.matched)} · ${fmtSize(total)}`
      : `${files(list.length)} · ${fmtSize(total)}`;
    el.body.replaceChildren(
      h('div', { class: 'result-head' },
        h('span', null, shown),
        h('span', { class: 'links' },
          link('Alles selecteren', () => select(list.map((f) => f.id))),
          link('Niets selecteren', () => select([])))),
      h('div', { class: 'table' },
        h('div', { class: 'row head' },
          h('span'), h('span', null, 'Bestand'), h('span', { class: 'num' }, 'Grootte'),
          h('span', { class: 'num date' }, 'Gewijzigd'), h('span')),
        list.map((f) => h('label', { class: 'row' },
          checkbox(f), fileCell(f),
          h('span', { class: 'num' }, fmtSize(f.size)),
          h('span', { class: 'num date muted' }, fmtDate(f.modTime)),
          revealButton(f)))),
    );
  }

  function keepOne(pick) {
    const ids = [];
    for (const g of st.result.groups) {
      const keep = g.files.reduce(pick);
      for (const f of g.files) if (f !== keep) ids.push(f.id);
    }
    select(ids);
  }

  function renderDupes() {
    const { groups } = st.result;
    if (groups.length === 0) {
      message('Geen dubbele bestanden gevonden', 'In deze map staan geen bestanden met dezelfde inhoud.');
      return;
    }
    const wasted = groups.reduce((sum, g) => sum + g.size * (g.files.length - 1), 0);
    const count = `${nf(groups.length)} ${groups.length === 1 ? 'groep' : 'groepen'}`;
    const shown = st.result.found > groups.length
      ? `De ${nf(groups.length)} grootste van ${nf(st.result.found)} groepen · tot ${fmtSize(wasted)} te besparen`
      : `${count} · tot ${fmtSize(wasted)} te besparen`;
    const newest = (a, b) => (new Date(b.modTime) > new Date(a.modTime) ? b : a);
    const oldest = (a, b) => (new Date(b.modTime) < new Date(a.modTime) ? b : a);

    el.body.replaceChildren(
      h('div', { class: 'result-head' },
        h('span', null, shown),
        h('span', { class: 'links' },
          link('Nieuwste bewaren', () => keepOne(newest)),
          link('Oudste bewaren', () => keepOne(oldest)),
          link('Niets selecteren', () => select([])))),
      ...groups.map((g) => {
        const node = h('div', { class: 'table group' });
        for (const f of g.files) st.byId.set(f.id, { file: f, group: g });
        g.node = node;
        node.append(
          h('div', { class: 'group-head' },
            h('span', null, `${nf(g.files.length)} identieke bestanden · ${fmtSize(g.size)} per stuk`),
            h('span', { class: 'save' }, `bespaar ${fmtSize(g.size * (g.files.length - 1))}`)),
          h('div', { class: 'warn' }, 'Alle exemplaren zijn geselecteerd: er blijft geen kopie over.'),
          ...g.files.map((f) => h('label', { class: 'row' },
            checkbox(f), fileCell(f),
            h('span', { class: 'num date muted' }, fmtDate(f.modTime)),
            revealButton(f))),
        );
        return node;
      }),
    );
  }

  // groupsFullySelected returns the duplicate groups of which no copy would
  // be left behind.
  function groupsFullySelected() {
    if (kind !== 'dupes' || !st.result) return [];
    return st.result.groups.filter((g) => g.files.every((f) => st.selected.has(f.id)));
  }

  function updateSummary() {
    let bytes = 0;
    for (const id of st.selected) bytes += st.byId.get(id).file.size;
    const n = st.selected.size;
    el.summary.replaceChildren(...(n === 0
      ? [st.result ? 'Vink aan wat weg mag.' : '']
      : [h('strong', null, files(n)), ` geselecteerd · ${fmtSize(bytes)}`]));
    el.trash.disabled = n === 0 || st.busy;
    if (kind === 'dupes' && st.result) {
      const full = new Set(groupsFullySelected());
      for (const g of st.result.groups) if (g.node) g.node.classList.toggle('all-selected', full.has(g));
    }
  }

  function setScanning(on) {
    el.scan.textContent = on ? 'Stoppen' : 'Scannen';
    el.scan.classList.toggle('btn-primary', !on);
  }

  async function poll(job) {
    while (st.job === job) {
      let r;
      try {
        r = await api(`/api/job?id=${encodeURIComponent(job)}`);
      } catch (e) {
        if (st.job !== job) return;
        st.job = null;
        setScanning(false);
        renderIdle();
        toast(e.message, true);
        return;
      }
      if (st.job !== job) return;
      if (r.state === 'running') {
        renderProgress(r.progress);
        await new Promise((resolve) => { setTimeout(resolve, 350); });
        continue;
      }
      st.job = null;
      setScanning(false);
      if (r.state === 'done') {
        st.result = r.result;
        renderResult();
      } else {
        renderIdle();
        if (r.state === 'error') toast(r.error, true);
      }
      return;
    }
  }

  async function start() {
    if (!st.root) { toast('Kies eerst een map.', true); return; }
    st.result = null;
    st.selected = new Set();
    st.byId = new Map();
    st.progress = null;
    updateSummary();
    try {
      const res = await api('/api/scan', {
        kind,
        root: st.root,
        minSize: Number(el.min.value),
        olderThanDays: el.age ? Number(el.age.value) : 0,
        includeHidden: el.hidden.checked,
      });
      st.job = res.job;
      setScanning(true);
      renderProgress({ phase: 'scan', files: 0, bytes: 0 });
      poll(res.job);
    } catch (e) {
      renderIdle();
      toast(e.message, true);
    }
  }

  async function stop() {
    const job = st.job;
    st.job = null;
    setScanning(false);
    renderIdle();
    try { await api('/api/job/cancel', { id: job }); } catch { /* already gone */ }
  }

  async function trash() {
    const ids = [...st.selected];
    let bytes = 0;
    for (const id of ids) bytes += st.byId.get(id).file.size;
    const full = groupsFullySelected().length;
    const ok = await confirmDialog({
      title: `${files(ids.length)} naar de Prullenbak verplaatsen?`,
      paragraphs: [`Je maakt ${fmtSize(bytes)} vrij zodra je de Prullenbak leegt. Tot die tijd kun je de bestanden terugzetten.`],
      warning: full > 0
        ? `Let op: bij ${nf(full)} ${full === 1 ? 'groep heb' : 'groepen heb'} je alle exemplaren geselecteerd. Daarvan blijft geen kopie over.`
        : '',
      okLabel: 'Naar Prullenbak',
      danger: true,
    });
    if (!ok) return;

    st.busy = true;
    el.trash.textContent = 'Bezig met verplaatsen…';
    updateSummary();
    try {
      const res = await api('/api/trash', { ids });
      const gone = new Set(res.removed);
      if (kind === 'large') {
        st.result.files = st.result.files.filter((f) => !gone.has(f.id));
      } else {
        for (const g of st.result.groups) g.files = g.files.filter((f) => !gone.has(f.id));
        st.result.groups = st.result.groups.filter((g) => g.files.length > 1);
      }
      st.selected = new Set(ids.filter((id) => !gone.has(id) && allFiles().some((f) => f.id === id)));
      const scroll = el.body.scrollTop;
      renderResult();
      el.body.scrollTop = scroll;
      if (res.failed.length > 0) {
        const first = res.failed[0];
        toast(`${files(res.failed.length)} niet verplaatst. ${first.name || 'Bestand'}: ${first.error}`, true);
      } else {
        toast(`${files(res.removed.length)} naar de Prullenbak verplaatst (${fmtSize(res.freed)}).`);
      }
    } catch (e) {
      toast(e.message, true);
    }
    st.busy = false;
    el.trash.textContent = 'Naar Prullenbak';
    updateSummary();
    refreshInfo();
    scanJunk();
  }

  el.folder.addEventListener('click', async () => {
    const path = await pickFolder(st.root);
    if (path) setRoot(path);
  });
  el.scan.addEventListener('click', () => (st.job ? stop() : start()));
  el.trash.addEventListener('click', trash);

  renderFolder();
  renderIdle();
}

/* Start -------------------------------------------------------------- */

async function init() {
  try {
    info = await api('/api/info');
    junk.cats = (await api('/api/junk')).categories;
  } catch (e) {
    toast(e.message, true);
    return;
  }
  renderSidebar();
  for (const c of junk.cats) if (c.default && junkAvailable(c)) junk.selected.add(c.id);
  scanView('large');
  scanView('dupes');
  scanJunk();

  // While this stream is open the app knows its page is still on screen.
  new EventSource(`/api/alive?t=${encodeURIComponent(token)}`);
}

init();
