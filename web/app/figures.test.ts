import {test} from 'node:test';
import assert from 'node:assert/strict';
import {anyKnown,countTotal,pullsURL} from './figures.ts';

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
test('the open pull request link is built only from a plain owner/name', () => {
  assert.equal(pullsURL('rodriveracom/harnessdoctor'),'https://github.com/rodriveracom/harnessdoctor/pulls?q=is%3Apr+is%3Aopen');
  assert.equal(pullsURL(''),undefined);
  assert.equal(pullsURL('a/b/c'),undefined);
  assert.equal(pullsURL('a/b?x=1'),undefined);
  assert.equal(pullsURL('../evil'),undefined);
});
