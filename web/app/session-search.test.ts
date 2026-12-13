import {test} from 'node:test';
import assert from 'node:assert/strict';
import {clearSearchOnEscape} from './session-search.ts';

test('Escape clears search without interrupting input composition', () => {
  let query='dost', prevented=false;
  const run=(key:string,isComposing=false) => clearSearchOnEscape({key,nativeEvent:{isComposing},preventDefault:()=>{prevented=true}},()=>{query=''});
  run('a');
  run('Escape',true);
  assert.equal(query,'dost');
  assert.equal(prevented,false);
  run('Escape');
  assert.equal(query,'');
  assert.equal(prevented,true);
});
