// Grid guide: the pure logic (source/lib/GuideGrid.bs) under brs, and the
// scene wiring that can't run off-device (GuideScene, AppScene routing,
// Home's Guide button).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runBrs } from './brs-run.mjs';

const LIB = ['source/lib/Recordings.brs', 'source/lib/GuideGrid.brs'];
const bs = (v) => `ParseJson("${JSON.stringify(v).replace(/"/g, '""')}")`;

const read = (p) => readFileSync(new URL(`../components/${p}`, import.meta.url), 'utf8');

const prog = (over = {}) => ({
    start: '2026-11-30T15:00:00Z',
    stop: '2026-11-30T16:00:00Z',
    title: 'The News',
    subtitle: '',
    description: '',
    locked: false,
    ...over,
});
const row = (over = {}) => ({
    channelId: 3,
    guideNumber: '5.1',
    name: 'KSTP',
    favorite: false,
    watchable: true,
    programs: [prog()],
    ...over,
});
const NOW = '2026-11-30T15:36:46Z';

test('window starts on the half hour holding now', () => {
    const out = runBrs(LIB, `
        out.a = bowtie_guideGrid_windowStartSecs(1764517006)
        out.b = bowtie_guideGrid_windowStartSecs(1764516600)
        out.hours = bowtie_guideGrid_windowHours()
    `);
    assert.equal(out.a, 1764516600);
    assert.equal(out.b, 1764516600);
    assert.ok(out.hours > 0 && out.hours <= 24, 'the server refuses spans over 24 h');
});

test('phase: past, now (start inclusive, stop exclusive), future', () => {
    const out = runBrs(LIB, `
        out.now = bowtie_guideGrid_phase(${bs(prog())}, "${NOW}")
        out.past = bowtie_guideGrid_phase(${bs(prog({ stop: '2026-11-30T15:36:46Z' }))}, "${NOW}")
        out.future = bowtie_guideGrid_phase(${bs(prog({ start: '2026-11-30T16:00:00Z', stop: '2026-11-30T17:00:00Z' }))}, "${NOW}")
        out.startnow = bowtie_guideGrid_phase(${bs(prog({ start: NOW }))}, "${NOW}")
    `);
    assert.deepEqual(out, { now: 'now', past: 'past', future: 'future', startnow: 'now' });
});

test('rows: favorites first, else server order; bare array or {channels}', () => {
    const data = [row({ channelId: 1 }), row({ channelId: 2, favorite: true }), row({ channelId: 3, programs: null })];
    const out = runBrs(LIB, `
        r = bowtie_guideGrid_rows(${bs(data)})
        out.ids = []
        for each x in r
            out.ids.push(x.channelId)
        end for
        out.progs = r[2].programs.count()
        out.wrapped = bowtie_guideGrid_rows(${bs({ channels: data })}).count()
        out.bad = bowtie_guideGrid_rows(${bs({ error: 'x' })}).count()
    `);
    assert.deepEqual(out.ids, [2, 1, 3]);
    assert.equal(out.progs, 0);
    assert.equal(out.wrapped, 3);
    assert.equal(out.bad, 0);
});

test('labels: channel column and program blocks', () => {
    const out = runBrs(LIB, `
        out.ch = bowtie_guideGrid_channelLabel(${bs(row())})
        out.fav = bowtie_guideGrid_channelLabel(${bs(row({ favorite: true }))})
        out.plain = bowtie_guideGrid_blockTitle(${bs(prog())})
        out.newep = bowtie_guideGrid_blockTitle(${bs(prog({ isNew: true }))})
        out.marked = bowtie_guideGrid_blockTitle(${bs(prog({ recording: { id: 4, state: 'scheduled' } }))})
        out.failed = bowtie_guideGrid_blockTitle(${bs(prog({ recording: { id: 4, state: 'failed' } }))})
        out.locked = bowtie_guideGrid_blockTitle(${bs(prog({ locked: true }))})
        out.empty = bowtie_guideGrid_blockTitle(${bs(prog({ title: '' }))})
    `);
    assert.equal(out.ch, '5.1  KSTP');
    assert.equal(out.fav, '★ 5.1  KSTP');
    assert.equal(out.plain, 'The News');
    assert.equal(out.newep, 'The News · New');
    assert.equal(out.marked, '● The News');
    assert.equal(out.failed, 'The News');
    assert.equal(out.locked, 'Blocked');
    assert.equal(out.empty, 'No information');
});

