'use strict';

const MAX_IMAGE_BYTES = 10 * 1024 * 1024;
const IMAGE_TYPES = ['image/jpeg', 'image/png', 'image/webp', 'image/gif'];
const TYPE_LABEL = { film: 'Film', game: 'Spiel' };
const ICONS = {
  star: 'M12 3.5l2.6 5.4 5.9.8-4.3 4.1 1 5.9-5.2-2.8-5.2 2.8 1-5.9L3.5 9.7l5.9-.8z',
  film: 'M4 5h16v14H4zM8 5v14M16 5v14M4 9.7h4M4 14.3h4M16 9.7h4M16 14.3h4',
  game: 'M7.5 7h9a5 5 0 0 1 4.9 6l-.6 3a2.4 2.4 0 0 1-4.3.9L15 15H9l-1.5 1.9a2.4 2.4 0 0 1-4.3-.9l-.6-3a5 5 0 0 1 4.9-6zM8.5 9.5v3M7 11h3M15.5 11h.01',
  edit: 'M4 20l1-4L16 5l3 3L8 19zM14 7l3 3',
  image: 'M4 5h16v14H4zM4 16l5-5 4 4 2-2 5 5M15.5 9h.01',
  trash: 'M5 7h14M10 4h4M7 7l1 13h8l1-13M10.5 11v5M13.5 11v5',
  close: 'M6 6l12 12M18 6L6 18',
};

const $ = (id) => document.getElementById(id);
const detailDialog = $('detail');
const addDialog = $('add');
const confirmDialog = $('confirm');
const pageTitle = document.title;

const averageFormat = new Intl.NumberFormat('de-DE', { minimumFractionDigits: 1, maximumFractionDigits: 1 });
const dateFormat = new Intl.DateTimeFormat('de-DE', { dateStyle: 'long' });
const collator = new Intl.Collator('de', { sensitivity: 'base', numeric: true });

/* ---------- DOM helpers ---------- */

// Strings always become text nodes, so data can never turn into markup.
function h(tag, props = {}, ...children) {
  const el = document.createElement(tag);
  for (const [key, value] of Object.entries(props)) {
    if (value === undefined || value === null || value === false) continue;
    if (key.startsWith('on')) el.addEventListener(key.slice(2), value);
    else el.setAttribute(key, value === true ? '' : value);
  }
  el.append(...children.filter((c) => c !== null && c !== undefined && c !== false));
  return el;
}

function icon(name) {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', `icon icon-${name}`);
  const path = document.createElementNS(ns, 'path');
  path.setAttribute('d', ICONS[name]);
  svg.append(path);
  return svg;
}

let lastId = 0;
const uid = (prefix) => `${prefix}-${++lastId}`;

function button(label, { iconName, variant = '', ...props } = {}) {
  return h('button', { type: 'button', class: `btn ${variant}`.trim(), ...props }, iconName && icon(iconName), label);
}

function setError(el, message, action) {
  el.replaceChildren();
  if (message) el.append(h('p', {}, message));
  if (message && action) el.append(action);
}

const errorBox = () => h('div', { class: 'error', role: 'alert' });

// Disables the button while fn runs; disabling drops focus, so put it back.
async function whileBusy(btn, fn) {
  const hadFocus = document.activeElement === btn;
  btn.disabled = true;
  btn.classList.add('is-busy');
  try {
    return await fn();
  } finally {
    btn.disabled = false;
    btn.classList.remove('is-busy');
    const active = document.activeElement;
    if (hadFocus && btn.isConnected && (!active || active === document.body || active.tagName === 'DIALOG')) btn.focus();
  }
}

function onSubmit(form, submitButton, errorEl, fn) {
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (submitButton.disabled) return;
    setError(errorEl);
    await whileBusy(submitButton, async () => {
      try {
        await fn();
      } catch (err) {
        setError(errorEl, err.message, err.action);
      }
    });
  });
}

/* ---------- API ---------- */

class ApiError extends Error {
  constructor(message, status) {
    super(message);
    this.status = status;
  }
}

async function api(path, { method = 'GET', json, form, signal } = {}) {
  let res;
  let text;
  try {
    res = await fetch(path, {
      method,
      signal,
      headers: json ? { 'Content-Type': 'application/json' } : undefined,
      body: json ? JSON.stringify(json) : form,
    });
    text = await res.text();
  } catch (err) {
    if (err.name === 'AbortError') throw err;
    throw new ApiError('Keine Verbindung zu reviewlog. Läuft das Programm noch?', 0);
  }
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    // handled below: a body that is not JSON counts as an error
  }
  if (!res.ok) throw new ApiError(data?.error || `Das hat nicht geklappt (Fehler ${res.status}).`, res.status);
  if (res.status !== 204 && !data) throw new ApiError('Die Antwort von reviewlog war unlesbar.', res.status);
  return data;
}

function uploadCover(id, file) {
  const form = new FormData();
  form.append('file', file);
  return api(`/api/titles/${id}/cover`, { method: 'PUT', form });
}

