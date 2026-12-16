(() => {
  const host = document.createElement('div');
  host.id = 'shared-update-center';
  const root = host.attachShadow({ mode: 'open' });
  document.body.append(host);

  // Shadow DOM 隔离各应用的布局规则，同时继承 xwang-ui 的浅色 / 深色主题。
  const icon = path => `<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">
    <path d="${path}" fill="none" stroke="currentColor" stroke-width="1.8"
      stroke-linecap="round" stroke-linejoin="round"/>
  </svg>`;
  const icons = {
    app: icon('M4 4h6v6H4z M14 4h6v6h-6z M4 14h6v6H4z M14 14h6v6h-6z'),
    scraper: icon('M8 6l-6 6 6 6 M16 6l6 6-6 6 M14 3l-4 18'),
    dlre: icon('M12 3v12 M7 10l5 5 5-5 M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4'),
    external: icon('M14 4h6v6 M20 4l-9 9 M10 5H6a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h11a2 2 0 0 0 2-2v-4'),
    restart: icon('M3 11a9 9 0 1 1 2 7 M3 5v6h6'),
    arrow: icon('M4 12h16m-6-6 6 6-6 6'),
    chevron: icon('m6 9 6 6 6-6'),
  };
  root.innerHTML = `<style>
    :host {
      --accent: color-mix(in srgb, var(--color-primary) 81%, var(--color-foreground));
      --positive: color-mix(in srgb, var(--color-success) 65%, var(--color-foreground));
      --negative: color-mix(in srgb, var(--color-danger) 78%, var(--color-foreground));
      --caution: color-mix(in srgb, var(--color-warning) 64%, var(--color-foreground));
      font: 14px/1.55 var(--font-sans);
      --wails-draggable: no-drag;
      -webkit-app-region: no-drag;
    }
    *, *::before, *::after { box-sizing: border-box }
    [hidden], .message:empty, .notice:empty, #subtitle:empty { display: none !important }
    dialog {
      width: min(520px, calc(100vw - 32px));
      max-height: min(88vh, calc(100vh - 32px));
      padding: 0;
      border: 1px solid var(--color-border);
      border-radius: calc(var(--radius-card) * 2);
      background: var(--color-surface);
      color: var(--color-foreground);
      box-shadow: var(--shadow-dialog);
      font: inherit;
      overflow: hidden;
    }
    dialog[open] { display: flex; flex-direction: column }
    dialog::backdrop { background: var(--color-overlay); backdrop-filter: blur(3px) }
    @media (prefers-reduced-motion: no-preference) {
      dialog[open] { animation: enter var(--duration-base) var(--ease-out) }
      dialog[open]::backdrop { animation: fade var(--duration-fast) }
      @keyframes enter { from { opacity: 0; transform: translateY(6px) scale(.985) } }
      @keyframes fade { from { opacity: 0 } }
    }
    header {
      position: relative;
      flex: none;
      display: grid;
      align-content: center;
      min-height: 108px;
      padding: 20px 162px 20px 24px;
      background: linear-gradient(108deg, var(--color-surface), var(--color-primary-soft));
      border-bottom: 1px solid var(--color-border);
      isolation: isolate;
    }
    header::before {
      content: "";
      position: absolute;
      inset: 0;
      background: radial-gradient(var(--color-primary) .85px, transparent 1px) 0 0 / 13px 13px;
      mask-image: linear-gradient(to right,transparent 40%,black);
      opacity: .16;
      z-index: -1;
    }
    .art { position: absolute; right: 12px; top: 50%; transform: translateY(-50%); width: 154px }
    h2 { font-size: 21px; line-height: 1.4; margin: 0; letter-spacing: -.02em; outline: none }
    #subtitle { margin: 6px 0 0; color: var(--color-muted); font-size: 13px }
    main { padding: 0 24px; min-height: 0; overflow: auto; overscroll-behavior: contain }
    .item { padding-block: 18px; display: grid; grid-template-columns: 40px minmax(0,1fr); gap: 8px 13px }
    .item + .item { border-top: 1px solid var(--color-border) }
    .icon { width: 16px; height: 16px; flex: none; display: block }
    .tile {
      display: grid;
      place-items: center;
      background: var(--color-primary-soft);
      color: var(--accent);
      width: 40px;
      height: 40px;
      border-radius: var(--radius-panel);
      margin-top: 2px;
    }
    .tile .icon { width: 22px; height: 22px }
    [data-id="scraper"] .tile {
      background: color-mix(in srgb, var(--color-primary-soft) 70%, var(--color-danger-soft));
      color: color-mix(in srgb, var(--accent) 72%, var(--color-danger));
    }
    [data-id="dlre"] .tile {
      background: color-mix(in srgb, var(--color-success-soft), var(--color-primary-soft));
      color: color-mix(in srgb, var(--positive) 65%, var(--accent));
    }
    .row, .versions, .line, footer, button, summary {
      display: flex;
      align-items: center;
      gap: 8px;
    }
    .row { justify-content: space-between; min-width: 0 }
    .name { font-size: 15px; font-weight: 600; overflow-wrap: anywhere }
    .versions, .size, .line, .message, .notes, .status {
      font-size: 12px;
      color: var(--color-muted);
      font-variant-numeric: tabular-nums;
    }
    .versions { flex-wrap: wrap; gap: 3px 8px; margin-top: 4px; overflow-wrap: anywhere }
    .versions .icon { width: 14px; color: var(--color-muted) }
    [data-state="installed"] .versions :is(.current,.icon) { display: none }
    .latest { color: var(--accent); font-weight: 600 }
    .status { color: var(--accent); font-weight: 500 }
    .size, .status { flex: none; white-space: nowrap }
    .extra { grid-column: 2; min-width: 0; display: flex; flex-direction: column; gap: 8px }
    .message, .notes, .notice { overflow-wrap: anywhere; white-space: pre-wrap; user-select: text }
    .notes {
      background: var(--color-background);
      border-radius: var(--radius-card);
      padding: 10px 12px;
      margin-top: 8px;
      line-height: 1.7;
    }
    button, summary {
      cursor: pointer;
      font: inherit;
      border: 1px solid var(--color-border-strong);
      border-radius: var(--radius-card);
      background: transparent;
      color: inherit;
      justify-content: center;
      padding: 0 15px;
      min-height: 36px;
      font-weight: 500;
      transition: background-color var(--duration-fast), color var(--duration-fast);
    }
    button:hover:not(:disabled) { background: var(--color-surface-2) }
    button:disabled { opacity: .55; cursor: default }
    button:focus-visible, summary:focus-visible { outline: 2px solid var(--color-primary); outline-offset: 2px }
    .primary { background: var(--color-primary); border-color: transparent; color: var(--color-on-primary); font-weight: 600 }
    .primary:hover:not(:disabled) { background: var(--color-primary-hover) }
    .primary:active:not(:disabled) { background: var(--color-primary-active) }
    .page, summary {
      width: fit-content;
      min-height: 22px;
      padding: 0;
      font-size: 12px;
      gap: 4px;
      color: var(--color-muted);
      border: none;
      border-radius: var(--radius-control);
    }
    .page { color: var(--accent); float: right; margin-left: 10px }
    .page .icon, summary .icon { width: 14px; height: 14px }
    .page:hover:not(:disabled), summary:hover { color: var(--accent); background: transparent; text-decoration: underline }
    summary { list-style: none }
    summary::-webkit-details-marker { display: none }
    details[open] summary .icon { transform: rotate(180deg) }
    .line { justify-content: space-between }
    progress {
      display: block; width: 100%; height: 6px; border: none;
      appearance: none; overflow: hidden; background: var(--color-surface-3);
      border-radius: var(--radius-pill); margin-top: 6px; accent-color: var(--color-primary);
    }
    progress::-webkit-progress-bar { background: var(--color-surface-3) }
    progress::-webkit-progress-value { background: var(--color-primary); border-radius: var(--radius-pill) }
    progress:indeterminate { appearance: auto }
    .notice { font-size: 13px; padding: 10px 12px; margin-bottom: 14px; border-radius: var(--radius-card) }
    #error { background: var(--color-danger-soft); color: var(--negative) }
    [data-state="failed"] :is(.message,.status) { color: var(--negative) }
    [data-state="cancelled"] .status { color: var(--color-muted) }
    [data-state="manual"] .status, [data-state="waiting"] .status { color: var(--caution) }
    [data-state="installed"] .status, [data-state="ready"] .status { color: var(--positive) }
    footer {
      flex: none;
      justify-content: flex-end;
      flex-wrap: wrap;
      gap: 10px;
      padding: 16px 24px;
      background: var(--color-background);
      border-top: 1px solid var(--color-border);
    }
    #hint { margin-right: auto; color: var(--color-muted); font-size: 12px; flex: 1 1 150px }
    #toast {
      position: fixed;
      left: 50%;
      bottom: 28px;
      transform: translateX(-50%);
      background: var(--color-foreground);
      color: var(--color-surface);
      padding: 10px 18px;
      max-width: min(90vw,540px);
      overflow-wrap: anywhere;
      font-size: 13px;
      border-radius: var(--radius-panel);
      box-shadow: var(--shadow-card);
      z-index: 1000;
      opacity: 0;
      transition: opacity var(--duration-base);
      pointer-events: none;
    }
    #toast.show { opacity: 1 }
    @media (max-height: 650px) {
      header { min-height: 92px; padding-block: 14px }
      .art { width: 132px }
      .item { padding-block: 12px }
      footer { padding-block: 12px }
    }
    @media (max-width: 500px) {
      header { padding: 16px 18px; min-height: 88px }
      .art { display: none }
      main { padding-inline: 16px }
      footer { padding: 12px 16px }
      .item { grid-template-columns: 32px minmax(0,1fr); column-gap: 10px }
      .tile { width: 32px; height: 32px }
      .extra { grid-column: 1/-1 }
      .row { flex-wrap: wrap; gap: 4px }
    }
  </style>
  <dialog aria-labelledby="heading" aria-describedby="subtitle">
    <header>
      <h2 id="heading" tabindex="-1" autofocus></h2>
      <p id="subtitle" role="status"></p>
      <svg class="art" aria-hidden="true" viewBox="0 0 164 100" fill="none">
        <defs>
          <linearGradient id="blue" x1=".3" x2=".75" y2="1">
            <stop stop-color="#99d7ff"/><stop offset=".5" stop-color="#548dff"/><stop offset="1" stop-color="#1444e1"/>
          </linearGradient>
          <linearGradient id="glass" x2=".3" y2="1">
            <stop stop-color="white"/><stop offset="1" stop-color="#bbe1ff"/>
          </linearGradient>
          <filter id="shadow" x="-.5" y="-.5" width="2" height="2">
            <feDropShadow dx="0" dy="4" stdDeviation="4" flood-color="#1745c5" flood-opacity=".25"/>
          </filter>
          <path id="spark" d="M0 -8 Q1 -1 8 0 Q1 1 0 8 Q-1 1 -8 0 Q-1 -1 0 -8Z"/>
        </defs>
        <ellipse cx="82" cy="54" rx="74" ry="21" transform="rotate(-11 82 54)" stroke="#77a5ff" stroke-opacity=".7" stroke-dasharray="3 4"/>
        <use href="#spark" x="31" y="29" fill="#6593ff"/>
        <use href="#spark" transform="translate(137 68) scale(.75)" fill="#679fff"/>
        <circle cx="120" cy="17" r="2.4" fill="#94b6ff"/>
        <circle cx="37" cy="78" r="2.2" fill="#6fafff"/>
        <g transform="rotate(-10 81 50)" filter="url(#shadow)">
          <rect x="49" y="22" width="64" height="64" rx="18" fill="#204bd6"/>
          <rect x="49" y="16" width="64" height="64" rx="18" fill="url(#blue)" stroke="url(#glass)" stroke-width="1.5"/>
          <path d="M51 35 Q51 18 68 18 H94 Q110 18 111 34 Q77 37 51 61Z" fill="white" opacity=".12"/>
          <path d="M81 57V34 M67 47l14-14 14 14 M72 65h18" stroke="#1141bf" stroke-width="7" stroke-linecap="round" stroke-linejoin="round" opacity=".25"/>
          <path d="M81 54V31 M67 44l14-14 14 14 M72 63h18" stroke="white" stroke-width="7" stroke-linecap="round" stroke-linejoin="round"/>
        </g>
      </svg>
    </header>
    <main>
      <div id="list"></div>
      <div class="notice" id="error" role="alert"></div>
    </main>
    <footer>
      <span id="hint"></span>
      <button id="later">稍后再说</button>
      <button id="update" class="primary">${icons.dlre}<span>立即更新</span></button>
      <button id="cancel">取消下载</button>
      <button id="restartNo">暂不重启</button>
      <button id="restartYes" class="primary">${icons.restart}立即重启</button>
    </footer>
  </dialog>
  <div id="toast" role="status"></div>`;

  const $ = selector => root.querySelector(selector);
  // Wails v3：更新服务名按 Go 模块路径生成，由页面 meta 声明；运行时通过内置的
  // /wails/runtime.js 加载，共享脚本不再依赖各项目的 bindings 或 v2 兼容全局。
  const serviceName = document.querySelector('meta[name="wails-update-service"]')?.content?.trim() || '';
  let runtimePromise = null;
  const runtime = () => runtimePromise || (runtimePromise = import('/wails/runtime.js'));
  const call = (method, ...args) => runtime().then(rt => rt.Call.ByName(`${serviceName}.${method}`, ...args));
  const service = serviceName ? new Proxy({}, {
    get: (_target, method) => typeof method === 'string' ? (...args) => call(method, ...args) : undefined,
  }) : null;
  const api = () => service;
  const openURL = url => runtime().then(rt => rt.Browser.OpenURL(url)).catch(() => {});
  const showWindow = () => runtime().then(rt => rt.Window.Show()).catch(() => {});
  const dialog = $('dialog');
  const labels = {
    available: '可更新', downloading: '正在下载', ready: '已就绪', waiting: '等待任务结束',
    failed: '更新失败', installed: '已更新', restarting: '正在重启', manual: '手动更新',
    current: '已是最新', unavailable: '不可用', unknown: '检查中', cancelled: '已取消',
  };
  const activities = {
    download: '正在下载更新', mirror: '正在通过镜像下载', apply: '正在安装', discard: '正在清理更新包',
  };
  let state = null, error = '', ok = '', activity = '', toastTimer = 0, pending = null, cancelled = false;
  const rows = new Map();
  const dismissed = new Set();
  const sleep = ms => new Promise(done => setTimeout(done, ms));
  const text = (el, value) => {
    if (el.textContent !== value) el.textContent = value;
  };
  const items = () => (state?.items || []).filter(x => rows.has(x.id));
  const available = s => (s?.items || []).filter(x => x.state === 'available');
  const installable = x => !x.manualOnly && ['available', 'ready', 'failed'].includes(x.state);
  const keyOf = list => list.map(x => x.id + ':' + (x.latest || '')).join('|');
  const size = n => n >= 1048576 ? (n / 1048576).toFixed(1) + ' MB' : Math.ceil(n / 1024) + ' KB';
  const version = v => /^\d/.test(v) ? 'v' + v : v;
  const cancelledDownload = x => cancelled && x.state === 'failed' &&
    /context canceled|已取消/.test(x.message || '');

  function toast(message) {
    const el = $('#toast');
    text(el, message);
    el.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.remove('show'), 2600);
  }

  // 每次打开时创建一次。轮询仅更新变化的字段，保留说明的展开状态、滚动位置和键盘焦点。
  function createRow(item) {
    const box = document.createElement('section');
    box.className = 'item';
    box.dataset.id = item.id;
    box.innerHTML = `
      <span class="tile">${icons[item.id] || icons.app}</span>
      <div>
        <div class="row"><strong class="name"></strong><span class="status"></span></div>
        <div class="row">
          <div class="versions">
            <span class="current"></span>${icons.arrow}<span class="latest"></span>
          </div>
          <span class="size"></span>
        </div>
      </div>
      <div class="extra">
        <div class="message"></div>
        <div class="transfer">
          <div class="line"><span class="bytes"></span><strong class="percent"></strong></div>
          <progress></progress>
        </div>
        <div class="links">
          <button class="page">发布页${icons.external}</button>
          <details>
            <summary>更新说明${icons.chevron}</summary>
            <div class="notes"></div>
          </details>
        </div>
      </div>`;
    const find = selector => box.querySelector(selector);
    const page = find('.page');
    page.title = '打开' + item.label + '的 GitHub 发布页';
    let releaseURL = '';
    page.onclick = () => { if (releaseURL) void openURL(releaseURL); };
    const bar = find('progress');
    bar.setAttribute('aria-label', item.label + '下载进度');
    const status = find('.status');
    const current = find('.current');
    const latest = find('.latest');
    const message = find('.message');
    const notes = find('.notes');
    const details = find('details');
    const links = find('.links');
    const transfer = find('.transfer');
    const bytes = find('.bytes');
    const percent = find('.percent');
    const total = find('.size');
    text(find('.name'), item.label);
    box.setAttribute('aria-label', item.label);

    function update(x) {
      const downloading = x.state === 'downloading';
      const kind = x.manualOnly ? 'manual' : cancelledDownload(x) ? 'cancelled' : x.state;
      box.dataset.state = kind;
      const queued = kind === 'available' && ['download', 'mirror'].includes(activity);
      text(status, queued ? '等待下载' : labels[kind] || kind);
      text(current, version(x.current) || (x.path ? '版本未知' : '未安装'));
      text(latest, version(x.latest) || '版本未知');
      text(total, x.size > 0 && !downloading ? size(x.size) : '');
      // 后端的错误说明和发布说明均只作为文本显示。
      const redundant = kind === 'cancelled' || x.message === '已下载并校验，等待应用' ||
        (kind === 'available' && x.message === '尚未安装');
      text(message, redundant ? '' : x.message || '');
      text(notes, x.notes || '');
      details.hidden = !x.notes;
      releaseURL = /^https:\/\/github\.com\//.test(x.page || '') ? x.page : '';
      page.hidden = !releaseURL;
      page.disabled = Boolean(activity);
      links.hidden = page.hidden && details.hidden;
      transfer.hidden = !downloading;
      if (downloading) {
        const done = Math.max(0, x.downloaded || 0);
        text(bytes, x.size ? `${size(done)} / ${size(x.size)}` : `已下载 ${size(done)}`);
        if (x.size > 0) {
          bar.max = x.size;
          bar.value = done;
          text(percent, Math.min(100, done / x.size * 100).toFixed(1) + '%');
        } else {
          bar.removeAttribute('value');
          text(percent, '');
        }
      }
    }
    rows.set(item.id, update);
    return box;
  }

  function open(list) {
    dismissed.add(keyOf(list));
    rows.clear();
    $('#list').replaceChildren(...list.map(createRow));
    error = ''; ok = ''; cancelled = false;
    render();
    if (!dialog.open) dialog.showModal();
    $('main').scrollTop = 0;
  }

  function render() {
    if (!rows.size) return;
    const list = items();
    const automatic = list.filter(installable);
    const busy = Boolean(activity);
    const waiting = list.some(x => x.state === 'waiting');
    const restarting = list.some(x => x.state === 'restarting');
    const manual = list.filter(x => x.manualOnly).length;
    const manualOnly = manual > 0 && manual === list.length;
    const total = automatic.reduce((n, x) => n + (x.size || 0), 0);
    const withApp = automatic.some(x => x.id === 'app');
    for (const x of list) rows.get(x.id)(x);

    let heading = '发现新版本';
    let subtitle = `共 ${list.length} 项更新`;
    if (manual) subtitle += `，其中 ${manual} 项需手动更新`;
    if (automatic.length && automatic.every(x => x.size > 0)) subtitle += ` · 需下载 ${size(total)}`;
    let hint = withApp && !busy && !restarting ? '下载后将询问是否重启' : '';

    if (restarting) {
      heading = '正在重启';
      subtitle = '应用将在更新完成后重新打开。';
    } else if (pending) {
      heading = '更新已就绪';
      subtitle = '下载和校验已完成，是否立即重启应用？';
      hint = '暂不重启会丢弃更新包';
    } else if (busy) {
      heading = waiting ? '等待任务结束' : activities[activity];
      subtitle = waiting ? '当前任务结束后会继续更新。' :
        activity === 'mirror' ? '直连下载失败，已切换到镜像。' : '请保持应用运行。';
    } else if (list.some(cancelledDownload)) {
      heading = '已取消下载';
      subtitle = '你可以稍后重新下载。';
    } else if (error) {
      heading = '更新未完成';
      subtitle = '请重试，或前往发布页手动下载。';
    } else if (ok) {
      heading = ok;
      subtitle = '';
    } else if (manualOnly) {
      heading = '有可用更新';
      subtitle = '请前往发布页手动下载。';
    }
    text($('#heading'), heading);
    text($('#subtitle'), subtitle);
    text($('#hint'), hint);
    text($('#error'), list.some(x => x.message === error) ? '' : error);
    $('#later').hidden = Boolean(pending);
    text($('#later'), busy ? '后台运行' : error || ok || manualOnly ? '关闭' : '稍后再说');
    $('#update').hidden = busy || Boolean(pending) || !automatic.length || restarting;
    text($('#update span'), error ? '重试更新' : '立即更新');
    $('#cancel').hidden = !busy || restarting || Boolean(pending) || (activity === 'apply' && !waiting);
    $('#cancel').disabled = cancelled;
    text($('#cancel'), cancelled ? '正在取消…' : waiting ? '取消等待' : '取消下载');
    $('#restartYes').hidden = $('#restartNo').hidden = !pending;
    $('#restartYes').disabled = $('#restartNo').disabled = busy;
  }
  async function waitIdle() {
    for (let i = 0; i < 1200; i++) {
      state = await api().GetState();
      render();
      if (!state.busy) return state;
      await sleep(1500);
    }
    throw new Error('更新超时，请稍后在设置中重试');
  }
  async function downloadWith(mode, ids) {
    await api().SetSource({mode, mirror: ''});
    await api().Download(ids);
    state = await waitIdle();
    try { await api().SetSource({mode: 'direct', mirror: ''}); } catch { /* ignore */ }
    const failed = (state.items || []).filter(x => ids.includes(x.id) && x.state === 'failed');
    if (failed.length) throw new Error(failed[0].message || '下载失败');
    const ready = ids.filter(id => {
      const item = (state.items || []).find(x => x.id === id);
      return item && (item.state === 'ready' || item.state === 'installed');
    });
    if (ready.length !== ids.length) throw new Error('更新包尚未准备好');
    return ready;
  }

  async function apply(ids) {
    activity = 'apply';
    render();
    await api().Apply(ids);
    state = await waitIdle();
    const results = state.items.filter(x => ids.includes(x.id));
    const broken = results.find(x => x.state === 'failed');
    if (broken) throw new Error(broken.message || '更新失败');
    // 取消等待时后端保留已校验的包，不能显示为安装成功。
    ok = results.some(x => x.state === 'ready') ? '已取消等待' : '更新完成';
  }

  async function run(restart = false) {
    if (!api() || activity || Boolean(pending) !== restart) return;
    const ids = pending || items().filter(installable).map(x => x.id);
    if (!ids.length) return;
    pending = null;
    cancelled = false;
    error = ''; ok = '';
    try {
      if (restart) {
        await apply(ids);
        return;
      }
      activity = 'download';
      render();
      let ready;
      try {
        ready = await downloadWith('direct', ids);
      } catch (e) {
        if (cancelled) throw e;
        activity = 'mirror';
        render();
        ready = await downloadWith('mirror', ids);
      }
      if (ready.includes('app')) {
        // 主程序替换会退出进程，先等用户确认是否现在重启。
        pending = ready;
      } else {
        await apply(ready);
      }
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      try { state = await api().GetState(); } catch { /* 保留上次快照 */ }
      activity = '';
      render();
      // 后台下载结束也要给出重启选择，不能让已下载的主程序卡在不可见的确认框里。
      if (pending && !dialog.open) dialog.showModal();
      if (dialog.open && !root.activeElement) $('#heading').focus();
      if (!dialog.open && (error || ok)) toast(items().some(cancelledDownload) ? '已取消下载' : error || ok);
    }
  }

  async function restartLater() {
    if (!pending || activity) return;
    activity = 'discard';
    render();
    try {
      await api().Discard(pending);
      pending = null;
      dialog.close();
    } catch (e) {
      error = '未能丢弃更新包，请重试。' + String(e);
      if (!dialog.open) dialog.showModal();
    } finally {
      activity = '';
      render();
    }
  }
  function maybeOpen(s) {
    if (dialog.open || s.busy || activity || pending) return;
    const list = available(s).filter(x => x.path);
    if (!list.length) return;
    const key = keyOf(list);
    if (dismissed.has(key)) return;
    open(list);
  }
  async function refresh() {
    if (!api()) return;
    try {
      if (await api().ConfirmReady()) void showWindow();
    } catch { /* retry startup confirmation on the next refresh */ }
    try {
      state = await api().GetState();
      if (dialog.open) render();
      else maybeOpen(state);
    } catch { /* ignore */ }
  }
  window.checkForUpdates = async () => {
    if (!api()) return 'unavailable';
    if (activity || pending) {
      if (!dialog.open) dialog.showModal();
      return 'available';
    }
    let checked = false;
    try { await api().Check(); checked = true; } catch (e) { toast('检查更新失败：' + e); }
    try { state = await api().GetState(); } catch { /* ignore */ }
    const list = available(state);
    if (list.length) {
      open(list);
      return 'available';
    }
    if (checked) toast('当前已是最新版本');
    return 'current';
  };
  window.openUpdateCenter = () => window.checkForUpdates();
  $('#later').onclick = () => dialog.close();
  $('#update').onclick = () => run();
  $('#restartYes').onclick = () => run(true);
  $('#restartNo').onclick = restartLater;
  $('#cancel').onclick = async () => {
    if (!api() || cancelled) return;
    cancelled = true;
    render();
    try { await api().Cancel(); }
    catch (e) { cancelled = false; error = String(e); render(); }
  };
  dialog.addEventListener('cancel', event => {
    if (pending) {
      event.preventDefault();
      void restartLater();
    }
  });
  setInterval(refresh, 1500);
  setTimeout(refresh, 800);
})();
