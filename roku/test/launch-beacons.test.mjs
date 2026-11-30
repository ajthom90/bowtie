// Launch beacons for Roku certification 3.2 (source/lib/LaunchBeacons.bs),
// run under brs: Connect and Login are sign-in dialogs before Home, and
// AppLaunchComplete fires once, when Home first settles.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { runBrs } from './brs-run.mjs';

const LIB = ['source/lib/LaunchBeacons.brs'];

test('signed in at launch: Checking, then Home settles once', () => {
    const out = runBrs(LIB, `
        s = bowtie_beacons_newState()
        out.checking = bowtie_beacons_onPhase(s, "checking")
        out.home = bowtie_beacons_onPhase(s, "home")
        out.settled = bowtie_beacons_onHomeSettled(s)
        out.again = bowtie_beacons_onHomeSettled(s)
    `);
    assert.deepEqual(out.checking, []);
    assert.deepEqual(out.home, []);
    assert.deepEqual(out.settled, ['AppLaunchComplete']);
    assert.deepEqual(out.again, []);
});

test('first run: Connect and Login are one dialog, closed on reaching Home', () => {
    const out = runBrs(LIB, `
        s = bowtie_beacons_newState()
        out.connect = bowtie_beacons_onPhase(s, "connect")
        out.login = bowtie_beacons_onPhase(s, "login")
        out.home = bowtie_beacons_onPhase(s, "home")
        out.settled = bowtie_beacons_onHomeSettled(s)
    `);
    assert.deepEqual(out.connect, ['AppDialogInitiate']);
    assert.deepEqual(out.login, []);
    assert.deepEqual(out.home, ['AppDialogComplete']);
    assert.deepEqual(out.settled, ['AppLaunchComplete']);
});

test('nothing after launch: change server or sign out sends no beacons', () => {
    const out = runBrs(LIB, `
        s = bowtie_beacons_newState()
        bowtie_beacons_onPhase(s, "home")
        bowtie_beacons_onHomeSettled(s)
        out.connect = bowtie_beacons_onPhase(s, "connect")
        out.login = bowtie_beacons_onPhase(s, "login")
        out.home = bowtie_beacons_onPhase(s, "home")
        out.settled = bowtie_beacons_onHomeSettled(s)
    `);
    assert.deepEqual(out.connect, []);
    assert.deepEqual(out.login, []);
    assert.deepEqual(out.home, []);
    assert.deepEqual(out.settled, []);
});

test('a dialog still open when Home settles is closed first', () => {
    const out = runBrs(LIB, `
        s = bowtie_beacons_newState()
        bowtie_beacons_onPhase(s, "login")
        out.settled = bowtie_beacons_onHomeSettled(s)
    `);
    assert.deepEqual(out.settled, ['AppDialogComplete', 'AppLaunchComplete']);
});
