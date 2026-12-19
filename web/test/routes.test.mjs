import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const read = name => readFileSync(new URL('../' + name, import.meta.url), 'utf8');

for (const base of ['http://127.0.0.1:19090/', 'https://example.test/looking-glass/']) {
  test('dashboard requests stay under ' + base, () => {
    for (const [file, route, action] of [
      ['index.html', '#network', 'logout'],
      ['login.html', 'login?invalid', 'login']
    ]) {
      const current = new URL(route, base);
      const html = read(file);
      for (const [, path] of html.matchAll(/(?:src|href|action)="([^"]+)"/g)) {
        assert.ok(new URL(path, current).href.startsWith(base), path);
      }
      assert.equal(new URL(html.match(/action="([^"]+)"/)[1], current).href, base + action);
    }
    const app = read('app.js');
    assert.equal(new URL(app.match(/fetch\('([^']+)'/)[1], base).href, base + 'api/history?range=');
    assert.equal(new URL(app.match(/location\.replace\('([^']+)'/)[1], base).href, base + 'login');
  });
}

test('dashboard, guide and access screen use embedded, relative resources', () => {
  for (const file of ['index.html', 'guide.html', 'access.html', 'login.html']) {
    const html = read(file);
    assert.match(html, /id="theme"/);
    assert.match(html, /src="\.\/theme\.js"/);
    for (const [, path] of html.matchAll(/(?:src|href|action)="([^"]+)"/g)) {
      if (path.startsWith('https://github.com/') || path.startsWith('#')) continue;
      assert.ok(path.startsWith('./'), path);
      if (path === './' || path.startsWith('./#') || !path.slice(2).includes('.')) continue;
      assert.ok(read(path).length, path);
    }
  }
  const doc = read('guide.html');
  const sections = [...doc.matchAll(/href="#([^"]+)"/g)].map(m => m[1]);
  assert.ok(sections.length > 0);
  for (const id of sections) assert.ok(doc.includes('id="' + id + '"'), id);
  assert.match(doc, /<svg/);
});