function imageProblem(file) {
  if (file.type && !IMAGE_TYPES.includes(file.type)) return 'Bitte ein Bild im Format JPEG, PNG, WebP oder GIF wählen.';
  if (file.size > MAX_IMAGE_BYTES) return 'Das Bild ist größer als 10 MB.';
  return '';
}

/* ---------- Toasts ---------- */

// Everything outside a modal dialog is inert and would not be announced,
// so toasts live in whichever dialog is on top.
function toastHost() {
  const open = [confirmDialog, addDialog, detailDialog].find((d) => d.open);
  return open ? open.querySelector('.toasts') : $('page-toasts');
}

function moveToasts() {
  const host = toastHost();
  for (const toastEl of document.querySelectorAll('.toast')) {
    if (toastEl.parentElement !== host) host.append(toastEl);
  }
}

function toast(message, kind = 'success') {
  const el = h('div', { class: `toast toast-${kind}` }, h('p', {}, message));
  const close = h('button', { type: 'button', class: 'btn btn-icon', 'aria-label': 'Meldung schließen', onclick: () => el.remove() }, icon('close'));
  el.append(close);
  // One success message at a time; errors stay until read.
  if (kind === 'success') document.querySelectorAll('.toast-success').forEach((t) => t.remove());
  toastHost().append(el);
  setTimeout(() => el.remove(), kind === 'error' ? 10000 : 5000);
}

/* ---------- Dialogs ---------- */

function showDialog(dialog) {
  if (!dialog.open) dialog.showModal();
  moveToasts();
}

for (const dialog of [detailDialog, addDialog, confirmDialog]) {
  let pressedBackdrop = false;
  const canClose = () => !(dialog === confirmDialog && $('confirm-ok').disabled);
  dialog.addEventListener('pointerdown', (e) => { pressedBackdrop = e.target === dialog; });
  dialog.addEventListener('click', (e) => {
    const onBackdrop = pressedBackdrop && e.target === dialog;
    if ((onBackdrop || e.target.closest('[data-close]')) && canClose()) dialog.close();
  });
  dialog.addEventListener('cancel', (e) => {
    if (e.target === dialog && !canClose()) e.preventDefault();
  });
  dialog.addEventListener('close', moveToasts);
}

// Runs the action inside the dialog, so a failure can be read and retried there.
function confirmAction({ heading, text, label, run }) {
  $('confirm-heading').textContent = heading;
  $('confirm-text').textContent = text;
  setError($('confirm-error'));
  const ok = $('confirm-ok');
  ok.textContent = label;
  return new Promise((resolve) => {
    let done = false;
    ok.onclick = () => whileBusy(ok, async () => {
      setError($('confirm-error'));
      try {
        await run();
        done = true;
      } catch (err) {
        setError($('confirm-error'), err.message);
      }
    }).then(() => { if (done) confirmDialog.close(); });
    confirmDialog.addEventListener('close', () => resolve(done), { once: true });
    showDialog(confirmDialog);
    $('confirm-cancel').focus();
  });
}

/* ---------- Form fields ---------- */

function textField({ label, hint, value = '', multiline = false, ...attrs }) {
  const id = uid('field');
  const input = h(multiline ? 'textarea' : 'input', { id, autocomplete: 'off', ...(multiline ? {} : { type: 'text' }), ...attrs });
  input.value = value;
  const error = h('p', { class: 'field-error', id: `${id}-error`, role: 'alert' });
  const el = h('div', { class: 'field' },
    h('label', { for: id }, label, hint && h('span', { class: 'hint' }, ` ${hint}`)), input, error);
  input.setAttribute('aria-describedby', error.id);
  const showError = (message) => {
    error.textContent = message;
    input.toggleAttribute('aria-invalid', false);
    if (message) {
      input.setAttribute('aria-invalid', 'true');
      input.focus();
    }
  };
  input.addEventListener('input', () => { if (error.textContent) showError(''); });
  return { el, input, showError };
}

function typeField(value, onChange) {
  const name = uid('type');
  const el = h('fieldset', { class: 'segment' }, h('legend', { class: 'sr-only' }, 'Art'));
  for (const [type, label] of Object.entries(TYPE_LABEL)) {
    const input = h('input', { type: 'radio', name, value: type, onchange: () => onChange?.(type) });
    input.checked = type === value;
    el.append(h('label', {}, input, h('span', {}, label)));
  }
  return { el, get value() { return el.querySelector('input:checked').value; } };
}

function nameAndYear(title = {}) {
  const name = textField({ label: 'Name', value: title.name, maxlength: 200 });
  const year = textField({ label: 'Jahr', hint: '(optional)', value: title.year ?? '', inputmode: 'numeric', maxlength: 4 });
  year.el.classList.add('field-year');
  return {
    el: h('div', { class: 'field-row' }, name.el, year.el),
    name,
    // null when something is invalid
    read() {
      const nameValue = name.input.value.trim();
      const yearText = year.input.value.trim();
      const yearValue = yearText === '' ? null : Number(yearText);
      const yearOk = yearText === '' || (/^\d{4}$/.test(yearText) && yearValue >= 1870 && yearValue <= 2100);
      year.showError(yearOk ? '' : 'Bitte ein Jahr von 1870 bis 2100 eingeben.');
      name.showError(nameValue ? '' : 'Bitte einen Namen eingeben.');
      return nameValue && yearOk ? { name: nameValue, year: yearValue } : null;
    },
  };
}

