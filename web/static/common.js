// shared helpers
const $ = (s, el = document) => el.querySelector(s);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

// Theme persistence (dark glass / light frost)
(function initTheme() {
  if (localStorage.getItem('gp_theme') === 'light') document.documentElement.classList.add('light');
  window.addEventListener('DOMContentLoaded', () => {
    const btn = $('#themeToggle');
    if (!btn) return;
    const sync = () => { btn.textContent = document.documentElement.classList.contains('light') ? '🌙' : '☀️'; };
    sync();
    btn.onclick = () => {
      const isLight = document.documentElement.classList.toggle('light');
      localStorage.setItem('gp_theme', isLight ? 'light' : 'dark');
      sync();
      window.dispatchEvent(new Event('gp-theme'));
    };
  });
})();

function flag(cc) {
  if (!cc || cc.length !== 2) return '🌐';
  return String.fromCodePoint(...[...cc.toUpperCase()].map((c) => 0x1f1a5 + c.charCodeAt(0)));
}

function latClass(ms) {
  if (ms == null) return 'x';
  if (ms < 50) return 'g';
  if (ms < 150) return 'y';
  if (ms < 250) return 'o';
  return 'r';
}

function fmtMs(v) {
  return v == null || isNaN(v) ? '-' : v.toFixed(v < 10 ? 2 : 1);
}

function location_(n) {
  return [n.country, n.city].filter(Boolean).join(' · ') || '-';
}

async function copyText(text, btn) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = document.createElement('textarea');
    ta.value = text; document.body.appendChild(ta); ta.select();
    document.execCommand('copy'); ta.remove();
  }
  if (btn) { const o = btn.textContent; btn.textContent = '已复制'; setTimeout(() => (btn.textContent = o), 1200); }
}

// Minimal SSE-over-fetch reader so that HTTP errors can be shown.
async function streamSSE(url, onEvent, signal) {
  const resp = await fetch(url, { signal, headers: { Accept: 'text/event-stream' } });
  if (!resp.ok) {
    let msg = resp.statusText;
    try { msg = (await resp.json()).error || msg; } catch {}
    throw new Error(msg);
  }
  const reader = resp.body.getReader();
  const dec = new TextDecoder();
  let buf = '';
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += dec.decode(value, { stream: true });
    let i;
    while ((i = buf.indexOf('\n\n')) >= 0) {
      const chunk = buf.slice(0, i); buf = buf.slice(i + 2);
      let ev = 'message', data = '';
      for (const line of chunk.split('\n')) {
        if (line.startsWith('event:')) ev = line.slice(6).trim();
        else if (line.startsWith('data:')) data += line.slice(5).trim();
      }
      if (data) onEvent(ev, JSON.parse(data));
    }
  }
}
