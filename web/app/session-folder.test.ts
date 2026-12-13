import {test} from 'node:test';
import assert from 'node:assert/strict';
import {sessionFolderBranch} from './session-folder.ts';

test('the session branch is labelled as a folder association', () => {
  assert.equal(sessionFolderBranch('main'), 'Session folder: main');
});
