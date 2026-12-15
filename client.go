package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	d "github.com/rodriveracom/dostoevsky"
)

//go:embed config/rules.json
var builtRules []byte

type profile struct {
	Server, ID string
	Key        ed25519.PrivateKey
}

var clientHTTP = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func profilePath() (string, error) {
	if dir := os.Getenv("HARNESSDOCTOR_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "collector.json"), nil
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "harnessdoctor", "collector.json"), nil
}

type statusError struct{ status int }

func (e statusError) Error() string {
	return fmt.Sprintf("collector request returned HTTP %d", e.status)
}

func send(ctx context.Context, p profile, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, "POST", p.Server+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("HD-Version", version)
	if v, ok := usageReport.Load().(string); ok {
		r.Header.Set("HD-Usage", v)
	}
	host, name := reporter()
	r.Header.Set("HD-Host", label(host))
	r.Header.Set("HD-User", label(name))
	if p.ID != "" {
		stamp := strconv.FormatInt(now(), 10)
		nonce := secret(16)
		r.Header.Set("HD-Device", p.ID)
		r.Header.Set("HD-Time", stamp)
		r.Header.Set("HD-Nonce", nonce)
		r.Header.Set("HD-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(p.Key, signedText(p.ID, "POST", path, stamp, nonce, b))))
	}
	res, err := clientHTTP.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return &refusedError{res.StatusCode, res.Header.Get(credentialHeader)}
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}
func serverURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback())
}

// privateProfile keeps the credential readable by its own account only.
func privateProfile(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("collector profile must be a regular file")
	}
	if info.Mode().Perm()&0077 != 0 {
		return errors.New("collector profile requires private file permissions (0600)")
	}
	return nil
}
func collectorCommand(args []string) error {
	return collectorCommandWatch(args, 0, privateProfile, func() {
		note("collector: startup or local sweep has not progressed for over two minutes")
	})
}

// collectorCommandWatch permits exercising a stalled startup without changing
// the process-wide environment or the production watchdog deadline.
func collectorCommandWatch(args []string, watchLimit time.Duration, checkProfile func(string) error, stalled func()) error {
	return collectorCommandWatchScan(args, watchLimit, checkProfile, stalled, findLogs)
}