const ids = (opts) => opts.buttons.map((b) => b.id);

test('options: on air offers Watch now, Record, Record series', () => {
    const out = runBrs(LIB, `
        o = bowtie_guideGrid_options(${bs(row())}, ${bs(prog({ subtitle: 'Evening', description: 'Headlines.' }))}, "${NOW}", 0)
        out.o = snapshot(o)
    `);
    assert.deepEqual(ids(out.o), ['watch', 'record', 'series', 'cancel']);
    assert.equal(out.o.title, 'The News');
    assert.equal(out.o.lines[0], '5.1  KSTP · Today 3:00–4:00 PM');
    assert.deepEqual(out.o.lines.slice(1), ['Evening', 'Headlines.']);
});

test('options: later today records but cannot be watched yet', () => {
    const out = runBrs(LIB, `
        out.o = snapshot(bowtie_guideGrid_options(${bs(row())}, ${bs(prog({ start: '2026-11-30T20:00:00Z', stop: '2026-11-30T21:00:00Z' }))}, "${NOW}", 0))
    `);
    assert.deepEqual(ids(out.o), ['record', 'series', 'cancel']);
});

test('options: already scheduled drops Record and says so', () => {
    const out = runBrs(LIB, `
        out.o = snapshot(bowtie_guideGrid_options(${bs(row())}, ${bs(prog({ recording: { id: 9, state: 'recording' } }))}, "${NOW}", 0))
    `);
    assert.deepEqual(ids(out.o), ['watch', 'series', 'cancel']);
    assert.ok(out.o.lines.includes('Recording now'));
});

test('options: busy tuners, ended, and blocked programs', () => {
    const out = runBrs(LIB, `
        out.busy = snapshot(bowtie_guideGrid_options(${bs(row({ watchable: false }))}, ${bs(prog())}, "${NOW}", 0))
        out.past = snapshot(bowtie_guideGrid_options(${bs(row())}, ${bs(prog({ start: '2026-11-30T14:00:00Z', stop: '2026-11-30T15:00:00Z' }))}, "${NOW}", 0))
        out.locked = snapshot(bowtie_guideGrid_options(${bs(row())}, ${bs(prog({ locked: true, description: 'secret' }))}, "${NOW}", 0))
    `);
    assert.deepEqual(ids(out.busy), ['record', 'series', 'cancel']);
    assert.ok(out.busy.lines.includes('All tuners are busy right now.'));
    assert.deepEqual(ids(out.past), ['cancel']);
    assert.equal(out.past.buttons[0].label, 'OK');
    assert.ok(out.past.lines.includes('This program has ended.'));
    assert.deepEqual(ids(out.locked), ['record', 'series', 'cancel']);
    assert.equal(out.locked.title, 'Blocked by parental controls');
    assert.ok(!out.locked.lines.includes('secret'));
});

test('player channels: joinable rows only, in grid order, with a lookup', () => {
    const rows = [row({ channelId: 1 }), row({ channelId: 2, watchable: false }), row({ channelId: 3, name: 'Three' })];
    const out = runBrs(LIB, `
        ch = bowtie_guideGrid_playerChannels(${bs(rows)})
        out.ch = snapshot(ch)
        out.idx = bowtie_guideGrid_indexOfChannel(ch, 3)
        out.missing = bowtie_guideGrid_indexOfChannel(ch, 2)
        out.byid = snapshot(bowtie_guideGrid_byId(${bs(rows)}))
    `);
    assert.deepEqual(out.ch.map((c) => c.id), [1, 3]);
    assert.deepEqual(out.ch[1], { id: 3, guideNumber: '5.1', name: 'Three' });
    assert.equal(out.idx, 1);
    assert.equal(out.missing, -1);
    assert.deepEqual(Object.keys(out.byid).sort(), ['1', '2', '3']);
});

