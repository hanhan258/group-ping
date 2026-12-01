(() => {
  let token = localStorage.getItem('gp_admin') || '';
  let info = { public_url: location.origin };
  let tokens = [];

  async function api(method, path, body) {
    const resp = await fetch('api/admin/' + path, {
      method,
      headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' },
      body: body ? JSON.stringify(body) : undefined,
    });
    const data = await resp.json().catch(() => ({}));
    if (resp.status === 401) { showLogin('管理令牌错误'); throw new Error('unauthorized'); }
    if (!resp.ok) throw new Error(data.error || resp.statusText);
    return data;
  }

  function showLogin(err) {
    $('#login').style.display = ''; $('#app').style.display = 'none'; $('#logout').style.display = 'none';
    $('#loginErr').textContent = err || '';
  }
  function showApp() {
    $('#login').style.display = 'none'; $('#app').style.display = ''; $('#logout').style.display = '';
  }

  $('#loginForm').onsubmit = async (e) => {
    e.preventDefault();
    token = $('#adminToken').value.trim();
    try { await refresh(); await loadAlerts(); localStorage.setItem('gp_admin', token); showApp(); } catch {}
  };
  $('#logout').onclick = (e) => { e.preventDefault(); localStorage.removeItem('gp_admin'); token = ''; showLogin(); };

  document.querySelectorAll('.tabs button').forEach((b) => {
    b.onclick = () => {
      document.querySelectorAll('.tabs button').forEach((x) => x.classList.toggle('active', x === b));
      $('#tab-nodes').style.display = b.dataset.tab === 'nodes' ? '' : 'none';
      $('#tab-tokens').style.display = b.dataset.tab === 'tokens' ? '' : 'none';
      $('#tab-alerts').style.display = b.dataset.tab === 'alerts' ? '' : 'none';
      $('#upgradeAll').style.display = b.dataset.tab === 'nodes' ? '' : 'none';
    };
  });

  $('#tType').onchange = () => { $('#tMax').disabled = $('#tType').value !== 'shared'; };

  function installCmd(t) {
    return `curl -fsSL ${info.public_url}/install.sh | sudo sh -s -- --token ${t}`;
  }
  function dockerCmd(t) {
    return `docker run -d --name group-ping-agent --restart=always --net=host --cap-add=NET_RAW \\\n  -v group-ping:/etc/group-ping -e GP_SERVER=${info.public_url} -e GP_TOKEN=${t} \\\n  ghcr.io/hanhan258/group-ping-agent:latest`;
  }
  function showCmd(t) {
    $('#cmdBox').style.display = '';
    const ins = installCmd(t), dk = dockerCmd(t);
    $('#cmdInstall').innerHTML = `${esc(ins)}<button class="ghost sm copy">复制</button>`;
    $('#cmdDocker').innerHTML = `${esc(dk)}<button class="ghost sm copy">复制</button>`;
    $('#cmdInstall .copy').onclick = (e) => copyText(ins, e.target);
    $('#cmdDocker .copy').onclick = (e) => copyText(dk.replace(/\\\n\s*/g, ''), e.target);
  }

  $('#tokenForm').onsubmit = async (e) => {
    e.preventDefault();
    try {
      const t = await api('POST', 'tokens', {
        type: $('#tType').value, note: $('#tNote').value,
        max_uses: +$('#tMax').value || 0, expires_hours: +$('#tExp').value || 0,
        tags: $('#tTags').value.split(',').map((s) => s.trim()).filter(Boolean),
      });
      showCmd(t.token);
      refresh();
    } catch (err) { alert(err.message); }
  };

  $('#upgradeAll').onclick = async () => {
    if (!confirm('向所有在线远程节点下发升级指令？节点将下载新版二进制并自动重启。')) return;
    try {
      const r = await api('POST', 'upgrade-all');
      alert(`已下发升级给 ${r.sent} 个节点（跳过 ${r.skipped} 个），目标版本: ${r.version}`);
    } catch (err) { alert(err.message); }
  };

  function ago(ts) {
    if (!ts || ts.startsWith('0001')) return '-';
    const s = (Date.now() - new Date(ts)) / 1000;
    if (s < 60) return '刚刚';
    if (s < 3600) return Math.floor(s / 60) + ' 分钟前';
    if (s < 86400) return Math.floor(s / 3600) + ' 小时前';
    return Math.floor(s / 86400) + ' 天前';
  }

  function renderNodes(nodes) {
    const on = nodes.filter((n) => n.online).length;
    $('#nodeCount').textContent = `(${on}/${nodes.length})`;
    $('#nodeRows').innerHTML = nodes.map((n) => `
      <tr data-id="${esc(n.id)}">
        <td><span class="dot ${n.online ? 'on' : ''}"></span>${n.enabled ? (n.online ? '在线' : '离线') : '<span class="muted">已禁用</span>'}</td>
        <td><span class="flag">${flag(n.country_code)}</span>${esc(n.name)}${n.built_in ? '<span class="badge">内置</span>' : ''}${n.hostname && n.hostname !== n.name ? ` <small class="muted">${esc(n.hostname)}</small>` : ''}</td>
        <td class="muted">${esc(location_(n))}</td>
        <td class="muted">${esc(n.isp || '-')} <small>${esc(n.asn)}</small></td>
        <td class="muted">${esc(n.ip || '-')}${n.ipv6 ? ' <span class="tag">v6</span>' : ''}</td>
        <td class="muted">${esc(n.os)}/${esc(n.arch)}</td>
        <td class="muted">${esc(n.version)}</td>
        <td>${(n.tags && n.tags.length) ? n.tags.map((t) => `<span class="tag">${esc(t)}</span>`).join('') : '<span class="muted">-</span>'}</td>
        <td class="muted">${n.online ? '-' : ago(n.last_seen)}</td>
        <td>
          <button class="ghost sm" data-act="rename">改名</button>
          <button class="ghost sm" data-act="tags">标签</button>
          ${!n.built_in && n.online ? '<button class="ghost sm" data-act="upgrade">升级</button>' : ''}
          <button class="ghost sm" data-act="toggle">${n.enabled ? '禁用' : '启用'}</button>
          ${!n.built_in ? '<button class="danger sm" data-act="delete">删除</button>' : ''}
        </td>
      </tr>`).join('') || '<tr><td colspan="10" class="empty">还没有节点，在上方生成安装命令即可添加</td></tr>';
    window._nodes = nodes;
  }

  $('#nodeRows').onclick = async (e) => {
    const b = e.target.closest('button'); if (!b) return;
    const id = b.closest('tr').dataset.id;
    const n = window._nodes.find((x) => x.id === id);
    try {
      if (b.dataset.act === 'rename') {
        const name = prompt('新名称（留空恢复自动命名）', n.name);
        if (name === null) return;
        await api('PATCH', 'nodes/' + id, { name });
      } else if (b.dataset.act === 'tags') {
        const t = prompt('标签（逗号分隔）', (n.tags || []).join(','));
        if (t === null) return;
        await api('PATCH', 'nodes/' + id, { tags: t.split(',').map((s) => s.trim()).filter(Boolean) });
      } else if (b.dataset.act === 'upgrade') {
        if (!confirm(`向节点 ${n.name} 下发升级指令？`)) return;
        const r = await api('POST', 'nodes/' + id + '/upgrade');
        alert(`已下发升级指令（版本 ${r.version}），节点将在几秒内重启上线`);
      } else if (b.dataset.act === 'toggle') {
        await api('PATCH', 'nodes/' + id, { enabled: !n.enabled });
      } else if (b.dataset.act === 'delete') {
        if (!confirm(`确定删除节点 ${n.name}？节点将被断开且需要重新注册。`)) return;
        await api('DELETE', 'nodes/' + id);
      }
      refresh();
    } catch (err) { alert(err.message); }
  };

  function tokenStatus(t) {
    if (t.expires_at && new Date(t.expires_at) < new Date()) return '<span class="muted">已过期</span>';
    if ((t.type === 'once' && t.uses >= 1) || (t.max_uses > 0 && t.uses >= t.max_uses)) return '<span class="muted">已用完</span>';
    return '<span class="ok">有效</span>';
  }

  function renderTokens() {
    $('#tokenRows').innerHTML = tokens.map((t) => `
      <tr data-id="${esc(t.id)}">
        <td>${t.type === 'shared' ? '共享' : '一次性'}</td>
        <td>${esc(t.note || '-')}</td>
        <td>${t.uses}${t.max_uses ? ' / ' + t.max_uses : t.type === 'shared' ? ' / ∞' : ''}</td>
        <td>${(t.tags && t.tags.length) ? t.tags.map((x) => `<span class="tag">${esc(x)}</span>`).join('') : '<span class="muted">-</span>'}</td>
        <td class="muted">${t.expires_at ? new Date(t.expires_at).toLocaleString() : '永久'}</td>
        <td>${tokenStatus(t)}</td>
        <td>
          <button class="ghost sm" data-act="cmd">安装命令</button>
          <button class="danger sm" data-act="del">删除</button>
        </td>
      </tr>`).join('') || '<tr><td colspan="7" class="empty">暂无令牌</td></tr>';
  }

  $('#tokenRows').onclick = async (e) => {
    const b = e.target.closest('button'); if (!b) return;
    const id = b.closest('tr').dataset.id;
    const t = tokens.find((x) => x.id === id);
    if (b.dataset.act === 'cmd') { showCmd(t.token); window.scrollTo({ top: 0, behavior: 'smooth' }); }
    if (b.dataset.act === 'del' && confirm('删除该令牌？已注册的节点不受影响。')) {
      try { await api('DELETE', 'tokens/' + id); refresh(); } catch (err) { alert(err.message); }
    }
  };

  // alerts
  async function loadAlerts() {
    const a = await api('GET', 'alerts');
    $('#aEnabled').checked = !!a.enabled;
    $('#aURL').value = a.webhook_url || '';
    $('#aDelay').value = a.delay_sec || 30;
  }

  $('#alertForm').onsubmit = async (e) => {
    e.preventDefault();
    $('#aMsg').textContent = '';
    try {
      await api('PUT', 'alerts', {
        enabled: $('#aEnabled').checked,
        webhook_url: $('#aURL').value.trim(),
        delay_sec: +$('#aDelay').value || 30,
      });
      $('#aMsg').className = 'ok';
      $('#aMsg').textContent = '已保存';
    } catch (err) {
      $('#aMsg').className = 'err';
      $('#aMsg').textContent = err.message;
    }
  };

  $('#aTest').onclick = async () => {
    $('#aMsg').className = 'muted';
    $('#aMsg').textContent = '发送中...';
    try {
      await api('POST', 'alerts/test', { webhook_url: $('#aURL').value.trim() });
      $('#aMsg').className = 'ok';
      $('#aMsg').textContent = '测试消息已发送';
    } catch (err) {
      $('#aMsg').className = 'err';
      $('#aMsg').textContent = err.message;
    }
  };

  async function refresh() {
    const [nodes, tks] = await Promise.all([api('GET', 'nodes'), api('GET', 'tokens')]);
    tokens = tks;
    renderNodes(nodes);
    renderTokens();
  }

  (async () => {
    try { info = await (await fetch('api/info')).json(); } catch {}
    if (!token) return showLogin();
    try { await refresh(); await loadAlerts(); showApp(); } catch {}
    setInterval(() => { if (token && $('#app').style.display !== 'none') refresh().catch(() => {}); }, 5000);
  })();
})();