function ratingField(value = null) {
  const name = uid('rating');
  const state = h('span', { class: 'rating-state' });
  const error = h('p', { class: 'field-error', id: uid('rating-error'), role: 'alert' });
  const options = h('div', { class: 'rating-options' });
  const el = h('fieldset', { class: 'rating', 'aria-describedby': error.id },
    h('legend', {}, 'Bewertung ', state), options,
    h('div', { class: 'rating-scale', 'aria-hidden': 'true' }, h('span', {}, '0 = schlecht'), h('span', {}, '10 = großartig')), error);
  const inputs = [];
  const current = () => {
    const checked = inputs.find((i) => i.checked);
    return checked ? Number(checked.value) : null;
  };
  const update = () => {
    const rating = current();
    state.textContent = rating === null ? 'noch nicht gewählt' : `${rating} von 10`;
    if (rating !== null) error.textContent = '';
  };
  for (let n = 0; n <= 10; n++) {
    const input = h('input', { type: 'radio', name, value: n, onchange: update });
    input.checked = n === value;
    inputs.push(input);
    options.append(h('label', {}, input, h('span', {}, String(n))));
  }
  update();
  return {
    el,
    get value() { return current(); },
    clear() {
      inputs.forEach((i) => { i.checked = false; });
      update();
    },
    showError(message) {
      error.textContent = message;
      inputs[0].focus();
    },
  };
}

/* ---------- Covers ---------- */

function placeholder(name, type, className) {
  return h('div', { class: `cover placeholder ${className}`, 'aria-hidden': 'true' }, icon(type), h('span', {}, name));
}

function coverImage(src, { name, type, className = '', alt = '', lazy = false }) {
  if (!src) return placeholder(name, type, className);
  const img = h('img', { alt, referrerpolicy: 'no-referrer', loading: lazy ? 'lazy' : undefined, decoding: 'async' });
  const el = h('div', { class: `cover ${className}` }, img);
  img.addEventListener('error', () => el.replaceWith(placeholder(name, type, className)), { once: true });
  img.src = src;
  return el;
}

/* ---------- List ---------- */

const list = { titles: null, error: null };
const cards = new Map();

async function loadTitles() {
  list.error = null;
  list.titles = null;
  renderList();
  try {
    list.titles = (await api('/api/titles')).titles;
  } catch (err) {
    list.error = err;
  }
  renderList();
}

function upsertTitle({ reviews, ...title }) {
  if (!list.titles) return;
  const index = list.titles.findIndex((t) => t.id === title.id);
  if (index < 0) list.titles.push(title);
  else list.titles[index] = title;
  renderList();
}

function removeTitle(id) {
  views.delete(id);
  if (!list.titles) return;
  list.titles = list.titles.filter((t) => t.id !== id);
  renderList();
}