// collectorCommandWatchScan allows a controlled discovery call in an isolated
// collector fixture. Production always supplies findLogs.
func collectorCommandWatchScan(args []string, watchLimit time.Duration, checkProfile func(string) error, stalled func(), scan func(context.Context, string, Config, paneSample, []censusProcess) map[string]transcript) error {
	// log.Print lines carry the time already; keep them in the same zone.
	log.SetFlags(log.LstdFlags | log.LUTC)
	// collector pair enrolls a credential that only sends observations.
	if len(args) == 1 && args[0] == "status" {
		return collectorStatus()
	}
	if len(args) > 0 && args[0] == "start" {
		return collectorStart(args[1:], os.Stdout)
	}
	if len(args) > 0 && args[0] == "pair" {
		return loginCommand(args[1:], true)
	}
	if len(args) > 0 && args[0] == "migrate-outbox" {
		return collectorMigrateOutbox(args[1:])
	}
	path, err := profilePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	fs := flag.NewFlagSet("collector", flag.ContinueOnError)
	conf := fs.String("config", "", "local session inventory")
	limit := fs.Int64("outbox-bytes", 16<<20, "maximum retained observation frame bytes")
	age := fs.Duration("outbox-age", 3*time.Minute, "maximum age of queued session snapshots")
	interval := fs.Duration("interval", 6*time.Second, "time between local observation sweeps")
	batch := fs.Int("batch", 64, "observations per request")
	socket := fs.String("tmux-socket", "", "socket of a tmux server shared by another account")
	repositories := fs.String("repositories", "", "on or off, overriding harnessdoctor repositories")
	if err = fs.Parse(args); err != nil {
		return err
	}
	if *interval <= 0 || fs.NArg() != 0 || *batch < 1 || *batch > 128 || *repositories != "" && *repositories != "on" && *repositories != "off" {
		return errors.New("usage: collector [--batch 1..128] [--config FILE] [--repositories on|off]")
	}
	tmuxSocket = *socket
	// This observes local startup and completed sweeps, not server delivery.
	// Include the configured sleep so a deliberately slow polling interval is
	// not itself mistaken for a stalled sweep.
	progress := make(chan struct{}, 1)
	if watchLimit <= 0 {
		watchLimit = 2*time.Minute + *interval
	}
	go watchCollectorProgress(ctx, watchLimit, progress, stalled)
	if err = checkProfile(path); err != nil {
		return err
	}
	f, err := openConfiguredLog(path)
	if err != nil {
		return errors.New("pair this machine first: in the browser open Devices, choose Add a device and run the command it shows")
	}
	info, err := f.Stat()
	if err != nil || info.Mode().Perm()&0077 != 0 {
		f.Close()
		return errors.New("collector profile requires private file permissions (0600)")
	}
	b, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		return errors.New("could not read collector profile")
	}
	var p profile
	if json.Unmarshal(b, &p) != nil || len(p.Key) != ed25519.PrivateKeySize || !serverURL(p.Server) || p.ID == "" {
		return errors.New("invalid collector profile")
	}
	if *conf == "" {
		*conf = inventoryPath("")
		if os.Getenv("HARNESSDOCTOR_CONFIG_DIR") == "" {
			*conf = filepath.Join(dir, "sessions.json")
		}
		if err = retryFullDisk(ctx, func() error { return editInventory(*conf, func([]byte) ([]byte, error) { return nil, nil }) }); err != nil {
			return err
		}
	}
	var q *outbox
	err = retryFullDisk(ctx, func() error {
		var openErr error
		q, openErr = openOutbox(ctx, filepath.Join(dir, "outbox-"+p.ID), *limit, *age)
		return openErr
	})
	if err != nil {
		return err
	}
	defer q.node.Close()
	done := make(chan struct{})
	firstSweep := make(chan struct{})
	scanning := func() bool { return *repositories == "on" || *repositories == "" && scanningOn(dir) }
	if !scanning() {
		// Covers the flag and a hand-edited setting, which run no command.
		if err = retryFullDisk(ctx, func() error { return markOff(dir) }); err != nil {
			return err
		}
	}
	go func() {
		defer close(done)
		select {
		case <-firstSweep:
			deliver(ctx, p, q, *batch, mayShare(dir, scanning), noteCleared(dir))
		case <-ctx.Done():
		}
	}()
	defer func() { cancel(); <-done }()
	r, err := decodeRules(builtRules)
	if err != nil {
		return err
	}
	// Repository facts are gathered apart from session states, so that a slow
	// disk delays them and nothing else.
	var watched struct {
		sync.Mutex
		targets []Target
		chart   string
		retired string
		roots   []string
		authors []string
	}
	scope := &followScope{}
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		chart := fileReader[[]chartSeat]{what: "the org chart", load: readChart}
		retired := fileReader[map[string]string]{what: "the retired list", load: readRetired}
		var below rootFinder
		incomplete := false
		reportRepositories(ctx, q, dir, scanning, func() []Target {
			watched.Lock()
			targets, path := slices.Clone(watched.targets), watched.chart
			roots, authors, list := watched.roots, watched.authors, watched.retired
			watched.Unlock()
			// Read here, so that a slow chart or folder delays repository facts
			// alone. Until the machine has been looked at once, nothing is read.
			if targets == nil {
				return nil
			}
			var marks map[string]string
			if list != "" {
				marks = retired.read(list)
			}
			retiredProjects.Store(marks)
			if path != "" {
				targets = withChart(targets, chart.read(path))
			}
			rootTargets := below.targets(ctx, roots, authors)
			incomplete = repositorySourcesIncomplete(path, chart.problem, roots, &below)
			return append(targets, rootTargets...)
		}, scope, func() bool { return incomplete })
	}()
	defer func() { cancel(); <-scanned }()
	var scanWorker collectorScanWorker
	var readWorker collectorReadWorker
	var scanUnavailable, readStalled bool
	var meter usageMeter
	loaded := false
	deliveryStarted := false
	var lastCollectorConfig Config
	var found finding
	var host string
	var mail mailCounter
	sharer := &activitySharer{}
	defer func() {
		cancel()
		if !waitActivityShutdown(&sharer.done, 2*time.Second) {
			note("collector: activity reader did not stop")
		}
	}()
	home, _ := os.UserHomeDir()
	var mailError, discoverError, followError, tmuxError, placeError, captureError string
	for ctx.Err() == nil {
		beforeFollow, beforeFollowErr := readCollectorInventory(*conf)
		// Said once each time it changes, not on every sweep.
		problem := ""
		if err := followSessions(ctx, *conf, p.ID); err != nil && ctx.Err() == nil {
			problem = err.Error()
		}
		if problem != "" && problem != followError {
			note("could not follow tmux sessions:", problem)
		}
		followError = problem
		discoveryFresh := false
		var discoveryInput Config
		discoveryInputOK := false
		if current, err := os.ReadFile(*conf); err == nil {
			if c, err := parseInventory(current); err == nil {
				discoveryInput, discoveryInputOK = c, true
				problem = ""
				if err = discoverSessions(ctx, *conf, c, &found); err != nil && ctx.Err() == nil {
					problem = err.Error()
				} else if err == nil && c.Discover && !c.Follow {
					discoveryFresh = true
				}
				if problem != "" && problem != discoverError {
					note("could not discover sessions:", problem)
				}
				discoverError = problem
			}
		}
		b, err := os.ReadFile(*conf)
		var c Config
		if err == nil {
			c, err = parseInventory(b)
		}
		if err != nil && !loaded {
			return err
		}
		inventoryOK := err == nil
		if err == nil {
			lastCollectorConfig = c
		} else {
			note("inventory rejected:", err)
			c = lastCollectorConfig
		}
		// Sampling, reports and repository scanning all start from this.
		follow, discover := c.Follow, c.Discover && !c.Follow
		c = consented(c)
		c.Seats = append(slices.Clip(c.Seats), stillPassing(c, found.passing)...)
		if scope.withdraws(follow, discover) {
			// Forget the earlier list before marking the withdrawal, so that no
			// sweep can take the old list with the new mark.
			watched.Lock()
			watched.targets = nil
			watched.Unlock()
		}
		scope.observe(follow, discover)
		sample := batchPanes(ctx, c.Seats, r)
		if ctx.Err() != nil {
			break
		}
		// Each said once when it changes.
		if sample.detail != tmuxError {
			if sample.detail != "" {
				notef("degraded: tmux could not be read (%s): %s\n", sample.problem, sample.detail)
			} else {
				note("tmux is answering again")
			}
			tmuxError = sample.detail
		}
		if sample.captureDetail != captureError {
			if sample.captureDetail != "" {
				note("a screen could not be captured:", sample.captureDetail)
			}
			captureError = sample.captureDetail
		}
		problem = ""
		if err := rememberPlaces(*conf, c.Seats, sample.places); err != nil {
			problem = err.Error()
		}
		if problem != "" && problem != placeError {
			note("could not record where sessions are:", problem)
		}
		placeError = problem
		sweep := context.WithValue(ctx, paneKey{}, sample)
		if !deliveryStarted {
			sweep = context.WithValue(sweep, freshSweepKey{}, true)
		}
		counts, asked, mailErr := mail.read(ctx, c, time.Now())
		if asked && ctx.Err() == nil {
			problem = ""
			if mailErr != nil {
				problem = mailErr.Error()
			}
			if problem != mailError {
				if problem != "" {
					note("degraded:", problem)
				} else {
					note("mail counts are arriving again")
				}
				mailError = problem
			}
		}
		sweep = context.WithValue(sweep, mailKey{}, counts)
		host = machine(host, c)
		sweep = context.WithValue(sweep, hostKey{}, host)
		var table []censusProcess
		if c.FindLogs {
			table = readProcesses(ctx)
		}
		// One blocked filesystem open must not stop the sweep, and no late
		// lookup may be mistaken for the current inventory. The worker owns
		// detached inputs and a missing result is an unknown lookup.
		scanConfig, scanSample, scanTable := snapshotCollectorScan(c, sample, table)
		logs, scanOK := scanWorker.run(ctx, 2*time.Second, func() map[string]transcript {
			return scan(ctx, home, scanConfig, scanSample, scanTable)
		})
		if !scanOK != scanUnavailable && ctx.Err() == nil {
			if scanOK {
				note("collector: transcript discovery is answering again")
			} else {
				note("collector: transcript discovery unavailable; usage is unknown")
			}
			scanUnavailable = !scanOK
		}
		logs = collectorScanResult(ctx, home, c, sample, logs, scanOK)
		sweep = context.WithValue(sweep, logKey{}, logs)
		sweep = context.WithValue(sweep, emailKey{}, c.ConfigEmail)
		sweep = context.WithValue(sweep, collectorReadKey{}, &readWorker)
		sharer.step(ctx, p, c.Seats, logs, time.Now())
		active := map[string]bool{}
		for _, t := range c.Seats {
			active[t.ID] = true
			active[sessionName(t)] = true
		}
		saved := true
		pressure := false
		checkpointPressure := false
		for _, t := range c.Seats {
			if err = collect(sweep, t, c, r, q); err != nil {
				if ctx.Err() != nil {
					return err
				}
				// A store that cannot take more is not the end of the collector:
				// delivery goes on, and so frees the room.
				note("collector: observations not saved:", err)
				checkpointPressure = errors.Is(err, errCheckpointCapacity) || errors.Is(err, errOutboxCapacity)
				pressure = errors.Is(err, errDiskPressure) || checkpointPressure
				saved = false
				break
			}
		}
		if stalled := readWorker.stalled(time.Now(), 2*time.Minute); stalled != readStalled {
			if stalled {
				note("collector: transcript read has been blocked for two minutes")
			} else {
				note("collector: blocked transcript read finished")
			}
			readStalled = stalled
		}
		if saved {
			if err = listOffline(sweep, c, sample, active, host, q); err != nil {
				note("collector: observations not saved:", err)
				checkpointPressure = errors.Is(err, errCheckpointCapacity) || errors.Is(err, errOutboxCapacity)
				pressure = errors.Is(err, errDiskPressure) || checkpointPressure
				saved = false
			}
		}
		// A capacity refusal used to stop the sweep before it could enqueue a
		// retirement that frees checkpoint space. Only derive absences from a
		// complete, stable inventory and an available tmux sample, and check the
		// inventory again while holding its edit lock before writing them.
		if checkpointPressure && inventoryOK && beforeFollowErr == nil && discoveryInputOK && followError == "" && (!discover || discoverError == "" && discoveryFresh && found.looked) && sample.available && !sample.blind && stableInitialInventory(beforeFollow, discoveryInput, lastCollectorConfig, lastCollectorConfig) {
			text, offlineErr := readOfflineTextChecked(c.OfflineLog)
			if offlineErr == nil {
				var retireErr error
				_, guardErr := startInitialDelivery(*conf, lastCollectorConfig, func() {
					retireErr = retireAbsentAtCapacity(ctx, q, active, sample, text)
				})
				if guardErr != nil {
					note("collector: cannot confirm inventory for retirement:", guardErr)
				}
				if retireErr != nil {
					note("collector: capacity retirement not saved:", retireErr)
				}
			} else {
				note("collector: offline inventory unavailable:", offlineErr)
			}
		}
		var removed []string
		q.Lock()
		for id := range q.last {
			if !saved {
				break
			}
			// Until the machine has been looked at once, a row not in the list
			// may be one that only looking would find.
			if !active[id] && (!discover || found.looked) {
				removed = append(removed, id)
			}
		}
		q.Unlock()
		for _, id := range removed {
			if err = q.put(ctx, Seat{ID: id, State: "retired", At: now()}); err != nil {
				if ctx.Err() != nil {
					return err
				}
				note("collector: observations not saved:", err)
				checkpointPressure = errors.Is(err, errOutboxCapacity)
				pressure = errors.Is(err, errDiskPressure) || checkpointPressure
				saved = false
				break
			}
		}
		if pressure && !deliveryStarted {
			// Reclaim obsolete snapshots without sending an incomplete sweep.
			// Copies precede the checkpoint, so failure retains the old queue.
			recover := recoverInitialPressure
			if checkpointPressure {
				recover = recoverInitialCheckpointCapacity
			}
			if err := recover(ctx, p, q, mayShare(dir, scanning), noteCleared(dir)); err != nil {
				note("collector: pressure recovery failed:", err)
			}
		}
		targets := append([]Target(nil), c.Seats...)
		for i, t := range targets {
			if t.Checkout == "" {
				if p := sample.panes[sample.pane(t)]; p != nil {
					targets[i].Checkout = p.path
				} else {
					targets[i].Checkout = "unknown"
				}
			}
		}
		watched.Lock()
		watched.targets, watched.chart = targets, c.Chart
		watched.roots, watched.authors, watched.retired = c.RepositoryRoots, c.SeatedAuthors, c.Retired
		watched.Unlock()
		if !deliveryStarted {
			inventoryOK = inventoryOK && beforeFollowErr == nil && discoveryInputOK && stableInitialInventory(beforeFollow, discoveryInput, lastCollectorConfig, lastCollectorConfig)
		}
		if !deliveryStarted && initialSweepReady(saved, inventoryOK, followError, discover, discoverError, discoveryFresh) {
			started, err := startInitialDelivery(*conf, lastCollectorConfig, func() { close(firstSweep) })
			if err != nil {
				note("collector: cannot confirm inventory for delivery:", err)
			}
			deliveryStarted = started
		}
		loaded = true
		meter.sample(scanning(), r.Version)
		select {
		case progress <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
		case <-time.After(*interval):
		}
	}
	return nil
}

