import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';

test('runtime data stays outside Git', () => {
    const git = (...args) => execFileSync('git', args, { encoding: 'utf8' });
    const files = git('ls-files', '-z', '--', 'Assignments', 'PDFs', 'Data', 'output', 'NativeAnnotations');
    assert.equal(files.split('\0').filter(Boolean).length, 0);
    for (const path of ['Data/students.csv', 'Assignments/HW9/output/grades.csv',
        'PDFs/test.pdf', 'assignments.json', 'grades.xlsx', 'NativeAnnotations/a.pdf']) {
        assert.equal(git('check-ignore', '--no-index', path).trim(), path);
    }
});

test('synthetic roster preserves leading zeros and input order', () => {
    const rows = file => readFileSync('testdata/' + file, 'utf8').trim().split(/\r?\n/).slice(1);
    assert.deepEqual(rows('students.csv').map(row => row.split(',')[2]), ['0003', '0001', '0004', '0002', '0005']);
    assert.deepEqual(rows('rubric.csv'), ['Q1,10', 'Q2,20']);
});