const fold = (s) => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
const byName = (a, b) => collator.compare(a.name, b.name) || a.id - b.id;
const descNullsLast = (key) => (a, b) => (b[key] ?? -1) - (a[key] ?? -1) || byName(a, b);
const SORTS = {
  newest: (a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || b.id - a.id,
  name: byName,
  rating: descNullsLast('avg_rating'),
  year: descNullsLast('year'),
};

const filterType = () => document.querySelector('input[name="filter-type"]:checked').value;

function visibleTitles() {
  const words = fold($('filter-text').value).split(/\s+/).filter(Boolean);
  const type = filterType();
  return list.titles
    .filter((t) => (!type || t.type === type) && words.every((w) => fold(`${t.name} ${t.year ?? ''}`).includes(w)))
    .sort(SORTS[$('sort').value]);
}

function metaText(title) {
  return [TYPE_LABEL[title.type], title.year].filter(Boolean).join(' · ');
}

// Unchanged cards keep their node, so filtering does not reload images.
function card(title) {
  const key = JSON.stringify(title);
  const cached = cards.get(title.id);
  if (cached?.key === key) return cached.el;
  const rating = title.avg_rating === null
    ? h('span', { class: 'sr-only' }, 'noch nicht bewertet')
    : h('span', { class: 'card-rating' }, icon('star'), h('span', { class: 'sr-only' }, 'Bewertung '), averageFormat.format(title.avg_rating));
  const el = h('li', {},
    h('a', { class: 'card', href: `#/titel/${title.id}`, 'data-id': title.id },
      coverImage(title.cover_url, { name: title.name, type: title.type, lazy: true }),
      h('span', { class: 'card-name', title: title.name }, title.name),
      h('span', { class: 'card-meta' }, h('span', {}, metaText(title)), rating)));
  cards.set(title.id, { key, el });
  return el;
}

function stateBox(heading, text, action, role) {
  return h('div', { class: 'state', role }, h('h2', {}, heading), text && h('p', {}, text), action);
}

function renderList() {
  const container = $('list');
  const { titles, error } = list;
  $('toolbar').hidden = !titles?.length;
  container.toggleAttribute('aria-busy', false);
  if (error) {
    const heading = error.status === 0 ? 'Keine Verbindung' : 'Die Sammlung konnte nicht geladen werden';
    container.replaceChildren(stateBox(heading, error.message, button('Erneut versuchen', { onclick: loadTitles }), 'alert'));
    return;
  }
  if (!titles) {
    container.setAttribute('aria-busy', 'true');
    container.replaceChildren(h('p', { class: 'sr-only', role: 'status' }, 'Sammlung wird geladen'),
      h('div', { class: 'grid', 'aria-hidden': 'true' }, ...Array.from({ length: 6 }, () => h('div', { class: 'cover skeleton' }))));
    return;
  }
  if (!titles.length) {
    container.replaceChildren(stateBox('Noch nichts eingetragen', 'Such nach einem Film oder Spiel und gib deine erste Bewertung ab.',
      button('Ersten Titel hinzufügen', { onclick: openAdd })));
    return;
  }
  const visible = visibleTitles();
  $('count').textContent = visible.length === titles.length ? `${titles.length} Titel` : `${visible.length} von ${titles.length} Titeln`;
  if (!visible.length) {
    container.replaceChildren(stateBox('Kein Treffer', 'Zu diesem Filter passt kein Titel in deiner Sammlung.',
      button('Filter zurücksetzen', { onclick: resetFilter })));
    return;
  }
  let grid = container.querySelector('ul.grid');
  if (!grid) {
    grid = h('ul', { class: 'grid', role: 'list' });
    container.replaceChildren(grid);
  }
  grid.replaceChildren(...visible.map(card));
}

function resetFilter() {
  $('toolbar').reset();
  renderList();
  $('filter-text').focus();
}

/* ---------- Wikipedia search (add dialog and cover picker) ---------- */

function createSearch({ label, value = '', getType, imagesOnly = false, onPick }) {
  const field = textField({ label, value, type: 'search', enterkeyhint: 'search', maxlength: 200 });
  const status = h('p', { class: 'search-status', role: 'status' });
  const error = errorBox();
  const results = h('ul', { class: imagesOnly ? 'cover-results' : 'results', role: 'list' });
  const el = h('div', { class: 'search' }, field.el, error, status, results);
  let timer;
  let controller;
  let picking = false;

  function cancel() {
    clearTimeout(timer);
    controller?.abort();
  }

  function resultItem(result, type) {
    const btn = h('button', { type: 'button', class: 'result' },
      coverImage(result.image_url, { name: '', type, lazy: true }),
      h('span', { class: 'result-text' },
        h('span', { class: 'result-name' }, result.name, result.year && h('span', { class: 'result-year' }, ` ${result.year}`)),
        !imagesOnly && result.description && h('span', { class: 'result-description' }, result.description)));
    btn.disabled = picking;
    btn.addEventListener('click', async () => {
      if (picking) return;
      picking = true;
      setError(error);
      const setDisabled = () => results.querySelectorAll('button').forEach((b) => { b.disabled = picking; });
      setDisabled();
      btn.classList.add('is-busy');
      try {
        await onPick(result, type);
      } catch (err) {
        setError(error, err.message, err.action);
        error.scrollIntoView({ block: 'nearest' });
      } finally {
        picking = false;
        setDisabled();
        btn.classList.remove('is-busy');
      }
    });
    return h('li', {}, btn);
  }

  async function run() {
    cancel();
    setError(error);
    const query = field.input.value.trim();
    if (query.length < 2) {
      results.replaceChildren();
      status.textContent = 'Mindestens zwei Zeichen eingeben.';
      return;
    }
    const own = controller = new AbortController();
    const type = getType();
    status.textContent = 'Suche läuft …';
    try {
      const data = await api(`/api/search?${new URLSearchParams({ type, q: query })}`, { signal: own.signal });
      if (own.signal.aborted) return;
      const found = imagesOnly ? data.results.filter((r) => r.image_url) : data.results;
      results.replaceChildren(...found.map((r) => resultItem(r, type)));
      if (found.length) status.textContent = `${found.length} Treffer aus Wikipedia`;
      else status.textContent = imagesOnly ? 'Keine Bilder gefunden.' : 'Nichts gefunden. Du kannst den Titel manuell anlegen.';
    } catch (err) {
      if (own.signal.aborted) return;
      results.replaceChildren();
      status.textContent = '';
      setError(error, err.message, button('Erneut versuchen', { onclick: run }));
    }
  }

  field.input.addEventListener('input', () => {
    cancel();
    setError(error);
    if (field.input.value.trim().length < 2) run();
    else timer = setTimeout(run, 500); // Wikipedia limits frequent requests
  });
  field.input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      run();
    }
  });
  if (!value) status.textContent = 'Mindestens zwei Zeichen eingeben.';

  return {
    el,
    input: field.input,
    cancel,
    run,
    restart() {
      results.replaceChildren();
      run();
    },
  };
}

