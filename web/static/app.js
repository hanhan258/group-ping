(() => {
  let nodes = [];
  const selected = new Set();
  let firstLoad = true;
  let rows = new Map();
  let sortKey = 'avg', sortAsc = true;
  let ctrl = null;
  let count = 4;
  let kind = 'ping';
  let vizMode = 'china';
  let meta = null;
  let targetGeo = null;
  let filterIP = '';

  const portIn = $('#port'), countSel = $('#count'), targetIn = $('#target');

  function classifyLine(n) {
    if (n.country_code && n.country_code !== 'CN') return '海外';
    const s = (n.isp || '') + (n.name || '');
    if (/电信|ct/i.test(s)) return '电信';
    if (/联通|cu/i.test(s)) return '联通';
    if (/移动|cm/i.test(s)) return '移动';
    return '其他';
  }

  function ispBadge(n) {
    const line = classifyLine(n);
    const cls = line === '电信' ? 'isp-ct' : line === '联通' ? 'isp-cu' : line === '移动' ? 'isp-cm' : line === '海外' ? 'isp-os' : 'isp-ot';
    return `<span class="isp-b ${cls}">${esc(n.isp || line)}</span>`;
  }

  function setKind(k) {
    kind = k;
    document.querySelectorAll('#modeTabs button').forEach((b) => b.classList.toggle('active', b.dataset.k === k));
    portIn.style.display = k === 'tcping' ? '' : 'none';
    countSel.style.display = k === 'dns' ? 'none' : '';
    if (k === 'http') targetIn.placeholder = '输入 URL 或域名，例如 https://www.baidu.com';
    else if (k === 'dns') targetIn.placeholder = '输入域名，例如 www.baidu.com';
    else targetIn.placeholder = '输入 IP 或域名，例如 1.1.1.1 / baidu.com';
  }

  $('#modeTabs').onclick = (e) => {
    const b = e.target.closest('button');
    if (b) setKind(b.dataset.k);
  };

  $('#linePills').onclick = (e) => {
    const b = e.target.closest('button'); if (!b) return;
    document.querySelectorAll('#linePills button').forEach((x) => x.classList.toggle('active', x === b));
    const line = b.dataset.line;
    selected.clear();
    nodes.filter((n) => n.online).forEach((n) => {
      if (line === 'all' || classifyLine(n) === line) selected.add(n.id);
    });
    renderPicker();
  };

  $('#togglePicker').onclick = () => {
    const p = $('#picker');
    const hide = p.style.display !== 'none';
    p.style.display = hide ? 'none' : '';
    $('#togglePicker').textContent = hide ? '展开节点' : '收起节点';
  };

  $('#vizTabs').onclick = (e) => {
    const b = e.target.closest('button'); if (!b) return;
    vizMode = b.dataset.v;
    document.querySelectorAll('#vizTabs button').forEach((x) => x.classList.toggle('active', x === b));
    renderViz();
  };

  async function loadNodes() {
    try { nodes = await (await fetch('api/nodes')).json(); } catch { return; }
    if (firstLoad) {
      nodes.filter((n) => n.online).forEach((n) => selected.add(n.id));
      firstLoad = false;
    }
    renderPicker();
  }

  function renderPicker() {
    const online = nodes.filter((n) => n.online).length;
    const selOnline = [...selected].filter((id) => nodes.find((n) => n.id === id && n.online)).length;
    $('#nodeInfo').textContent = `在线 ${online}/${nodes.length} · 已选 ${selOnline}`;
    $('#picker').innerHTML = nodes.map((n) => {
      const tip = [n.country, n.city, n.isp, n.asn].filter(Boolean).join(' ') || n.name;
      return `<span class="chip ${selected.has(n.id) ? 'sel' : ''} ${n.online ? '' : 'off'}" data-id="${esc(n.id)}" title="${esc(tip)}">
        <span class="dot ${n.online ? 'on' : ''}"></span>${esc(n.name)}${n.ipv6 ? ' <small class="muted">v6</small>' : ''}
      </span>`;
    }).join('') || '<span class="muted">暂无节点，请到节点管理页面添加</span>';
  }

  $('#picker').onclick = (e) => {
    const c = e.target.closest('.chip');
    if (!c || c.classList.contains('off')) return;
    const id = c.dataset.id;
    selected.has(id) ? selected.delete(id) : selected.add(id);
    renderPicker();
  };

  document.querySelectorAll('th.sortable').forEach((th) => {
    th.onclick = () => {
      const k = th.dataset.k;
      if (sortKey === k) sortAsc = !sortAsc; else { sortKey = k; sortAsc = true; }
      document.querySelectorAll('th.sortable').forEach((t) => (t.textContent = t.textContent.replace(/ [▲▼]$/, '')));
      th.textContent += sortAsc ? ' ▲' : ' ▼';
      renderTable();
    };
  });

  function liveStat(r) {
    const ok = r.seq.filter((s) => s && !s.timeout && !s.error).map((s) => s.rtt_ms);
    if (!ok.length) return {};
    const avg = ok.reduce((a, b) => a + b, 0) / ok.length;
    const sd = Math.sqrt(ok.reduce((a, b) => a + (b - avg) ** 2, 0) / ok.length);
    return { min: Math.min(...ok), max: Math.max(...ok), avg, stddev: sd };
  }
  function liveLoss(r) {
    const sent = r.seq.filter(Boolean).length;
    if (!sent) return 0;
    return ((sent - r.seq.filter((s) => s && !s.timeout && !s.error).length) / sent) * 100;
  }

  function sortVal(r) {
    switch (sortKey) {
      case 'name': return r.node.name;
      case 'loc': return (r.node.country_code || '') + (r.node.city || '');
      case 'loss': return r.done ? r.done.loss : liveLoss(r);
      default: {
        const v = r.done ? r.done[sortKey] : liveStat(r)[sortKey];
        return v == null || (r.done && r.done.recv === 0) ? Infinity : v;
      }
    }
  }

  function renderProgress() {
    if (!meta) return;
    const all = [...rows.values()];
    const done = all.filter((r) => r.done).length;
    const pct = all.length ? Math.round((done / all.length) * 100) : 0;
    $('#progWrap').style.display = '';
    $('#progFill').style.width = pct + '%';
    $('#progPct').textContent = `${pct}% (${done}/${all.length})`;
    $('#progText').textContent = done < all.length ? `正在并发测试 ${meta.target} ...` : `测试完成 · 共 ${all.length} 个监测点`;
  }

  function renderViz() {
    if (!rows.size || !window.PingViz) return;
    const items = [...rows.values()].map((r) => {
      const st = r.done && !r.done.error ? r.done : liveStat(r);
      const err = (r.done && r.done.error) || (r.done && r.done.recv === 0);
      const loss = r.done ? r.done.loss : liveLoss(r);
      return {
        node: r.node, seq: r.seq,
        min: st.min, avg: err ? null : st.avg, max: st.max, loss,
        err: !!err,
        color: err ? 'r' : st.avg != null ? latClass(st.avg) : 'idle',
        label: err ? (r.done.error || '超时') : st.avg != null ? `平均 ${fmtMs(st.avg)}ms` : '测试中',
      };
    });
    window.PingViz.render(vizMode, $('#vizBody'), items, targetGeo, (ok) => {
      if (!ok && vizMode === 'china') {
        vizMode = 'bars';
        document.querySelectorAll('#vizTabs button').forEach((x) => x.classList.toggle('active', x.dataset.v === 'bars'));
      }
      renderViz();
    });
  }

  function renderSummary() {
    if (!meta) return;
    const kindStr = meta.kind === 'tcping' ? `TCP:${meta.port}` : meta.kind.toUpperCase();
    const geoStr = targetGeo ? [targetGeo.country, targetGeo.region, targetGeo.city, targetGeo.isp].filter(Boolean).join(' · ') : '';
    $('#statTarget').innerHTML = `
      <div class="t-main">${esc(meta.target)} <span class="badge">${kindStr}</span></div>
      <div class="t-sub">${meta.resolved ? `解析 IP：${esc(meta.resolved)}` : ''}${geoStr ? ` · ${esc(geoStr)}` : ''}</div>`;

    const valid = [...rows.values()].map((r) => {
      const st = r.done && !r.done.error ? r.done : liveStat(r);
      return st.avg != null && !(r.done && r.done.recv === 0) ? { node: r.node, avg: st.avg } : null;
    }).filter(Boolean);

    const fastest = valid.length ? valid.reduce((a, b) => (a.avg < b.avg ? a : b)) : null;
    const slowest = valid.length ? valid.reduce((a, b) => (a.avg > b.avg ? a : b)) : null;
    $('#statPair').innerHTML = `
      <div class="mini-box"><div class="k">最快节点</div><div class="v lat-${latClass(fastest?.avg)}">${fastest ? fmtMs(fastest.avg) + ' ms' : '-'}</div><div class="sub" title="${esc(fastest?.node.name || '')}">${esc(fastest?.node.name || '等待数据')}</div></div>
      <div class="mini-box"><div class="k">最慢节点</div><div class="v lat-${latClass(slowest?.avg)}">${slowest ? fmtMs(slowest.avg) + ' ms' : '-'}</div><div class="sub" title="${esc(slowest?.node.name || '')}">${esc(slowest?.node.name || '等待数据')}</div></div>`;

    // ISP averages
    const byLine = new Map();
    for (const v of valid) {
      const k = classifyLine(v.node);
      const cur = byLine.get(k) || { sum: 0, cnt: 0 };
      cur.sum += v.avg; cur.cnt++;
      byLine.set(k, cur);
    }
    const order = ['电信', '联通', '移动', '海外', '其他'];
    const ispCards = order.filter((k) => byLine.has(k)).map((k) => {
      const avg = byLine.get(k).sum / byLine.get(k).cnt;
      return `<div class="isp-card"><div class="k">${k}平均</div><div class="v lat-${latClass(avg)}">${fmtMs(avg)} ms</div></div>`;
    });
    $('#ispGrid').innerHTML = ispCards.join('');

    // Resolved IP distribution
    const byIP = new Map();
    let totalIP = 0;
    for (const r of rows.values()) {
      if (r.ip) { byIP.set(r.ip, (byIP.get(r.ip) || 0) + 1); totalIP++; }
    }
    const ipList = [...byIP.entries()].sort((a, b) => b[1] - a[1]);
    $('#ipStats').innerHTML = `<div class="title"><span>解析 IP 统计（点击筛选）</span><span>${ipList.length} 个 IP</span></div>` +
      (ipList.map(([ip, cnt]) => `
        <div class="ip-row ${filterIP === ip ? 'active' : ''}" data-ip="${esc(ip)}">
          <code>${esc(ip)}</code>
          <span class="muted">${cnt} 节点 (${Math.round((cnt / Math.max(1, totalIP)) * 100)}%)</span>
        </div>`).join('') || '<div class="muted" style="font-size:12px">暂无解析记录</div>');
  }

  $('#ipStats').onclick = (e) => {
    const row = e.target.closest('.ip-row'); if (!row) return;
    filterIP = filterIP === row.dataset.ip ? '' : row.dataset.ip;
    $('#clearIP').style.display = filterIP ? '' : 'none';
    $('#clearIP').textContent = `✕ IP: ${filterIP}`;
    renderSummary();
    renderTable();
  };
  $('#clearIP').onclick = () => { filterIP = ''; $('#clearIP').style.display = 'none'; renderSummary(); renderTable(); };
  $('#filterText').oninput = () => renderTable();
  $('#onlyErr').onchange = () => renderTable();

  function renderTable() {
    const q = $('#filterText').value.trim().toLowerCase();
    const onlyErr = $('#onlyErr').checked;
    const list = [...rows.values()].filter((r) => {
      if (filterIP && r.ip !== filterIP) return false;
      if (onlyErr) {
        const loss = r.done ? r.done.loss : liveLoss(r);
        if (!(r.done && r.done.error) && loss === 0) return false;
      }
      if (q) {
        const hay = `${r.node.name} ${r.node.country} ${r.node.city} ${r.node.isp} ${r.ip || ''}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    }).sort((a, b) => {
      const x = sortVal(a), y = sortVal(b);
      const c = typeof x === 'string' ? x.localeCompare(y) : x - y;
      return sortAsc ? c : -c;
    });

    $('#rows').innerHTML = list.map((r) => {
      const st = r.done && !r.done.error ? r.done : liveStat(r);
      const loss = r.done ? r.done.loss : liveLoss(r);
      const bars = Array.from({ length: count }, (_, i) => {
        const s = r.seq[i];
        if (!s) return '<i class="p"></i>';
        if (s.timeout || s.error) return `<i class="x" title="${esc(s.error || '超时')}"></i>`;
        const h = Math.max(3, Math.min(18, 3 + Math.log2(1 + s.rtt_ms) * 1.8));
        return `<i class="${latClass(s.rtt_ms)}" style="height:${h}px" title="${fmtMs(s.rtt_ms)} ms${s.detail ? ' · ' + esc(s.detail) : ''}"></i>`;
      }).join('');
      const err = r.done && r.done.error;
      const detail = (r.done && r.done.detail) || [...r.seq].reverse().find((s) => s && s.detail)?.detail || '';
      const lossCls = loss === 0 ? 'lat-g' : loss < 50 ? 'lat-o' : 'lat-r';
      return `<tr>
        <td>${ispBadge(r.node)}${esc(r.node.name)}</td>
        <td class="muted">${esc(location_(r.node))}</td>
        <td class="muted" style="font-family:ui-monospace,Consolas,monospace;font-size:12px">${esc(r.ip || '-')}</td>
        ${err ? `<td colspan="5" class="err">${esc(err)}</td>` : `
        <td class="num ${r.seq.some(Boolean) ? lossCls : ''}">${r.seq.some(Boolean) ? loss.toFixed(0) + '%' : '-'}</td>
        <td class="num lat-${latClass(st.min)}">${fmtMs(st.min)}</td>
        <td class="num"><span class="lat-pill ${latClass(st.avg)}">${fmtMs(st.avg)}${st.avg != null ? 'ms' : ''}</span></td>
        <td class="num lat-${latClass(st.max)}">${fmtMs(st.max)}</td>
        <td class="num muted">${fmtMs(st.stddev)}</td>`}
        <td><div class="row" style="gap:8px;flex-wrap:nowrap"><span class="bars">${bars}</span>${detail ? `<span class="detail" title="${esc(detail)}">${esc(detail)}</span>` : ''}${r.done ? '' : '<small class="muted">…</small>'}</div></td>
      </tr>`;
    }).join('') || '<tr><td colspan="9" class="empty">没有匹配的监测点</td></tr>';
  }

  $('#exportCSV').onclick = () => {
    if (!rows.size) return;
    const lines = ['节点,位置,运营商,响应IP,丢包(%),最快(ms),平均(ms),最慢(ms),抖动(ms),详情/错误'];
    for (const r of rows.values()) {
      const st = r.done && !r.done.error ? r.done : liveStat(r);
      const loss = r.done ? r.done.loss : liveLoss(r);
      const note = (r.done && (r.done.error || r.done.detail)) || '';
      lines.push([r.node.name, location_(r.node), r.node.isp, r.ip, loss.toFixed(0), fmtMs(st.min), fmtMs(st.avg), fmtMs(st.max), fmtMs(st.stddev), note]
        .map((v) => `"${String(v ?? '').replace(/"/g, '""')}"`).join(','));
    }
    const blob = new Blob(['\ufeff' + lines.join('\n')], { type: 'text/csv;charset=utf-8' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = `group-ping-${(meta?.target || 'result').replace(/[^a-zA-Z0-9.-]/g, '_')}.csv`;
    a.click();
  };

  let renderPending = false;
  const scheduleRender = () => {
    if (renderPending) return;
    renderPending = true;
    requestAnimationFrame(() => {
      renderPending = false;
      renderProgress();
      renderSummary();
      renderViz();
      renderTable();
    });
  };

  $('#form').onsubmit = async (e) => {
    e.preventDefault();
    $('#msg').textContent = '';
    if (ctrl) ctrl.abort();
    const ids = [...selected].filter((id) => nodes.find((n) => n.id === id && n.online));
    if (!ids.length) { $('#msg').textContent = '请至少选择一个在线节点'; return; }
    const p = new URLSearchParams({
      target: targetIn.value.trim(), kind, count: countSel.value,
      ipv: $('#ipv').value, port: portIn.value, nodes: ids.join(','),
    });
    history.replaceState(null, '', '?' + new URLSearchParams({ t: targetIn.value.trim(), k: kind, p: portIn.value }));
    rows = new Map(); meta = null; targetGeo = null; filterIP = '';
    $('#clearIP').style.display = 'none';
    const btn = $('#go'); btn.disabled = true; btn.textContent = '测试中...';
    ctrl = new AbortController();
    try {
      await streamSSE('api/measure?' + p, (ev, d) => {
        if (ev === 'start') {
          meta = d; count = d.count;
          d.nodes.forEach((n) => rows.set(n.id, { node: n, seq: [], done: null, ip: d.resolved }));
          $('#overview').style.display = '';
          $('#resultCard').style.display = '';
        } else if (ev === 'target_geo') {
          targetGeo = d;
        } else if (ev === 'result') {
          const r = rows.get(d.node_id); if (!r) return;
          r.seq[d.seq - 1] = d; if (d.ip) r.ip = d.ip;
        } else if (ev === 'done') {
          const r = rows.get(d.node_id); if (!r) return;
          r.done = d; if (d.ip) r.ip = d.ip;
        } else if (ev === 'end' && d.timeout) {
          rows.forEach((r) => { if (!r.done) r.done = { error: '超时未返回' }; });
        }
        scheduleRender();
      }, ctrl.signal);
    } catch (err) {
      if (err.name !== 'AbortError') $('#msg').textContent = err.message;
    } finally {
      btn.disabled = false; btn.textContent = '单次测试';
      scheduleRender();
    }
  };

  const qs = new URLSearchParams(location.search);
  if (qs.get('t')) targetIn.value = qs.get('t');
  if (qs.get('p')) portIn.value = qs.get('p');
  setKind(qs.get('k') || 'ping');

  loadNodes();
  setInterval(loadNodes, 15000);
  window.addEventListener('gp-theme', () => renderViz());
})();
