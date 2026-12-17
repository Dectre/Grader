import assert from 'node:assert/strict';
import test from 'node:test';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';

const html = readFileSync('index.html', 'utf8');
const handler = html.slice(html.indexOf("document.addEventListener('keydown', e => {"),
    html.indexOf('window.onload = initApp'));

function shortcuts(tagName, { grade = false, modal = false } = {}) {
    const calls = [];
    let keydown;
    const activeElement = {
        tagName,
        classList: { contains: cls => grade && cls === 'q-input' },
        closest: () => modal,
        blur: () => calls.push('blur'),
    };
    vm.runInNewContext(handler, {
        document: { activeElement, addEventListener: (_, listener) => { keydown = listener; } },
        state: {},
        focusedQuestion: () => grade ? 'Q1' : null,
        maxFocused: () => calls.push('max'),
        lockFocused: () => calls.push('lock'),
        toggleLockAll: () => calls.push('lock all'),
        submitGrade: advance => calls.push(advance ? 'save next' : 'save'),
        goNext: () => calls.push('next'),
        goPrev: () => calls.push('previous'),
        moveField: delta => calls.push(delta),
    });
    return { calls, press(event) { keydown({ preventDefault() {}, ...event }); } };
}

test('grading field accepts max, lock, arrows and queue navigation', () => {
    const app = shortcuts('INPUT', { grade: true });
    app.press({ altKey: true, code: 'KeyM' });
    app.press({ altKey: true, code: 'KeyL' });
    app.press({ ctrlKey: true, shiftKey: true, code: 'KeyL' });
    app.press({ key: 'ArrowDown' });
    app.press({ key: 'PageDown' });
    assert.deepEqual(app.calls, ['max', 'lock', 'lock all', 1, 'next']);
});

test('typing, AltGr and native dialogs do not trigger grading shortcuts', () => {
    const notes = shortcuts('TEXTAREA');
    notes.press({ altKey: true, code: 'KeyM' });
    notes.press({ key: 'PageDown' });
    notes.press({ ctrlKey: true, key: 'Enter', isComposing: true });
    assert.deepEqual(notes.calls, []);

    const grade = shortcuts('INPUT', { grade: true });
    grade.press({ ctrlKey: true, altKey: true, code: 'KeyL' });
    grade.press({ ctrlKey: true, altKey: true, key: 'Enter' });
    assert.deepEqual(grade.calls, []);

    const dialog = shortcuts('SELECT', { modal: true });
    dialog.press({ ctrlKey: true, key: 'Enter', shiftKey: true });
    assert.deepEqual(dialog.calls, []);
});