/* ---------- Add dialog ---------- */

// Kept until something was added, so closing by accident loses nothing.
let addForm = null;

function openAdd() {
  addForm ??= createAddForm();
  $('add-body').replaceChildren(addForm.el);
  showDialog(addDialog);
  addForm.focus();
}

function duplicateError(err, { type, name, year }) {
  const existing = err.status === 409 && list.titles?.find((t) => t.type === type && t.year === year && fold(t.name) === fold(name));
  if (existing) {
    err.action = button('Vorhandenen Titel öffnen', {
      onclick: () => {
        addDialog.close();
        location.hash = `#/titel/${existing.id}`;
      },
    });
  }
  return err;
}

function createAddForm() {
  const search = createSearch({
    label: 'In Wikipedia suchen',
    getType: () => type.value,
    onPick: async (result, resultType) => {
      const { external_id, name, year, image_url } = result;
      const body = { type: resultType, name, year, external_id };
      if (image_url) body.image_url = image_url;
      try {
        const { title, warning } = await api('/api/titles', { method: 'POST', json: body });
        finish(title, warning);
      } catch (err) {
        throw duplicateError(err, body);
      }
    },
  });
  const type = typeField('film', () => {
    if (!manual.hidden) return;
    if (search.input.value.trim().length >= 2) search.restart();
  });

  const fields = nameAndYear();
  const fileError = h('p', { class: 'field-error', role: 'alert' });
  const preview = h('div', { class: 'file-preview' });
  const fileId = uid('file');
  const file = h('input', { type: 'file', id: fileId, class: 'sr-only', accept: IMAGE_TYPES.join(',') });
  const removeFile = button('Entfernen', { variant: 'btn-quiet', onclick: () => { file.value = ''; showFile(); file.focus(); } });
  let previewUrl;
  function showFile() {
    URL.revokeObjectURL(previewUrl);
    const chosen = file.files[0];
    fileError.textContent = chosen ? imageProblem(chosen) : '';
    if (fileError.textContent) file.value = '';
    const ok = file.files[0];
    preview.replaceChildren();
    if (ok) {
      previewUrl = URL.createObjectURL(ok);
      preview.append(h('img', { src: previewUrl, alt: 'Vorschau des gewählten Bildes' }));
    }
    removeFile.hidden = !ok;
  }
  file.addEventListener('change', showFile);
  removeFile.hidden = true;

  const manualError = errorBox();
  const save = button('Titel anlegen', { variant: 'btn-primary', type: 'submit' });
  const manual = h('form', { class: 'stack', novalidate: true, hidden: true },
    fields.el,
    h('div', { class: 'field' }, h('span', { class: 'field-label' }, 'Cover ', h('span', { class: 'hint' }, '(optional, höchstens 10 MB)')),
      h('div', { class: 'file-row' }, preview, file, h('label', { for: fileId, class: 'btn' }, icon('image'), 'Bild wählen'), removeFile), fileError),
    manualError,
    h('div', { class: 'form-actions' }, button('Zurück zur Suche', { onclick: () => setManual(false) }), save));
  onSubmit(manual, save, manualError, async () => {
    const values = fields.read();
    if (!values) return;
    const body = { type: type.value, ...values };
    const image = file.files[0];
    let title;
    let warning;
    try {
      ({ title, warning } = await api('/api/titles', { method: 'POST', json: body }));
    } catch (err) {
      throw duplicateError(err, body);
    }
    if (image) {
      try {
        title = await uploadCover(title.id, image);
      } catch (err) {
        warning = `Der Titel ist gespeichert, aber ohne Bild: ${err.message}`;
      }
    }
    finish(title, warning);
  });

  const toManual = h('div', { class: 'manual-switch' }, h('span', {}, 'Nicht dabei?'), button('Manuell anlegen', { onclick: () => setManual(true) }));
  function setManual(on) {
    manual.hidden = !on;
    search.el.hidden = on;
    toManual.hidden = on;
    if (on) {
      search.cancel();
      if (!fields.name.input.value) fields.name.input.value = search.input.value.trim();
      fields.name.input.focus();
    } else {
      search.input.focus();
      if (search.input.value.trim().length >= 2) search.restart();
    }
  }

  const form = {
    el: h('div', { class: 'stack' }, type.el, search.el, toManual, manual),
    focus: () => (manual.hidden ? search.input : fields.name.input).focus(),
    cancel: search.cancel,
  };

  function finish(title, warning) {
    URL.revokeObjectURL(previewUrl);
    if (addForm === form) addForm = null;
    const view = getView(title.id);
    view.notice = warning || '';
    setDetail(view, title);
    toast(`„${title.name}“ hinzugefügt`);
    if (!addDialog.open) return; // closed while saving: do not pull the user elsewhere
    addDialog.close();
    location.hash = `#/titel/${title.id}`;
  }

  return form;
}

