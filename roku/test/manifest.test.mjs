// Validates roku/manifest against rules the Roku firmware enforces at sideload
// time but bsc does not check (a bad manifest compiles locally, then the device
// rejects the whole package with "Install Failure: Compilation Failed").
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const manifest = Object.fromEntries(
    readFileSync(new URL('../manifest', import.meta.url), 'utf8')
        .split(/\r?\n/)
        .filter((line) => line.trim() && !line.trim().startsWith('#'))
        .map((line) => {
            const i = line.indexOf('=');
            return [line.slice(0, i).trim(), line.slice(i + 1).trim()];
        })
);

// BrightScript reserved words that firmware refuses as #const names.
const RESERVED = new Set([
    'and', 'box', 'createobject', 'dim', 'each', 'else', 'elseif', 'end', 'endfunction',
    'endif', 'endsub', 'endwhile', 'eval', 'exit', 'exitwhile', 'false', 'for', 'function',
    'getglobalaa', 'getlastruncompileerror', 'getlastrunruntimeerror', 'goto', 'if',
    'invalid', 'let', 'line_num', 'm', 'next', 'not', 'objfun', 'or', 'pos', 'print',
    'rem', 'return', 'run', 'step', 'stop', 'sub', 'tab', 'then', 'to', 'true', 'type', 'while',
]);

test('bs_const entries are NAME=true|false with non-reserved names', () => {
    if (!('bs_const' in manifest)) return;
    for (const entry of manifest.bs_const.split(';')) {
        const m = /^([A-Za-z_][A-Za-z0-9_]*)=(true|false)$/i.exec(entry.trim());
        assert.ok(m, `bs_const entry "${entry}" must be NAME=true|false`);
        assert.ok(!RESERVED.has(m[1].toLowerCase()), `bs_const name "${m[1]}" is a reserved word`);
    }
});

test('required channel keys are present', () => {
    for (const key of ['title', 'major_version', 'minor_version', 'build_version', 'ui_resolutions']) {
        assert.ok(manifest[key], `manifest is missing ${key}`);
    }
});

// Roku certification and Static Analysis (2026): RSG 1.3, focus icons at the
// current sizes for every resolution, and no third-party trademark in the
// subtitle.
test('store certification keys are present', () => {
    assert.equal(manifest.rsg_version, '1.3');
    for (const key of ['mm_icon_focus_fhd', 'mm_icon_focus_hd', 'mm_icon_focus_sd', 'splash_screen_fhd', 'splash_screen_hd']) {
        assert.ok(manifest[key], `manifest is missing ${key}`);
    }
    assert.equal(manifest.supports_input_launch, '1');
    assert.doesNotMatch(manifest.subtitle ?? '', /hdhomerun/i);
});

function pngSize(rel) {
    const buf = readFileSync(new URL(`../${rel}`, import.meta.url));
    return [buf.readUInt32BE(16), buf.readUInt32BE(20)];
}

test('focus icons are FHD 540x405, HD 290x218, SD 246x140', () => {
    assert.deepEqual(pngSize('images/mm_icon_focus_fhd.png'), [540, 405]);
    assert.deepEqual(pngSize('images/mm_icon_focus_hd.png'), [290, 218]);
    assert.deepEqual(pngSize('images/mm_icon_focus_sd.png'), [246, 140]);
});

test('developer tools are off in the committed manifest', () => {
    assert.match(manifest.bs_const ?? '', /(^|;)DEV_TOOLS=false($|;)/);
});
