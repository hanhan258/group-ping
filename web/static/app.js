(() => {
  let nodes = [];
  const selected = new Set();
  const expandedTrace = new Set();
  let firstLoad = true;
  let rows = new Map();
  let sortKey = 'avg', sortAsc = true;
  let ctrl = null;
  let runningCont = false;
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

  function routeTag(asn) {
    if (!asn) return '';
    const map = {
      AS4809: ['CN2 GIA/GT', true],
      AS9929: ['联通 9929', true],
      AS58807: ['移动 CMIN2', true],
      AS58453: ['移动 CMI', true],
      AS4134: ['电信 163', false],
      AS4837: ['联通 4837', false],
      AS9808: ['移动骨干', false],
    };
    const hit = map[asn.toUpperCase()];
    if (!hit) return `<span class="route-b route-std">${esc(asn)}</span>`;
    return `<span class="route-b ${hit[1] ? 'route-vip' : 'route-std'}">${hit[0]} (${esc(asn)})</span>`;
  }

  function setKind(k) {
    kind = k;
    document.querySelectorAll('#modeTabs button').forEach((b) => b.classList.toggle('active', b.dataset.k === k));
    portIn.style.display = k === 'tcping' ? '' : 'none';
    const noCount = k === 'dns' || k === 'trace';
    countSel.style.display = noCount ? 'none' : '';
    $('#goCont').style.display = noCount ? 'none' : '';
    if (k === 'http') targetIn.placeholder = '输入 URL 或域名，例如 https://www.baidu.com';
    else if (k === 'dns') targetIn.placeholder = '输入域名，例如 www.baidu.com';
    else if (k === 'trace') targetIn.placeholder = '输入 IP 或域名进行多节点路由追踪，例如 1.1.1.1';
    else targetIn.placeholder = '输入 IP 或域名，例如 1.1.1.1 / baidu.com';
  }

  function setViz(v) {
    vizMode = v;
    document.querySelectorAll('#vizTabs button').forEach((x) => x.classList.toggle('active', x.dataset.v === v));
    renderViz();
  }

  $('#modeTabs').onclick = (e) => { const b = e.target.closest('button'); if (b) setKind(b.dataset.k); };
  $('#vizTabs').onclick = (e) => { const b = e.target.closest('button'); if (b) setViz(b.dataset.v); };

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

  function pushSample(r, d) {
    if (!r.stat) r.stat = { sent: 0, recv: 0, min: Infinity, max: 0, sum: 0, sumSq: 0 };
    r.stat.sent++;
    if (!d.timeout && !d.error) {
      const v = d.rtt_ms;
      r.stat.recv++;
      if (v < r.stat.min) r.stat.min = v;
      if (v > r.stat.max) r.stat.max = v;
      r.stat.sum += v;
      r.stat.sumSq += v * v;
    }
    r.seq.push(d);
    if (r.seq.length > 60) r.seq.shift();
  }

  function liveStat(r) {
    if (r.stat && r.stat.recv > 0) {
      const avg = r.stat.sum / r.stat.recv;
      const variance = Math.max(0, r.stat.sumSq / r.stat.recv - avg * avg);
      return { min: r.stat.min, max: r.stat.max, avg, stddev: Math.sqrt(variance) };
    }
    const ok = (r.seq || []).filter((s) => s && !s.timeout && !s.error).map((s) => s.rtt_ms);
    if (!ok.length) return {};
    const avg = ok.reduce((a, b) => a + b, 0) / ok.length;
    const sd = Math.sqrt(ok.reduce((a, b) => a + (b - avg) ** 2, 0) / ok.length);
    return { min: Math.min(...ok), max: Math.max(...ok), avg, stddev: sd };
  }

  function liveLoss(r) {
    if (r.stat && r.stat.sent > 0) return ((r.stat.sent - r.stat.recv) / r.stat.sent) * 100;
    const sent = (r.seq || []).filter(Boolean).length;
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
    $('#progWrap').style.display = '';
    if (meta.continuous) {
      const totalSent = all.reduce((a, r) => a + (r.stat ? r.stat.sent : 0), 0);
      $('#progFill').style.width = runningCont ? '100%' : '100%';
      $('#progPct').textContent = runningCont ? `持续中 · 已发 ${totalSent} 包` : `已停止 · 共发 ${totalSent} 包`;
      $('#progText').textContent = runningCont ? `正在持续监测 ${meta.target}（点「停止测试」结束）` : `持续监测已结束 · ${meta.target}`;
      return;
    }
    const done = all.filter((r) => r.done).length;
    const pct = all.length ? Math.round((done / all.length) * 100) : 0;
    $('#progFill').style.width = pct + '%';
    $('#progPct').textContent = `${pct}% (${done}/${all.length})`;
    $('#progText').textContent = done < all.length ? `正在并发测试 ${meta.target} ...` : `测试完成 · 共 ${all.length} 个监测点`;
  }

  function renderViz() {
    if (!rows.size || !window.PingViz) return;
    const items = [...rows.values()].map((r) => {
      const st = r.done && !r.done.error && !meta?.continuous ? r.done : liveStat(r);
      const err = (r.done && r.done.error) || (r.done && r.done.recv === 0 && !meta?.continuous);
      const loss = r.done && !meta?.continuous ? r.done.loss : liveLoss(r);
      return {
        node: r.node, seq: r.seq,
        min: st.min, avg: err ? null : st.avg, max: st.max, loss,
        err: !!err,
        color: err ? 'r' : st.avg != null ? latClass(st.avg) : 'idle',
        label: err ? (r.done.error || '超时') : st.avg != null ? `平均 ${fmtMs(st.avg)}ms` : '测试中',
      };
    });
    window.PingViz.render(vizMode, $('#vizBody'), items, targetGeo, (ok) => {
      if (!ok && vizMode === 'china') setViz('bars');
      else renderViz();
    });
  }

  function renderSummary() {
    if (!meta) return;
    const kindMap = { tcping: `TCP:${meta.port}`, http: 'HTTP', dns: 'DNS', trace: '路由追踪', ping: 'ICMP' };
    const kindStr = kindMap[meta.kind] || meta.kind.toUpperCase();
    const geoStr = targetGeo ? [targetGeo.country, targetGeo.region, targetGeo.city, targetGeo.isp].filter(Boolean).join(' · ') : '';
    $('#statTarget').innerHTML = `
      <div class="t-main">${esc(meta.target)} <span class="badge">${kindStr}${meta.continuous ? ' · 持续' : ''}</span></div>
      <div class="t-sub">${meta.resolved ? `解析 IP：${esc(meta.resolved)}` : ''}${geoStr ? ` · ${esc(geoStr)}` : ''}</div>`;

    const valid = [...rows.values()].map((r) => {
      const st = r.done && !r.done.error && !meta.continuous ? r.done : liveStat(r);
      return st.avg != null && !(r.done && r.done.recv === 0 && !meta.continuous) ? { node: r.node, avg: st.avg } : null;
    }).filter(Boolean);

    const fastest = valid.length ? valid.reduce((a, b) => (a.avg < b.avg ? a : b)) : null;
    const slowest = valid.length ? valid.reduce((a, b) => (a.avg > b.avg ? a : b)) : null;
    $('#statPair').innerHTML = `
      <div class="mini-box"><div class="k">最快节点</div><div class="v lat-${latClass(fastest?.avg)}">${fastest ? fmtMs(fastest.avg) + ' ms' : '-'}</div><div class="sub" title="${esc(fastest?.node.name || '')}">${esc(fastest?.node.name || '等待数据')}</div></div>
      <div class="mini-box"><div class="k">最慢节点</div><div class="v lat-${latClass(slowest?.avg)}">${slowest ? fmtMs(slowest.avg) + ' ms' : '-'}</div><div class="sub" title="${esc(slowest?.node.name || '')}">${esc(slowest?.node.name || '等待数据')}</div></div>`;

    const byLine = new Map();
    for (const v of valid) {
      const k = classifyLine(v.node);
      const cur = byLine.get(k) || { sum: 0, cnt: 0 };
      cur.sum += v.avg; cur.cnt++;
      byLine.set(k, cur);
    }
    const order = ['电信', '联通', '移动', '海外', '其他'];
    $('#ispGrid').innerHTML = order.filter((k) => byLine.has(k)).map((k) => {
      const avg = byLine.get(k).sum / byLine.get(k).cnt;
      return `<div class="isp-card"><div class="k">${k}平均</div><div class="v lat-${latClass(avg)}">${fmtMs(avg)} ms</div></div>`;
    }).join('');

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

  function renderHopTable(hops) {
    if (!hops || !hops.length) return '<span class="muted">正在探测路由跳数...</span>';
    return `<table class="hop-table">
      <thead><tr><th style="width:52px">跳数</th><th style="width:150px">路由 IP</th><th>归属地 / 运营商 / 线路</th><th class="num" style="width:88px">延迟</th></tr></thead>
      <tbody>${hops.map((h) => `<tr>
        <td class="muted">#${h.ttl}</td>
        <td style="font-family:ui-monospace,Consolas,monospace">${h.loss ? '<span class="muted">* (超时)</span>' : esc(h.ip)}</td>
        <td>${h.loss ? '<span class="muted">-</span>' : `${esc(h.geo || '-')}${routeTag(h.asn)}`}</td>
        <td class="num">${h.loss ? '<span class="muted">-</span>' : `<span class="lat-${latClass(h.rtt)}">${fmtMs(h.rtt)} ms</span>`}</td>
      </tr>`).join('')}</tbody>
    </table>`;
  }

  function renderTable() {
    const q = $('#filterText').value.trim().toLowerCase();
    const onlyErr = $('#onlyErr').checked;
    const isTrace = meta && meta.kind === 'trace';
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
      const st = r.done && !r.done.error && !meta?.continuous ? r.done : liveStat(r);
      const loss = r.done && !meta?.continuous ? r.done.loss : liveLoss(r);
      const recent = meta?.continuous ? r.seq.slice(-10) : r.seq;
      const barCount = meta?.continuous ? Math.max(recent.length, 1) : count;
      const bars = isTrace ? '' : Array.from({ length: barCount }, (_, i) => {
        const s = recent[i];
        if (!s) return '<i class="p"></i>';
        if (s.timeout || s.error) return `<i class="x" title="${esc(s.error || '超时')}"></i>`;
        const h = Math.max(3, Math.min(18, 3 + Math.log2(1 + s.rtt_ms) * 1.8));
        return `<i class="${latClass(s.rtt_ms)}" style="height:${h}px" title="#${s.seq} ${fmtMs(s.rtt_ms)} ms${s.detail ? ' · ' + esc(s.detail) : ''}"></i>`;
      }).join('');
      const err = r.done && r.done.error;
      const detail = isTrace
        ? `${(r.hops || []).length} 跳${expandedTrace.has(r.node.id) ? ' ▾' : ' ▸'}`
        : (r.done && r.done.detail) || [...r.seq].reverse().find((s) => s && s.detail)?.detail || '';
      const lossCls = loss === 0 ? 'lat-g' : loss < 50 ? 'lat-o' : 'lat-r';
      const hasData = (r.stat && r.stat.sent > 0) || r.seq.some(Boolean);

      const mainRow = `<tr ${isTrace ? `data-trace="${esc(r.node.id)}" style="cursor:pointer"` : ''}>
        <td>${ispBadge(r.node)}${esc(r.node.name)}</td>
        <td class="muted">${esc(location_(r.node))}</td>
        <td class="muted" style="font-family:ui-monospace,Consolas,monospace;font-size:12px">${esc(r.ip || '-')}</td>
        ${err ? `<td colspan="5" class="err">${esc(err)}</td>` : `
        <td class="num ${hasData ? lossCls : ''}">${hasData ? loss.toFixed(0) + '%' : '-'}</td>
        <td class="num lat-${latClass(st.min)}">${fmtMs(st.min)}</td>
        <td class="num"><span class="lat-pill ${latClass(st.avg)}">${fmtMs(st.avg)}${st.avg != null ? 'ms' : ''}</span></td>
        <td class="num lat-${latClass(st.max)}">${fmtMs(st.max)}</td>
        <td class="num muted">${fmtMs(st.stddev)}</td>`}
        <td><div class="row" style="gap:8px;flex-wrap:nowrap">${bars ? `<span class="bars">${bars}</span>` : ''}${detail ? `<span class="detail" title="${esc(detail)}">${esc(detail)}</span>` : ''}${r.done ? '' : '<small class="muted">…</small>'}</div></td>
      </tr>`;

      if (isTrace && expandedTrace.has(r.node.id)) {
        return mainRow + `<tr class="trace-sub"><td colspan="9">${renderHopTable(r.hops)}</td></tr>`;
      }
      return mainRow;
    }).join('') || '<tr><td colspan="9" class="empty">没有匹配的监测点</td></tr>';
  }

  $('#rows').onclick = (e) => {
    const tr = e.target.closest('tr[data-trace]');
    if (!tr) return;
    const id = tr.dataset.trace;
    expandedTrace.has(id) ? expandedTrace.delete(id) : expandedTrace.add(id);
    renderTable();
  };

  $('#exportCSV').onclick = () => {
    if (!rows.size) return;
    const lines = ['节点,位置,运营商,响应IP,丢包(%),最快(ms),平均(ms),最慢(ms),抖动(ms),详情/错误'];
    for (const r of rows.values()) {
      const st = r.done && !r.done.error && !meta?.continuous ? r.done : liveStat(r);
      const loss = r.done && !meta?.continuous ? r.done.loss : liveLoss(r);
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

  $('#shareBtn').onclick = async () => {
    if (!meta || !rows.size) return;
    const btn = $('#shareBtn');
    const orig = btn.textContent;
    btn.disabled = true; btn.textContent = '生成中...';
    try {
      const snapshot = {
        created_at: new Date().toISOString(),
        meta, targetGeo,
        rows: [...rows.values()].map((r) => ({
          node: r.node, ip: r.ip, seq: r.seq.slice(-30), stat: r.stat, done: r.done, hops: r.hops,
        })),
      };
      const resp = await fetch('api/share', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(snapshot),
      });
      const data = await resp.json();
      if (!resp.ok) throw new Error(data.error || resp.statusText);
      await copyText(data.url);
      btn.textContent = '✓ 已复制分享链接';
      setTimeout(() => (btn.textContent = orig), 2200);
    } catch (err) {
      alert('分享失败: ' + err.message);
      btn.textContent = orig;
    } finally {
      btn.disabled = false;
    }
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

  async function startMeasure(continuous) {
    $('#msg').textContent = '';
    $('#shareBanner').style.display = 'none';
    if (ctrl) { ctrl.abort(); ctrl = null; }

    const ids = [...selected].filter((id) => nodes.find((n) => n.id === id && n.online));
    if (!ids.length) { $('#msg').textContent = '请至少选择一个在线节点'; return; }
    const targetVal = targetIn.value.trim();
    if (!targetVal) { $('#msg').textContent = '请输入目标 IP 或域名'; return; }

    const p = new URLSearchParams({
      target: targetVal, kind, count: countSel.value,
      ipv: $('#ipv').value, port: portIn.value, nodes: ids.join(','),
    });
    if (continuous) p.set('continuous', '1');
    history.replaceState(null, '', '?' + new URLSearchParams({ t: targetVal, k: kind, p: portIn.value }));

    rows = new Map(); meta = null; targetGeo = null; filterIP = ''; expandedTrace.clear();
    $('#clearIP').style.display = 'none';
    if (continuous) setViz('chart');

    runningCont = continuous;
    const goBtn = $('#go'), contBtn = $('#goCont');
    goBtn.disabled = true;
    if (continuous) {
      contBtn.className = 'danger';
      contBtn.textContent = '■ 停止测试';
    } else {
      goBtn.textContent = '测试中...';
      contBtn.disabled = true;
    }

    ctrl = new AbortController();
    try {
      await streamSSE('api/measure?' + p, (ev, d) => {
        if (ev === 'start') {
          meta = d; count = d.count || 4;
          d.nodes.forEach((n) => {
            rows.set(n.id, { node: n, seq: [], stat: null, done: null, hops: [], ip: d.resolved });
            if (d.kind === 'trace' && d.nodes.length <= 3) expandedTrace.add(n.id);
          });
          $('#overview').style.display = '';
          $('#resultCard').style.display = '';
        } else if (ev === 'target_geo') {
          targetGeo = d;
        } else if (ev === 'result') {
          const r = rows.get(d.node_id); if (!r) return;
          if (d.ip) r.ip = d.ip;
          if (d.hop) {
            r.hops.push(d.hop);
          } else {
            pushSample(r, d);
          }
        } else if (ev === 'done') {
          const r = rows.get(d.node_id); if (!r) return;
          r.done = d;
          if (d.ip) r.ip = d.ip;
          if (d.hops && d.hops.length) r.hops = d.hops;
        } else if (ev === 'end' && d.timeout) {
          rows.forEach((r) => { if (!r.done) r.done = { error: '超时未返回' }; });
        }
        scheduleRender();
      }, ctrl.signal);
    } catch (err) {
      if (err.name !== 'AbortError') $('#msg').textContent = err.message;
    } finally {
      runningCont = false;
      ctrl = null;
      goBtn.disabled = false; goBtn.textContent = '单次测试';
      contBtn.disabled = false; contBtn.className = 'ghost'; contBtn.textContent = '持续测试';
      scheduleRender();
    }
  }

  $('#form').onsubmit = (e) => { e.preventDefault(); startMeasure(false); };
  $('#goCont').onclick = () => {
    if (runningCont && ctrl) { ctrl.abort(); return; }
    startMeasure(true);
  };

  async function loadShare(id) {
    try {
      const resp = await fetch('api/share/' + encodeURIComponent(id));
      if (!resp.ok) throw new Error('分享记录不存在或已过期');
      const snap = await resp.json();
      meta = snap.meta;
      targetGeo = snap.targetGeo || null;
      count = (meta && meta.count) || 4;
      rows = new Map();
      expandedTrace.clear();
      (snap.rows || []).forEach((r) => {
        rows.set(r.node.id, r);
        if (meta.kind === 'trace' && snap.rows.length <= 3) expandedTrace.add(r.node.id);
      });
      if (meta.target) targetIn.value = meta.target;
      if (meta.port) portIn.value = meta.port;
      setKind(meta.kind || 'ping');
      const when = snap.created_at ? new Date(snap.created_at).toLocaleString() : '';
      $('#shareBanner').innerHTML = `🔗 正在查看分享的测试快照${when ? `（${esc(when)}）` : ''} — <a href="./">发起新测试</a>`;
      $('#shareBanner').style.display = '';
      $('#overview').style.display = '';
      $('#resultCard').style.display = '';
      scheduleRender();
    } catch (err) {
      $('#msg').textContent = err.message;
    }
  }

  const qs = new URLSearchParams(location.search);
  if (qs.get('share')) {
    loadShare(qs.get('share'));
  } else {
    if (qs.get('t')) targetIn.value = qs.get('t');
    if (qs.get('p')) portIn.value = qs.get('p');
    setKind(qs.get('k') || 'ping');
  }

  loadNodes();
  setInterval(loadNodes, 15000);
  window.addEventListener('gp-theme', () => renderViz());
})();
