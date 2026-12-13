import { advisoryAgeUpperBound, advisoryDeadline } from './advisory-deadline.ts';

// Local generation fences requests started before withdrawal, disconnect,
// suspension or any other loss of timing/authorization certainty. The caller
// must invalidate on each such event and begin a fresh request on recovery.
export type AdvisoryRequest = { generation: number; started: number };
export type AdvisorySample<T> = { epoch: number; revision: number; remainingMs: number; value: T };

export class AdvisoryLifecycle<T> {
  private generation = 0;
  private epoch = -1;
  private revision = -1;
  private blockedEpoch = -1;
  private withdrawn = true;
  private authorizedEpoch: number | null = null;
  private current: { value: T; deadline: number } | null = null;

  begin(started: number): AdvisoryRequest {
    return { generation: this.generation, started };
  }

  // Withdrawal hides immediately and permanently fences the current epoch,
  // even if the server request fails or an old response arrives later.
  withdraw() {
    this.withdrawn = true;
    this.blockedEpoch = Math.max(this.blockedEpoch, this.epoch, this.authorizedEpoch ?? -1);
    this.authorizedEpoch = null;
    this.invalidate();
  }

  // Only an authenticated new consent grant may reopen the local display.
  authorize(epoch: number): boolean {
    if (!Number.isSafeInteger(epoch) || epoch < 0 || epoch <= this.blockedEpoch || epoch <= this.epoch || epoch <= (this.authorizedEpoch ?? -1)) return false;
    this.invalidate();
    this.withdrawn = false;
    this.authorizedEpoch = epoch;
    return true;
  }

  invalidate() {
    this.generation++;
    this.current = null;
  }

  accept(request: AdvisoryRequest, sample: AdvisorySample<T>, receivedAt: number): boolean {
    if (this.withdrawn || request.generation !== this.generation || !Number.isSafeInteger(sample.epoch) ||
        !Number.isSafeInteger(sample.revision) || sample.epoch < 0 || sample.revision < 0 ||
        sample.epoch <= this.blockedEpoch || sample.epoch !== this.authorizedEpoch || sample.epoch < this.epoch ||
        (sample.epoch === this.epoch && sample.revision <= this.revision)) return false;
    const deadline = advisoryDeadline(request.started, receivedAt, sample.remainingMs);
    if (deadline === null) return false;
    this.epoch = sample.epoch;
    this.revision = sample.revision;
    this.current = { value: sample.value, deadline };
    return true;
  }

  // An authenticated tombstone establishes an ordering floor without making
  // any sample visible; delayed responses at or below that floor cannot revive.
  tombstone(epoch: number, revision: number): boolean {
    if (!Number.isSafeInteger(epoch) || !Number.isSafeInteger(revision) || epoch < 0 || revision < 0 ||
        epoch < (this.authorizedEpoch ?? -1) || epoch < this.epoch || (epoch === this.epoch && revision <= this.revision)) return false;
    this.epoch = epoch;
    this.revision = revision;
    this.blockedEpoch = Math.max(this.blockedEpoch, epoch);
    this.authorizedEpoch = null;
    this.withdrawn = true;
    this.invalidate();
    return true;
  }

  display(now: number): { value: T; ageUpperBoundSeconds: number } | null {
    if (this.current === null) return null;
    const age = advisoryAgeUpperBound(this.current.deadline, now);
    if (age === null) {
      this.current = null;
      return null;
    }
    return { value: this.current.value, ageUpperBoundSeconds: age };
  }
}
