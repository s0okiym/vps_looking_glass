import test from 'node:test';
import assert from 'node:assert/strict';
import { format, unitFor, view, pages, links, services } from '../views.js';
import { timeFrame } from '../charts.js';

test('missing samples and real zeros remain distinct', () => {
  for (const n of [undefined, null, NaN, Infinity]) assert.equal(format(n, 'ms'), '—');
  assert.equal(format(0, 'ms'), '0 ms');
  assert.equal(format(0, 'B/s'), '0 B/s');
  assert.equal(format(0.001, '%'), '<0.01 %');
});

test('labels keep kernel event rates distinct from TCP segment counts', () => {
  assert.equal(unitFor('net.edge.retrans'), '次/s');
  assert.equal(unitFor('tcp.retrans_ps'), '段/s');
  assert.equal(unitFor('svc.tts.throttled_ms_ps'), 'ms/s');
  assert.equal(format(2048, unitFor('net.tx_bps')), '2 KiB/s');
  assert.equal(format(0.025, unitFor('rtt.stream.p95_ms')), '25 µs');
  assert.equal(format(1300, unitFor('disk.await_ms')), '1.3 s');
});

test('charts scale to available history and keep a visible tail on interruption', () => {
  assert.equal(timeFrame([], 900, 5, 1200).width, 900);
  assert.equal(timeFrame([{t:1200}], 900, 5, 1200).width, 30);
  const frame = timeFrame([{t:920},{t:1000}], 900, 5, 1200);
  assert.equal(frame.start, 920);
  assert.equal(frame.start + frame.width, 1200);
});

test('each chart has named series with defined metric keys and units', () => {
  for (const page of Object.keys(pages)) {
    const spec = view(page, Object.keys(links)[0], Object.keys(services)[0]);
    assert.ok(spec.stats.length && spec.charts.length);
    for(const chart of spec.charts) {
      assert.ok(chart.title && chart.unit && chart.series.length);
      for(const line of chart.series) assert.ok(line.name && line.key && line.color);
    }
  }
});

test('charts on each page have distinct titles for full-screen selection', () => {
  for (const name of Object.keys(pages)) {
    const charts = view(name, 'edge', 'tts').charts;
    assert.equal(new Set(charts.map(c => c.title)).size, charts.length);
  }
});
