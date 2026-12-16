import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

const html = readFileSync('index.html', 'utf8');
const code = html.slice(html.indexOf('function reviewQueue('), html.indexOf('function setReviewFilter('));
const { queue, next } = vm.runInNewContext(code + '\n({queue: reviewQueue, next: nextInQueue})');
const students = [
    { index: 0, fully_graded: true, is_submitted: true, flagged: true, has_pdf: true },
    { index: 1, is_submitted: true, has_pdf: true },
    { index: 2, not_submitted: true, is_submitted: true },
    { index: 3, has_pdf: true, flagged: true },
    { index: 4 },
];

test('review filters preserve roster order and explicit absence', () => {
    const indices = filter => Array.from(queue(students, filter), student => student.index);
    assert.deepEqual(indices('partial'), [1]);
    assert.deepEqual(indices('pending'), [3, 4]);
    assert.deepEqual(indices('flagged'), [0, 3]);
    assert.deepEqual(indices('no-pdf'), [4]);
    assert.deepEqual(indices('absent'), [2]);
});

test('queue navigation stops at the boundaries and skips filtered rows', () => {
    const flagged = queue(students, 'flagged');
    assert.equal(next(flagged, 0, true).index, 3);
    assert.equal(next(flagged, 3, false).index, 0);
    assert.equal(next(flagged, 3, true), undefined);
    assert.equal(next(flagged, 0, false), undefined);
    assert.equal(next(flagged, 2, true).index, 3);
});
