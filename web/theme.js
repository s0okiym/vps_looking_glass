// Run in <head> before the first paint. Keep the preference local to this app.
(() => {
  const key = 'looking-glass:theme';
  const root = document.documentElement;
  function apply(value) {
    const dark = value === 'dark';
    root.dataset.theme = dark ? 'dark' : 'light';
    document.querySelector('meta[name=theme-color]')?.setAttribute('content', dark ? '#0c1323' : '#f4f7fc');
    const toggle = document.getElementById('theme');
    if (!toggle) return;
    toggle.title = dark ? '切换到浅色主题' : '切换到深色主题';
    toggle.setAttribute('aria-label', toggle.title);
  }
  let preference;
  try { preference = localStorage.getItem(key); } catch { /* Storage may be disabled. */ }
  apply(preference);
  document.addEventListener('DOMContentLoaded', () => {
    const toggle = document.getElementById('theme');
    if (!toggle) return;
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('class', 'icon');
    svg.setAttribute('aria-hidden', 'true');
    for (const [mode, d] of Object.entries({
      moon: 'M20.7 14A9 9 0 0 1 10 3.3 9 9 0 1 0 20.7 14Z',
      sun: 'M12 7.5a4.5 4.5 0 1 0 .01 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5'
    })) {
      const path = document.createElementNS(ns, 'path');
      path.setAttribute('class', mode);
      path.setAttribute('d', d);
      svg.append(path);
    }
    toggle.append(svg);
    apply(root.dataset.theme);
    toggle.addEventListener('click', () => {
      apply(root.dataset.theme === 'light' ? 'dark' : 'light');
      try { localStorage.setItem(key, root.dataset.theme); } catch { /* Use this page's selection. */ }
    });
  });
  window.addEventListener('storage', e => { if (e.key === key || e.key === null) apply(e.newValue); });
})();
