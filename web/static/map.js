// Lightweight zero-dependency SVG world map for node latency visualization.
window.PingMap = (() => {
  const LAND = [
    // North America
    'M70,72 L135,55 L195,58 L245,88 L268,120 L250,155 L220,175 L195,192 L180,218 L155,215 L138,185 L110,165 L85,130 Z',
    // Greenland
    'M295,38 L355,32 L380,62 L352,95 L312,88 Z',
    // South America
    'M215,232 L260,240 L296,278 L286,325 L258,365 L238,402 L222,395 L215,345 L202,292 Z',
    // Europe
    'M448,78 L495,62 L548,68 L565,98 L540,126 L505,134 L478,125 L452,135 L438,112 Z',
    // UK / Ireland
    'M432,96 L445,92 L448,110 L435,114 Z',
    // Africa
    'M442,154 L498,148 L545,162 L578,205 L568,265 L535,332 L498,342 L475,295 L465,245 L435,212 L430,178 Z',
    // Madagascar
    'M578,288 L590,285 L588,318 L575,315 Z',
    // Asia
    'M555,68 L660,52 L775,58 L845,82 L832,120 L795,148 L772,188 L735,215 L698,218 L665,205 L635,218 L602,195 L568,175 L548,138 Z',
    // Japan
    'M822,128 L838,122 L845,148 L828,162 L818,152 Z',
    // Southeast Asia / Indonesia
    'M735,235 L775,238 L792,252 L748,255 Z',
    'M798,242 L835,245 L842,258 L802,256 Z',
    // Australia
    'M778,295 L848,292 L878,325 L868,365 L825,375 L782,355 L768,325 Z',
    // New Zealand
    'M898,362 L912,358 L915,385 L898,388 Z',
  ];

  const COLORS = {
    idle: '#3b82f6',
    g: '#22c55e',
    y: '#eab308',
    o: '#f97316',
    r: '#ef4444',
    x: '#6b7280',
  };

  function project(lat, lon) {
    return [((lon + 180) / 360) * 1000, ((90 - lat) / 180) * 480];
  }

  function render(container, items) {
    const withGeo = items.filter((it) => it.node && (it.node.lat || it.node.lon));
    if (!withGeo.length) {
      container.style.display = 'none';
      return;
    }
    container.style.display = '';
    const grid = [];
    for (let y = 80; y < 480; y += 80) grid.push(`<line x1="0" y1="${y}" x2="1000" y2="${y}" class="map-grid"/>`);
    for (let x = 100; x < 1000; x += 100) grid.push(`<line x1="${x}" y1="0" x2="${x}" y2="480" class="map-grid"/>`);

    const dots = withGeo.map((it) => {
      const [x, y] = project(it.node.lat, it.node.lon);
      const col = COLORS[it.color] || COLORS.idle;
      const tip = `${it.node.name} (${[it.node.country, it.node.city].filter(Boolean).join(' · ') || '-'})\n${it.label}`;
      const pulse = it.active ? `<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="12" fill="${col}" opacity="0.28"><animate attributeName="r" from="5" to="16" dur="1.4s" repeatCount="indefinite"/><animate attributeName="opacity" from="0.5" to="0" dur="1.4s" repeatCount="indefinite"/></circle>` : '';
      return `<g class="map-node">${pulse}<circle cx="${x.toFixed(1)}" cy="${y.toFixed(1)}" r="5.5" fill="${col}" stroke="#0f1419" stroke-width="1.5"><title>${esc(tip)}</title></circle></g>`;
    }).join('');

    container.innerHTML = `
      <div class="map-head">
        <span class="muted">节点延迟分布（共 ${withGeo.length} 个定位节点）</span>
        <span class="map-legend">
          <span><i style="background:${COLORS.g}"></i>&lt;50ms</span>
          <span><i style="background:${COLORS.y}"></i>50-150ms</span>
          <span><i style="background:${COLORS.o}"></i>150-250ms</span>
          <span><i style="background:${COLORS.r}"></i>&gt;250ms/异常</span>
        </span>
      </div>
      <svg viewBox="0 0 1000 480" class="world-map" preserveAspectRatio="xMidYMid meet">
        ${grid.join('')}
        ${LAND.map((d) => `<path d="${d}" class="map-land"/>`).join('')}
        ${dots}
      </svg>`;
  }

  return { render };
})();
