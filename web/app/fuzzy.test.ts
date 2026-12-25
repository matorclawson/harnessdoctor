import {test} from 'node:test';
import assert from 'node:assert/strict';
import {rank} from './fuzzy.ts';

const items = [
  {title: 'Settings', detail: 'Page', href: '/settings'},
  {title: 'api-refactor', detail: 'Session · Claude Code · build-host', href: '/sessions/api-refactor'},
  {title: 'docs', detail: 'Session · Codex · api-host', href: '/sessions/docs'},
  {title: 'harnessdoctor', detail: 'Repository · example/harnessdoctor', href: '/repositories/harnessdoctor'},
];
const titles = (q: string) => rank(q, items).map(i => i.title);

test('a title match ranks above a match in the detail', () => {
  assert.deepEqual(titles('api'), ['api-refactor', 'docs']);
});
test('every typed word has to match', () => {
  assert.deepEqual(titles('codex api'), ['docs']);
  assert.deepEqual(titles('codex settings'), []);
});
test('one typo and skipped letters are forgiven in longer words', () => {
  assert.deepEqual(titles('setings'), ['Settings']);
  assert.deepEqual(titles('setitngs'), ['Settings']);
  assert.deepEqual(titles('hrnsdr'), ['harnessdoctor']);
  assert.deepEqual(titles('xq'), []);
});
test('an empty query lists the items in order, up to the limit', () => {
  assert.deepEqual(rank('  ', items, 2).map(i => i.title), ['Settings', 'api-refactor']);
});
