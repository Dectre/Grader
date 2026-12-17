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
        globalThis.reviewGrades = gradeReview;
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

test('conflict review merges disjoint grades and requires a choice for overlapping notes', () => {
    const { reviewGrades } = grader();
    const base = { grades: { Q1: 0, Q2: 2 }, description: 'Original', not_submitted: false, question_notes: { Q2: 'original' } };
    const draft = { grades: { Q1: 5, Q2: 2 }, comments: 'Original', not_submitted: false, question_notes: { Q2: '' } };
    const latest = { grades: { Q1: 0, Q2: 8 }, description: 'New general note', not_submitted: false, question_notes: { Q2: 'revised' } };
    const review = reviewGrades(['Q1', 'Q2'], base, draft, latest);
    assert.deepEqual({ ...review.result.grades }, { Q1: 5, Q2: 8 });
    assert.equal(review.result.comments, 'New general note');
    const overlap = review.rows.find(row => row.disputed);
    assert.equal(overlap.label, 'Q2 note');
    assert.equal(review.result.question_notes.Q2, 'revised');
    overlap.apply(overlap.yours);
    assert.equal(review.result.question_notes.Q2, '');
});

test('absence which would erase saved scores requires a grouped choice', () => {
    const { reviewGrades } = grader();
    const base = { grades: { Q1: '' }, description: '', not_submitted: false };
    const draft = { grades: { Q1: '' }, comments: '', not_submitted: true };
    const latest = { grades: { Q1: 0 }, description: '', not_submitted: false };
    const review = reviewGrades(['Q1'], base, draft, latest);
    const overlap = review.rows.find(row => row.disputed);
    assert.equal(overlap.label, 'Submission status and scores');
    assert.equal(review.result.grades.Q1, 0);
    overlap.apply(overlap.yours);
    assert.equal(review.result.not_submitted, true);
    assert.equal(review.result.grades.Q1, '');
});

test('question titles that match inherited keys still have blank notes when absent', () => {
    const { reviewGrades } = grader();
    const base = { grades: { toString: 1 }, description: '', not_submitted: false, question_notes: { Q2: 'original' } };
    const draft = { grades: { toString: 1 }, comments: '', not_submitted: false, question_notes: { toString: 'mine' } };
    const latest = { grades: { toString: 1 }, description: '', not_submitted: false, question_notes: null };
    const review = reviewGrades(['toString'], base, draft, latest);
    assert.equal(review.rows[0].disputed, false);
    assert.equal(review.result.question_notes.toString, 'mine');
});
