(() => {
  const host = document.createElement('div');
  host.id = 'shared-update-center';
  const root = host.attachShadow({ mode: 'open' });
  document.body.append(host);
  root.innerHTML = `<style>
  :host{font:14px system-ui,-apple-system,sans-serif;color:#202734;--accent:#2563eb}
  button{font:inherit;cursor:pointer;border:1px solid #d6dce7;border-radius:8px;padding:8px 14px;background:#fff;color:inherit}
  button:hover{background:#f0f5ff}button:disabled{opacity:.45;cursor:default}
  dialog{border:1px solid #d6dce7;border-radius:16px;width:min(640px,90vw);max-height:85vh;padding:0;color:inherit;box-shadow:0 20px 80px #0004}
  dialog::backdrop{background:#0f172a66}
  header{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:18px 22px;border-bottom:1px solid #e5e7eb}
  h2{font-size:18px;margin:0}main{padding:18px 22px;overflow:auto}
  .item{border:1px solid #e1e6ee;border-radius:10px;padding:12px 14px;margin:10px 0}
  .row{display:flex;justify-content:space-between;gap:10px;align-items:center}
  .name{font-weight:600}.meta{color:#64748b;font-size:12px;margin-top:6px;overflow-wrap:anywhere}
  .notes{color:#52627a;font-size:12px;margin-top:8px;white-space:pre-wrap;max-height:120px;overflow:auto}
  .error{color:#b42318;white-space:pre-wrap;margin-top:10px}.ok{color:#067647;margin-top:10px}
  .actions{display:flex;gap:8px;flex-wrap:wrap;margin-top:16px}
  .primary{color:#fff;background:var(--accent);border-color:var(--accent)}.primary:hover{background:#1d4ed8}
  progress{width:100%;height:8px;margin-top:8px}
  .toast{position:fixed;left:50%;bottom:28px;transform:translateX(-50%);background:#1f2937;color:#fff;padding:10px 18px;border-radius:10px;box-shadow:0 8px 30px #0004;z-index:1000;opacity:0;transition:opacity .2s;pointer-events:none}
  .toast.show{opacity:1}
  @media(prefers-color-scheme:dark){:host{color:#e2e8f0}dialog,button{background:#192232;color:#e2e8f0;border-color:#3a4658}.item{border-color:#3a4658}.meta,.notes{color:#a4b2c6}button:hover{background:#25344c}.error{color:#fda29b}.ok{color:#75e0a7}}
  </style><dialog><header><h2>软件更新</h2><button id="later">稍后</button></header><main><div id="list"></div><div class="error" id="error"></div><div class="ok" id="ok"></div><div class="actions"><button class="primary" id="update">立即更新</button><button id="cancel">取消下载</button></div><div class="actions" id="restartBar" style="display:none"><span class="meta" id="restartText"></span><button class="primary" id="restartYes">立即重启</button><button id="restartNo">暂不重启</button></div></main></dialog><div class="toast" id="toast"></div>`;
  const $ = s => root.querySelector(s);
  const api = () => window.go?.updatecore?.Service;
  const dialog = $('dialog');
  const labels = {available: '可更新', downloading: '正在下载', ready: '准备应用', waiting: '等待任务结束', failed: '失败', installed: '更新成功', restarting: '正在重启'};
  let state = null, focus = new Set(), error = '', ok = '', busy = false, toastTimer = 0, pending = null, cancelled = false;
  const dismissed = new Set();
  const sleep = ms => new Promise(done => setTimeout(done, ms));
  const text = (el, value) => { el.textContent = value || ''; };
  const items = () => (state?.items || []).filter(x => focus.has(x.id));
  const available = s => (s?.items || []).filter(x => x.state === 'available');
  const installable = () => items().filter(x => !x.manualOnly && ['available', 'ready', 'failed'].includes(x.state));
  const keyOf = list => list.map(x => x.id + ':' + (x.latest || '')).join('|');
  function toast(message) {
    const el = $('#toast');
    text(el, message);
    el.classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.remove('show'), 2600);
  }
  function open(list) {
    focus = new Set(list.map(x => x.id));
    dismissed.add(keyOf(list));
    error = ''; ok = '';
    render();
    if (!dialog.open) dialog.showModal();
  }
  function render() {
    const list = $('#list'); list.replaceChildren();
    for (const item of items()) {
      const box = document.createElement('div'); box.className = 'item';
      const row = document.createElement('div'); row.className = 'row';
      const name = document.createElement('div'); name.className = 'name'; text(name, item.label);
      const status = document.createElement('span'); status.className = 'meta'; text(status, labels[item.state] || item.state);
      row.append(name, status); box.append(row);
      const meta = document.createElement('div'); meta.className = 'meta';
      text(meta, `当前 ${item.current || (item.path ? '版本未知' : '未安装')} → 最新 ${item.latest || '未知'}${item.size ? ' · ' + (item.size / 1048576).toFixed(1) + ' MB' : ''}`);
      box.append(meta);
      if (item.message) { const p = document.createElement('div'); p.className = 'meta'; text(p, item.message); box.append(p); }
      if (item.notes) {
        const detail = document.createElement('details');
        const summary = document.createElement('summary'); text(summary, '更新说明');
        const notes = document.createElement('div'); notes.className = 'notes'; text(notes, item.notes);
        detail.append(summary, notes); box.append(detail);
      }
      if (item.state === 'downloading') {
        const bar = document.createElement('progress'); bar.max = item.size || 1; bar.value = item.downloaded; box.append(bar);
      }
      if (/^https:\/\/github\.com\//.test(item.page || '')) {
        const page = document.createElement('button'); text(page, '打开发布页下载');
        page.disabled = busy;
        page.onclick = () => window.runtime?.BrowserOpenURL(item.page);
        box.append(page);
      }
      list.append(box);
    }
    $('#update').disabled = busy || !installable().length || Boolean(pending);
    $('#cancel').disabled = !busy;
    $('#restartBar').style.display = pending ? 'flex' : 'none';
    $('#restartYes').disabled = busy;
    $('#restartNo').disabled = busy;
    text($('#restartText'), pending ? '下载完成，是否立即重启程序完成更新？' : '');
    text($('#error'), error);
    text($('#ok'), ok);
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
  async function run() {
    if (!api() || busy || !focus.size || pending) return;
    const ids = installable().map(x => x.id);
    if (!ids.length) return;
    busy = true; cancelled = false; error = ''; ok = ''; render();
    try {
      let ready;
      try {
        ready = await downloadWith('direct', ids);
      } catch (e) {
        if (cancelled) throw e;
        error = '直连下载失败，正在改用镜像…'; render();
        ready = await downloadWith('mirror', ids);
      }
      error = '';
      if (ready.includes('app')) {
        // 主程序替换会退出进程，先等用户确认是否现在重启。
        pending = ready;
        render();
        return;
      }
      await api().Apply(ready);
      state = await waitIdle();
      const broken = (state.items || []).filter(x => ready.includes(x.id) && x.state === 'failed');
      if (broken.length) throw new Error(broken[0].message || '更新失败');
      ok = '更新完成';
    } catch (e) {
      error = String(e);
    } finally {
      busy = false;
      try { state = await api().GetState(); } catch { /* ignore */ }
      render();
    }
  }
  async function restartNow() {
    if (!api() || !pending || busy) return;
    const ids = pending; pending = null; busy = true; error = ''; ok = ''; render();
    try {
      await api().Apply(ids);
      state = await waitIdle();
      const broken = (state.items || []).filter(x => ids.includes(x.id) && x.state === 'failed');
      if (broken.length) throw new Error(broken[0].message || '更新失败');
      ok = '更新完成，正在重启程序';
    } catch (e) {
      error = String(e);
    } finally {
      busy = false;
      try { state = await api().GetState(); } catch { /* ignore */ }
      render();
    }
  }
  async function restartLater() {
    if (!pending) return;
    const ids = pending; pending = null; error = '';
    try { await api()?.Discard(ids); } catch { /* ignore */ }
    ok = '已取消重启，更新包已丢弃，可稍后重新更新';
    render();
  }
  function maybeOpen(s) {
    if (dialog.open || s.busy) return;
    const list = available(s).filter(x => x.path);
    if (!list.length) return;
    const key = keyOf(list);
    if (dismissed.has(key)) return;
    dismissed.add(key);
    open(list);
  }
  async function refresh() {
    if (!api()) return;
    try {
      if (await api().ConfirmReady()) window.runtime?.WindowShow?.();
    } catch { /* retry startup confirmation on the next refresh */ }
    try {
      state = await api().GetState();
      render();
      maybeOpen(state);
    } catch { /* ignore */ }
  }
  window.checkForUpdates = async () => {
    if (!api()) return 'unavailable';
    let checked = false;
    try { await api().Check(); checked = true; } catch (e) { toast('检查更新失败：' + e); }
    try { state = await api().GetState(); } catch { /* ignore */ }
    const list = available(state);
    if (list.length) {
      dismissed.delete(keyOf(list));
      open(list);
      return 'available';
    }
    if (checked) toast('当前已是最新版本');
    return 'current';
  };
  window.openUpdateCenter = () => window.checkForUpdates();
  $('#later').onclick = () => dialog.close();
  $('#update').onclick = () => run();
  $('#restartYes').onclick = () => restartNow();
  $('#restartNo').onclick = () => restartLater();
  $('#cancel').onclick = () => { cancelled = true; if (api()) api().Cancel().catch(() => undefined); };
  dialog.addEventListener('close', () => { if (pending) void restartLater(); });
  setInterval(refresh, 1500);
  setTimeout(refresh, 800);
})();
