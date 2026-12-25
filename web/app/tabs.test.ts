import {test} from 'node:test';
import assert from 'node:assert/strict';
import {band,inTab,tabOf} from './tabs.ts';

test('a stopped process is in its own band, not among those that need input', () => {
  assert.equal(band('gone'),'stopped');
  assert.equal(band('waiting-for-approval'),'attention');
  assert.equal(band('auth-required'),'attention');
  assert.equal(band('working'),'working');
  assert.equal(band('idle-ok'),'idle-ok');
  assert.equal(band('no-runner'),'unknown');
  assert.equal(band('offline'),'unknown');
});
test('stopped sessions are only under Stopped, offline ones also in a search', () => {
  assert.equal(inTab('all','gone',false),false);
  assert.equal(inTab('all','gone',true),false);
  assert.equal(inTab('stopped','gone',false),true);
  assert.equal(inTab('attention','gone',false),false);
  assert.equal(inTab('all','offline',false),false);
  assert.equal(inTab('all','offline',true),true);
  assert.equal(inTab('offline','offline',false),true);
  assert.equal(tabOf('gone'),'stopped');
});
test('live sessions are listed under all and under their band only', () => {
  assert.equal(inTab('all','waiting-for-approval',false),true);
  assert.equal(inTab('attention','waiting-for-approval',false),true);
  assert.equal(inTab('working','waiting-for-approval',false),false);
  assert.equal(inTab('working','working',false),true);
  assert.equal(inTab('stopped','working',false),false);
  assert.equal(inTab('auth-required','auth-required',false),true);
  assert.equal(inTab('auth-required','waiting-for-approval',false),false);
});
