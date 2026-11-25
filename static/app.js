(() => {
  const panesEl = document.getElementById('panes');
  const tabsEl = document.getElementById('tabs');
  const tabAddEl = document.getElementById('tab-add');
  const toolbar = document.getElementById('toolbar');
  const statusEl = document.getElementById('status');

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

  function activeTab() {
    return tabs.find((tab) => tab.id === activeId) || null;
  }

  function tabById(id) {
    return tabs.find((tab) => tab.id === id) || null;
  }

  function saveTabs() {
    try {
      localStorage.setItem('term-share.tabs', JSON.stringify(tabs.map((tab) => ({ id: tab.id, title: tab.title }))));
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

  function hardenTextarea(term) {
    const textarea = term.textarea;
    if (!textarea) return;
    textarea.setAttribute('autocapitalize', 'off');
    textarea.setAttribute('autocorrect', 'off');
    textarea.setAttribute('autocomplete', 'off');
    textarea.setAttribute('spellcheck', 'false');
  }

  function createTab(id, title) {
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
    term.open(pane);
    hardenTextarea(term);

    const tab = {
      id,
      title: title || 'shell',
      el,
      titleEl,
      pane,
      term,
      fit,
      socket: null,
      queue: [],
      want: false,
      failStreak: 0,
      delay: 500,
      timer: null,
    };
    el.dataset.state = 'closed';
    tabs.push(tab);
    bindPane(tab);

    term.onData((data) => {
      if (activeId === tab.id) sendInput(tab, applyModifiers(data));
    });
    term.onTitleChange((value) => {
      const clean = value.trim().slice(0, 40);
      if (!clean || clean === tab.title) return;
      tab.title = clean;
      titleEl.textContent = clean;
      saveTabs();
    });

    return tab;
  }

  function bindPane(tab) {
    let startY = null;
    tab.pane.addEventListener('touchstart', (event) => {
      if (event.touches.length === 1) startY = event.touches[0].clientY;
    }, { passive: true });
    tab.pane.addEventListener('touchmove', (event) => {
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
      }
    }, { passive: true });
    tab.pane.addEventListener('touchend', () => {
      startY = null;
    }, { passive: true });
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
      disconnect(prev);
    }
    activeId = tab.id;
    tab.pane.classList.add('active');
    tab.el.classList.add('active');
    tab.el.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    saveTabs();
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
      sendResize(tab);
      const queued = tab.queue;
      tab.queue = [];
      for (const payload of queued) send(tab, { type: 'input', data: payload });
    };

    ws.onmessage = (event) => {
      if (tab.socket !== ws) return;
      if (typeof event.data === 'string') return;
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
    if (!data) return;
    const payload = bytesToBase64(encoder.encode(data));
    if (tab.socket && tab.socket.readyState === WebSocket.OPEN) {
      send(tab, { type: 'input', data: payload });
      return;
    }
    if (tab.socket && tab.socket.readyState === WebSocket.CONNECTING && tab.queue.length < 64) {
      tab.queue.push(payload);
    }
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
    sendResize(tab);
  }

  function scheduleFit() {
    clearTimeout(fitTimer);
    fitTimer = setTimeout(fitActive, 120);
  }

  function changeFont(delta) {
    fontSize = Math.max(9, Math.min(24, fontSize + delta));
    try {
      localStorage.setItem('term-share.fontSize', String(fontSize));
    } catch {}
    for (const tab of tabs) tab.term.options.fontSize = fontSize;
    fitActive();
  }

  async function createSession() {
    const res = await api('/api/sessions', { method: 'POST' });
    if (!res.ok) throw new Error('cannot create session');
    const data = await res.json();
    return data.id;
  }

  async function addTab() {
    try {
      const id = await createSession();
      const tab = createTab(id, 'shell');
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
      else addTab();
    }
    saveTabs();
  }

  function closeTab(id) {
    removeTab(id, true);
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

  async function init() {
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
      });
    }
    for (const id of serverIds) {
      if (!ordered.some((entry) => entry.id === id)) ordered.push({ id, title: 'shell' });
    }
    if (ordered.length === 0) {
      try {
        ordered.push({ id: await createSession(), title: 'shell' });
      } catch {
        setStatus('off');
        return;
      }
    }

    for (const item of ordered) createTab(item.id, item.title);

    let active = null;
    try {
      active = localStorage.getItem('term-share.active');
    } catch {}
    if (!active || !tabs.some((tab) => tab.id === active)) active = tabs[0].id;
    activateTab(active);
    saveTabs();
  }

  tabsEl.addEventListener('click', (event) => {
    const tabEl = event.target.closest('.tab');
    if (!tabEl) return;
    if (event.target.closest('.tab-close')) {
      closeTab(tabEl.dataset.id);
      return;
    }
    activateTab(tabEl.dataset.id);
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
    if (button.id === 'logout') {
      await logout();
    }
  });

  window.addEventListener('resize', scheduleFit);
  if (window.visualViewport) window.visualViewport.addEventListener('resize', scheduleFit);
  new ResizeObserver(scheduleFit).observe(panesEl);

  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible') return;
    const tab = activeTab();
    if (tab && !tab.socket) connect(tab);
  });

  window.addEventListener('online', () => {
    const tab = activeTab();
    if (tab && !tab.socket) connect(tab);
  });

  init();
})();
