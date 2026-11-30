// A live stream that ends (Video state "finished": tuner lost, stopped by an
// admin, the playlist closed) must not leave a frozen picture: it takes the
// bounded-retry path and ends on "The stream stopped. Try again."
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const scene = readFileSync(new URL('../components/PlayerScene.bs', import.meta.url), 'utf8');

function body(src, signature) {
    const start = src.indexOf(signature);
    assert.ok(start >= 0, `missing ${signature}`);
    return src.slice(start, src.indexOf('end sub', start));
}

test('onVideoState handles "finished" while playing or starting', () => {
    const state = body(scene, 'sub onVideoState(');
    assert.match(state, /if m\.uiPhase <> "playing" and m\.uiPhase <> "starting" then return/);
    assert.match(state, /else if st = "finished"\s+(?:'[^\n]*\n\s+)*handleStreamFinished\(\)/);
});

test('a finished live stream retries the same session, then fails with Try again', () => {
    const finished = body(scene, 'sub handleStreamFinished(');
    assert.match(finished, /startBoundedRetry\(\)/);
    assert.match(finished, /showFailed\(bowtie\.client\.streamStoppedText\(\), ""\)/);
    const retry = body(scene, 'sub startBoundedRetry(');
    assert.match(retry, /if m\.retryAttempt >= 3/);
    assert.match(retry, /showFailed\(bowtie\.client\.streamStoppedText\(\), ""\)/);
});
