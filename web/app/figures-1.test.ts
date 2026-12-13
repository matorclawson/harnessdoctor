import {test} from 'node:test';
import assert from 'node:assert/strict';
import {anyKnown,countTotal} from './figures.ts';

test('a total over unknown figures is blank, not zero', () => {
  assert.equal(countTotal([null,null]),'');
  assert.equal(countTotal([]),'');
  assert.equal(anyKnown([null]),false);
});
