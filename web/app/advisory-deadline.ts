// A response's remaining lifetime is measured at the server after the browser
// starts its request. Anchoring it at request start cannot extend that lifetime
// by network delay. Clock continuity and consent are checked by the caller.
export function advisoryDeadline(requestStart: number, receivedAt: number, remainingMs: number) {
  if (![requestStart, receivedAt, remainingMs].every(Number.isFinite) ||
      requestStart < 0 || receivedAt < requestStart || remainingMs <= 0 || remainingMs > 30000) return null;
  const deadline = requestStart + remainingMs;
  return Number.isFinite(deadline) && receivedAt < deadline ? deadline : null;
}

export function advisoryAgeUpperBound(deadline: number, now: number) {
  if (!Number.isFinite(deadline) || !Number.isFinite(now) || now < deadline - 30000 || now >= deadline) return null;
  // This is a conservative upper bound, rounded up for display.
  return Math.ceil((30000 - (deadline - now)) / 1000);
}