// A source being read again is not evidence that its previous results still
// cover the current configuration. No configured source is a valid empty set.
func repositorySourcesIncomplete(chart, chartProblem string, roots []string, finder *rootFinder) bool {
	return chart != "" && chartProblem != "" || len(roots) > 0 && (!finder.complete || finder.pending != nil)
}

// Capacity pressure is independent of free disk space. Try one necessary fact
// after coalescing; pressureBatch never sends stale session snapshots.
func recoverInitialCheckpointCapacity(ctx context.Context, p profile, q *outbox, share func(int64) bool, cleared func(int64)) error {
	if err := q.compactInitial(ctx, time.Now()); err != nil && !errors.Is(err, d.ErrLimit) && !errors.Is(err, errOutboxCapacity) {
		return err
	}
	return deliverPressure(ctx, p, q, share, cleared)
}

// Retry only a full filesystem; invalid inventory and other errors remain fatal.
func retryFullDisk(ctx context.Context, operation func() error) error {
	alerted := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := operation()
		if !errors.Is(err, syscall.ENOSPC) {
			return err
		}
		if !alerted {
			note("collector: disk full during startup; retrying until space is available")
			alerted = true
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func retireAbsentAtCapacity(ctx context.Context, q *outbox, active map[string]bool, sample paneSample, offlineText string) error {
	protected := make(map[string]bool, len(active))
	for id := range active {
		protected[id] = true
	}
	for id := range offlineClosed(offlineText) {
		protected[id] = true
	}
	q.Lock()
	var removed []string
	for id := range q.last {
		if !protected[id] && !sample.hasSession(id) {
			removed = append(removed, id)
		}
	}
	q.Unlock()
	slices.Sort(removed)
	for _, id := range removed {
		if err := q.put(ctx, Seat{ID: id, State: "retired", At: now()}); err != nil {
			return err
		}
	}
	return nil
}

func recoverInitialPressure(ctx context.Context, p profile, q *outbox, share func(int64) bool, cleared func(int64)) error {
	if err := q.compactInitial(ctx, time.Now()); err != nil {
		// A checkpoint that is too large to compact can still be reduced by a
		// retirement at the head. pressureBatch will not send old snapshots.
		if (errors.Is(err, d.ErrLimit) || errors.Is(err, errOutboxCapacity)) && q.free() < q.reserve {
			return deliverPressure(ctx, p, q, share, cleared)
		}
		return err
	}
	if q.free() < q.reserve {
		return deliverPressure(ctx, p, q, share, cleared)
	}
	return nil
}

func readCollectorInventory(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return parseInventory(b)
}

func stableInitialInventory(beforeFollow, discoveryInput, sampled, latest Config) bool {
	return beforeFollow.Follow == sampled.Follow && reflect.DeepEqual(discoveryInput, sampled) && reflect.DeepEqual(latest, sampled)
}

// Start while holding the same lock used by registration and other inventory
// edits, so an edit cannot slip between the final check and opening delivery.
func startInitialDelivery(path string, expected Config, start func()) (bool, error) {
	started := false
	err := editInventory(path, func(b []byte) ([]byte, error) {
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
		current, err := parseInventory(b)
		if err != nil {
			return nil, err
		}
		if reflect.DeepEqual(current, expected) {
			start()
			started = true
		}
		return nil, nil
	})
	return started, err
}

// An unavailable pane may be reported as unknown, but a failed inventory or
// discovery cannot establish which sessions need a fresh observation.
func initialSweepReady(saved, inventoryOK bool, followError string, discover bool, discoverError string, looked bool) bool {
	return saved && inventoryOK && followError == "" && (!discover || discoverError == "" && looked)
}

// deliverPressure attempts one necessary fact while normal delivery is held
// for the first complete sweep. It never sends an old session snapshot.
func deliverPressure(ctx context.Context, p profile, q *outbox, share func(int64) bool, cleared func(int64)) error {
	b, err := q.pressureBatch(ctx)
	if err != nil || len(b.Events) == 0 {
		return err
	}
	if r := b.Events[0].Repository; r != nil && !share(r.At) {
		b.Events[0].Repository = &localReport{At: r.At}
	}
	b.markPartial()
	var res struct {
		Status string
		Next   int64
	}
	sendOne := func(batch envelope) error {
		if jsonSize(batch) > wireLimit {
			return statusError{http.StatusRequestEntityTooLarge}
		}
		return send(ctx, p, "/api/collector/batch", batch, &res)
	}
	err = sendOne(b)
	var refused statusError
	if errors.As(err, &refused) && refused.status == http.StatusBadRequest {
		plain := b
		if plain.withoutDetail() {
			err = sendOne(plain)
		}
	}
	if errors.As(err, &refused) && (refused.status == http.StatusBadRequest || refused.status == http.StatusRequestEntityTooLarge) {
		if advanceErr := q.deferRefusedPressure(ctx, b.First, b.Events[0]); advanceErr != nil {
			return advanceErr
		}
		// Back off even after moving the head so a permanently refused lone fact
		// cannot produce a tight retry loop.
		return err
	}
	if err != nil {
		return err
	}
	if res.Status != "live" || res.Next != b.First+1 {
		return errors.New("pressure delivery was not acknowledged")
	}
	return acknowledgeDelivery(ctx, q, b, res.Next, cleared)
}

// mayShare reports whether repository facts gathered at a given time may leave
// this machine.
func mayShare(dir string, scanning func() bool) func(int64) bool {
	return func(at int64) bool { return scanning() && at > offSince(dir) }
}

type reportQueue interface {
	append(context.Context, entry) error
}

// reportRepositories sends repository facts when they change, and now and then
// when they do not. One sweep runs at a time.
func reportRepositories(ctx context.Context, q reportQueue, dir string, scanning func() bool, targets func() []Target, scope *followScope, sourceIncomplete func() bool) {
	local := newScanner(dir)
	var scanned int // the scope mark that local and sent belong to
	var sent string
	var sentAt time.Time
	noted := false
	var optedOut int64
	var clearAt, swept time.Time
	wait := 10 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = time.Minute
		on := scanning()
		if on {
			noted = false
		} else if !noted {
			noted = markOff(dir) == nil
		}
		// After an opt-out, however brief, start again and send afresh.
		if at := offSince(dir); at != optedOut {
			local, sent, optedOut, clearAt = newScanner(dir), "", at, time.Time{}
		}
		// An empty report replaces what the server shows for this machine. It is
		// queued again if the server has not had it, in case the queue shed it,
		// and the next report then follows it.
		if pendingClear(dir) && time.Since(clearAt) >= 15*time.Minute {
			if err := q.append(ctx, entry{Event: observation{Repository: &localReport{At: now()}}}); err != nil {
				// Nothing newer may be queued ahead of the clear.
				note("repository clear not saved:", err)
				wait = 10 * time.Second
				continue
			}
			clearAt, sent = time.Now(), ""
		}
		if !on {
			local, sent = newScanner(dir), ""
			continue
		}
		// The mark first: a list read after it is at least as new.
		mark := scope.mark()
		if mark != scanned {
			local, sent, scanned = newScanner(dir), "", mark
		}
		current := targets()
		if len(current) == 0 {
			continue
		}
		var start bool
		if swept.IsZero() {
			swept = time.Now()
		}
		if start, wait = pace(loadPerCore(ctx), time.Since(swept)); !start {
			continue
		}
		swept = time.Now()
		started := now()
		slow := time.AfterFunc(sweepPatience, func() {
			note("collector: reading repositories has not finished; the system may be waiting for permission to read a folder")
		})
		repos, missing, stopped := sweepWhile(ctx, local, current, scanning)
		slow.Stop()
		if ctx.Err() != nil {
			return
		}
		// A sweep that an opt-out overlapped is thrown away.
		if stopped || offSince(dir) >= started {
			wait = time.Second
			continue
		}
		wait = sooner(wait, local.pending)
		// Dated from the sweep's start, so a later opt-out always covers it.
		report := localReport{At: started, Unmapped: missing, Why: local.why, Pending: local.pending, Incomplete: local.mappingIncomplete || sourceIncomplete != nil && sourceIncomplete()}
		if root := cutRoot(); root != "" {
			// A path is sent only where paths were agreed to.
			report.WalkCut = "a search root"
			if pathsOn(dir) && sendablePath(homeShort(root)) {
				report.WalkCut = homeShort(root)
			}
		}
		for _, r := range repos {
			report.Repos = append(report.Repos, localRepo{r.ID, r.Trees, r.LocalHead, r.Branches, r.Base, r.ScannedAt, r.Truncated, r.Summary, r.Owners, r.Failed, retiredAs(r.ID)})
		}
		facts, err := json.Marshal([]any{report.Repos, report.Unmapped, report.Why, report.Pending, report.WalkCut, report.Incomplete})
		if err != nil || string(facts) == sent && time.Since(sentAt) < 15*time.Minute {
			continue
		}
		published, err := scope.publish(mark, func() error { return q.append(ctx, entry{Event: observation{Repository: &report}}) })
		if err != nil {
			note("repository observation not saved:", err)
			continue
		}
		if !published {
			// Following was switched off during the sweep: scan again without it.
			wait = time.Second
			continue
		}
		sent, sentAt = string(facts), time.Now()
	}
}

// sweepWhile runs one sweep and stops it, its Git command included, if
// scanning is turned off meanwhile.
func sweepWhile(ctx context.Context, local *scanner, targets []Target, scanning func() bool) ([]RepoFact, []string, bool) {
	sweeping, stop := context.WithCancel(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			select {
			case <-sweeping.Done():
				return
			case <-time.After(time.Second):
				if !scanning() {
					stop()
					return
				}
			}
		}
	}()
	repos, missing := local.sweep(sweeping, targets)
	stop()
	<-watched
	return repos, missing, !scanning()
}

