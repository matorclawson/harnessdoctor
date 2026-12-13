package main

import (
	"context"
	"encoding/json"
	"errors"
	d "github.com/rodriveracom/dostoevsky"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var outPart = d.Partition{Topic: "outbox"}

const outGroup = "delivery"

type entry struct {
	Event        observation
	Offset       int64
	File         uint64
	MigrationKey string `json:",omitempty"`
}
type deliveryCheckpoint struct {
	Seats map[string]Seat
	Lost  int64
}

// checkpointSeat has the same fields as Seat, with zero values omitted. Go's
// struct conversion checks that the fields stay in sync as Seat evolves.
type checkpointSeat struct {
	ID, CLI, Host, State, Rule, Hash string `json:",omitempty"`
	Name                             string `json:",omitempty"`
	Since, Activity, At              int64  `json:",omitempty"`
	ProcessCount                     int    `json:",omitempty"`
	CPUTimeMS                        int64  `json:",omitempty"`
	Window, Repeats, PID             int    `json:",omitempty"`
	Usage                            Usage
	Mail                             *Mail  `json:",omitempty"`
	Config                           string `json:",omitempty"`
	ConfigEmail                      string `json:",omitempty"`
	Started                          int64  `json:",omitempty"`
	Resets                           int64  `json:",omitempty"`
	Doing                            string `json:",omitempty"`
	FlagSource                       string `json:",omitempty"`
	FlagAt                           int64  `json:",omitempty"`
	StopReason                       string `json:",omitempty"`
	RestartWhen                      string `json:",omitempty"`
}

// Keep JSON names and types compatible with older collectors on rollback.
func encodeDeliveryCheckpoint(seats map[string]Seat, lost int64) ([]byte, error) {
	compact := make(map[string]checkpointSeat, len(seats))
	for id, seat := range seats {
		compact[id] = checkpointSeat(seat)
	}
	return json.Marshal(struct {
		Seats map[string]checkpointSeat
		Lost  int64
	}{compact, lost})
}

func (q *outbox) encodeCheckpoint(seats map[string]Seat, lost int64) ([]byte, error) {
	return q.encodeCheckpointWithRetired(seats, lost, q.baselineRetired, q.repositoryAckAt)
}

func (q *outbox) encodeCheckpointWithRetired(seats map[string]Seat, lost int64, retired []byte, repositoryAckAt int64) ([]byte, error) {
	if q.translated && q.baselinePath != "" {
		snapshot, err := encodeDeliveryCheckpoint(seats, lost)
		if err != nil {
			return nil, err
		}
		if int64(len(snapshot)) > q.snapshotCap {
			return nil, errCheckpointCapacity
		}
		return encodeExternalTranslatedCheckpoint(q.wireBase, q.baselineHash, retired, repositoryAckAt, snapshot)
	}
	if q.translated {
		return encodeTranslatedCheckpoint(q.wireBase, q.baselineHash, retired, repositoryAckAt, seats, lost)
	}
	return encodeDeliveryCheckpoint(seats, lost)
}

func frameBytes(r d.Record) int64 {
	b, _ := json.Marshal(struct{ Record d.Record }{r})
	return int64(len(b)) + 20
}

// recordBound includes slack for timestamp formatting and offset growth between
// planning a copy and publishing it. The outbox lock serializes the writes.
func recordBound(value []byte, offset int64) int64 {
	return frameBytes(d.Record{Partition: outPart, Message: d.Message{Value: value}, Offset: offset, Time: time.Now().UTC()}) + 64
}

// diskReserve is what the disk holding the outbox must keep free.
const diskReserve = 64 << 20

var errDiskPressure = errors.New("the disk is nearly full: observation not stored")
var errCheckpointCapacity = errors.New("checkpoint capacity reached: observation not stored")
var errOutboxCapacity = errors.New("outbox capacity reached: observation not stored")
var errInvalidObservation = errors.New("observation contains invalid data and was not stored")

func freeBytes(path string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 1 << 62 // unknown: do not refuse
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

type outbox struct {
	unread holds
	lost   int64
	over   bool // held observations are past their budget
	path   string
	// free is the bytes the disk holding the outbox has free, and reserve what
	// is kept back so that an acknowledgment can still be written and reclaim
	// space: below it, new observations are refused, not stored.
	free    func() int64
	reserve int64
	pressed bool
	sync.Mutex
	node                     *d.Node
	first, end, bytes, limit int64
	oldest                   time.Time
	age                      time.Duration
	last, base               map[string]Seat
	budget                   *checkpointBudget // under q's lock; nil means rebuild
	checkpointLimit          int               // engine's maximum state; overridable in legacy fixtures
	capacity                 int64             // maximum retained observation frames
	migrationCeiling         int64             // temporary bound for a preexisting oversized journal
	wireBase                 int64             // server offset corresponding to local offset zero
	baselineHash             string            // binds the retained migration baseline
	snapshotCap              int64
	snapshotHash             string
	snapshotUncertain        bool
	snapshotCleanupPending   bool
	baselinePath             string         // archive baseline and pending-fact location
	baselineIndex            map[string]int // deterministic indexes into baselineRetired
	baselineRetired          []byte         // committed baseline retirements
	repositoryAckAt          int64          // newest acknowledged migrated-era repository report
	translated               bool           // journal contains the old-reader fence
	retainPending            bool           // committed floor has not yet been retained
	census                   census
}

func openOutbox(ctx context.Context, path string, limit int64, age time.Duration) (*outbox, error) {
	return openOutboxUsing(ctx, path, limit, age, true)
}

// A migration working copy can be replayed without rewriting the copied
// journal on open. Ordinary collectors retain their committed floor on open.
func openOutboxUsing(ctx context.Context, path string, limit int64, age time.Duration, retainOnOpen bool) (*outbox, error) {
	return openOutboxInternal(ctx, path, limit, age, retainOnOpen, false)
}

// migrationLocked is only for cutover verification while the caller holds the
// migration gate and the intent deliberately fences ordinary opens.
func openOutboxInternal(ctx context.Context, path string, limit int64, age time.Duration, retainOnOpen, migrationLocked bool) (*outbox, error) {
	if limit < 1 || age <= 0 {
		return nil, errors.New("positive outbox bounds required")
	}
	if !migrationLocked {
		gate, err := lockMigration(path)
		if err != nil {
			return nil, err
		}
		defer gate.Close()
		// A cutover can temporarily remove the journal directory. Never create
		// an empty replacement while the migration intent is present.
		if _, err := os.Lstat(path + ".migration.json"); err == nil {
			return nil, errors.New("collector migration incomplete; resume migration before starting")
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	n, err := d.Open(path, d.Config{Node: "collector", Nodes: []string{"collector"}, Topics: map[string]int{"outbox": 1}})
	if err != nil {
		return nil, err
	}
	q := &outbox{node: n, limit: limit, capacity: limit, age: age, last: map[string]Seat{}, base: map[string]Seat{}, path: path, reserve: diskReserve, checkpointLimit: d.MaxValue}
	q.free = func() int64 { return freeBytes(path) }
	q.unread.path = path + "-held.json"
	fail := func(err error) (*outbox, error) { n.Close(); return nil, err }
	wireState, sidecar, err := readWireBase(path)
	if err != nil {
		return fail(err)
	}
	q.wireBase, q.baselineHash, q.baselinePath = wireState.Base, wireState.BaselineHash, wireState.BaselinePath
	pos, err := n.Position(ctx, outPart, outGroup)
	if err != nil {
		return fail(err)
	}
	q.first = pos.Next
	q.end = q.first
	invalidIdentities := 0
	snapshot, translated, err := decodeOutboxCheckpoint(pos.State, sidecar, wireState, path)
	if err != nil {
		return fail(err)
	}
	q.translated = translated
	if translated && q.baselinePath != "" {
		q.snapshotCap = min(max(q.capacity, int64(d.MaxValue)), int64(256<<20))
		// A lower configured limit cannot make the last committed snapshot
		// unreadable. Keep a bounded allowance until it has shrunk.
		if raw, err := encodeDeliveryCheckpoint(snapshot.Seats, snapshot.Lost); err != nil {
			return fail(err)
		} else {
			q.snapshotCap = max(q.snapshotCap, int64(len(raw)))
		}
		q.checkpointLimit = int(q.snapshotCap)
	}
	if translated {
		baseline, err := readMigrationBaseline(wireState)
		if err != nil {
			return fail(err)
		}
		if len(baseline) > 1_000_000 {
			return fail(errors.New("migration baseline has too many identities"))
		}
		var marker translatedCheckpoint
		if err := strict(pos.State, &marker); err != nil {
			return fail(err)
		}
		if marker.RepositoryAckAt < 0 {
			return fail(errors.New("invalid migrated repository acknowledgment"))
		}
		q.repositoryAckAt = marker.RepositoryAckAt
		if len(marker.Retired) != (len(baseline)+7)/8 {
			return fail(errors.New("invalid migration retirement bitmap"))
		}
		if len(baseline)%8 != 0 && len(marker.Retired) > 0 && marker.Retired[len(marker.Retired)-1]&^byte((1<<uint(len(baseline)%8))-1) != 0 {
			return fail(errors.New("invalid migration retirement bitmap"))
		}
		q.baselineRetired = append([]byte(nil), marker.Retired...)
		if q.snapshotCap == 0 {
			q.checkpointLimit -= 256 + 4*((len(marker.Retired)+2)/3)
		}
		if q.checkpointLimit <= 0 {
			return fail(errors.New("migration retirement bitmap exceeds checkpoint limit"))
		}
		ids := make([]string, 0, len(baseline))
		for id := range baseline {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		q.baselineIndex = make(map[string]int, len(ids))
		for i, id := range ids {
			q.baselineIndex[id] = i
			if q.baselineRetired[i/8]&(1<<uint(i%8)) == 0 {
				q.last[id] = baseline[id]
			}
		}
	}
	if translated && q.snapshotCap > 0 {
		var marker translatedCheckpoint
		if err := strict(pos.State, &marker); err != nil {
			return fail(err)
		}
		q.snapshotHash = marker.SnapshotHash
		if err := cleanupOutboxSnapshots(path, q.snapshotHash); err != nil {
			return fail(err)
		}
	}
	if err := cleanupRetentionTemps(path); err != nil {
		return fail(err)
	}
	if len(pos.State) > 0 {
		q.base = snapshot.Seats
		if q.base == nil {
			q.base = map[string]Seat{}
		}
		q.lost = snapshot.Lost
		for id, s := range q.base {
			if !validID(id) || !validID(s.ID) || id != s.ID {
				if q.translated {
					return fail(errors.New("invalid identity in translated checkpoint"))
				}
				delete(q.base, id)
				invalidIdentities++
				continue
			}
			if index, ok := q.baselineIndex[id]; ok && q.baselineRetired[index/8]&(1<<uint(index%8)) != 0 {
				return fail(errors.New("retired baseline identity in checkpoint"))
			}
			q.last[id] = s
		}
	}
	for {
		r, err := n.Read(ctx, outPart, q.end, false)
		if errors.Is(err, d.ErrEmpty) {
			break
		}
		if err != nil {
			return fail(err)
		}
		var v entry
		if err = json.Unmarshal(r.Value, &v); err != nil {
			return fail(err)
		}
		if v.MigrationKey != "" && (!q.translated || q.baselinePath == "" || !validMigrationKey(v.MigrationKey)) {
			return fail(errors.New("invalid migration key in queue"))
		}
		if s := v.Event.Session; s != nil && !validID(s.ID) {
			invalidIdentities++
		}
		applyLocal(q.last, v)
		if q.end == q.first {
			q.oldest = r.Time
		}
		q.end++
		q.bytes += frameBytes(r)
	}
	if q.snapshotCap > 0 {
		budget, err := q.checkpointBudgetForQueue(ctx)
		if err != nil {
			return fail(err)
		}
		if budget.bytes > 256<<20 {
			return fail(errors.New("queued checkpoint exceeds maximum snapshot size"))
		}
		q.budget = budget
		q.snapshotCap = max(q.snapshotCap, int64(budget.bytes))
		q.checkpointLimit = int(q.snapshotCap)
	}
	if invalidIdentities > 0 {
		log.Printf("collector: ALERT invalid session identity in local outbox or checkpoint (%d entries); it cannot be retired on the server", invalidIdentities)
	}
	if err = q.preparePhysicalRecovery(); err != nil {
		return fail(err)
	}
	if retainOnOpen && q.first > 0 {
		if err = n.Retain(ctx, map[d.Partition]int64{outPart: q.first}); err != nil {
			return fail(err)
		}
		q.finishPhysicalRecovery()
	}
	return q, nil
}

// The storage engine opens and locks the valid journal before this runs. A
// retention temp left by a dead process was never installed; removing it only
// after successful recovery avoids discarding a possible recovery candidate
// when opening the journal fails.
func cleanupRetentionTemps(path string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	removed := false
	for _, entry := range entries {
		name := entry.Name()
		suffix, ok := strings.CutPrefix(name, ".retention-")
		if !ok || suffix == "" {
			continue
		}
		if _, err := strconv.ParseUint(suffix, 10, 32); err != nil {
			continue
		}
		if !entry.Type().IsRegular() {
			return errors.New("unexpected retention temporary file type")
		}
		if err := os.Remove(filepath.Join(path, name)); err != nil {
			return err
		}
		removed = true
	}
	if !removed {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func applyLocal(m map[string]Seat, v entry) {
	if v.Event.Session == nil {
		return
	}
	s := *v.Event.Session
	if !validID(s.ID) {
		return
	}
	if s.State == "retired" {
		delete(m, s.ID)
		return
	}
	s.Usage.Offset = v.Offset
	s.Usage.File = v.File
	m[s.ID] = s
}
func (q *outbox) processes() *census   { return &q.census }
func (q *outbox) held() *holds         { return &q.unread }
func (q *outbox) prior(id string) Seat { q.Lock(); defer q.Unlock(); return q.last[id] }
func (q *outbox) normalize(s Seat) Seat {
	// An invalid optional field must not hold every other session behind the
	// startup gate. Keep the identity and report unknown, rather than sending
	// a state we cannot validate. An invalid identity or retirement remains an
	// error: neither can safely be attributed to a session.
	wire := s
	wire.Usage.Offset, wire.Usage.File = 0, 0
	if s.State != "retired" && validID(s.ID) && validID(s.Host) && validHarness(s.CLI) && !validateEvent(observation{Session: &wire}) {
		log.Print("collector: invalid session observation; reporting unknown")
		// Re-read usage on the next sweep; the omitted usage was not reported.
		s = Seat{ID: s.ID, Host: s.Host, CLI: s.CLI, State: "unknown", Rule: "observation.invalid", At: s.At}
	}
	return s
}
func (q *outbox) put(ctx context.Context, s Seat) error {
	s = q.normalize(s)
	v := entry{Offset: s.Usage.Offset, File: s.Usage.File}
	s.Usage.Offset = 0
	s.Usage.File = 0
	v.Event.Session = &s
	return q.append(ctx, v)
}
func (q *outbox) append(ctx context.Context, v entry) error {
	if rp := v.Event.Repository; rp != nil {
		copyReport := *rp
		copyReport.Repos = append([]localRepo(nil), rp.Repos...)
		// A name the server would refuse is left out, not sent.
		encoded := func(name string) string {
			if !sendable(name) {
				return ""
			}
			return wireBranch(name)
		}
		for i, r := range copyReport.Repos {
			trees := append([]TreeFact(nil), r.Trees...)
			for j := range trees {
				trees[j].Branch = encoded(trees[j].Branch)
				trees[j].RemoteBranch = encoded(trees[j].RemoteBranch)
				if !sendablePath(trees[j].Path) {
					trees[j].Path = ""
				}
			}
			copyReport.Repos[i].Trees = trees
			var branches []BranchFact
			for _, b := range workFirst(r.Branches) {
				if b.Name = encoded(b.Name); b.Name == "" {
					copyReport.Repos[i].Truncated = true
					continue
				}
				branches = append(branches, b)
			}
			copyReport.Repos[i].Branches = branches
		}
		fitReport(&copyReport)
		v.Event.Repository = &copyReport
	}
	if !validateEvent(v.Event) {
		return errInvalidObservation
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	q.Lock()
	defer q.Unlock()
	return q.appendLocked(ctx, v, b)
}

// appendLocked writes an already validated and encoded entry with q locked.
func (q *outbox) appendLocked(ctx context.Context, v entry, b []byte) error {
	if q.snapshotUncertain {
		return errors.New("snapshot checkpoint outcome uncertain; reopen outbox")
	}
	if err := q.retrySnapshotCleanup(); err != nil {
		return err
	}
	var err error
	if q.end >= 1<<60-q.wireBase {
		return errWireOffsetExhausted
	}
	prospective := recordBound(b, q.end)
	reserve := q.reserve
	if q.snapshotCap > 0 {
		// Leave room for the next snapshot, the retained journal rewrite,
		// and both the new frame and its rewrite copy.
		for _, amount := range []int64{q.snapshotCap, q.bytes, prospective, prospective} {
			if amount < 0 || reserve > math.MaxInt64-amount {
				reserve = math.MaxInt64
				break
			}
			reserve += amount
		}
	}
	if free := q.free(); free < reserve {
		if !q.pressed {
			q.pressed = true
			log.Printf("collector: ALERT the disk has %d bytes free, below the %d kept back for acknowledgments; new observations are not stored until the server takes the backlog", free, reserve)
		}
		return errDiskPressure
	}
	if q.pressed {
		q.pressed = false
		log.Print("collector: the disk has room again; observations are stored")
	}
	if err := q.retryRetain(ctx); err != nil {
		return err
	}
	// Leave part of the queue for facts that cannot be regenerated as ordinary
	// snapshots. A refused retirement or clear remains an obligation upstream.
	capacity := q.capacity
	critical := v.Event.Session != nil && v.Event.Session.State == "retired" || v.Event.Repository != nil && len(v.Event.Repository.Repos) == 0
	if !critical {
		capacity -= min(capacity/4, int64(2<<20))
	}
	if q.bytes > capacity || prospective > capacity-q.bytes {
		return errOutboxCapacity
	}
	if err := q.checkPhysical(prospective); err != nil {
		return err
	}
	if q.budget == nil {
		q.budget, err = q.checkpointBudgetForQueue(ctx)
		if err != nil {
			return err
		}
	}
	var budgetID string
	var budgetSize int
	retired := false
	if s := v.Event.Session; s != nil && validID(s.ID) {
		budgetID, retired = s.ID, s.State == "retired"
		if !retired {
			seat := *s
			seat.Usage.Offset, seat.Usage.File = v.Offset, v.File
			var projected int
			projected, budgetSize, err = q.budget.projected(s.ID, seat)
			if err != nil {
				return err
			}
			if projected > q.checkpointLimit {
				return errCheckpointCapacity
			}
		}
	}
	r, err := q.node.Publish(ctx, outPart.Topic, d.Message{Value: b})
	if err != nil {
		return err
	}
	if budgetID != "" {
		if retired {
			q.budget.retire(budgetID)
		} else {
			q.budget.commit(budgetID, budgetSize)
		}
	}
	if q.first == q.end {
		q.oldest = r.Time
	}
	q.end = r.Offset + 1
	q.bytes += frameBytes(r)
	applyLocal(q.last, v)
	return q.advance(ctx, q.first, true)
}

// Each checkpoint stores the usage cursors at its floor before any records leave the journal.
func (q *outbox) advance(ctx context.Context, to int64, expire bool) error {
	return q.move(ctx, to, expire, expire)
}

// discard gives up on the oldest observation, which the server will not take,
// and counts it as lost so that the server accepts the offset gap.
func (q *outbox) discard(ctx context.Context, offset int64) error {
	q.Lock()
	defer q.Unlock()
	if q.first != offset || q.first == q.end {
		return nil
	}
	return q.move(ctx, offset+1, false, true)
}

func (q *outbox) discardWire(ctx context.Context, offset int64) error {
	local, err := q.localOffset(offset)
	if err != nil {
		return err
	}
	return q.discard(ctx, local)
}

// alert says, once for each time the held observations pass their budget and
// once when they are back within it, that nothing is being dropped.
func (q *outbox) alert(over bool) {
	if over == q.over {
		return
	}
	q.over = over
	if over {
		log.Printf("collector: ALERT the outbox holds %d bytes the server has not acknowledged, over its budget of %d; nothing is dropped, and delivery must resume", q.bytes, q.limit)
	} else {
		log.Print("collector: the outbox is back within its budget")
	}
}

func (q *outbox) move(ctx context.Context, to int64, expire, lose bool) error {
	return q.moveUsing(ctx, to, expire, lose, q.node.Retain)
}

// retryRetain prevents further journal growth after a committed checkpoint
// whose old records could not be reclaimed. The caller holds q's lock.
func (q *outbox) retryRetain(ctx context.Context) error {
	if !q.retainPending {
		return nil
	}
	if err := q.checkPhysical(0); err != nil {
		return err
	}
	if err := q.node.Retain(ctx, map[d.Partition]int64{outPart: q.first}); err != nil {
		return err
	}
	q.retainPending = false
	q.finishPhysicalRecovery()
	return nil
}

func (q *outbox) moveUsing(ctx context.Context, to int64, expire, lose bool, retain func(context.Context, map[d.Partition]int64) error) error {
	if q.snapshotUncertain {
		return errors.New("snapshot checkpoint outcome uncertain; reopen outbox")
	}
	if err := q.retrySnapshotCleanup(); err != nil {
		return err
	}
	if err := q.retryRetain(ctx); err != nil {
		return err
	}
	if to > q.end {
		return errors.New("acknowledgment past end")
	}
	if expire {
		// The bounds only say when to complain. What the server has not
		// acknowledged is never dropped, however old or large it has grown.
		q.alert(q.bytes > q.limit)
		return nil
	}
	i := q.first
	size := q.bytes
	retired := append([]byte(nil), q.baselineRetired...)
	repositoryAckAt := q.repositoryAckAt
	var completed []string
	var base map[string]Seat
	for i < q.end {
		r, err := q.node.Read(ctx, outPart, i, false)
		if err != nil {
			return err
		}
		if i >= to {
			q.oldest = r.Time
			break
		}
		if base == nil {
			base = map[string]Seat{}
			for k, v := range q.base {
				base[k] = v
			}
		}
		var v entry
		if err = json.Unmarshal(r.Value, &v); err != nil {
			return err
		}
		if lose && v.MigrationKey != "" {
			return errMigrationPending
		}
		if s := v.Event.Session; s != nil {
			if index, ok := q.baselineIndex[s.ID]; ok {
				mask := byte(1 << uint(index%8))
				if s.State == "retired" {
					retired[index/8] |= mask
				} else {
					retired[index/8] &^= mask
				}
			}
		}
		if !lose && q.translated {
			if v.MigrationKey != "" {
				completed = append(completed, v.MigrationKey)
			}
			if r := v.Event.Repository; r != nil {
				repositoryAckAt = max(repositoryAckAt, r.At)
			}
		}
		applyLocal(base, v)
		size -= frameBytes(r)
		i++
	}
	if i == q.first {
		return nil
	}
	lost := q.lost
	if lose {
		lost += i - q.first
	} else {
		lost = 0
	}
	b, err := q.encodeCheckpointWithRetired(base, lost, retired, repositoryAckAt)
	if err != nil {
		return err
	}
	if err := q.checkPhysical(0); err != nil {
		return err
	}
	var snapshotHash string
	if q.snapshotCap > 0 {
		snapshot, err := encodeDeliveryCheckpoint(base, lost)
		if err != nil {
			return err
		}
		q.snapshotCleanupPending = true
		snapshotHash, err = writeOutboxSnapshot(q.path, snapshot)
		if err != nil {
			return err
		}
	}
	for _, key := range completed {
		if err := q.markMigrationDone(key, "acknowledged"); err != nil {
			return err
		}
	}
	if err = q.node.CommitBatch(ctx, outPart, outGroup, q.first, i, b); err != nil {
		if q.snapshotCap > 0 {
			q.snapshotUncertain = true
		}
		return err
	}
	q.lost = lost
	q.first = i
	q.bytes = size
	q.base = base
	q.baselineRetired = retired
	q.repositoryAckAt = repositoryAckAt
	q.budget = nil
	q.retainPending = true
	if q.snapshotCap > 0 {
		q.snapshotHash = snapshotHash
		if err := q.retrySnapshotCleanup(); err != nil {
			return err
		}
	}
	if err := retain(ctx, map[d.Partition]int64{outPart: i}); err != nil {
		return err
	}
	q.retainPending = false
	q.finishPhysicalRecovery()
	return nil
}
func (q *outbox) batch(ctx context.Context, n int) (envelope, error) {
	q.Lock()
	defer q.Unlock()
	if err := q.advance(ctx, q.first, true); err != nil {
		return envelope{}, err
	}
	first, err := q.wireOffset(q.first)
	if err != nil {
		return envelope{}, err
	}
	b := envelope{First: first, Floor: first, Dropped: q.lost}
	size := 0
	for i := q.first; i < q.end && len(b.Events) < n; i++ {
		r, err := q.node.Read(ctx, outPart, i, false)
		if err != nil {
			return b, err
		}
		if size+len(r.Value) > 1500<<10 && len(b.Events) > 0 {
			break
		}
		var v entry
		if err = json.Unmarshal(r.Value, &v); err != nil {
			return b, err
		}
		size += len(r.Value)
		b.Events = append(b.Events, v.Event)
	}
	return b, nil
}
