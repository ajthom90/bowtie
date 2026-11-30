// "Still watching?" and recovery budget (source/lib/IdleWatch.bs), run under
// brs with an injected clock. Mirrors web/src/player/idleModel.test.ts.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { runBrs } from './brs-run.mjs';

const LIB = ['source/lib/IdleWatch.brs'];
const T0 = 1791100000;

test('playing: asks after 4 hours without a press, stops 60 s later', () => {
    const out = runBrs(LIB, `
        out.before = bowtie_idle_state(${T0} + 14399, ${T0}, 0)
        out.prompt = bowtie_idle_state(${T0} + 14400, ${T0}, 0)
        out.stop = bowtie_idle_state(${T0} + 14460, ${T0}, 0)
    `);
    assert.equal(out.before.kind, 'active');
    assert.equal(out.prompt.kind, 'prompt');
    assert.equal(out.prompt.remaining, 60);
    assert.equal(out.stop.kind, 'stop');
});

test('paused: asks after 15 minutes; a press after the pause counts', () => {
    const out = runBrs(LIB, `
        out.paused = bowtie_idle_state(${T0} + 900, ${T0} - 50, ${T0})
        out.pressed = bowtie_idle_state(${T0} + 900, ${T0} + 10, ${T0})
        out.text = bowtie_idle_promptText(42)
    `);
    assert.equal(out.paused.kind, 'prompt');
    assert.equal(out.pressed.kind, 'active');
    assert.match(out.text, /Still watching\?.*42 s/);
});

test('recovery: two restarts, then give up, however slow each attempt is', () => {
    const out = runBrs(LIB, `
        r = bowtie_idle_newRecovery()
        out.a = bowtie_idle_allowRestart(r, ${T0})
        out.b = bowtie_idle_allowRestart(r, ${T0} + 300)
        out.c = bowtie_idle_allowRestart(r, ${T0} + 600)
    `);
    assert.deepEqual([out.a, out.b, out.c], [true, true, false]);
});

test('recovery: a minute of playing refills the budget', () => {
    const out = runBrs(LIB, `
        r = bowtie_idle_newRecovery()
        out.a = bowtie_idle_allowRestart(r, ${T0})
        out.b = bowtie_idle_allowRestart(r, ${T0} + 5)
        bowtie_idle_markHealthy(r, ${T0} + 10)
        bowtie_idle_markHealthy(r, ${T0} + 40)
        out.short = bowtie_idle_allowRestart(r, ${T0} + 69)
        r2 = bowtie_idle_newRecovery()
        bowtie_idle_allowRestart(r2, ${T0})
        bowtie_idle_allowRestart(r2, ${T0} + 5)
        bowtie_idle_markHealthy(r2, ${T0} + 10)
        out.long = bowtie_idle_allowRestart(r2, ${T0} + 70)
    `);
    assert.deepEqual([out.a, out.b, out.short, out.long], [true, true, false, true]);
});