// sweepPatience is how long a repository sweep runs before the log says so.
const sweepPatience = 3 * time.Minute

// plainFor is how long the newer fields are left out after a refusal.
const plainFor = 10 * time.Minute

func acknowledgeDelivery(ctx context.Context, q *outbox, batch envelope, next int64, cleared func(int64)) error {
	return acknowledgeDeliveryUsing(ctx, q, batch, next, cleared, q.advance)
}

func acknowledgeDeliveryUsing(ctx context.Context, q *outbox, batch envelope, next int64, cleared func(int64), advance func(context.Context, int64, bool) error) error {
	local, err := q.localOffset(next)
	if err != nil {
		return err
	}
	q.Lock()
	err = advance(ctx, local, false)
	committed := q.first >= local
	q.Unlock()
	if !committed {
		return err
	}
	for _, event := range batch.Events[:next-batch.First] {
		if r := event.Repository; r != nil && len(r.Repos) == 0 && !r.Incomplete && r.Pending == 0 && r.WalkCut == "" {
			cleared(r.At)
		}
	}
	return err
}

// deliver sends the queue in order. A request the server can never take is
// split, and a single such observation dropped, so the rest always gets through.
func deliver(ctx context.Context, p profile, q *outbox, n int, share func(int64) bool, cleared func(int64)) {
	deliverWithWait(ctx, p, q, n, share, cleared, func(ctx context.Context, delay time.Duration) bool {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		}
	})
}

