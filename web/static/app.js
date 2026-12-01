(() => {
  let nodes = [];
  const selected = new Set();
  let firstLoad = true;
  let rows = new Map(); // node_id -> state
  let sortKey = 'avg', sortAsc = true;
  let ctrl = null;
  let count = 4;

  const kindSel = $('#kind'), portIn = $('#port'), countSel = $('#count'), targetIn = $('#target');
  function syncKindUI() {
    const k = kindSel.value;
    portIn.style.display = k === 'tcping' ? '' : 'none';
    countSel.style.display = k === 'dns' ? 'none' : '';
    if (k === 'http') targetIn.placeholder = '输入 URL 或域名，例如 https://www.cloudflare.com';
    else if (k === 'dns') targetIn.placeholder = '输入域名，例如 www.baidu.com';
    else targetIn.placeholder = '输入 IP 或域名，例如 1.1.1.1 / example.com';
  }
  kindSel.onchange = syncKindUI;

  async function loadNodes() {
    try {
      nodes = await (await fetch('api/nodes')).json();
    } catch { return; }
    if (firstLoad) {
      nodes.filter((n) => n.online).forEach((n) => selected.add(n.id));
      firstLoad = false;
    }
    renderPicker();
    renderMap();
  }

  function renderPicker() {
    const online = nodes.filter((n) => n.online).length;
    $('#nodeInfo').textContent = `共 ${nodes.length} 个节点，在线 ${online} 个，已选 ${[...selected].filter((id) => nodes.find((n) => n.id === id && n.online)).length} 个`;
    $('#picker').innerHTML = nodes.map((n) => {
      const tip = [n.country, n.city, n.isp, n.asn].filter(Boolean).join(' ') || n.name;
      return `
      <span class="chip ${selected.has(n.id) ? 'sel' : ''} ${n.online ? '' : 'off'}" data-id="${esc(n.id)}" title="${esc(tip)}">
        <span class="dot ${n.online ? 'on' : ''}"></span><span class="flag">${flag(n.country_code)}</span>${esc(n.name)}${n.ipv6 ? ' <small class="muted">v6</small>' : ''}
      </span>`;
    }).join('') || '<span class="muted">暂无节点，请到管理页面添加</span>';
  }

  function renderMap() {
    if (!window.PingMap) return;
    const items = (rows.size ? [...rows.values()].map((r) => {
      const st = r.done && !r.done.error ? r.done : liveStat(r);
      const err = (r.done && r.done.error) || (r.done && r.done.recv === 0);
      const col = err ? 'r' : st.avg != null ? latClass(st.avg) : 'idle';
      const label = err ? (r.done.error || '全部超时') : st.avg != null ? `平均 ${fmtMs(st.avg)} ms` : '测试中...';
      return { node: r.node, color: col, label, active: !r.done };
    }) : nodes.filter((n) => n.online).map((n) => ({
      node: n, color: 'idle', label: '在线就绪', active: false,
    })));
    window.PingMap.render($('#mapCard'), items);
  }

  $('#picker').onclick = (e) => {
    const c = e.target.closest('.chip');
    if (!c || c.classList.contains('off')) return;
    const id = c.dataset.id;
    selected.has(id) ? selected.delete(id) : selected.add(id);
    renderPicker();
  };
  $('#selAll').onclick = () => { nodes.filter((n) => n.online).forEach((n) => selected.add(n.id)); renderPicker(); };
  $('#selNone').onclick = () => { selected.clear(); renderPicker(); };

  document.querySelectorAll('th.sortable').forEach((th) => {
    th.onclick = () => {
      const k = th.dataset.k;
      if (sortKey === k) sortAsc = !sortAsc; else { sortKey = k; sortAsc = true; }
      document.querySelectorAll('th.sortable').forEach((t) => (t.textContent = t.textContent.replace(/ [▲▼]$/, '')));
      th.textContent += sortAsc ? ' ▲' : ' ▼';
      renderRows();
    };
  });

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

  function renderRows() {
    const list = [...rows.values()].sort((a, b) => {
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
        <td><span class="flag">${flag(r.node.country_code)}</span>${esc(r.node.name)}</td>
        <td class="muted">${esc(location_(r.node))}</td>
        <td class="muted">${esc(r.node.isp || '-')} <small>${esc(r.node.asn || '')}</small></td>
        <td class="muted">${esc(r.ip || '-')}</td>
        ${err ? `<td colspan="5" class="err">${esc(err)}</td>` : `
        <td class="num ${r.seq.some(Boolean) ? lossCls : ''}">${r.seq.some(Boolean) ? loss.toFixed(0) + '%' : '-'}</td>
        <td class="num lat-${latClass(st.min)}">${fmtMs(st.min)}</td>
        <td class="num lat-${latClass(st.avg)}"><b>${fmtMs(st.avg)}</b></td>
        <td class="num lat-${latClass(st.max)}">${fmtMs(st.max)}</td>
        <td class="num muted">${fmtMs(st.stddev)}</td>`}
        <td><div class="row" style="gap:8px;flex-wrap:nowrap"><span class="bars">${bars}</span>${detail ? `<span class="detail" title="${esc(detail)}">${esc(detail)}</span>` : ''}${r.done ? '' : '<small class="muted">…</small>'}</div></td>
      </tr>`;
    }).join('');
    renderSummary();
    renderMap();
  }

  let meta = null;
  function kindLabel(m) {
    if (m.kind === 'tcping') return 'TCP:' + m.port;
    if (m.kind === 'http') return 'HTTP';
    if (m.kind === 'dns') return 'DNS';
    return 'ICMP';
  }
  function renderSummary() {
    if (!meta) return;
    const all = [...rows.values()];
    const finished = all.filter((r) => r.done).length;
    const avgs = all.map((r) => (r.done && r.done.recv ? r.done.avg : null)).filter((v) => v != null);
    const best = avgs.length ? Math.min(...avgs) : null;
    const mean = avgs.length ? avgs.reduce((a, b) => a + b, 0) / avgs.length : null;
    $('#summary').innerHTML = `
      <span>目标<b>${esc(meta.target)}</b>${meta.resolved && meta.resolved !== meta.target ? ` <span class="muted">(${esc(meta.resolved)})</span>` : ''}</span>
      <span>类型<b>${kindLabel(meta)}</b></span>
      <span>进度<b>${finished}/${all.length}</b></span>
      <span>最快<b class="lat-${latClass(best)}">${fmtMs(best)}</b></span>
      <span>平均<b class="lat-${latClass(mean)}">${fmtMs(mean)}</b></span>`;
  }

  let renderPending = false;
  const scheduleRender = () => {
    if (renderPending) return;
    renderPending = true;
    requestAnimationFrame(() => { renderPending = false; renderRows(); });
  };

  $('#form').onsubmit = async (e) => {
    e.preventDefault();
    $('#msg').textContent = '';
    if (ctrl) ctrl.abort();
    const ids = [...selected].filter((id) => nodes.find((n) => n.id === id && n.online));
    if (!ids.length) { $('#msg').textContent = '请至少选择一个在线节点'; return; }
    const p = new URLSearchParams({
      target: targetIn.value.trim(), kind: kindSel.value, count: countSel.value,
      ipv: $('#ipv').value, port: portIn.value, nodes: ids.join(','),
    });
    history.replaceState(null, '', '?' + new URLSearchParams({ t: targetIn.value.trim(), k: kindSel.value, p: portIn.value }));
    rows = new Map(); meta = null;
    const btn = $('#go'); btn.disabled = true; btn.textContent = '测试中...';
    ctrl = new AbortController();
    try {
      await streamSSE('api/measure?' + p, (ev, d) => {
        if (ev === 'start') {
          meta = d; count = d.count;
          d.nodes.forEach((n) => rows.set(n.id, { node: n, seq: [], done: null, ip: d.resolved }));
          $('#resultCard').style.display = '';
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
      btn.disabled = false; btn.textContent = '开始测试';
      scheduleRender();
    }
  };

  const qs = new URLSearchParams(location.search);
  if (qs.get('t')) targetIn.value = qs.get('t');
  if (qs.get('k')) kindSel.value = qs.get('k');
  if (qs.get('p')) portIn.value = qs.get('p');
  syncKindUI();

  loadNodes();
  setInterval(loadNodes, 15000);
})();
