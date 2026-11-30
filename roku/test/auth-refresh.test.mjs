// A token refresh that fails must sign the user out only when the server
// refused the token (401). No answer (code 0 / negative curl codes), a
// timeout, 429, a 5xx or a proxy's error page keeps the saved sign-in, so a
// server reboot doesn't sign every TV in the house out (and Roku
// certification's "don't lose the sign-in" check passes).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runBrs } from './brs-run.mjs';

const AUTH = ['source/lib/AuthState.brs'];
const CLIENT_AUTH = ['source/lib/BowtieClient.brs', 'source/lib/AuthState.brs'];
const read = (p) => readFileSync(new URL(`../${p}`, import.meta.url), 'utf8');
const body = (src, name) => {
    const start = src.indexOf(name);
    assert.ok(start >= 0, `${name} not found`);
    return src.slice(start, src.indexOf('end sub', start));
};

// ── Pure: which failures are a refusal ──────────────────────────────────────

test('only a 401 from /auth/refresh counts as a refusal', () => {
    const out = runBrs(CLIENT_AUTH, `
        codes = [401, 0, -6, -28, 400, 403, 429, 500, 502, 503, 200]
        res = []
        for each c in codes
            body = ""
            if c = 401 then body = "{""error"":""invalid or expired refresh token""}"
            if c = 200 then body = "<html>not json</html>"
            p = bowtie_client_parseResponse("refresh", c, body, "http://h/")
            res.push(bowtie_auth_isRefreshRejected(p))
        end for
        out.res = res
    `);
    assert.deepEqual(out.res, [true, false, false, false, false, false, false, false, false, false, false]);
});

// ── Pure: reducer ───────────────────────────────────────────────────────────

test('refreshError at boot keeps the refresh token and asks for no sign-out', () => {
    const out = runBrs(AUTH, `
        s = bowtie_auth_initialState()
        r = bowtie_auth_reduce(s, { type: "boot", refreshToken: "rt" })
        r = bowtie_auth_reduce(r.state, { type: "refreshError" })
        out.state = snapshot(r.state)
        out.actions = r.actions
    `);
    assert.equal(out.state.refreshToken, 'rt');
    assert.equal(out.state.phase, 'checking');
    assert.deepEqual(out.actions, ['none']);
});

test('refreshError mid-session keeps the user and token; the next 401 refreshes again', () => {
    const out = runBrs(AUTH, `
        s = bowtie_auth_initialState()
        r = bowtie_auth_reduce(s, { type: "loginOk", accessToken: "a", refreshToken: "rt", user: { username: "andrew" } })
        r = bowtie_auth_reduce(r.state, { type: "response401", request: { id: "x" } })
        out.first = r.actions
        r = bowtie_auth_reduce(r.state, { type: "refreshError" })
        out.state = snapshot(r.state)
        out.actions = r.actions
        r = bowtie_auth_reduce(r.state, { type: "response401", request: { id: "y" } })
        out.again = r.actions
    `);
    assert.deepEqual(out.first, ['doRefresh']);
    assert.equal(out.state.refreshToken, 'rt');
    assert.equal(out.state.phase, 'ready');
    assert.equal(out.state.accessToken, undefined);
    assert.equal(out.state.pendingRetry, undefined);
    assert.deepEqual(out.actions, ['none']);
    assert.deepEqual(out.again, ['doRefresh']);
});

test('refreshFail (a refusal) still clears the sign-in', () => {
    const out = runBrs(AUTH, `
        s = bowtie_auth_initialState()
        r = bowtie_auth_reduce(s, { type: "boot", refreshToken: "rt" })
        r = bowtie_auth_reduce(r.state, { type: "refreshFail" })
        out.state = snapshot(r.state)
        out.actions = r.actions
    `);
    assert.equal(out.state.refreshToken, undefined);
    assert.deepEqual(out.actions, ['clearAndSignOut']);
});

// ── ApiTask wiring ──────────────────────────────────────────────────────────

const task = read('components/tasks/ApiTask.bs');

test('explicit refresh signs out only on a refusal', () => {
    const run = task.slice(task.indexOf('if kind = "refresh"\n        if parsed.ok'), task.indexOf('return', task.indexOf('if kind = "refresh"\n        if parsed.ok')));
    assert.match(run, /isRefreshRejected\(parsed\)[\s\S]*applyRefreshFail\(\)[\s\S]*else[\s\S]*applyRefreshError\(\)/);
});

test('refresh after a 401 signs out only on a refusal', () => {
    const sub = body(task, 'sub doRefreshThenRetry(');
    const fail = sub.slice(sub.indexOf('if parsed.ok <> true'));
    assert.match(fail, /if bowtie\.auth\.isRefreshRejected\(parsed\)\s+applyRefreshFail\(\)/);
    assert.match(fail, /else[\s\S]*applyRefreshError\(\)\s+emitResponse\(pendingItem\.id, parsed\)/);
});

test('applyRefreshError never clears the registry', () => {
    const sub = body(task, 'sub applyRefreshError(');
    assert.match(sub, /type: "refreshError"/);
    assert.doesNotMatch(sub, /clearAndSignOut|clearRefreshToken|registry/);
});

// ── AppScene: boot refresh with no answer → Offline, not Login ─────────────

const scene = read('components/AppScene.bs');
const sceneXml = read('components/AppScene.xml');

test('boot refresh: 401 → Login, anything else → Offline', () => {
    const sub = body(scene, 'sub onApiResponse(');
    assert.match(sub, /if resp\.ok = true\s+showHome\(\)\s+else if isRefusal\(resp\)\s+[^\n]*\n\s+setPhase\("login"\)\s+else[\s\S]*setPhase\("offline"\)/);
    assert.match(scene, /function isRefusal[\s\S]*resp\.error\.code = 401/);
});

test('Offline offers Try again (re-runs the boot refresh) and Change server', () => {
    assert.match(sceneXml, /<Group id="offlineGroup" visible="false">/);
    assert.match(sceneXml, /Can't reach your Bowtie server/);
    assert.match(scene, /offlineButtons\.buttons = \["Try again", "Change server"\]/);
    const sub = body(scene, 'sub onOfflineButton(');
    assert.match(sub, /buttonSelected = 0\s+[^\n]*\n\s+setPhase\("checking"\)\s+enqueueBootRefresh\(\)/);
    assert.match(sub, /clearAll\(\)[\s\S]*setPhase\("connect"\)/);
    const set = body(scene, 'sub setPhase(');
    assert.match(set, /m\.offlineGroup\.visible = false/);
    assert.match(set, /phase = "offline"[\s\S]*m\.offlineButtons\.setFocus\(true\)/);
});