func deliverWithWait(ctx context.Context, p profile, q *outbox, n int, share func(int64) bool, cleared func(int64), pause func(context.Context, time.Duration) bool) {
	status := ""
	limit := n
	// A server of an earlier release refuses the model and the worktree path.
	// When it refuses a request that carries them, they are left out for a while.
	var plainUntil time.Time
	initial := true
	var retry collectorRetryBackoff
	for ctx.Err() == nil {
		var err error
		if initial {
			err = q.compactInitial(ctx, time.Now())
			initial = err != nil
		} else {
			err = q.compactDue(ctx, time.Now())
		}
		if errors.Is(err, errMigrationPending) {
			// Deliver the original migration offset; compaction may not copy it.
			err, initial = nil, false
		}
		if err == nil && q.translated && q.baselinePath != "" {
			_, importErr := q.importMigrationFact(ctx, share)
			// Drain existing entries before retrying admission under pressure.
			if importErr != nil && !errors.Is(importErr, errOutboxCapacity) && !errors.Is(importErr, errCheckpointCapacity) && !errors.Is(importErr, errDiskPressure) {
				err = importErr
			}
		}
		if errors.Is(err, errWireOffsetExhausted) {
			// No copies can be allocated at the terminal sequence. Existing
			// records can still be delivered at their already assigned offsets.
			err, initial = nil, false
		}
		if errors.Is(err, d.ErrLimit) || errors.Is(err, errOutboxCapacity) {
			// Preserve forward progress for retirements and clears even when a
			// full compaction cannot fit. Old status snapshots are never sent by
			// this recovery path.
			err = deliverPressure(ctx, p, q, share, cleared)
			if err == nil {
				initial = false
				continue
			}
		}
		var batch envelope
		if err == nil {
			batch, err = q.batch(ctx, limit)
		}
		// Reports queued before repository scanning was turned off keep their
		// place in the queue and lose their content.
		for i, event := range batch.Events {
			if r := event.Repository; r != nil && !share(r.At) {
				batch.Events[i].Repository = &localReport{At: r.At}
			}
		}
		batch.markPartial()
		var res struct {
			Status string
			Next   int64
		}
		detailed := false
		if time.Now().Before(plainUntil) {
			batch.withoutDetail()
		} else {
			bare := batch
			detailed = bare.withoutDetail()
		}
		if err == nil {
			if jsonSize(batch) > wireLimit {
				err = statusError{http.StatusRequestEntityTooLarge}
			} else {
				err = send(ctx, p, "/api/collector/batch", batch, &res)
			}
		}
		wait := 10 * time.Second
		state := res.Status
		var refused statusError
		switch {
		case detailed && errors.As(err, &refused) && refused.status == http.StatusBadRequest:
			state = "the server refused the model, session facts or worktree path; sending without them (upgrade the server)"
			plainUntil, wait = time.Now().Add(plainFor), 50*time.Millisecond
		case errors.As(err, &refused) && (refused.status == http.StatusRequestEntityTooLarge || refused.status == http.StatusBadRequest) && len(batch.Events) > 0:
			state = err.Error()
			if len(batch.Events) > 1 {
				limit, wait = len(batch.Events)/2, 50*time.Millisecond
			} else if err = q.discardWire(ctx, batch.First); err == nil {
				notef("collector: dropped one observation the server refused (HTTP %d)\n", refused.status)
				limit, wait = n, 50*time.Millisecond
			}
		case err != nil:
			state = err.Error()
			wait = retry.failure()
		case res.Status == "live" && res.Next >= batch.First && res.Next <= batch.First+int64(len(batch.Events)):
			err = acknowledgeDelivery(ctx, q, batch, res.Next, cleared)
			if err != nil {
				state = err.Error()
				wait = retry.failure()
			} else {
				retry.success()
				if len(batch.Events) == limit {
					wait = 0
				}
			}
			limit = min(n, 2*limit)
		}
		if state != status {
			note("collector:", state)
			status = state
		}
		if !pause(ctx, wait) {
			return
		}
	}
}

