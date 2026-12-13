import { test } from 'node:test';
import { strict as assert } from 'node:assert';
import { advisoryDeadline, advisoryAgeUpperBound } from './advisory-deadline.ts';

test('network delay cannot extend validity and expiry is unknown', () => {
  const deadline = advisoryDeadline(1000, 6000, 30000);
  assert.equal(deadline, 31000);
  assert.equal(advisoryAgeUpperBound(deadline, 6000), 5);
  assert.equal(advisoryAgeUpperBound(deadline, 30999), 30);
  assert.equal(advisoryAgeUpperBound(deadline, 31000), null);
  assert.equal(advisoryDeadline(1000, 31000, 30000), null);

  // Invalid timing cannot revive a sample.

  for (const args of [[1, 0, 100], [1, 2, 30001], [1, 2, 0], [1, 2, NaN], [1, Infinity, 1]]) {
    assert.equal(advisoryDeadline(args[0], args[1], args[2]), null);
  }
  assert.equal(advisoryAgeUpperBound(31000, 999), null);
  assert.equal(advisoryAgeUpperBound(100, -1), null);
  assert.equal(advisoryAgeUpperBound(0, 0), null);

  // Each displayed sample must keep its own deadline: a newer response must
  // not reset the age or extend the lifetime of an older displayed sample.
  const older = advisoryDeadline(1000, 2000, 20000)!;
  const newer = advisoryDeadline(10000, 11000, 30000)!;
  assert.equal(advisoryAgeUpperBound(older, 11000), 20);
  assert.equal(advisoryAgeUpperBound(newer, 11000), 1);
  assert.equal(advisoryAgeUpperBound(older, 21000), null);
  assert.equal(advisoryAgeUpperBound(newer, 21000), 11);
});
