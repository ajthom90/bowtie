// Deep links for Roku certification 5.1 / 5.2 (source/lib/DeepLink.bs), run
// under brs: launch args or roInput info → what to play, and finding it in
// the lists Home already loads.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runBrs } from './brs-run.mjs';

const LIB = ['source/lib/Recordings.brs', 'source/lib/DeepLink.brs'];
const read = (rel) => readFileSync(new URL(`../${rel}`, import.meta.url), 'utf8');

test('media types map to a channel, a recording or Recordings', () => {
    const out = runBrs(LIB, `
        out.live = bowtie_deepLink_parse({ contentId: "12", mediaType: "live" })
        out.episode = bowtie_deepLink_parse({ contentId: "345", mediaType: "episode" })
        out.movie = bowtie_deepLink_parse({ contentId: "7", mediaType: "movie" })
        out.short = bowtie_deepLink_parse({ contentId: "8", mediaType: "shortFormVideo" })
        out.special = bowtie_deepLink_parse({ contentId: "9", mediaType: "tvSpecial" })
        out.series = bowtie_deepLink_parse({ contentId: "4", mediaType: "series" })
        out.season = bowtie_deepLink_parse({ contentId: "4", mediaType: "Season" })
    `);
    assert.deepEqual(out.live, { kind: 'channel', id: '12' });
    assert.deepEqual(out.episode, { kind: 'recording', id: '345' });
    assert.deepEqual(out.movie, { kind: 'recording', id: '7' });
    assert.deepEqual(out.short, { kind: 'recording', id: '8' });
    assert.deepEqual(out.special, { kind: 'recording', id: '9' });
    assert.deepEqual(out.series, { kind: 'recordings', id: '4' });
    assert.deepEqual(out.season, { kind: 'recordings', id: '4' });
});

test('missing or unknown values are no link', () => {
    const out = runBrs(LIB, `
        out.none = (bowtie_deepLink_parse(invalid) = invalid)
        out.noType = (bowtie_deepLink_parse({ contentId: "12" }) = invalid)
        out.noId = (bowtie_deepLink_parse({ mediaType: "live" }) = invalid)
        out.blank = (bowtie_deepLink_parse({ contentId: "  ", mediaType: "live" }) = invalid)
        out.unknown = (bowtie_deepLink_parse({ contentId: "1", mediaType: "game" }) = invalid)
        out.number = bowtie_deepLink_parse({ contentId: 12, mediaType: "live" })
    `);
    assert.equal(out.none, true);
    assert.equal(out.notype, true);
    assert.equal(out.noid, true);
    assert.equal(out.blank, true);
    assert.equal(out.unknown, true);
    assert.deepEqual(out.number, { kind: 'channel', id: '12' });
});

test('channel ids match numbers or strings; absent or busy channels are -1', () => {
    const out = runBrs(LIB, `
        chans = [{ id: 3, name: "KARE" }, { id: "12", name: "TPT" }]
        out.three = bowtie_deepLink_channelIndex(chans, "3")
        out.twelve = bowtie_deepLink_channelIndex(chans, "12")
        out.missing = bowtie_deepLink_channelIndex(chans, "99")
        out.empty = bowtie_deepLink_channelIndex(invalid, "3")
    `);
    assert.equal(out.three, 0);
    assert.equal(out.twelve, 1);
    assert.equal(out.missing, -1);
    assert.equal(out.empty, -1);
});

test('only a ready recording that parental controls allow plays', () => {
    const out = runBrs(LIB, `
        list = bowtie_recordings_parseList([
            { id: 1, state: "ready", title: "News" },
            { id: 2, state: "converting", title: "Game" },
            { id: 3, state: "ready", locked: true, title: "Late movie" }
        ])
        r = bowtie_deepLink_playableRecording(list, "1")
        out.ready = r.title
        out.converting = (bowtie_deepLink_playableRecording(list, "2") = invalid)
        out.locked = (bowtie_deepLink_playableRecording(list, "3") = invalid)
        out.missing = (bowtie_deepLink_playableRecording(list, "4") = invalid)
    `);
    assert.equal(out.ready, 'News');
    assert.equal(out.converting, true);
    assert.equal(out.locked, true);
    assert.equal(out.missing, true);
});

test('main.bs forwards launch args and roInput events to AppScene', () => {
    const main = read('source/main.bs');
    assert.match(main, /CreateObject\("roInput"\)/);
    assert.match(main, /roInputEvent/);
    assert.match(main, /scene\.deepLinkArgs = \{ contentId: args\.contentId, mediaType: args\.mediaType \}/);
    assert.match(main, /scene\.deepLinkArgs = \{ contentId: info\.contentId, mediaType: info\.mediaType \}/);
    const app = read('components/AppScene.bs');
    assert.match(app, /observeField\("deepLinkArgs", "onDeepLinkArgs"\)/);
    assert.match(app, /setPhase\("home"\)\n    deliverDeepLink\(\)/);
});
