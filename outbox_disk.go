package main

import (
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"syscall"
)

// A preexisting journal can already exceed the new ceiling. Permit only a
// bounded one-rewrite migration allowance, based on its recovered size. New
// observations still have to fit the ordinary retained-frame capacity.
func (q *outbox) preparePhysicalRecovery() error {
	err := q.checkPhysical(0)
	if err == nil {
		return nil
	}
	if !errors.Is(err, errOutboxCapacity) {
		return err
	}
	journal, err := os.Stat(filepath.Join(q.path, "journal.v1"))
	if err != nil {
		return err
	}
	if q.bytes <= q.capacity && journal.Size() <= q.physicalLimit()/2 {
		return errOutboxCapacity
	}
	used, err := allocatedFiles(q.path)
	if err != nil {
		return err
	}
	const slack = int64(8 << 20)
	if q.snapshotCap > math.MaxInt64-slack || q.bytes > math.MaxInt64-slack-q.snapshotCap || used > math.MaxInt64-q.bytes-slack-q.snapshotCap {
		return errors.New("legacy outbox too large to bound")
	}
	q.migrationCeiling = used + q.bytes + slack + q.snapshotCap
	if err := q.checkPhysical(0); err != nil {
		return err
	}
	log.Printf("collector: ALERT existing outbox exceeds its new budget; bounded recovery temporarily allows %d journal bytes", q.migrationCeiling)
	return nil
}

func (q *outbox) finishPhysicalRecovery() {
	if q.migrationCeiling == 0 {
		return
	}
	prior := q.migrationCeiling
	q.migrationCeiling = 0
	if err := q.checkPhysical(0); err != nil {
		q.migrationCeiling = prior
		return
	}
	log.Print("collector: outbox is back within its normal journal ceiling")
}

// physicalLimit reserves room for the original queue, compaction copies, a
// replacement journal, checkpoint frames and filesystem block rounding.
// The configured capacity bounds retained observation frames; the larger
// physical ceiling includes the storage engine's rewrite overhead.
func (q *outbox) physicalLimit() int64 {
	const overhead = int64(8 << 20)
	if q.capacity > (math.MaxInt64-overhead)/4 {
		return math.MaxInt64
	}
	base := 4*q.capacity + overhead
	if q.snapshotCap > (math.MaxInt64-base)/2 {
		return math.MaxInt64
	}
	return max(base+2*q.snapshotCap, q.migrationCeiling)
}

// allocatedFiles reports actual allocated blocks for regular files only.
func allocatedFiles(path string) (int64, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, entry := range entries {
		info, err := os.Lstat(filepath.Join(path, entry.Name()))
		if err != nil {
			return 0, err
		}
		if !info.Mode().IsRegular() {
			return 0, errors.New("unexpected file in outbox journal directory")
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Blocks < 0 || stat.Blocks > math.MaxInt64/512 {
			return 0, errors.New("cannot measure outbox allocation")
		}
		size := stat.Blocks * 512
		if size > math.MaxInt64-total {
			return 0, errors.New("outbox allocation overflow")
		}
		total += size
	}
	return total, nil
}

// checkPhysical reserves allocated-file space for an optional set of new
// record frames, a checkpoint and a complete retention rewrite. q is locked.
// The previously replaced inode is held open by the engine but is truncated to
// a fence; the fixed slack includes that inode and file-block rounding.
func (q *outbox) checkPhysical(additional int64) error {
	if additional < 0 || q.bytes < 0 {
		return errors.New("invalid outbox size")
	}
	available := q.physicalLimit()
	var fs syscall.Statfs_t
	if err := syscall.Statfs(q.path, &fs); err != nil {
		return err
	}
	block := int64(fs.Bsize)
	if block <= 0 || block > math.MaxInt64/4 {
		return errors.New("invalid outbox filesystem block size")
	}
	rounding := max(int64(64<<10), 4*block)
	used, err := allocatedFiles(q.path)
	if err != nil {
		return err
	}
	if used > available {
		return errOutboxCapacity
	}
	available -= used
	// A new frame appears once in the old journal and once in its replacement.
	// The fixed reservation covers a maximum-sized checkpoint and seed, config,
	// the fenced old inode, and allocation rounding on supported filesystems.
	for _, size := range []int64{additional, additional, q.bytes, 4 << 20, rounding, q.snapshotCap} {
		if size > available {
			return errOutboxCapacity
		}
		available -= size
	}
	return nil
}
