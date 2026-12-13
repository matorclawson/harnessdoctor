import {test} from 'node:test';
import assert from 'node:assert/strict';
import {anyKnown,countTotal} from './figures.ts';

test('a filtered subset of rows is judged by its own rows', () => {
  const all=[5,null,null];
  assert.equal(countTotal(all),5);
  assert.equal(countTotal(all.slice(1)),'');
});
