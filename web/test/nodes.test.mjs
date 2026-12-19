import test from 'node:test';
import assert from 'node:assert/strict';
import {
  compareHistory, comparisonCharts, latestOf, requestedMode, snapshotState, summary, validateHistory
} from '../nodes.js';
import {models, nodeLinks, nodeServices, pages, unitFor, view} from '../views.js';

const point = (t, value) => ({t, m: {'cpu.busy': value}});
const history = (id, points) => ({id, now: 1000, step: 5, points});

test('accept legacy local APIs, never accept the wrong node as a remote snapshot', () => {
  const local = history(undefined, []);
  assert.equal(validateHistory(local, 'mira'), local);
  assert.throws(() => validateHistory(local, 'sg'));
  assert.throws(() => validateHistory(history('mira', []), 'sg'));
  assert.throws(() => validateHistory(history('sg', []), 'mira'));
  assert.throws(() => validateHistory(history('sg', [{t: 1000}]), 'sg'));
  assert.throws(() => validateHistory(null, 'mira'));
});

test('join only matching timestamps and keep missing samples distinct from measured zero', () => {
  const mira = history('mira', [point(990, 0), point(1000, 55)]);
  const sg = history('sg', [point(990, 2), point(995, 0), point(1000, null)]);
  const {points} = compareHistory({mira, sg}, 900, 1000);
  assert.deepEqual(points, [
    {t: 990, m: {'mira.cpu.busy': 0, 'sg.cpu.busy': 2}},
    {t: 995, m: {'sg.cpu.busy': 0}},
    {t: 1000, m: {'mira.cpu.busy': 55}},
  ]);
  assert.deepEqual(mira.points[0], point(990, 0));
});

test('stale cache retains its own timestamp, never moves to the newest bucket or extends the live range', () => {
  const mira = history('mira', [point(1000, 5)]);
  const sg = {...history('sg', [point(90, 8), point(105, 0)]), now: 109, offline: true};
  const merged = compareHistory({mira, sg}, 900, 1010);
  assert.equal(merged.now, 1000);
  assert.equal(snapshotState(sg), 'offline');
  assert.equal(latestOf(sg).t, 105);
  assert.deepEqual(merged.points, [
    {t: 105, m: {'sg.cpu.busy': 0}},
    {t: 1000, m: {'mira.cpu.busy': 5}},
  ]);
  assert.equal(compareHistory({sg}, 900, 1010).points.length, 0);
  assert.equal(compareHistory({}, 900, 1010), null);
  assert.deepEqual(compareHistory({mira}, 900, 1010).points, [{t: 1000, m: {'mira.cpu.busy': 5}}]);
});

test('node status uses the live snapshot, not an aggregated trend bucket', () => {
  const sg = history('sg', [point(900, 10)]);
  assert.equal(snapshotState(sg), 'stale');
  sg.latest = point(999, 12);
  assert.equal(snapshotState(sg), 'online');
  sg.latest.m['probe.net'] = 0;
  assert.equal(snapshotState(sg), 'degraded');
  assert.equal(snapshotState(history('mira', [])), 'empty');
  assert.equal(snapshotState(undefined), 'unavailable');
});

test('combined alerts preserve origin and newest-first ordering', () => {
  const mira = {...history('mira', []), alerts: [{t: 995, level: 'warn', message: 'A'}]};
  const sg = {...history('sg', []), alerts: [{t: 996, level: 'info', message: 'B'}]};
  assert.deepEqual(compareHistory({mira, sg}, 900, 1000).alerts.map(a => a.message), ['sg · B', 'mira · A']);
  assert.equal(mira.alerts[0].message, 'A');
});

test('every comparison chart uses both node colors, correct units and a distinct zoom title', () => {
  assert.equal(summary.length, 10);
  for (const page of Object.keys(pages)) {
    const charts = comparisonCharts(page);
    assert.ok(charts.length > 0);
    assert.equal(new Set(charts.map(c => c.title)).size, charts.length);
    for (const {series, unit} of charts) {
      assert.deepEqual(series.map(s => s.color), ['blue', 'mint']);
      const metric = series[0].key.slice(5);
      assert.equal(unitFor(metric), unit);
      assert.equal(series[1].key, 'sg.' + metric);
      const points = [{t: 995, m: {[metric]: 42}}];
      const sg = history('sg', points);
      assert.equal(compareHistory({sg}, 900, 1000).points[0].m[series[1].key], 42);
    }
  }
});

test('sg exposes only local services and forwarded AI endpoints, with no SSH RTT or local inference', () => {
  assert.deepEqual(nodeServices('sg', {}), ['studio', 'nginx', 'xray', 'ssh', 'docker']);
  assert.equal(nodeServices('mira', {}).includes('ssh'), false);
  assert.ok(nodeServices('mira', {'svc.ssh.tasks': 1}).includes('ssh'));
  assert.equal(nodeLinks('sg').includes('tunnel'), false);
  assert.ok(nodeLinks('mira').includes('tunnel'));
  assert.doesNotMatch(JSON.stringify(view('overview', 'edge', 'studio', 'sg')), /rtt\.tunnel/);
  for (const id of models) {
    const spec = view('ai', 'edge', 'studio', 'sg', id);
    assert.equal(spec.select, 'remote');
    assert.equal(spec.stats[0].key, 'rtt.' + id + '.count');
    assert.doesNotMatch(JSON.stringify(spec), /svc\.(tts|llm|design|sfx)|rtt\.tunnel/);
  }
});

test('bookmarks accept only one known node or comparison view', () => {
  for (const id of ['mira', 'sg', 'compare']) assert.equal(requestedMode('?node=' + id), id);
  for (const search of ['', '?node=', '?node=sg&node=mira', '?node=__proto__', '?node=https://example.org'])
    assert.equal(requestedMode(search), null);
});
