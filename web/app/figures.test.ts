import {test} from 'node:test';
import assert from 'node:assert/strict';
import {anyKnown,countTotal} from './figures.ts';

test('a total over unknown figures is blank, not zero', () => {
  assert.equal(countTotal([null,null]),'');
  assert.equal(countTotal([]),'');
  assert.equal(anyKnown([null]),false);
});
test('a real zero stays a zero, and unknown rows add nothing', () => {
  assert.equal(countTotal([0,0]),0);
  assert.equal(countTotal([3,null,4]),7);
});
test('a filtered subset of rows is judged by its own rows', () => {
  const all=[5,null,null];
  assert.equal(countTotal(all),5);
  assert.equal(countTotal(all.slice(1)),'');
});
