(() => {
  const panesEl = document.getElementById('panes');
  const tabsEl = document.getElementById('tabs');
  const tabAddEl = document.getElementById('tab-add');
  const toolbar = document.getElementById('toolbar');
  const statusEl = document.getElementById('status');
  const searchbarEl = document.getElementById('searchbar');
  const searchInput = document.getElementById('search-input');
  const scrollBottomEl = document.getElementById('scroll-bottom');
  const fileInput = document.getElementById('file-input');
  const modalEl = document.getElementById('modal');
  const modalTitle = document.getElementById('modal-title');
  const modalBody = document.getElementById('modal-body');
  const toastEl = document.getElementById('toast');
  const readonlyBadge = document.getElementById('readonly-badge');
  const notifyButton = document.getElementById('notify-toggle');

  const NET_INTERVALS = { slow: 100, normal: 16, fast: 8 };
  const KEY_SEQUENCES = {
    esc: '\x1b',
    tab: '\t',
    left: '\x1b[D',
    up: '\x1b[A',
    down: '\x1b[B',
    right: '\x1b[C',
  };
  const CTRL_ARROWS = {
    '\x1b[A': '\x1b[1;5A',
    '\x1b[B': '\x1b[1;5B',
    '\x1b[C': '\x1b[1;5C',
    '\x1b[D': '\x1b[1;5D',
  };
  const ALT_ARROWS = {
    '\x1b[A': '\x1b[1;3A',
    '\x1b[B': '\x1b[1;3B',
    '\x1b[C': '\x1b[1;3C',
    '\x1b[D': '\x1b[1;3D',
  };
  const THEME = {
    background: '#1c1c1f',
    foreground: '#ffffff',
    cursor: '#ffffff',
    selectionBackground: '#5e5c64',
    black: '#241f31',
    red: '#c01c28',
    green: '#2ec27e',
    yellow: '#f5c211',
    blue: '#1e78e4',
    magenta: '#9841bb',
    cyan: '#0ab9dc',
    white: '#c0bfbc',
    brightBlack: '#5e5c64',
    brightRed: '#ed333b',
    brightGreen: '#57e389',
    brightYellow: '#f8e45c',
    brightBlue: '#51a1ff',
    brightMagenta: '#c061cb',
    brightCyan: '#4fd2fd',
    brightWhite: '#f6f5f4',
  };

  const encoder = new TextEncoder();

  let netMode = readNetMode();
  let fontSize = readFontSize();
  let tabs = [];
  let activeId = null;
  let pendingCtrl = false;
  let pendingAlt = false;
  let fitTimer = null;
  let readOnly = false;
  let swRegistration = null;
  let toastTimer = null;
  let lastTabTap = { id: null, time: 0 };
  let notifyCursor = readNotifyCursor();

  function readNetMode() {
    try {
      const stored = localStorage.getItem('term-share.net');
      if (NET_INTERVALS[stored]) return stored;
    } catch {}
    return 'normal';
  }

  function readFontSize() {
    try {
      const stored = Number(localStorage.getItem('term-share.fontSize'));
      if (stored >= 9 && stored <= 24) return stored;
    } catch {}
    return 14;
  }

  function readNotifyCursor() {
    try {
      const stored = Number(localStorage.getItem('term-share.notifyId'));
      if (Number.isFinite(stored) && stored >= 0) return stored;
    } catch {}
    return 0;
  }

  function setNotifyCursor(id) {
    if (!Number.isFinite(id) || id < 0 || id === notifyCursor) return;
    notifyCursor = id;
    try {
      localStorage.setItem('term-share.notifyId', String(id));
    } catch {}
  }

  function activeTab() {
    return tabs.find((tab) => tab.id === activeId) || null;
  }

  function tabById(id) {
    return tabs.find((tab) => tab.id === id) || null;
  }

  function saveTabs() {
    try {
      localStorage.setItem('term-share.tabs', JSON.stringify(tabs.map((tab) => ({
        id: tab.id,
        title: tab.title,
        customTitle: tab.customTitle,
      }))));
      if (activeId) localStorage.setItem('term-share.active', activeId);
    } catch {}
  }

  async function api(path, options) {
    const res = await fetch(path, Object.assign({ cache: 'no-store' }, options || {}));
    if (res.status === 401) {
      location.replace('/login');
      throw new Error('unauthorized');
    }
    return res;
  }

  function setStatus(state) {
    statusEl.className = state;
    statusEl.title = state === 'ok' ? 'connected' : state === 'warn' ? 'reconnecting' : 'disconnected';
  }

  function showToast(title, body) {
    toastEl.textContent = body ? `${title}: ${body}` : title;
    toastEl.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      toastEl.hidden = true;
    }, 4000);
  }

  function hardenTextarea(term) {
    const textarea = term.textarea;
    if (!textarea) return;
    textarea.setAttribute('autocapitalize', 'off');
    textarea.setAttribute('autocorrect', 'off');
    textarea.setAttribute('autocomplete', 'off');
    textarea.setAttribute('spellcheck', 'false');
  }

  function createTab(id, title, customTitle) {
    const el = document.createElement('div');
    el.className = 'tab';
    el.dataset.id = id;
    el.setAttribute('role', 'tab');
    const titleEl = document.createElement('span');
    titleEl.className = 'tab-title';
    titleEl.textContent = title || 'shell';
    const closeEl = document.createElement('button');
    closeEl.type = 'button';
    closeEl.className = 'tab-close';
    closeEl.setAttribute('aria-label', 'close tab');
    closeEl.textContent = '×';
    el.append(titleEl, closeEl);
    tabsEl.append(el);

    const pane = document.createElement('div');
    pane.className = 'term-pane';
    panesEl.append(pane);

    const term = new Terminal({
      cursorBlink: true,
      fontFamily: '"term-share mono", "term-share symbols", monospace',
      fontSize,
      scrollback: 5000,
      theme: THEME,
    });
    const fit = new FitAddon.FitAddon();
    term.loadAddon(fit);
    const findAddon = new SearchAddon.SearchAddon();
    term.loadAddon(findAddon);
    term.open(pane);
    hardenTextarea(term);

    const tab = {
      id,
      title: title || 'shell',
      customTitle: Boolean(customTitle),
      el,
      titleEl,
      pane,
      term,
      fit,
      findAddon,
      socket: null,
      queue: [],
      want: false,
      failStreak: 0,
      delay: 500,
      timer: null,
      renaming: false,
    };
    el.dataset.state = 'closed';
    tabs.push(tab);
    bindPane(tab);

    term.onData((data) => {
      if (readOnly) return;
      if (activeId === tab.id) sendInput(tab, applyModifiers(data));
    });
    term.onTitleChange((value) => {
      if (tab.customTitle) return;
      const clean = value.trim().slice(0, 40);
      if (!clean || clean === tab.title) return;
      tab.title = clean;
      titleEl.textContent = clean;
      saveTabs();
    });
    term.onScroll(() => {
      if (activeId === tab.id) updateScrollButton();
    });

    return tab;
  }

  function bindPane(tab) {
    let startY = null;
    let pinchStart = null;
    let pinchFont = fontSize;

    tab.pane.addEventListener('touchstart', (event) => {
      if (event.touches.length === 2) {
        pinchStart = touchDistance(event.touches);
        pinchFont = fontSize;
        startY = null;
        return;
      }
      pinchStart = null;
      if (event.touches.length === 1) startY = event.touches[0].clientY;
    }, { passive: true });

    tab.pane.addEventListener('touchmove', (event) => {
      if (event.touches.length === 2 && pinchStart) {
        const ratio = touchDistance(event.touches) / pinchStart;
        if (ratio > 0.05) setFontSize(Math.round(pinchFont * ratio));
        return;
      }
      if (startY === null || event.touches.length !== 1) return;
      const touch = event.touches[0];
      const delta = startY - touch.clientY;
      const mouse = mouseReporting(tab.term);
      if (Math.abs(delta) < (mouse ? 24 : 16)) return;
      startY = touch.clientY;
      if (mouse) {
        dispatchWheel(tab.term, touch, delta > 0 ? 100 : -100);
      } else {
        tab.term.scrollLines(delta > 0 ? 3 : -3);
        updateScrollButton();
      }
    }, { passive: true });

    const reset = () => {
      startY = null;
      pinchStart = null;
    };
    tab.pane.addEventListener('touchend', reset, { passive: true });
    tab.pane.addEventListener('touchcancel', reset, { passive: true });
  }

  function touchDistance(touches) {
    const dx = touches[0].clientX - touches[1].clientX;
    const dy = touches[0].clientY - touches[1].clientY;
    return Math.hypot(dx, dy);
  }

  function mouseReporting(term) {
    const mode = term.modes && term.modes.mouseTrackingMode;
    return Boolean(mode) && mode !== 'none' && mode !== 'x10';
  }

  function dispatchWheel(term, touch, deltaY) {
    if (!term.element) return;
    term.element.dispatchEvent(new WheelEvent('wheel', {
      deltaY,
      deltaMode: WheelEvent.DOM_DELTA_PIXEL,
      clientX: touch.clientX,
      clientY: touch.clientY,
      cancelable: true,
    }));
  }

  function activateTab(id) {
    const tab = tabById(id);
    if (!tab) return;
    const prev = activeTab();
    if (prev && prev.id !== tab.id) {
      prev.pane.classList.remove('active');
      prev.el.classList.remove('active');
      prev.findAddon.clearDecorations();
      disconnect(prev);
    }
    activeId = tab.id;
    tab.pane.classList.add('active');
    tab.el.classList.add('active');
    tab.el.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    saveTabs();
    updateScrollButton();
    requestAnimationFrame(() => {
      if (activeId !== tab.id) return;
      fitActive();
      connect(tab);
      if (window.matchMedia('(pointer: fine)').matches) tab.term.focus();
    });
  }

  function connect(tab) {
    clearTimeout(tab.timer);
    tab.timer = null;
    if (tab.socket && (tab.socket.readyState === WebSocket.OPEN || tab.socket.readyState === WebSocket.CONNECTING)) return;
    tab.want = true;
    const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
    const url = `${scheme}://${location.host}/ws?session=${encodeURIComponent(tab.id)}&cols=${tab.term.cols}&rows=${tab.term.rows}`;
    if (activeId === tab.id) setStatus(tab.failStreak > 0 ? 'warn' : 'off');

    const ws = new WebSocket(url);
    ws.binaryType = 'arraybuffer';
    tab.socket = ws;
    tab.el.dataset.state = 'connecting';

    ws.onopen = () => {
      if (tab.socket !== ws) return;
      tab.failStreak = 0;
      tab.delay = 500;
      tab.el.dataset.state = 'open';
      tab.term.reset();
      if (activeId === tab.id) setStatus('ok');
      send(tab, { type: 'net', interval: NET_INTERVALS[netMode] });
      if (!readOnly) sendResize(tab);
      const queued = tab.queue;
      tab.queue = [];
      for (const payload of queued) send(tab, { type: 'input', data: payload });
      syncNotifications(true);
    };

    ws.onmessage = (event) => {
      if (tab.socket !== ws) return;
      if (typeof event.data === 'string') {
        handleServerMessage(event.data);
        return;
      }
      const bytes = new Uint8Array(event.data);
      if (bytes.length === 0 || bytes[0] !== 1) return;
      tab.term.write(bytes.subarray(1));
    };

    ws.onclose = () => {
      if (tab.socket !== ws) return;
      tab.socket = null;
      tab.el.dataset.state = 'closed';
      if (activeId === tab.id) setStatus('off');
      if (!tab.want) return;
      tab.failStreak++;
      tab.timer = setTimeout(() => connect(tab), tab.delay);
      tab.delay = Math.min(tab.delay * 2, 5000);
      if (tab.failStreak === 3) reconcile(tab);
    };

    ws.onerror = () => ws.close();
  }

  function disconnect(tab) {
    tab.want = false;
    tab.queue = [];
    tab.el.dataset.state = 'closed';
    clearTimeout(tab.timer);
    tab.timer = null;
    const ws = tab.socket;
    tab.socket = null;
    if (ws) ws.close();
  }

  async function reconcile(tab) {
    try {
      const res = await api('/api/sessions');
      if (!res.ok) return;
      const data = await res.json();
      if (!data.sessions.some((item) => item.id === tab.id)) removeTab(tab.id, false);
    } catch {}
  }

  function send(tab, message) {
    if (tab.socket && tab.socket.readyState === WebSocket.OPEN) tab.socket.send(JSON.stringify(message));
  }

  function sendResize(tab) {
    send(tab, { type: 'resize', cols: tab.term.cols, rows: tab.term.rows });
  }

  function sendInput(tab, data) {
    if (!data || readOnly) return;
    const payload = bytesToBase64(encoder.encode(data));
    if (tab.socket && tab.socket.readyState === WebSocket.OPEN) {
      send(tab, { type: 'input', data: payload });
      return;
    }
    if (tab.socket && tab.socket.readyState === WebSocket.CONNECTING && tab.queue.length < 64) {
      tab.queue.push(payload);
    }
  }

  function handleServerMessage(raw) {
    let message;
    try {
      message = JSON.parse(raw);
    } catch {
      return;
    }
    if (!message || message.type !== 'notify') return;
    if (Number.isFinite(message.id)) setNotifyCursor(message.id);
    deliverNotify(message.title, message.body, true);
  }

  function deliverNotify(title, body, native) {
    const name = title || 'term-share';
    if (native && window.TermShareAndroid && typeof window.TermShareAndroid.notify === 'function') {
      try {
        window.TermShareAndroid.notify(name, body || '');
      } catch {}
    }
    if (document.visibilityState === 'visible') showToast(name, body || '');
  }

  async function syncNotifications(show) {
    if (readOnly) return;
    let first = true;
    try {
      first = localStorage.getItem('term-share.notifyId') === null;
    } catch {}
    try {
      const res = await api(`/api/notifications?since=${encodeURIComponent(String(notifyCursor))}`);
      if (!res.ok) return;
      const data = await res.json();
      if (Array.isArray(data.notifications) && data.notifications.length && show && !first) {
        for (const item of data.notifications.slice(-3)) {
          deliverNotify(item.title, item.body, false);
        }
      }
      if (Number.isFinite(data.last)) setNotifyCursor(data.last);
    } catch {}
  }

  function applyModifiers(data) {
    const ctrl = pendingCtrl;
    const alt = pendingAlt;
    if (ctrl || alt) {
      pendingCtrl = false;
      pendingAlt = false;
      updateMods();
    }
    if (ctrl) {
      if (data.length === 1) {
        const code = data.toUpperCase().charCodeAt(0);
        if (code >= 64 && code <= 95) return String.fromCharCode(code - 64);
        if (code === 32) return '\x00';
      }
      if (CTRL_ARROWS[data]) return CTRL_ARROWS[data];
      return data;
    }
    if (alt) {
      if (data.length === 1) return '\x1b' + data;
      if (ALT_ARROWS[data]) return ALT_ARROWS[data];
      return data;
    }
    return data;
  }

  function updateMods() {
    for (const [name, active] of [['ctrl', pendingCtrl], ['alt', pendingAlt]]) {
      const button = toolbar.querySelector(`[data-mod="${name}"]`);
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
    }
  }

  function updateNetButtons() {
    for (const button of toolbar.querySelectorAll('[data-net]')) {
      const active = button.dataset.net === netMode;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
    }
  }

  function setNetMode(mode) {
    if (!NET_INTERVALS[mode]) return;
    netMode = mode;
    try {
      localStorage.setItem('term-share.net', mode);
    } catch {}
    updateNetButtons();
    const tab = activeTab();
    if (tab) send(tab, { type: 'net', interval: NET_INTERVALS[mode] });
  }

  function fitActive() {
    const tab = activeTab();
    if (!tab) return;
    try {
      tab.fit.fit();
    } catch {
      return;
    }
    if (!readOnly) sendResize(tab);
    updateScrollButton();
    if (!searchbarEl.hidden && searchInput.value && !tab.term.hasSelection()) runSearch(false);
  }

  function scheduleFit() {
    clearTimeout(fitTimer);
    fitTimer = setTimeout(fitActive, 120);
  }

  function setFontSize(value) {
    const next = Math.max(9, Math.min(24, Math.round(value)));
    if (next === fontSize) return;
    fontSize = next;
    try {
      localStorage.setItem('term-share.fontSize', String(fontSize));
    } catch {}
    for (const tab of tabs) tab.term.options.fontSize = fontSize;
    fitActive();
  }

  function changeFont(delta) {
    setFontSize(fontSize + delta);
  }

  function updateScrollButton() {
    const tab = activeTab();
    if (!tab) {
      scrollBottomEl.hidden = true;
      return;
    }
    const buffer = tab.term.buffer.active;
    scrollBottomEl.hidden = buffer.viewportY >= buffer.baseY;
  }

  function openSearch() {
    searchbarEl.hidden = false;
    const tab = activeTab();
    if (tab && tab.term.getSelection()) searchInput.value = tab.term.getSelection();
    searchInput.focus();
    searchInput.select();
  }

  function closeSearch() {
    searchbarEl.hidden = true;
    const tab = activeTab();
    if (tab) {
      tab.findAddon.clearDecorations();
      tab.term.focus();
    }
  }

  function runSearch(back) {
    const tab = activeTab();
    if (!tab) return;
    const query = searchInput.value;
    if (!query) {
      tab.findAddon.clearDecorations();
      return;
    }
    if (back) {
      tab.findAddon.findPrevious(query, { caseSensitive: false });
    } else {
      tab.findAddon.findNext(query, { caseSensitive: false, incremental: true });
    }
  }

  async function loadFonts() {
    if (!document.fonts) return;
    const pending = [];
    try {
      pending.push(document.fonts.load('14px "term-share mono"'));
    } catch {}
    try {
      pending.push(document.fonts.load('14px "term-share symbols"'));
    } catch {}
    try {
      await Promise.all(pending);
    } catch {}
  }

  async function loadIdentity() {
    try {
      const res = await api('/api/session');
      if (!res.ok) return true;
      const data = await res.json();
      readOnly = Boolean(data.readOnly);
      document.body.classList.toggle('readonly', readOnly);
      readonlyBadge.hidden = !readOnly;
      return true;
    } catch (err) {
      return String(err && err.message) !== 'unauthorized';
    }
  }

  async function createSession() {
    const res = await api('/api/sessions', { method: 'POST' });
    if (!res.ok) throw new Error('cannot create session');
    const data = await res.json();
    return data.id;
  }

  async function addTab() {
    if (readOnly) return;
    try {
      const id = await createSession();
      const tab = createTab(id, 'shell', false);
      activateTab(tab.id);
      saveTabs();
    } catch {}
  }

  function removeTab(id, deleteRemote) {
    const index = tabs.findIndex((tab) => tab.id === id);
    if (index === -1) return;
    const tab = tabs[index];
    const wasActive = activeId === id;
    if (wasActive) activeId = null;
    disconnect(tab);
    tab.term.dispose();
    tab.el.remove();
    tab.pane.remove();
    tabs.splice(index, 1);
    if (deleteRemote) api(`/api/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }).catch(() => {});
    if (wasActive) {
      if (tabs.length) activateTab(tabs[Math.min(index, tabs.length - 1)].id);
      else if (readOnly) showToast('Session is no longer available');
      else addTab();
    }
    saveTabs();
    updateScrollButton();
  }

  function closeTab(id) {
    if (readOnly) return;
    removeTab(id, true);
  }

  function beginRename(tab) {
    if (!tab || readOnly || tab.renaming) return;
    tab.renaming = true;
    const input = document.createElement('input');
    input.className = 'tab-rename';
    input.value = tab.title;
    input.maxLength = 40;
    input.autocomplete = 'off';
    tab.titleEl.hidden = true;
    tab.el.insertBefore(input, tab.titleEl);
    input.focus();
    input.select();

    let finished = false;
    const finish = (save) => {
      if (finished) return;
      finished = true;
      tab.renaming = false;
      const value = input.value.trim().slice(0, 40);
      input.remove();
      tab.titleEl.hidden = false;
      if (save && value) {
        tab.title = value;
        tab.customTitle = true;
        tab.titleEl.textContent = value;
        saveTabs();
      }
      requestAnimationFrame(() => {
        const current = activeTab();
        if (current && current.id === tab.id) current.term.focus();
      });
    };

    input.addEventListener('keydown', (event) => {
      event.stopPropagation();
      if (event.key === 'Enter') {
        event.preventDefault();
        finish(true);
      } else if (event.key === 'Escape') {
        event.preventDefault();
        finish(false);
      }
    });
    input.addEventListener('blur', () => finish(true));
  }

  function shellQuote(value) {
    return `'${String(value).replace(/'/g, `'\\''`)}'`;
  }

  async function uploadFiles(files) {
    if (readOnly || !files || !files.length) return;
    const form = new FormData();
    for (const file of files) form.append('file', file, file.name || 'file');
    try {
      const res = await api('/api/upload', { method: 'POST', body: form });
      if (!res.ok) {
        showToast('Upload failed');
        return;
      }
      const data = await res.json();
      if (!Array.isArray(data.files) || !data.files.length) return;
      const tab = activeTab();
      if (!tab) return;
      sendInput(tab, data.files.map(shellQuote).join(' ') + ' ');
      tab.term.focus();
    } catch (err) {
      if (String(err && err.message) !== 'unauthorized') showToast('Upload failed');
    }
  }

  function urlBase64ToUint8Array(base64) {
    const padding = '='.repeat((4 - (base64.length % 4)) % 4);
    const normalized = (base64 + padding).replace(/-/g, '+').replace(/_/g, '/');
    const raw = atob(normalized);
    const bytes = new Uint8Array(raw.length);
    for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
    return bytes;
  }

  function setNotifyState(enabled) {
    notifyButton.classList.toggle('active', enabled);
    notifyButton.setAttribute('aria-pressed', String(enabled));
  }

  async function setupPush() {
    if (readOnly) return;
    if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) {
      notifyButton.hidden = true;
      return;
    }
    try {
      swRegistration = await navigator.serviceWorker.register('/sw.js');
      const sub = await swRegistration.pushManager.getSubscription();
      setNotifyState(Boolean(sub));
    } catch {
      notifyButton.hidden = true;
    }
  }

  async function togglePush() {
    if (!swRegistration) return;
    try {
      const existing = await swRegistration.pushManager.getSubscription();
      if (existing) {
        await api('/api/push/unsubscribe', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ endpoint: existing.endpoint }),
        });
        await existing.unsubscribe();
        setNotifyState(false);
        showToast('Notifications off');
        return;
      }
      const permission = await Notification.requestPermission();
      if (permission !== 'granted') {
        showToast('Notifications are blocked');
        return;
      }
      const keyRes = await api('/api/push/key');
      if (!keyRes.ok) {
        showToast('Push is unavailable');
        return;
      }
      const { key } = await keyRes.json();
      const sub = await swRegistration.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: urlBase64ToUint8Array(key),
      });
      const res = await api('/api/push/subscribe', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(sub.toJSON()),
      });
      if (!res.ok) {
        await sub.unsubscribe().catch(() => {});
        showToast('Push is unavailable');
        return;
      }
      setNotifyState(true);
      showToast('Notifications on');
    } catch {
      showToast('Cannot change notification settings');
    }
  }

  function showModal(title, build) {
    modalTitle.textContent = title;
    modalBody.replaceChildren();
    build(modalBody);
    modalEl.hidden = false;
  }

  function hideModal() {
    modalEl.hidden = true;
    modalBody.replaceChildren();
  }

  function qrBlock(url) {
    const holder = document.createElement('div');
    holder.className = 'qr';
    try {
      const qr = qrcode(0, 'M');
      qr.addData(url);
      qr.make();
      holder.innerHTML = qr.createSvgTag({ cellSize: 4, margin: 8, scalable: true });
    } catch {}
    return holder;
  }

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      showToast('Copied');
      return;
    } catch {}
    const area = document.createElement('textarea');
    area.value = text;
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.append(area);
    area.select();
    try {
      document.execCommand('copy');
      showToast('Copied');
    } catch {
      showToast('Copy failed');
    }
    area.remove();
  }

  function linkModalContent(hint, url, onRevoke) {
    const body = document.createElement('div');
    const text = document.createElement('p');
    text.className = 'modal-hint';
    text.textContent = hint;
    body.append(text, qrBlock(url));

    const row = document.createElement('div');
    row.className = 'share-url';
    const input = document.createElement('input');
    input.type = 'text';
    input.readOnly = true;
    input.value = url;
    const copy = document.createElement('button');
    copy.type = 'button';
    copy.className = 'action primary';
    copy.textContent = 'Copy';
    copy.addEventListener('click', () => copyText(url));
    row.append(input, copy);
    body.append(row);

    if (onRevoke) {
      const actions = document.createElement('div');
      actions.className = 'modal-actions';
      const revoke = document.createElement('button');
      revoke.type = 'button';
      revoke.className = 'action danger';
      revoke.textContent = 'Revoke link';
      revoke.addEventListener('click', onRevoke);
      actions.append(revoke);
      body.append(actions);
    }
    return body;
  }

  async function openShareModal() {
    const tab = activeTab();
    if (!tab || readOnly) return;
    try {
      const res = await api(`/api/sessions/${encodeURIComponent(tab.id)}/share`, { method: 'POST' });
      if (!res.ok) {
        showToast('Cannot create share link');
        return;
      }
      const data = await res.json();
      const url = `${location.origin}/login?share=${encodeURIComponent(data.token)}`;
      showModal('Share this session', (body) => {
        body.append(linkModalContent(
          'Read-only link: anyone with it can watch this terminal but cannot type. Revoke it to disable access.',
          url,
          async () => {
            try {
              await api(`/api/sessions/${encodeURIComponent(tab.id)}/share`, { method: 'DELETE' });
              hideModal();
              showToast('Share link revoked');
            } catch {}
          },
        ));
      });
    } catch {}
  }

  async function openLinkModal() {
    if (readOnly) return;
    try {
      const res = await api('/api/link', { method: 'POST' });
      if (!res.ok) {
        showToast('Cannot create sign-in link');
        return;
      }
      const data = await res.json();
      const url = `${location.origin}/login?code=${encodeURIComponent(data.code)}`;
      showModal('Sign in on another device', (body) => {
        body.append(linkModalContent(
          'Open this link or scan the code on the device you want to sign in. Valid for 5 minutes, single use.',
          url,
          null,
        ));
      });
    } catch {}
  }

  async function logout() {
    if (!confirm('Log out of term-share?')) return;
    try {
      await fetch('/api/logout', { method: 'POST' });
    } catch {}
    location.replace('/login');
  }

  function bytesToBase64(bytes) {
    let binary = '';
    for (const byte of bytes) binary += String.fromCharCode(byte);
    return btoa(binary);
  }

  async function init() {
    if (!(await loadIdentity())) return;
    updateNetButtons();
    await loadFonts();

    let stored = [];
    try {
      const parsed = JSON.parse(localStorage.getItem('term-share.tabs') || '[]');
      if (Array.isArray(parsed)) stored = parsed;
    } catch {}

    let serverIds = [];
    try {
      const res = await api('/api/sessions');
      if (!res.ok) throw new Error('cannot list sessions');
      const data = await res.json();
      serverIds = data.sessions.map((item) => item.id);
    } catch (err) {
      if (String(err && err.message) === 'unauthorized') return;
      setStatus('off');
      return;
    }

    const ordered = [];
    for (const item of stored) {
      if (!item || typeof item.id !== 'string') continue;
      if (!serverIds.includes(item.id) || ordered.some((entry) => entry.id === item.id)) continue;
      ordered.push({
        id: item.id,
        title: typeof item.title === 'string' && item.title ? item.title : 'shell',
        customTitle: Boolean(item.customTitle),
      });
    }
    for (const id of serverIds) {
      if (!ordered.some((entry) => entry.id === id)) ordered.push({ id, title: 'shell', customTitle: false });
    }
    if (ordered.length === 0) {
      if (readOnly) {
        setStatus('off');
        showToast('Session is not available');
      } else {
        try {
          ordered.push({ id: await createSession(), title: 'shell', customTitle: false });
        } catch {
          setStatus('off');
          return;
        }
      }
    }

    for (const item of ordered) createTab(item.id, item.title, item.customTitle);

    if (!tabs.length) {
      setupPush();
      return;
    }

    let active = null;
    try {
      active = localStorage.getItem('term-share.active');
    } catch {}
    if (!active || !tabs.some((tab) => tab.id === active)) active = tabs[0].id;
    activateTab(active);
    saveTabs();

    setupPush();
    syncNotifications(false);
  }

  tabsEl.addEventListener('click', (event) => {
    const tabEl = event.target.closest('.tab');
    if (!tabEl) return;
    if (event.target.closest('.tab-close')) {
      closeTab(tabEl.dataset.id);
      return;
    }
    const id = tabEl.dataset.id;
    const now = Date.now();
    const doubleTap = Boolean(event.target.closest('.tab-title'))
      && lastTabTap.id === id
      && now - lastTabTap.time < 400;
    lastTabTap = { id, time: now };
    activateTab(id);
    if (doubleTap) requestAnimationFrame(() => beginRename(tabById(id)));
  });

  tabAddEl.addEventListener('click', () => {
    addTab();
  });

  toolbar.addEventListener('pointerdown', (event) => {
    if (event.target.closest('button')) event.preventDefault();
  });

  toolbar.addEventListener('click', async (event) => {
    const button = event.target.closest('button');
    if (!button) return;
    if (button.dataset.net) {
      setNetMode(button.dataset.net);
      return;
    }
    const mod = button.dataset.mod;
    if (mod === 'ctrl') {
      pendingCtrl = !pendingCtrl;
      pendingAlt = false;
      updateMods();
      const tab = activeTab();
      if (tab) tab.term.focus();
      return;
    }
    if (mod === 'alt') {
      pendingAlt = !pendingAlt;
      pendingCtrl = false;
      updateMods();
      const tab = activeTab();
      if (tab) tab.term.focus();
      return;
    }
    const key = button.dataset.key;
    if (key && KEY_SEQUENCES[key]) {
      const tab = activeTab();
      if (tab) {
        sendInput(tab, applyModifiers(KEY_SEQUENCES[key]));
        tab.term.focus();
      }
      return;
    }
    if (button.id === 'font-up') {
      changeFont(1);
      return;
    }
    if (button.id === 'font-down') {
      changeFont(-1);
      return;
    }
    if (button.id === 'find-button') {
      openSearch();
      return;
    }
    if (button.id === 'file-button') {
      fileInput.click();
      return;
    }
    if (button.id === 'notify-toggle') {
      await togglePush();
      return;
    }
    if (button.id === 'share-button') {
      await openShareModal();
      return;
    }
    if (button.id === 'link-button') {
      await openLinkModal();
      return;
    }
    if (button.id === 'logout') {
      await logout();
    }
  });

  searchInput.addEventListener('input', () => runSearch(false));
  searchInput.addEventListener('keydown', (event) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      runSearch(event.shiftKey);
    } else if (event.key === 'Escape') {
      event.preventDefault();
      closeSearch();
    }
  });
  document.getElementById('search-prev').addEventListener('click', () => runSearch(true));
  document.getElementById('search-next').addEventListener('click', () => runSearch(false));
  document.getElementById('search-close').addEventListener('click', closeSearch);

  scrollBottomEl.addEventListener('click', () => {
    const tab = activeTab();
    if (!tab) return;
    tab.term.scrollToBottom();
    updateScrollButton();
  });

  fileInput.addEventListener('change', () => {
    uploadFiles(fileInput.files);
    fileInput.value = '';
  });

  document.addEventListener('paste', (event) => {
    const files = event.clipboardData && event.clipboardData.files;
    if (!files || !files.length) return;
    event.preventDefault();
    uploadFiles(files);
  });

  modalEl.addEventListener('click', (event) => {
    if (event.target === modalEl) hideModal();
  });
  document.getElementById('modal-close').addEventListener('click', hideModal);

  window.addEventListener('keydown', (event) => {
    if ((event.ctrlKey || event.metaKey) && event.shiftKey && event.key.toLowerCase() === 'f') {
      event.preventDefault();
      openSearch();
      return;
    }
    if (event.key === 'Escape' && !modalEl.hidden) {
      event.preventDefault();
      hideModal();
    }
  }, true);

  window.addEventListener('resize', scheduleFit);
  if (window.visualViewport) window.visualViewport.addEventListener('resize', scheduleFit);
  new ResizeObserver(scheduleFit).observe(panesEl);

  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible') return;
    const tab = activeTab();
    if (tab && !tab.socket) connect(tab);
    syncNotifications(true);
  });

  window.addEventListener('online', () => {
    const tab = activeTab();
    if (tab && !tab.socket) connect(tab);
  });

  init();
})();
