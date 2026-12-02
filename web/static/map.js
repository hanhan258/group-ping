// Visualization module:
// 1. "china": ITDog-style China provincial choropleth map (ECharts + Aliyun DataV GeoJSON, graceful fallback)
// 2. "world": Zero-dependency dot-matrix world map with target flight arcs
// 3. "bars":  Compact horizontal latency comparison bars with min-max range & sparklines
window.PingViz = (() => {
  const COLORS = { idle: '#3b82f6', g: '#22c55e', y: '#eab308', o: '#f97316', r: '#ef4444', x: '#6b7280' };

  // Map English/short Chinese province names from ip-api to DataV GeoJSON names
  const PROV_MAP = {
    'beijing': '北京市', '北京': '北京市', 'tianjin': '天津市', '天津': '天津市',
    'shanghai': '上海市', '上海': '上海市', 'chongqing': '重庆市', '重庆': '重庆市',
    'hebei': '河北省', '河北': '河北省', 'shanxi': '山西省', '山西': '山西省',
    'liaoning': '辽宁省', '辽宁': '辽宁省', 'jilin': '吉林省', '吉林': '吉林省',
    'heilongjiang': '黑龙江省', '黑龙江': '黑龙江省', 'jiangsu': '江苏省', '江苏': '江苏省',
    'zhejiang': '浙江省', '浙江': '浙江省', 'anhui': '安徽省', '安徽': '安徽省',
    'fujian': '福建省', '福建': '福建省', 'jiangxi': '江西省', '江西': '江西省',
    'shandong': '山东省', '山东': '山东省', 'henan': '河南省', '河南': '河南省',
    'hubei': '湖北省', '湖北': '湖北省', 'hunan': '湖南省', '湖南': '湖南省',
    'guangdong': '广东省', '广东': '广东省', 'hainan': '海南省', '海南': '海南省',
    'sichuan': '四川省', '四川': '四川省', 'guizhou': '贵州省', '贵州': '贵州省',
    'yunnan': '云南省', '云南': '云南省', 'shaanxi': '陕西省', '陕西': '陕西省',
    'gansu': '甘肃省', '甘肃': '甘肃省', 'qinghai': '青海省', '青海': '青海省',
    'taiwan': '台湾省', '台湾': '台湾省',
    'inner mongolia': '内蒙古自治区', '内蒙古': '内蒙古自治区',
    'guangxi': '广西壮族自治区', '广西': '广西壮族自治区',
    'tibet': '西藏自治区', '西藏': '西藏自治区',
    'ningxia': '宁夏回族自治区', '宁夏': '宁夏回族自治区',
    'xinjiang': '新疆维吾尔自治区', '新疆': '新疆维吾尔自治区',
    'hong kong': '香港特别行政区', '香港': '香港特别行政区',
    'macao': '澳门特别行政区', 'macau': '澳门特别行政区', '澳门': '澳门特别行政区',
  };

  function normProvince(n) {
    for (const raw of [n.region, n.city, n.country]) {
      if (!raw) continue;
      const low = raw.trim().toLowerCase().replace(/ province$| city$| autonomous region$/, '');
      if (PROV_MAP[low]) return PROV_MAP[low];
      for (const [k, v] of Object.entries(PROV_MAP)) {
        if (low.includes(k)) return v;
      }
    }
    return '';
  }

  let echartsState = 'idle'; // idle | loading | ready | failed
  let chinaPromise = null;
  let chartInst = null;
  let lastContainer = null;

  function loadScript(src) {
    return new Promise((resolve, reject) => {
      const s = document.createElement('script');
      s.src = src; s.async = true;
      s.onload = resolve; s.onerror = reject;
      document.head.appendChild(s);
    });
  }

  function ensureChinaMap() {
    if (echartsState === 'ready') return Promise.resolve(true);
    if (echartsState === 'failed') return Promise.resolve(false);
    if (chinaPromise) return chinaPromise;
    echartsState = 'loading';
    chinaPromise = (async () => {
      try {
        if (!window.echarts) {
          await loadScript('https://cdn.jsdelivr.net/npm/echarts@5/dist/echarts.min.js');
        }
        const resp = await fetch('https://geo.datav.aliyun.com/areas_v3/bound/100000_full.json');
        if (!resp.ok) throw new Error('geojson failed');
        const geo = await resp.json();
        window.echarts.registerMap('china', geo);
        echartsState = 'ready';
        return true;
      } catch {
        echartsState = 'failed';
        return false;
      }
    })();
    return chinaPromise;
  }

  function renderChina(container, items, targetGeo, onReady) {
    if (echartsState !== 'ready') {
      if (echartsState === 'failed') {
        renderBars(container, items);
        return;
      }
      if (!container.querySelector('.echarts-box')) {
        container.innerHTML = '<div class="echarts-box" style="display:flex;align-items:center;justify-content:center;color:var(--muted);font-size:12px">正在加载中国省级地图...</div>';
      }
      const first = !chinaPromise;
      const p = ensureChinaMap();
      if (first) p.then((ok) => { if (onReady) onReady(ok); });
      return;
    }

    let box = container.querySelector('.echarts-box');
    if (!box || lastContainer !== container) {
      if (chartInst) { chartInst.dispose(); chartInst = null; }
      container.innerHTML = '<div class="echarts-box"></div>';
      box = container.querySelector('.echarts-box');
      chartInst = window.echarts.init(box);
      lastContainer = container;
      window.addEventListener('resize', () => chartInst && chartInst.resize());
    }

    // Aggregate average latency per province
    const byProv = new Map();
    const scatter = [];
    for (const it of items) {
      const p = normProvince(it.node);
      if (p && it.avg != null) {
        const cur = byProv.get(p) || { sum: 0, cnt: 0 };
        cur.sum += it.avg; cur.cnt++;
        byProv.set(p, cur);
      } else if (p && it.err && !byProv.has(p)) {
        byProv.set(p, { sum: 9999, cnt: 1 });
      }
      if (it.node.lat || it.node.lon) {
        scatter.push({
          name: it.node.name,
          value: [it.node.lon, it.node.lat, it.avg != null ? it.avg : (it.err ? 9999 : -1)],
          labelText: `${it.node.city || it.node.name} ${it.avg != null ? fmtMs(it.avg) + 'ms' : (it.err ? '超时' : '')}`,
          itemStyle: { color: COLORS[it.color] || COLORS.idle },
        });
      }
    }

    const mapData = [];
    for (const [name, v] of byProv.entries()) {
      mapData.push({ name, value: +(v.sum / v.cnt).toFixed(1) });
    }

    const lines = [];
    const targetPts = [];
    if (targetGeo && (targetGeo.lat || targetGeo.lon)) {
      targetPts.push({
        name: `目标 ${targetGeo.city || targetGeo.country || targetGeo.ip}`,
        value: [targetGeo.lon, targetGeo.lat],
      });
      for (const it of items) {
        if (it.node.lat || it.node.lon) {
          lines.push({
            coords: [[it.node.lon, it.node.lat], [targetGeo.lon, targetGeo.lat]],
            lineStyle: { color: COLORS[it.color] || COLORS.idle },
          });
        }
      }
    }

    const isLight = document.documentElement.classList.contains('light');
    chartInst.setOption({
      backgroundColor: 'transparent',
      tooltip: {
        trigger: 'item',
        backgroundColor: isLight ? 'rgba(255,255,255,.92)' : 'rgba(20,26,38,.9)',
        borderColor: isLight ? 'rgba(15,23,42,.12)' : 'rgba(255,255,255,.14)',
        textStyle: { color: isLight ? '#0f172a' : '#f1f5f9', fontSize: 12 },
        formatter: (p) => {
          if (p.seriesType === 'map') {
            if (p.value == null || isNaN(p.value)) return `${p.name}：暂无节点`;
            return p.value >= 9999 ? `${p.name}：超时/不可达` : `${p.name}：平均 ${p.value} ms`;
          }
          if (p.seriesType === 'effectScatter' || p.seriesType === 'scatter') {
            const v = p.value?.[2];
            if (v == null) return p.name;
            if (v < 0) return `${p.name}：测试中`;
            return v >= 9999 ? `${p.name}：超时/异常` : `${p.name}：${v.toFixed(1)} ms`;
          }
          return p.name;
        },
      },
      visualMap: {
        show: false,
        type: 'piecewise',
        seriesIndex: 0,
        pieces: isLight ? [
          { min: 0, lt: 50, color: '#86efac' },
          { min: 50, lt: 150, color: '#fde047' },
          { min: 150, lt: 250, color: '#fdba74' },
          { min: 250, color: '#fca5a5' },
        ] : [
          { min: 0, lt: 50, color: '#166534' },
          { min: 50, lt: 150, color: '#854d0e' },
          { min: 150, lt: 250, color: '#9a3412' },
          { min: 250, color: '#991b1b' },
        ],
      },
      geo: {
        map: 'china',
        roam: false,
        zoom: 1.22,
        center: [104.5, 36],
        itemStyle: {
          areaColor: isLight ? 'rgba(203,213,225,.62)' : 'rgba(30,41,59,.68)',
          borderColor: isLight ? 'rgba(100,116,139,.45)' : 'rgba(148,163,184,.28)',
          borderWidth: 0.9,
        },
        emphasis: { itemStyle: { areaColor: isLight ? 'rgba(148,163,184,.55)' : 'rgba(51,65,85,.8)' }, label: { show: false } },
      },
      series: [
        {
          type: 'map',
          geoIndex: 0,
          data: mapData,
        },
        {
          type: 'lines',
          coordinateSystem: 'geo',
          zlevel: 2,
          effect: { show: true, period: 3.5, trailLength: 0.35, symbolSize: 4 },
          lineStyle: { width: 1.4, opacity: 0.72, curveness: 0.22 },
          data: lines,
        },
        {
          type: 'effectScatter',
          coordinateSystem: 'geo',
          zlevel: 3,
          rippleEffect: { brushType: 'stroke', scale: 3 },
          symbolSize: 8,
          label: {
            show: scatter.length <= 12,
            position: 'right',
            distance: 6,
            formatter: (p) => p.data.labelText,
            color: isLight ? '#0f172a' : '#f1f5f9',
            fontSize: 11,
            backgroundColor: isLight ? 'rgba(255,255,255,.82)' : 'rgba(15,20,28,.75)',
            padding: [2, 6],
            borderRadius: 6,
          },
          data: scatter,
        },
        {
          type: 'scatter',
          coordinateSystem: 'geo',
          zlevel: 4,
          symbol: 'pin',
          symbolSize: 22,
          itemStyle: { color: '#0a84ff' },
          label: { show: true, position: 'top', distance: 4, formatter: '{b}', color: isLight ? '#0062cc' : '#93c5fd', fontSize: 11, fontWeight: 'bold' },
          data: targetPts,
        },
      ],
    }, true);
  }

  // Dot-matrix world map (zero external dependencies)
  const LAND_BOXES = [
    [-165, 52, -125, 70], [-130, 30, -70, 62], [-105, 15, -82, 30],
    [-78, -12, -36, 10], [-72, -52, -48, -12], [-48, 60, -20, 76],
    [-10, 36, 42, 64], [5, 56, 30, 70], [-17, 12, 48, 36], [10, -34, 42, 12],
    [42, 42, 142, 72], [45, 12, 122, 42], [100, -8, 125, 22], [128, 31, 146, 45],
    [114, -38, 153, -12], [166, -46, 178, -35],
  ];
  function isLand(lon, lat) {
    for (const [x1, y1, x2, y2] of LAND_BOXES) if (lon >= x1 && lon <= x2 && lat >= y1 && lat <= y2) return true;
    return false;
  }
  function proj(lat, lon) { return [((lon + 180) / 360) * 760, ((90 - lat) / 180) * 320]; }
  const WORLD_DOTS = (() => {
    let out = '';
    for (let lat = -54; lat <= 74; lat += 5.2) {
      for (let lon = -170; lon <= 176; lon += 5.2) {
        if (isLand(lon, lat)) {
          const [x, y] = proj(lat, lon);
          out += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="1.45" fill="#64748b" opacity="0.32"/>`;
        }
      }
    }
    return out;
  })();

  function renderWorld(container, items, targetGeo) {
    if (chartInst) { chartInst.dispose(); chartInst = null; lastContainer = null; }
    const withGeo = items.filter((it) => it.node && (it.node.lat || it.node.lon));
    let arcs = '', targetMark = '';
    const isLight = document.documentElement.classList.contains('light');
    const txtColor = isLight ? '#0f172a' : '#f1f5f9';
    const strokeBg = isLight ? '#ffffff' : '#0d1218';
    const targetColor = isLight ? '#0062cc' : '#93c5fd';
    if (targetGeo && (targetGeo.lat || targetGeo.lon)) {
      const [tx, ty] = proj(targetGeo.lat, targetGeo.lon);
      arcs = withGeo.map((it) => {
        const [x, y] = proj(it.node.lat, it.node.lon);
        const col = COLORS[it.color] || COLORS.idle;
        const mx = (x + tx) / 2, my = Math.min(y, ty) - Math.max(18, Math.hypot(x - tx, y - ty) * 0.2);
        return `<path d="M${x.toFixed(1)},${y.toFixed(1)} Q${mx.toFixed(1)},${my.toFixed(1)} ${tx.toFixed(1)},${ty.toFixed(1)}" fill="none" stroke="${col}" stroke-width="1.6" stroke-dasharray="4 3" opacity="0.85"/>`;
      }).join('');
      targetMark = `<g>
        <circle cx="${tx.toFixed(1)}" cy="${ty.toFixed(1)}" r="10" fill="#0a84ff" opacity="0.25"/>
        <circle cx="${tx.toFixed(1)}" cy="${ty.toFixed(1)}" r="4.5" fill="#0a84ff" stroke="${strokeBg}" stroke-width="1.5"/>
        <text x="${tx.toFixed(1)}" y="${(ty - 10).toFixed(1)}" text-anchor="middle" fill="${targetColor}" font-size="11" font-weight="700">★ ${esc(targetGeo.city || targetGeo.country || targetGeo.ip)}</text>
      </g>`;
    }

    const dots = withGeo.map((it, idx) => {
      const [x, y] = proj(it.node.lat, it.node.lon);
      const col = COLORS[it.color] || COLORS.idle;
      const dx = it.node.lon > 110 ? 9 : -9;
      const anchor = it.node.lon > 110 ? 'start' : 'end';
      const dy = idx % 2 === 0 ? -7 : 13;
      const lbl = `${it.node.city || it.node.name}${it.avg != null ? ' · ' + fmtMs(it.avg) + 'ms' : ''}`;
      return `<g>
        <circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="8" fill="${col}" opacity="0.22"/>
        <circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="4" fill="${col}" stroke="${strokeBg}" stroke-width="1.5"><title>${esc(it.node.name + ' ' + it.label)}</title></circle>
        ${withGeo.length <= 12 ? `<text x="${(x + dx).toFixed(1)}" y="${(y + dy).toFixed(1)}" text-anchor="${anchor}" fill="${txtColor}" font-size="10.5" font-weight="600">${esc(lbl)}</text>` : ''}
      </g>`;
    }).join('');

    container.innerHTML = `<svg viewBox="0 0 760 320" class="world-map" preserveAspectRatio="xMidYMid meet">${WORLD_DOTS}${arcs}${targetMark}${dots}</svg>`;
  }

  function sparkline(seq, col) {
    const ok = seq.filter((s) => s && !s.timeout && !s.error).map((s) => s.rtt_ms);
    if (!ok.length) return '';
    const min = Math.min(...ok) * 0.85, max = Math.max(...ok) * 1.15 || 1;
    const W = 58, H = 20;
    const pts = seq.map((s, i) => {
      if (!s || s.timeout || s.error) return null;
      const x = seq.length <= 1 ? W / 2 : (i / (seq.length - 1)) * (W - 6) + 3;
      const y = H - 3 - ((s.rtt_ms - min) / (max - min || 1)) * (H - 6);
      return [x, y];
    }).filter(Boolean);
    const d = pts.map((p, i) => (i ? 'L' : 'M') + p[0].toFixed(1) + ',' + p[1].toFixed(1)).join(' ');
    return `<svg width="${W}" height="${H}" style="flex-shrink:0"><path d="${d}" fill="none" stroke="${col}" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>${pts.map((p) => `<circle cx="${p[0].toFixed(1)}" cy="${p[1].toFixed(1)}" r="2" fill="${col}"/>`).join('')}</svg>`;
  }

  function renderBars(container, items) {
    if (chartInst) { chartInst.dispose(); chartInst = null; lastContainer = null; }
    const sorted = [...items].sort((a, b) => (a.avg ?? 99999) - (b.avg ?? 99999));
    const maxVal = Math.max(80, ...sorted.map((x) => x.max || x.avg || 0)) * 1.08;
    container.innerHTML = `<div class="cmp-list">${sorted.map((it) => {
      const col = COLORS[it.color] || COLORS.idle;
      const avgPct = it.avg != null ? Math.min(100, (it.avg / maxVal) * 100) : 0;
      const minPct = it.min != null ? Math.min(100, (it.min / maxVal) * 100) : 0;
      const maxPct = it.max != null ? Math.min(100, (it.max / maxVal) * 100) : 0;
      return `<div class="cmp-item">
        <div class="cmp-name"><b>${esc(it.node.name)}</b><small>${esc(location_(it.node))} · ${esc(it.node.isp || '-')}</small></div>
        <div class="cmp-bar-wrap">
          <div class="cmp-track">
            <div class="cmp-fill" style="width:${avgPct.toFixed(1)}%;background:${col}"></div>
            ${it.min != null ? `<div class="cmp-range" style="left:${minPct.toFixed(1)}%;width:${Math.max(1, maxPct - minPct).toFixed(1)}%"></div>` : ''}
          </div>
          <div class="cmp-minmax"><span>min ${fmtMs(it.min)}</span><span>max ${fmtMs(it.max)}</span></div>
        </div>
        ${sparkline(it.seq || [], col)}
        <div class="cmp-val"><b style="color:${col}">${it.avg != null ? fmtMs(it.avg) + ' ms' : (it.err ? '异常' : '...')}</b><small>丢包 ${it.loss != null ? it.loss.toFixed(0) + '%' : '-'}</small></div>
      </div>`;
    }).join('')}</div>`;
  }

  const SERIES_COLORS = ['#0a84ff', '#30d158', '#ff9f0a', '#bf5af2', '#64d2ff', '#ff453a', '#ffd60a', '#ec4899', '#14b8a6', '#a3e635'];

  function renderChart(container, items) {
    if (chartInst) { chartInst.dispose(); chartInst = null; lastContainer = null; }
    const isLight = document.documentElement.classList.contains('light');
    const gridCol = isLight ? 'rgba(15,23,42,.09)' : 'rgba(255,255,255,.08)';
    const lblCol = isLight ? '#475569' : '#94a3b8';

    const series = items.slice(0, 10).map((it, idx) => ({
      name: it.node.name,
      color: SERIES_COLORS[idx % SERIES_COLORS.length],
      pts: (it.seq || []).filter(Boolean),
    }));

    let maxLen = 2, maxMs = 20;
    for (const s of series) {
      if (s.pts.length > maxLen) maxLen = s.pts.length;
      for (const p of s.pts) {
        if (!p.timeout && !p.error && p.rtt_ms > maxMs) maxMs = p.rtt_ms;
      }
    }
    maxMs = Math.ceil((maxMs * 1.15) / 10) * 10 || 20;

    const W = 720, H = 240, padL = 44, padR = 14, padT = 12, padB = 22;
    const plotW = W - padL - padR, plotH = H - padT - padB;
    const xAt = (i, n) => padL + (n <= 1 ? plotW / 2 : (i / Math.max(1, maxLen - 1)) * plotW);
    const yAt = (ms) => padT + plotH - (Math.min(maxMs, Math.max(0, ms)) / maxMs) * plotH;

    let grid = '';
    for (let k = 0; k <= 4; k++) {
      const val = (maxMs * k) / 4;
      const y = yAt(val);
      grid += `<line x1="${padL}" y1="${y.toFixed(1)}" x2="${W - padR}" y2="${y.toFixed(1)}" stroke="${gridCol}" stroke-width="1"/>`;
      grid += `<text x="${padL - 6}" y="${(y + 3.5).toFixed(1)}" text-anchor="end" fill="${lblCol}" font-size="10">${Math.round(val)}ms</text>`;
    }

    let paths = '';
    for (const s of series) {
      let d = '';
      let dots = '';
      s.pts.forEach((p, i) => {
        const x = xAt(i, s.pts.length);
        if (p.timeout || p.error) {
          dots += `<circle cx="${x.toFixed(1)}" cy="${(padT + plotH).toFixed(1)}" r="3" fill="#ff453a"><title>${esc(s.name)} #${p.seq}: 超时/错误</title></circle>`;
          return;
        }
        const y = yAt(p.rtt_ms);
        const prev = i > 0 ? s.pts[i - 1] : null;
        const cmd = !prev || prev.timeout || prev.error ? 'M' : 'L';
        d += `${cmd}${x.toFixed(1)},${y.toFixed(1)} `;
        dots += `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="2.6" fill="${s.color}"><title>${esc(s.name)} #${p.seq}: ${fmtMs(p.rtt_ms)} ms</title></circle>`;
      });
      if (d) paths += `<path d="${d}" fill="none" stroke="${s.color}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>`;
      paths += dots;
    }

    const legend = series.map((s) => `<span><i style="background:${s.color}"></i>${esc(s.name)}</span>`).join('');
    container.innerHTML = `<div class="chart-wrap">
      <div class="chart-legend">${legend || '<span class="muted">等待探测数据...</span>'}</div>
      <svg viewBox="0 0 ${W} ${H}" class="chart-svg" preserveAspectRatio="none">${grid}${paths}</svg>
    </div>`;
  }

  return {
    render(mode, container, items, targetGeo, onReady) {
      if (mode === 'china') renderChina(container, items, targetGeo, onReady);
      else if (mode === 'world') renderWorld(container, items, targetGeo);
      else if (mode === 'chart') renderChart(container, items);
      else renderBars(container, items);
    },
  };
})();
