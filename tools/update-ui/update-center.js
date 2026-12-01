(() => {
  const host = document.createElement('div');
  host.id = 'shared-update-center';
  const root = host.attachShadow({ mode: 'open' });
  document.body.append(host);
  root.innerHTML = `<style>
  :host{font:14px system-ui,-apple-system,sans-serif;color:#202734;--accent:#2563eb}button,input,select{font:inherit}button{cursor:pointer;border:1px solid #d6dce7;border-radius:8px;padding:8px 12px;background:#fff;color:inherit}button:hover{background:#f0f5ff}button:disabled{opacity:.45;cursor:default}.launcher{position:fixed;right:18px;bottom:16px;z-index:900;background:#fff;box-shadow:0 2px 14px #0002}.badge{color:var(--accent)}dialog{border:1px solid #d6dce7;border-radius:16px;width:min(780px,88vw);max-height:85vh;padding:0;color:inherit;box-shadow:0 20px 80px #0004}dialog::backdrop{background:#0f172a66}header{position:sticky;top:0;z-index:2;background:inherit;display:flex;align-items:center;justify-content:space-between;padding:20px 24px;border-bottom:1px solid #e5e7eb}h2{font-size:20px;margin:0}main{padding:20px 24px;overflow:auto}.bar,.actions{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.bar{margin-bottom:16px}select,input[type=text]{padding:8px;border:1px solid #d6dce7;border-radius:7px;min-width:0}input[type=text]{flex:1}.card{border:1px solid #e1e6ee;border-radius:10px;padding:14px;margin:10px 0}.row{display:flex;align-items:center;justify-content:space-between;gap:10px}.name{font-weight:600}.meta{color:#64748b;font-size:12px;margin:7px 0;overflow-wrap:anywhere}.error{color:#b42318;white-space:pre-wrap}.notice{color:#52627a;line-height:1.7}.primary{color:#fff;background:var(--accent);border-color:var(--accent)}.primary:hover{background:#1d4ed8}progress{width:100%;height:8px;margin-top:8px}details{margin-top:8px}pre{white-space:pre-wrap;font:inherit;max-height:160px;overflow:auto}.tools{margin-top:24px;padding-top:18px;border-top:1px solid #e5e7eb}.tools h3{margin:0}.path{width:100%;box-sizing:border-box}.pathrow{display:flex;gap:6px;margin:8px 0}.status{font-size:12px;color:#2563eb}.footer{margin-top:16px}a{color:#2563eb}.hidden{display:none}
  @media(prefers-color-scheme:dark){:host{color:#e2e8f0}dialog,.launcher,button{background:#192232;color:#e2e8f0;border-color:#3a4658}input,select{background:#111827;color:#e2e8f0}.card{border-color:#3a4658}.meta,.notice{color:#a4b2c6}button:hover{background:#25344c}.error{color:#fda29b}}
  </style><button class="launcher">更新中心 <span class="badge"></span></button><dialog><header><h2>更新中心</h2><button class="close">关闭</button></header><main><div class="bar"><label>下载源 <select id="mode"><option value="direct">GitHub 直连</option><option value="mirror">镜像加速</option><option value="custom">自定义镜像</option></select></label><input id="mirror" type="text" placeholder="https://mirror.example/" aria-label="自定义镜像前缀"><button id="source">保存来源</button><button id="check">检查更新</button></div><div class="meta" id="checked"></div><div role="status" class="error" id="error"></div><div id="items"></div><div class="actions footer"><button class="primary" id="download">下载所选</button><button id="apply">应用所选更新</button><button id="cancel">取消下载 / 等待</button></div><p class="notice">主程序更新需要重启。组件可单独更新；有任务运行时先等待任务结束，再应用更新。</p><section class="tools"><h3>外部工具</h3><p class="notice">默认检测系统 PATH。未找到时，请安装 FFmpeg 并将 bin 目录加入 PATH，或选择可执行文件。手动路径优先；清空可恢复自动检测。修改系统 PATH 后请重启应用。</p><div id="tools"></div><button id="detect">重新检测</button><span class="meta"> FFmpeg / ffprobe 由你自行安装和维护。</span></section></main></dialog>`;
  const $ = s => root.querySelector(s);
  const api = () => window.go?.updatecore?.Service;
  const dialog = $('dialog');
  let current, initialized = false, selected = new Set(), actionError = '', lastRender = '';
  const expanded = new Set();
  const stateNames = {unknown:'尚未检查',current:'已是最新',available:'可更新 / 安装',unavailable:'暂无兼容版本',downloading:'正在下载',ready:'等待应用',waiting:'等待任务结束',failed:'失败',installed:'更新成功',restarting:'正在重启'};
  const text = (el, value) => { el.textContent = value || ''; };
  async function run(fn) { actionError='';try {await fn();} catch(e){actionError=String(e);}await refresh(); }
  function chosen(){return [...selected]}
  function render(s) {
    const signature=JSON.stringify([s,actionError]);if(signature===lastRender)return;lastRender=signature;
    current=s;
    if(!initialized){$('#mode').value=s.source.mode||'direct';$('#mirror').value=s.source.mirror||'';initialized=true;}
    $('#mirror').classList.toggle('hidden',$('#mode').value!=='custom');
    text($('#checked'),s.checked?'上次检查：'+new Date(s.checked).toLocaleString():'尚未成功检查更新');
    text($('#error'),actionError||s.error||'');
    text($('.badge'),s.items.some(x=>x.state==='available')?'●':'');
    const list=$('#items');list.replaceChildren();
    for(const item of s.items){
      const card=document.createElement('div');card.className='card';
      const row=document.createElement('div');row.className='row';
      const label=document.createElement('label');label.className='name';
      const check=document.createElement('input');check.type='checkbox';check.setAttribute('aria-label',item.label);check.checked=selected.has(item.id);check.disabled=s.busy||item.state==='unavailable'||item.state==='unknown';check.onchange=()=>{check.checked?selected.add(item.id):selected.delete(item.id)};label.append(check,document.createTextNode(' '+item.label));
      const status=document.createElement('span');status.className='status';text(status,stateNames[item.state]||item.state);row.append(label,status);card.append(row);
      const meta=document.createElement('div');meta.className='meta';text(meta,`当前 ${item.current||'未检测'} → 可用 ${item.latest||'未知'}${item.size?' · '+(item.size/1048576).toFixed(1)+' MB':''}`);card.append(meta);
      if(item.path){const p=document.createElement('div');p.className='meta';text(p,(item.source||'当前路径')+'：'+item.path);card.append(p);}
      if(item.message){const p=document.createElement('div');p.className=item.state==='failed'?'error':'notice';text(p,item.message);card.append(p);}
      if(item.state==='downloading'){const p=document.createElement('progress');p.max=item.size||1;p.value=item.downloaded;card.append(p)}
      if(item.notes){const detail=document.createElement('details');detail.open=expanded.has(item.id);detail.ontoggle=()=>detail.open?expanded.add(item.id):expanded.delete(item.id);const title=document.createElement('summary');text(title,'更新说明');const notes=document.createElement('pre');text(notes,item.notes);detail.append(title,notes);card.append(detail)}
      if(item.page){const link=document.createElement('a');link.textContent='打开发布页';link.href='#';link.onclick=e=>{e.preventDefault();if(/^https:\/\/github\.com\//.test(item.page))window.runtime?.BrowserOpenURL(item.page)};card.append(link)}
      if(item.id!=='app'){const location=document.createElement('button');text(location,'新安装使用用户目录');location.disabled=s.busy;location.onclick=()=>run(async()=>{await api().UseUserDirectory(item.id);actionError='已选择用户目录，请下载此组件。已有受管组件仍更新原位置。'});card.append(location)}
      list.append(card);
    }
    for(const id of ['source','check','download','apply'])$('#'+id).disabled=s.busy;
    $('#cancel').disabled=!s.busy;
  }
  async function refresh(){if(!api())return;try{await api().ConfirmReady();render(await api().GetState());}catch(e){text($('#error'),String(e));}}
  async function tools(){if(!api())return;const values=await api().GetTools();const list=$('#tools');list.replaceChildren();for(const tool of values){const card=document.createElement('div');card.className='card';const name=document.createElement('div');name.className='name';text(name,tool.name);const row=document.createElement('div');row.className='pathrow';const input=document.createElement('input');input.type='text';input.value=tool.configured;input.placeholder='留空：自动检测系统 PATH';input.dataset.tool=tool.name;input.setAttribute('aria-label',tool.name+' 可执行文件路径');const pick=document.createElement('button');text(pick,'选择文件');pick.onclick=()=>run(async()=>{const p=await api().PickExecutable();if(p)input.value=p});const clear=document.createElement('button');text(clear,'清空');clear.onclick=()=>{input.value=''};row.append(input,pick,clear);const status=document.createElement('div');status.className=tool.error?'error':'meta';text(status,tool.error||'使用：'+tool.path);card.append(name,row,status);list.append(card)}const save=document.createElement('button');text(save,'保存工具路径');save.onclick=()=>run(async()=>{const values={};list.querySelectorAll('input[data-tool]').forEach(x=>values[x.dataset.tool]=x.value.trim());await api().ConfigureTools(values);await tools()});list.append(save)}
  window.openUpdateCenter=async()=>{if(!dialog.open)dialog.showModal();await refresh();await tools()};
  $('.launcher').onclick=()=>window.openUpdateCenter();$('.close').onclick=()=>dialog.close();
  $('#mode').onchange=()=>$('#mirror').classList.toggle('hidden',$('#mode').value!=='custom');
  $('#source').onclick=()=>run(()=>api().SetSource({mode:$('#mode').value,mirror:$('#mirror').value.trim()}));
  $('#check').onclick=()=>run(()=>api().Check());$('#download').onclick=()=>run(()=>api().Download(chosen()));$('#apply').onclick=()=>run(()=>api().Apply(chosen()));$('#cancel').onclick=()=>run(()=>api().Cancel());$('#detect').onclick=()=>run(tools);
  setInterval(refresh,1500);refresh();
})();