addDialog.addEventListener('close', () => addForm?.cancel());

/* ---------- Detail view ---------- */

// Views survive closing the dialog, so typed review text is still there on return.
const views = new Map();
let currentView = null;

function getView(id) {
  if (!views.has(id)) views.set(id, createView(id));
  return views.get(id);
}

function createView(id) {
  const view = { id, detail: null, revision: 0, notice: '', panel: null, edits: new Map() };
  view.noticeEl = h('div', { class: 'notice', role: 'alert' });
  view.coverEl = h('div', { class: 'detail-cover' });
  view.headEl = h('div', { class: 'detail-head' });
  view.editButton = button('Bearbeiten', { iconName: 'edit', 'aria-expanded': 'false', onclick: () => togglePanel(view, 'edit') });
  view.coverButton = button('Cover', { iconName: 'image', 'aria-expanded': 'false', onclick: () => togglePanel(view, 'cover') });
  view.panelEl = h('div', { class: 'panel', hidden: true });
  view.reviewsHeading = h('h3', { tabindex: '-1' });
  view.reviewsEl = h('ul', { class: 'reviews', role: 'list' });
  const form = reviewForm({
    label: 'Bewertung speichern',
    save: async (values) => {
      const review = await api(`/api/titles/${id}/reviews`, { method: 'POST', json: values });
      setReviews(view, [review, ...view.detail.reviews.filter((r) => r.id !== review.id)]);
      toast('Bewertung gespeichert');
    },
    clearAfterSave: true,
  });
  view.el = h('article', { class: 'detail' },
    view.coverEl,
    view.headEl,
    h('div', { class: 'detail-main' },
      view.noticeEl,
      h('div', { class: 'detail-actions' }, view.editButton, view.coverButton,
        button('Löschen', { iconName: 'trash', onclick: () => deleteTitle(view) })),
      view.panelEl,
      h('section', {}, h('h3', {}, 'Neue Bewertung'), form.el),
      h('section', {}, view.reviewsHeading, view.reviewsEl)));
  return view;
}

function setDetail(view, detail) {
  view.detail = detail;
  view.revision++;
  renderDetail(view);
  upsertTitle(detail);
}

function setReviews(view, reviews) {
  reviews.sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || b.id - a.id);
  const sum = reviews.reduce((total, r) => total + r.rating, 0);
  setDetail(view, {
    ...view.detail,
    reviews,
    review_count: reviews.length,
    avg_rating: reviews.length ? sum / reviews.length : null,
  });
}

function renderDetail(view) {
  const { detail } = view;
  const { name, type, reviews } = detail;
  view.noticeEl.replaceChildren();
  if (view.notice) {
    view.noticeEl.append(h('p', {}, view.notice),
      h('button', { type: 'button', class: 'btn btn-icon', 'aria-label': 'Hinweis schließen', onclick: () => { view.notice = ''; view.noticeEl.replaceChildren(); } }, icon('close')));
  }
  if (view.coverUrl !== detail.cover_url || view.coverName !== name || !view.coverEl.firstChild) {
    view.coverUrl = detail.cover_url;
    view.coverName = name;
    view.coverEl.replaceChildren(coverImage(detail.cover_url, { name, type, alt: `Cover von ${name}` }));
  }
  view.headEl.replaceChildren(
    h('h2', {}, name),
    h('p', { class: 'detail-meta' }, metaText(detail)),
    detail.avg_rating === null
      ? h('p', { class: 'detail-meta' }, 'Noch nicht bewertet')
      : h('p', { class: 'average' }, icon('star'), h('strong', {}, averageFormat.format(detail.avg_rating)), h('span', {}, ' von 10'),
        h('span', { class: 'average-count' }, reviews.length === 1 ? '1 Bewertung' : `${reviews.length} Bewertungen`)));

  view.reviewsHeading.textContent = 'Bewertungen';
  view.reviewsEl.replaceChildren(...(reviews.length
    ? reviews.map((r) => reviewItem(view, r))
    : [h('li', { class: 'reviews-empty' }, 'Noch keine Bewertung.')]));
  if (view === currentView) setDialogTitle(name);
}

function setDialogTitle(name) {
  detailDialog.setAttribute('aria-label', name || 'Titel');
  document.title = name ? `${name} – ${pageTitle}` : pageTitle;
}

function reviewForm({ review, label, save, onCancel, clearAfterSave }) {
  const rating = ratingField(review?.rating);
  const text = textField({ label: 'Text', hint: '(optional)', value: review?.review, multiline: true, rows: 3, maxlength: 10000 });
  const error = errorBox();
  const submit = button(label, { variant: 'btn-primary', type: 'submit' });
  const el = h('form', { class: 'stack', novalidate: true }, rating.el, text.el, error,
    h('div', { class: 'form-actions' }, onCancel && button('Abbrechen', { onclick: onCancel }), submit));
  onSubmit(el, submit, error, async () => {
    if (rating.value === null) {
      rating.showError('Bitte eine Bewertung von 0 bis 10 wählen.');
      return;
    }
    const sent = text.input.value;
    await save({ rating: rating.value, review: sent.trim() });
    if (!clearAfterSave) return;
    rating.clear();
    if (text.input.value === sent) text.input.value = '';
  });
  return { el, focus: () => (el.querySelector('input:checked') ?? el.querySelector('input')).focus() };
}