// listOffline lists a seat the host closed on purpose as offline even when it
// never had a row, with when the host closed it and what kind of reason it gave.
// A seat with a row, or whose tmux session is there, is left to collect. Each
// seat is marked active, so that the sweep does not retire the row it made.
func listOffline(ctx context.Context, c Config, sample paneSample, active map[string]bool, host string, e observer) error {
	if !sample.available || sample.blind {
		return nil
	}
	force, _ := ctx.Value(freshSweepKey{}).(bool)
	for name, closed := range offlineClosed(readOfflineText(c.OfflineLog)) {
		if active[name] || sample.hasSession(name) {
			continue
		}
		prev := e.prior(name)
		active[name] = true
		// A seat seen working after the host closed it has run again. A retired
		// row is no longer stored, so a retirement cannot be told from a seat
		// never seen, and such a seat is listed.
		if prev.Activity > closed.At {
			continue
		}
		if !force && prev.State == "offline" && prev.Rule == closed.Rule && prev.Since == closed.At && now()-prev.At < 15 {
			continue
		}
		row := Seat{ID: name, Name: prev.Name, CLI: prev.CLI, Host: host, State: "offline", Rule: closed.Rule, Since: closed.At, At: now(), Activity: prev.Activity, Window: prev.Window, Usage: prev.Usage, Config: prev.Config, ConfigEmail: prev.ConfigEmail}
		if row.CLI == "" {
			row.CLI = "none"
		}
		if err := e.put(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

// collectorMigrateOutbox is an explicit offline maintenance command; it never
// stops the collector or reads an owner credential.
func collectorMigrateOutbox(args []string) error {
	fs := flag.NewFlagSet("collector migrate-outbox", flag.ContinueOnError)
	archive := fs.String("archive", "", "directory for the frozen legacy journal")
	limit := fs.Int64("outbox-bytes", 16<<20, "maximum retained observation frame bytes")
	age := fs.Duration("outbox-age", 3*time.Minute, "maximum age of queued session snapshots")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *archive == "" || !filepath.IsAbs(*archive) || fs.NArg() != 0 || *limit < 1 || *age <= 0 {
		return errors.New("usage: collector migrate-outbox --archive ABSOLUTE_PATH")
	}
	path, err := profilePath()
	if err != nil {
		return err
	}
	if err := privateProfile(path); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var p profile
	if json.Unmarshal(data, &p) != nil || len(p.Key) != ed25519.PrivateKeySize || !serverURL(p.Server) || !validID(p.ID) {
		return errors.New("invalid collector profile")
	}
	dir := filepath.Dir(path)
	source := filepath.Join(dir, "outbox-"+p.ID)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return migrateLegacyCollector(ctx, p, source, *archive, *limit, *age, mayShare(dir, func() bool { return scanningOn(dir) }), noteCleared(dir))
}
