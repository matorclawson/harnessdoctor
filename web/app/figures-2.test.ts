import {test} from 'node:test';
import assert from 'node:assert/strict';
import {anyKnown,countTotal} from './figures.ts';

test('a real zero stays a zero, and unknown rows add nothing', () => {
  assert.equal(countTotal([0,0]),0);
  assert.equal(countTotal([3,null,4]),7);
});