// ── Scene wiring ────────────────────────────────────────────────────────────

const guide = read('GuideScene.bs');
const guideXml = read('GuideScene.xml');
const app = read('AppScene.bs');
const appXml = read('AppScene.xml');
const home = read('HomeScene.bs');
const homeXml = read('HomeScene.xml');

function tag(xml, id) {
    const at = xml.indexOf(`id="${id}"`);
    assert.ok(at >= 0, `no element ${id}`);
    return xml.slice(xml.lastIndexOf('<', at), xml.indexOf('>', at));
}
const xy = (t) => /translation="\[\s*(\d+)\s*,\s*(\d+)\s*\]"/.exec(t).slice(1).map(Number);

test('GuideScene draws a TimeGrid and asks for at most 24 hours', () => {
    assert.match(guideXml, /<TimeGrid\s+id="grid"/);
    assert.match(guideXml, /<field id="closed" type="boolean" alwaysNotify="true"/);
    assert.match(guideXml, /<field id="selectedChannel" type="assocarray" alwaysNotify="true"/);
    assert.match(guide, /kind: "guide"/);
    assert.match(guide, /m\.grid\.contentStartTime = m\.windowStart/);
    assert.match(guide, /item\.playStart = startSecs/);
    assert.match(guide, /item\.playDuration = stopSecs - startSecs/);
});

test('GuideScene records with the same calls as Home', () => {
    assert.match(guide, /kind: "createRecording"/);
    assert.match(guide, /kind: "createRecordingRule"/);
    assert.match(guide, /params: \{ channelId: m\.rows\[rowIndex\]\.channelId, programStart: program\.start, force: force \}/);
    assert.match(guide, /code = 409/);
    assert.match(guide, /"Record anyway", "Cancel"/);
    assert.match(guide, /m\.grid\.observeField\("programSelected", "onProgramSelected"\)/);
    assert.match(guide, /key = "back"[\s\S]*?m\.top\.closed = true/);
});

test('AppScene routes Home → Guide → Player and back to the Guide', () => {
    assert.match(appXml, /<GuideScene id="guideScene" visible="false"/);
    assert.match(app, /m\.guideScene\.apiTask = m\.apiTask/);
    assert.match(app, /m\.homeScene\.observeField\("openGuide", "onOpenGuide"\)/);
    assert.match(app, /m\.guideScene\.observeField\("selectedChannel", "onGuideSelectedChannel"\)/);
    assert.match(app, /m\.playerReturn = "guide"/);
    assert.match(app, /if back = "guide"\s+setPhase\("guide"\)/);
    assert.match(app, /m\.guideScene\.visible = false/);
});

test('Home has a Guide button left of Recordings on the header row', () => {
    const g = tag(homeXml, 'guideButton');
    const r = tag(homeXml, 'recordingsButton');
    const [gx, gy] = xy(g);
    const [rx, ry] = xy(r);
    assert.equal(gy, ry);
    const gMax = Number(/maxWidth="(\d+)"/.exec(g)[1]);
    assert.ok(gx + gMax < rx, 'Guide overlaps Recordings');
    assert.match(homeXml, /<field id="openGuide" type="boolean" alwaysNotify="true"/);
    assert.match(home, /m\.top\.openGuide = true/);
    assert.match(home, /key = "left" and m\.recordingsButton\.hasFocus\(\)\s+m\.guideButton\.setFocus\(true\)/);
    assert.match(home, /key = "right" and m\.guideButton\.hasFocus\(\)\s+m\.recordingsButton\.setFocus\(true\)/);
});
