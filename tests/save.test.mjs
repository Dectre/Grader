import assert from 'node:assert/strict';
import test from 'node:test';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';

const html = readFileSync('index.html', 'utf8');
const script = html.slice(html.lastIndexOf('<script>') + 8, html.lastIndexOf('</script>'));

function grader(fetch) {
    const listeners = {};
    const field = { style: {}, classList: { contains: () => false, add() {}, remove() {} },
        addEventListener() {}, setAttribute() {} };
    const context = vm.createContext({
        fetch, window: { addEventListener() {} }, localStorage: { getItem() {} },
        document: { getElementById: () => field, addEventListener: (key, fn) => listeners[key] = fn },
        setTimeout() {}, console, AbortController, URL, URLSearchParams, location: { search: '' }
    });
    vm.runInContext(script + `
        state.appData = { questions: ['Q1'], students: [{id:'0003'}, {id:'0001'}] };
        state.currentIndex = 0;
        state.sessionEdits['0003'] = { grades: { Q1: 0 }, comments: 'draft' };
        updateStatusLabel = updateDropdown = renderStats = () => {};
        goNext = () => { state.currentIndex++; };
        globalThis.model = state;
        globalThis.simulateLoads = async () => {
            renderStudentInfo = refreshLockUI = updateFlagButton = updatePdfVisibility = () => {};
            applyGradesToForm = (student, grades, desc) => { state.form = [student.id, desc]; };
            state.sessionEdits = {};
            let release;
            fetchStudentData = student => student.id === '0003'
                ? new Promise(resolve => { release = resolve; })
                : Promise.resolve({description:'B', flagged:true});
            const slow = loadStudent(0);
            await loadStudent(1);
            release({ description:'A', flagged:false });
            await slow;
        };
    `, context);
    return { ...context, saveNext: async () => {
        listeners.keydown({ key: 'Enter', ctrlKey: true, shiftKey: true, preventDefault() {} });
        await new Promise(resolve => setImmediate(resolve));
    }};
}

test('failed save keeps the draft on the current student', async () => {
    const app = grader(async () => ({ ok: false, json: async () => ({error: 'write failed'}) }));
    await app.saveNext();
    assert.equal(app.model.currentIndex, 0);
    assert.equal(app.model.sessionEdits['0003'].comments, 'draft');
});

test('confirmed save advances once', async () => {
    const app = grader(async () => ({ ok: true, headers: new Map(), json: async () => ({status: 'success'}) }));
    await app.saveNext();
    assert.equal(app.model.currentIndex, 1);
    assert.equal(app.model.sessionEdits['0003'], undefined);
});

test('late save response cannot clear newer edits', async () => {
    const app = grader(async () => ({ ok: true, headers: new Map(), json: async () => ({status: 'success'}) }));
    const saved = app.saveNext();
    app.model.sessionEdits['0003'] = { comments: 'newer' };
    await saved;
    assert.equal(app.model.currentIndex, 0);
    assert.equal(app.model.sessionEdits['0003'].comments, 'newer');
});

test('late student response cannot replace the next form', async () => {
    const app = grader();
    await app.simulateLoads();
    assert.equal(app.model.form.join(' '), '0001 B');
    assert.equal(app.model.appData.students[1].flagged, true);
});