function reviewItem(view, review) {
  const editing = view.edits.get(review.id);
  if (editing) return h('li', { class: 'review' }, editing.el);
  const date = h('time', { datetime: review.created_at }, dateFormat.format(new Date(review.created_at)));
  const label = `Bewertung vom ${date.textContent}`;
  return h('li', { class: 'review', 'data-review': review.id },
    h('div', { class: 'review-head' },
      h('p', { class: 'review-rating' }, h('strong', {}, String(review.rating)), ' von 10'), date,
      h('button', { type: 'button', class: 'btn btn-icon', 'data-edit': true, 'aria-label': `${label} bearbeiten`, title: 'Bearbeiten', onclick: () => editReview(view, review) }, icon('edit')),
      h('button', { type: 'button', class: 'btn btn-icon', 'aria-label': `${label} löschen`, title: 'Löschen', onclick: () => deleteReview(view, review) }, icon('trash'))),
    review.review && h('p', { class: 'review-text' }, review.review));
}

function editReview(view, review) {
  const close = () => {
    view.edits.delete(review.id);
    renderDetail(view);
    view.reviewsEl.querySelector(`[data-review="${review.id}"] [data-edit]`)?.focus();
  };
  const form = reviewForm({
    review,
    label: 'Änderung speichern',
    onCancel: close,
    save: async (values) => {
      const saved = await api(`/api/reviews/${review.id}`, { method: 'PUT', json: values });
      setReviews(view, view.detail.reviews.map((r) => (r.id === saved.id ? saved : r)));
      close();
      toast('Bewertung geändert');
    },
  });
  view.edits.set(review.id, form);
  renderDetail(view);
  form.focus();
}

async function deleteReview(view, review) {
  const deleted = await confirmAction({
    heading: 'Bewertung löschen?',
    text: 'Die Bewertung und ihr Text werden endgültig gelöscht.',
    label: 'Bewertung löschen',
    run: async () => {
      await deleteIgnoringMissing(`/api/reviews/${review.id}`);
      setReviews(view, view.detail.reviews.filter((r) => r.id !== review.id));
    },
  });
  if (!deleted) return;
  view.reviewsHeading.focus();
  toast('Bewertung gelöscht');
}

// Already gone is what the user wanted.
async function deleteIgnoringMissing(path) {
  try {
    await api(path, { method: 'DELETE' });
  } catch (err) {
    if (err.status !== 404) throw err;
  }
}

async function deleteTitle(view) {
  const { name } = view.detail;
  const deleted = await confirmAction({
    heading: 'Titel löschen?',
    text: `„${name}“ wird mit allen Bewertungen und dem Cover endgültig gelöscht.`,
    label: 'Titel löschen',
    run: () => deleteIgnoringMissing(`/api/titles/${view.id}`),
  });
  if (!deleted) return;
  if (currentView === view) detailDialog.close();
  removeTitle(view.id);
  toast(`„${name}“ gelöscht`);
}

/* Panels: edit title data, change cover */

function togglePanel(view, kind) {
  if (view.panel?.kind === kind) {
    closePanel(view);
    return;
  }
  closePanel(view);
  view.panel = kind === 'edit' ? editPanel(view) : coverPanel(view);
  view.panelEl.replaceChildren(view.panel.el);
  view.panelEl.hidden = false;
  view[`${kind}Button`].setAttribute('aria-expanded', 'true');
  view.panel.start();
}

function closePanel(view) {
  if (!view.panel) return;
  const { kind, stop } = view.panel;
  stop?.();
  view.panel = null;
  view.panelEl.hidden = true;
  view.panelEl.replaceChildren();
  const trigger = view[`${kind}Button`];
  trigger.setAttribute('aria-expanded', 'false');
  trigger.focus();
}

function editPanel(view) {
  const type = typeField(view.detail.type);
  const fields = nameAndYear(view.detail);
  const error = errorBox();
  const save = button('Speichern', { variant: 'btn-primary', type: 'submit' });
  const el = h('form', { class: 'stack', novalidate: true }, h('h3', {}, 'Titel bearbeiten'), type.el, fields.el, error,
    h('div', { class: 'form-actions' }, button('Abbrechen', { onclick: () => closePanel(view) }), save));
  onSubmit(el, save, error, async () => {
    const values = fields.read();
    if (!values) return;
    setDetail(view, await api(`/api/titles/${view.id}`, { method: 'PUT', json: { type: type.value, ...values } }));
    closePanel(view);
    toast('Änderungen gespeichert');
  });
  return { kind: 'edit', el, start: () => fields.name.input.focus() };
}

