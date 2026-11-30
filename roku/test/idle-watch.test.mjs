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

test('recovery: two restarts, then give up; a quiet minute refills it', () => {
    const out = runBrs(LIB, `
        r = bowtie_idle_newRecovery()
        out.a = bowtie_idle_allowRestart(r, ${T0})
        out.b = bowtie_idle_allowRestart(r, ${T0} + 5)
        out.c = bowtie_idle_allowRestart(r, ${T0} + 10)
        out.d = bowtie_idle_allowRestart(r, ${T0} + 70)
    `);
    assert.deepEqual([out.a, out.b, out.c, out.d], [true, true, false, true]);
});
