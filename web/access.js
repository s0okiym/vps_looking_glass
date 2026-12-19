// The fragment is cleared before the exchange. No secret goes into storage,
// the request URL, or the document. An external link may omit a Strict cookie
// on navigation, so also check the session once from the same origin.
(() => {
  const status = document.getElementById('access-status');
  if (!status) {
    // When the server already knows the device, a new grant is unnecessary.
    function clearLink() {
      if (location.hash.startsWith('#key=')) history.replaceState(null, '', location.pathname);
    }
    clearLink();
    window.addEventListener('hashchange', clearLink);
    return;
  }
  const prompt = '请在此浏览器中打开完整的专属访问链接。授权后，日常访问只需打开面板地址。';
  let current;
  async function check() {
    const hasKey = location.hash.startsWith('#key=');
    const key = /^#key=([0-9a-f]{64})$/.exec(location.hash)?.[1];
    if (hasKey) history.replaceState(null, '', location.pathname);
    current?.abort();
    if (hasKey && !key) {
      status.textContent = '访问链接不完整，请重新打开原始链接。';
      return;
    }

    const controller = new AbortController();
    current = controller;
    const timeout = setTimeout(() => controller.abort(), 10000);
    try {
      const options = {credentials: 'same-origin', cache: 'no-store', signal: controller.signal, redirect: 'error'};
      if (key) {
        const claim = await fetch('./api/session/claim', {
          ...options, method: 'POST', headers: {'Content-Type': 'application/json'},
          body: JSON.stringify({access_key: key})
        });
        if (claim.status === 403 || claim.status === 429) {
          status.textContent = claim.status === 429 ? '访问过于频繁，请稍后重新打开链接。' : '此链接已失效，请使用最新的访问链接。';
          return;
        }
        if (!claim.ok || !(await claim.json()).ready) throw Error();
      }
      const session = await fetch('./api/session', options);
      if (!session.ok) throw Error();
      if (!(await session.json()).ready) {
        status.textContent = key ? '浏览器无法保存授权，请允许本站使用 Cookie 后重新打开链接。' : prompt;
        return;
      }
      if (location.pathname.endsWith('/guide.html') || location.pathname.endsWith('/'))
        location.reload();
      else
        location.replace('./');
    } catch {
      if (controller === current) status.textContent = '暂时无法确认授权，请检查网络后重新打开链接。';
    } finally {
      clearTimeout(timeout);
    }
  }
  window.addEventListener('hashchange', check);
  check();
})();