function coverPanel(view) {
  const error = errorBox();
  const done = (detail, message) => {
    view.notice = '';
    setDetail(view, detail);
    closePanel(view);
    toast(message);
  };
  const upload = button('Bild hochladen', { iconName: 'image', onclick: () => file.click() });
  const file = h('input', { type: 'file', accept: IMAGE_TYPES.join(','), hidden: true, 'aria-label': 'Bild hochladen' });
  file.addEventListener('change', () => {
    const image = file.files[0];
    if (!image) return;
    const problem = imageProblem(image);
    setError(error, problem);
    file.value = '';
    if (problem) return;
    whileBusy(upload, async () => {
      try {
        done(await uploadCover(view.id, image), 'Cover geändert');
      } catch (err) {
        setError(error, err.message);
      }
    });
  });
  const remove = view.detail.cover_url && button('Cover entfernen', {
    iconName: 'trash',
    onclick: async () => {
      let detail;
      const removed = await confirmAction({
        heading: 'Cover entfernen?',
        text: 'Das Bild wird gelöscht. Du kannst jederzeit ein neues wählen.',
        label: 'Cover entfernen',
        run: async () => { detail = await api(`/api/titles/${view.id}/cover`, { method: 'DELETE' }); },
      });
      if (removed) done(detail, 'Cover entfernt');
    },
  });
  const search = createSearch({
    label: 'Oder ein Bild aus Wikipedia nehmen',
    value: view.detail.name,
    getType: () => view.detail.type,
    imagesOnly: true,
    onPick: async (result) => {
      done(await api(`/api/titles/${view.id}/cover`, { method: 'PUT', json: { image_url: result.image_url } }), 'Cover geändert');
    },
  });
  const el = h('div', { class: 'stack' }, h('h3', {}, 'Cover ändern'),
    h('div', { class: 'button-row' }, upload, file, remove), error, search.el,
    h('div', { class: 'form-actions' }, button('Abbrechen', { onclick: () => closePanel(view) })));
  return { kind: 'cover', el, stop: search.cancel, start: () => { upload.focus(); search.run(); } };
}

/* ---------- Routing ---------- */

let shownId = null;

function routeId() {
  const match = /^#\/titel\/(\d{1,15})$/.exec(location.hash);
  return match ? Number(match[1]) : null;
}

function applyRoute() {
  const id = routeId();
  const cameFromList = shownId === null;
  if (id === null) {
    if (detailDialog.open) detailDialog.close();
    return;
  }
  if (addDialog.open) addDialog.close();
  if (confirmDialog.open && id !== shownId) confirmDialog.close();
  // Remember that "back" leads to the list; survives reloads.
  if (cameFromList && started && !history.state) history.replaceState({ fromList: true }, '');
  shownId = id;
  showTitle(id);
}

async function showTitle(id) {
  if (currentView && currentView.id !== id) closePanel(currentView);
  const view = getView(id);
  currentView = view;
  const body = $('detail-body');
  if (view.detail) {
    body.replaceChildren(view.el);
    setDialogTitle(view.detail.name);
  } else {
    body.replaceChildren(h('div', { class: 'detail', role: 'status' }, h('span', { class: 'sr-only' }, 'Titel wird geladen'),
      h('div', { class: 'detail-cover' }, h('div', { class: 'cover skeleton' }))));
    setDialogTitle('');
  }
  showDialog(detailDialog);
  detailDialog.scrollTop = 0;

  const { revision } = view;
  try {
    const detail = await api(`/api/titles/${id}`);
    if (view.revision !== revision || views.get(id) !== view) return; // changed meanwhile, ours is newer
    setDetail(view, detail);
    if (currentView === view) body.replaceChildren(view.el);
  } catch (err) {
    if (currentView !== view) return;
    if (err.status === 404) {
      removeTitle(id);
      body.replaceChildren(stateBox('Titel nicht gefunden', 'Diesen Titel gibt es nicht oder er wurde gelöscht.',
        button('Zur Sammlung', { 'data-close': true }), 'alert'));
    } else if (view.detail) {
      toast(err.message, 'error');
    } else {
      body.replaceChildren(stateBox('Der Titel konnte nicht geladen werden', err.message,
        button('Erneut versuchen', { onclick: () => showTitle(id) }), 'alert'));
    }
  }
}

detailDialog.addEventListener('close', () => {
  if (detailDialog.open) return;
  const closedId = shownId;
  shownId = null;
  if (currentView) closePanel(currentView);
  currentView = null;
  document.title = pageTitle;
  if (routeId() !== null) {
    if (history.state?.fromList) history.back();
    else history.replaceState(null, '', location.pathname + location.search);
  }
  // The card may have been rebuilt or deleted since it opened the dialog.
  (document.querySelector(`.card[data-id="${closedId}"]`) ?? $('add-button')).focus();
});

/* ---------- Start ---------- */

let started = false;
$('add-button').addEventListener('click', openAdd);
$('toolbar').addEventListener('input', renderList);
$('toolbar').addEventListener('submit', (e) => e.preventDefault());
window.addEventListener('hashchange', applyRoute);
loadTitles();
applyRoute();
started = true;
