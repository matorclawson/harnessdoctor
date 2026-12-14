package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// enrollmentRoster is a dated snapshot of inbox-enrolled seat names. The
// timestamp describes the exported file, not the last observation of a seat.
type enrollmentRoster struct {
	Names             []string
	Prior             []string
	HistoryIncomplete bool
	ExportedAt        time.Time
}

// oaiRosterSnapshot retains mailbox lifecycle facts without treating them as
// runner state or projecting them into the name-only enrollment cache.
type oaiRosterSnapshot struct {
	Entries    []oaiRosterEntry
	ExportedAt time.Time
}

type oaiRosterEntry struct {
	Name              string
	Archived          bool
	CredentialEnabled bool
}

// Provisional v1 name syntax; compatibility with imported stores is not yet
// established, so the parser must remain unwired until the contract is agreed.
var oaiRosterName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// oaiRosterFreshness is only a wall-clock assessment of the export, not a
// liveness signal. Callers must supply a trusted clock and deployment limits.
func oaiRosterFreshness(exportedAt, now time.Time, staleAfter, futureTolerance time.Duration) string {
	if exportedAt.IsZero() || now.IsZero() || staleAfter <= 0 || futureTolerance < 0 {
		return "unavailable"
	}
	// Strip monotonic readings: exportedAt came from a serialized wall clock.
	age := now.Round(0).Sub(exportedAt.Round(0))
	if age < -futureTolerance {
		return "unavailable"
	}
	if age > staleAfter {
		return "stale"
	}
	return "fresh"
}

// selectOAIRoster is an unwired decision helper. previous is last-known
// historical data, never a substitute for current authority on an error.
// clockTrusted must come from a separately verified deployment mechanism.
func selectOAIRoster(data []byte, readErr error, previous *oaiRosterSnapshot, now time.Time, clockTrusted bool, staleAfter, futureTolerance time.Duration) (*oaiRosterSnapshot, string) {
	if readErr != nil || !clockTrusted {
		return previous, "unavailable"
	}
	current, err := parseOAIRoster(data)
	if err != nil {
		return previous, "unavailable"
	}
	status := oaiRosterFreshness(current.ExportedAt, now, staleAfter, futureTolerance)
	if status == "unavailable" {
		return previous, status
	}
	return current, status
}

// The cache contains the original document, so a reload cannot refresh its
// generation time. It is historical evidence and does not establish source
// authorization or clock confidence. File protection and persistence are not
// provided by these unwired encoding helpers.
type oaiRosterCacheEnvelope struct {
	Schema   int             `json:"schema"`
	Source   string          `json:"source"`
	Document json.RawMessage `json:"document"`
}

func encodeOAIRosterCache(source string, data []byte) ([]byte, error) {
	if source == "" || len(source) > 4096 || !utf8.ValidString(source) {
		return nil, errors.New("missing OAI cache source")
	}
	if _, err := parseOAIRoster(data); err != nil {
		return nil, err
	}
	encodedSource, err := json.Marshal(source)
	if err != nil {
		return nil, err
	}
	result := append([]byte(`{"schema":1,"source":`), encodedSource...)
	result = append(result, []byte(`,"document":`)...)
	result = append(result, data...)
	return append(result, '}'), nil
}

func decodeOAIRosterCache(data []byte, source string) (*oaiRosterSnapshot, error) {
	if source == "" || len(source) > 4096 || !utf8.ValidString(source) || len(data) > (8<<20) || validateOAIJSONDepth(data, 129) != nil {
		return nil, errors.New("invalid OAI cache")
	}
	if oaiFields(data, "schema", "source", "document") != nil {
		return nil, errors.New("invalid OAI cache fields")
	}
	var envelope oaiRosterCacheEnvelope
	if strict(data, &envelope) != nil || envelope.Schema != 1 || envelope.Source != source {
		return nil, errors.New("invalid OAI cache identity")
	}
	return parseOAIRoster(envelope.Document)
}

// readOAIRosterCache opens one cache inode and validates it as historical
// evidence. The caller must separately secure the directory and its ancestors;
// final-component no-follow does not establish path or source trust.
func readOAIRosterCache(path, source string) (*oaiRosterSnapshot, error) {
	if path == "" {
		return nil, errors.New("missing OAI cache path")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, statErr := f.Stat()
	if statErr != nil || !info.Mode().IsRegular() {
		closeErr := f.Close()
		return nil, errors.Join(errors.New("invalid OAI cache file"), statErr, closeErr)
	}
	data, readErr := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	closeErr := f.Close()
	if err := errors.Join(statErr, readErr, closeErr); err != nil {
		return nil, err
	}
	if len(data) > 8<<20 {
		return nil, errors.New("invalid OAI cache file")
	}
	return decodeOAIRosterCache(data, source)
}

// writeOAIRosterCache assumes a separately protected parent directory and a
// serialized writer. installed is true after rename even if directory sync
// fails; in that case crash durability is uncertain. This is not wired.
func writeOAIRosterCache(path, source string, data []byte) (installed bool, err error) {
	return writeOAIRosterCacheBeforeRename(path, source, data, nil)
}

// beforeRename permits interruption testing after the temporary file is synced.
func writeOAIRosterCacheBeforeRename(path, source string, data []byte, beforeRename func()) (installed bool, err error) {
	return writeOAIRosterCacheWithHooks(path, source, data, beforeRename, nil)
}

// afterRename permits process-interruption testing before directory sync.
func writeOAIRosterCacheWithHooks(path, source string, data []byte, beforeRename, afterRename func()) (installed bool, err error) {
	if path == "" {
		return false, errors.New("missing OAI cache path")
	}
	encoded, err := encodeOAIRosterCache(source, data)
	if err != nil {
		return false, err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".oai-roster-")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(encoded); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return false, err
	}
	if beforeRename != nil {
		beforeRename()
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return false, err
	}
	if afterRename != nil {
		afterRename()
	}
	d, err := os.Open(dir)
	if err != nil {
		return true, err
	}
	syncErr := d.Sync()
	closeErr = d.Close()
	return true, errors.Join(syncErr, closeErr)
}

// validateOAIJSON rejects duplicate members at every depth, including in
// extensions that the consumer otherwise ignores. Limit nesting as well as
// bytes so untrusted extensions cannot exhaust the stack.
func validateOAIJSON(data []byte) error { return validateOAIJSONDepth(data, 128) }

func validateOAIJSONDepth(data []byte, maxDepth int) error {
	if !utf8.Valid(data) {
		return errors.New("invalid JSON encoding")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		token, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		if depth >= maxDepth {
			return errors.New("JSON nesting limit")
		}
		switch delim {
		case '{':
			seen := make(map[string]bool)
			for d.More() {
				key, err := d.Token()
				name, ok := key.(string)
				if err != nil || !ok || seen[name] {
					return errors.New("invalid or duplicate JSON member")
				}
				seen[name] = true
				if err := value(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return errors.New("invalid JSON object")
			}
		case '[':
			for d.More() {
				if err := value(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return errors.New("invalid JSON array")
			}
		default:
			return errors.New("unexpected JSON delimiter")
		}
		return nil
	}
	if err := value(0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("invalid trailing data")
	}
	return nil
}

// Require canonical field names and prevent encoding/json's case-insensitive
// struct matching from allowing an extension to override a known field.
func oaiFields(data []byte, required ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return errors.New("invalid roster object")
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return errors.New("missing roster field")
		}
		for key := range fields {
			if key != name && strings.EqualFold(key, name) {
				return errors.New("ambiguous roster field")
			}
		}
	}
	return nil
}

// parseOAIRoster is an unwired parser for the proposed OAI artifact. Mail
// timestamps are not runner liveness and are deliberately not projected.
// The producer must establish snapshot completeness and trusted delivery.
func parseOAIRoster(data []byte) (*oaiRosterSnapshot, error) {
	var doc struct {
		Schema      string `json:"schema"`
		GeneratedAt string `json:"generated_at"`
		Entries     *[]struct {
			Name              string          `json:"name"`
			Archived          *bool           `json:"archived"`
			CredentialEnabled *bool           `json:"credential_enabled"`
			LastSentAt        json.RawMessage `json:"last_sent_at"`
			LastReceivedAt    json.RawMessage `json:"last_received_at"`
		} `json:"entries"`
	}
	if len(data) > 4<<20 || validateOAIJSON(data) != nil || oaiFields(data, "schema", "generated_at", "entries") != nil || json.Unmarshal(data, &doc) != nil || doc.Schema != "openagentinbox.roster/v1" || doc.Entries == nil || len(*doc.Entries) > rosterHistoryLimit {
		return nil, errors.New("invalid OAI roster")
	}
	var rawDoc struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(data, &rawDoc); err != nil {
		return nil, errors.New("invalid OAI roster entries")
	}
	for _, entry := range rawDoc.Entries {
		if oaiFields(entry, "name", "archived", "credential_enabled", "last_sent_at", "last_received_at") != nil {
			return nil, errors.New("invalid OAI roster fields")
		}
	}
	parseUTC := func(s string) (time.Time, error) {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil || !strings.HasSuffix(s, "Z") || t.IsZero() {
			return time.Time{}, errors.New("invalid UTC time")
		}
		return t, nil
	}
	at, err := parseUTC(doc.GeneratedAt)
	if err != nil {
		return nil, errors.New("invalid OAI roster generation time")
	}
	seen := make(map[string]bool, len(*doc.Entries))
	entries := make([]oaiRosterEntry, 0, len(*doc.Entries))
	for i, entry := range *doc.Entries {
		if !oaiRosterName.MatchString(entry.Name) || seen[entry.Name] || entry.Archived == nil || entry.CredentialEnabled == nil {
			return nil, errors.New("invalid OAI roster entry")
		}
		if i > 0 && (*doc.Entries)[i-1].Name >= entry.Name {
			return nil, errors.New("unsorted OAI roster")
		}
		for _, raw := range []json.RawMessage{entry.LastSentAt, entry.LastReceivedAt} {
			if string(raw) == "null" {
				continue
			}
			var stamp string
			if len(raw) == 0 || json.Unmarshal(raw, &stamp) != nil {
				return nil, errors.New("invalid OAI mail time")
			}
			if _, err := parseUTC(stamp); err != nil {
				return nil, errors.New("invalid OAI mail time")
			}
		}
		seen[entry.Name] = true
		entries = append(entries, oaiRosterEntry{Name: entry.Name, Archived: *entry.Archived, CredentialEnabled: *entry.CredentialEnabled})
	}
	return &oaiRosterSnapshot{Entries: entries, ExportedAt: at}, nil
}

// readEnrollmentRoster reads an explicit one-name-per-line export. It rejects
// duplicates, invalid identities, empty exports and oversized input rather than
// silently dropping malformed lines. It cannot establish export completeness.
func readEnrollmentRoster(path string) (*enrollmentRoster, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, statErr := f.Stat()
	data, readErr := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	closeErr := f.Close()
	if err := errors.Join(statErr, readErr, closeErr); err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || len(data) > 1<<20 {
		return nil, errors.New("invalid enrollment roster file")
	}
	seen := map[string]bool{}
	var names []string
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		name := strings.TrimSpace(scanner.Text())
		if name == "" {
			continue
		}
		if !validID(name) || seen[name] {
			return nil, errors.New("invalid or duplicate enrollment name")
		}
		seen[name] = true
		names = append(names, name)
		if len(names) > rosterHistoryLimit {
			return nil, errors.New("enrollment roster exceeds supported size")
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errors.New("empty enrollment roster")
	}
	sort.Strings(names)
	return &enrollmentRoster{Names: names, ExportedAt: info.ModTime().UTC()}, nil
}

// rosterRow joins an enrolled name to observed evidence without inventing a
// host, harness, last-seen time, or reason when they are unavailable.
type rosterRow struct {
	Name, State, Host, Harness, Reason, RestartWhen string
	Enrolled                                        bool
	LastSeen, Since                                 int64
}

// reconcileEnrollmentRoster preserves one row for each enrolled name. The
// caller supplies current observations and last-known facts separately; an
// absent observation is unknown unless a stop record supplies evidence.
func reconcileEnrollmentRoster(names []string, current []Seat, history map[string]Seat, stops map[string]stopRecord) ([]rosterRow, error) {
	enrolled := make(map[string]bool, len(names))
	for _, name := range names {
		if !validID(name) || enrolled[name] {
			return nil, errors.New("invalid or duplicate enrollment name")
		}
		enrolled[name] = true
	}
	knownName := func(name string) bool { _, stopped := stops[name]; return enrolled[name] || stopped }
	observed := make(map[string][]Seat)
	for _, seat := range current {
		name := seat.ID
		if seat.Name != "" && knownName(seat.Name) {
			name = seat.Name
		}
		if knownName(name) {
			observed[name] = append(observed[name], seat)
		}
	}
	ordered := append([]string(nil), names...)
	// Stop evidence can describe a formerly enrolled seat. Keep it visible,
	// explicitly outside the current roster, rather than silently losing it.
	for name := range stops {
		if !validID(name) {
			return nil, errors.New("invalid stopped seat name")
		}
		if !enrolled[name] {
			ordered = append(ordered, name)
		}
	}
	sort.Strings(ordered)
	rows := make([]rosterRow, 0, len(ordered))
	for _, name := range ordered {
		row := rosterRow{Name: name, State: "unknown", Enrolled: enrolled[name]}
		if old, ok := history[name]; ok {
			row.Host, row.Harness, row.LastSeen = old.Host, old.CLI, old.At
		}
		matches := observed[name]
		if len(matches) > 1 {
			row.Reason = "Multiple current observations"
			rows = append(rows, row)
			continue
		}
		if len(matches) == 1 {
			seat := matches[0]
			if seat.At >= row.LastSeen {
				row.Host, row.Harness, row.LastSeen = seat.Host, seat.CLI, seat.At
			}
			row.State, row.Since = seat.State, seat.Since
		}
		if stop, ok := stops[name]; ok {
			stopped, err := time.Parse(time.RFC3339Nano, stop.StoppedAt)
			if err != nil {
				return nil, errors.New("invalid roster stop time")
			}
			if len(matches) == 0 || stopped.Unix() >= matches[0].At {
				row.State, row.Since, row.Reason, row.RestartWhen = "offline", stopped.Unix(), stop.Reason, stop.RestartWhen
				if row.Reason == "" {
					row.Reason = "Stop reason unknown"
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// rosterCache keeps the last valid export across transient read/parse errors.
// A failed refresh is exposed separately; it never means every seat vanished.
type rosterCache struct {
	sync.Mutex
	path, cachePath        string
	latest                 *enrollmentRoster
	loaded, problem, dirty bool
	historyLost            bool
}
type storedEnrollmentRoster struct {
	Schema            int
	Source            string
	Names             []string
	Prior             []string `json:",omitempty"`
	HistoryIncomplete bool     `json:",omitempty"`
	ExportedAt        time.Time
}

func readCachedEnrollmentRoster(path, source string) *enrollmentRoster {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	info, statErr := f.Stat()
	data, readErr := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	closeErr := f.Close()
	if errors.Join(statErr, readErr, closeErr) != nil || !info.Mode().IsRegular() || len(data) > 4<<20 {
		return nil
	}
	var stored storedEnrollmentRoster
	if strict(data, &stored) != nil || stored.Schema != 1 || stored.Source != source || len(stored.Names) == 0 || len(stored.Names) > rosterHistoryLimit || stored.ExportedAt.IsZero() {
		return nil
	}
	for i, name := range stored.Names {
		if !validID(name) || (i > 0 && stored.Names[i-1] >= name) {
			return nil
		}
	}
	seen := make(map[string]bool, len(stored.Names))
	for _, name := range stored.Names {
		seen[name] = true
	}
	if len(stored.Names)+len(stored.Prior) > rosterHistoryLimit {
		return nil
	}
	for i, name := range stored.Prior {
		if !validID(name) || seen[name] || (i > 0 && stored.Prior[i-1] >= name) {
			return nil
		}
	}
	return &enrollmentRoster{Names: stored.Names, Prior: stored.Prior, HistoryIncomplete: stored.HistoryIncomplete, ExportedAt: stored.ExportedAt}
}
func (c *rosterCache) snapshot() (*enrollmentRoster, bool) {
	c.Lock()
	defer c.Unlock()
	if c.path == "" {
		return nil, false
	}
	if !c.loaded {
		c.latest = readCachedEnrollmentRoster(c.cachePath, c.path)
		if c.latest == nil && c.cachePath != "" {
			if _, err := os.Lstat(c.cachePath); err == nil || !errors.Is(err, os.ErrNotExist) {
				c.historyLost = true
			}
		}
		c.loaded = true
	}
	current, err := readEnrollmentRoster(c.path)
	c.problem = err != nil
	if err == nil {
		current.HistoryIncomplete = c.historyLost
		if c.latest != nil && c.latest.HistoryIncomplete {
			current.HistoryIncomplete = true
		}
	}
	if err == nil && c.latest != nil {
		all := make(map[string]bool, len(c.latest.Names)+len(c.latest.Prior))
		for _, name := range c.latest.Names {
			all[name] = true
		}
		for _, name := range c.latest.Prior {
			all[name] = true
		}
		for _, name := range current.Names {
			delete(all, name)
		}
		for name := range all {
			current.Prior = append(current.Prior, name)
		}
		sort.Strings(current.Prior)
		if len(current.Names)+len(current.Prior) > rosterHistoryLimit {
			err = errors.New("enrollment history exceeds supported size")
			c.problem = true
		}
	}
	if err == nil {
		changed := c.latest == nil || !slices.Equal(c.latest.Names, current.Names) || !slices.Equal(c.latest.Prior, current.Prior) || c.latest.HistoryIncomplete != current.HistoryIncomplete || !c.latest.ExportedAt.Equal(current.ExportedAt)
		if (changed || c.dirty) && c.cachePath != "" {
			c.dirty = true
			if err := atomicJSON(c.cachePath, storedEnrollmentRoster{Schema: 1, Source: c.path, Names: current.Names, Prior: current.Prior, HistoryIncomplete: current.HistoryIncomplete, ExportedAt: current.ExportedAt}); err != nil {
				c.problem = true
			} else {
				c.dirty = false
			}
		}
		c.latest = current
	} else if c.dirty && c.latest != nil && c.cachePath != "" {
		if err := atomicJSON(c.cachePath, storedEnrollmentRoster{Schema: 1, Source: c.path, Names: c.latest.Names, Prior: c.latest.Prior, HistoryIncomplete: c.latest.HistoryIncomplete, ExportedAt: c.latest.ExportedAt}); err == nil {
			c.dirty = false
		}
	}
	if c.latest == nil {
		return nil, c.problem
	}
	copy := *c.latest
	copy.Names = append([]string(nil), c.latest.Names...)
	copy.Prior = append([]string(nil), c.latest.Prior...)
	return &copy, c.problem
}

// addUnobservedEnrollments leaves all actual observations intact and adds an
// explicitly unknown row for each enrolled name that has no observation.
func addUnobservedEnrollments(rows []Seat, roster *enrollmentRoster, history map[string]rosterLastSeen) []Seat {
	if roster == nil {
		return rows
	}
	present := make(map[string]bool, len(rows)*2)
	for _, row := range rows {
		present[row.ID] = true
		if row.Name != "" {
			present[row.Name] = true
		}
	}
	for _, name := range roster.Names {
		if !present[name] {
			row := Seat{ID: name, CLI: "unknown", Host: "unknown", State: "unknown", Rule: "roster.unobserved"}
			if last, ok := history[name]; ok {
				row.At = last.At
				if last.Ambiguous {
					row.Rule = "roster.ambiguous"
				} else {
					row.Host, row.CLI, row.Rule = last.Host, last.Harness, "roster.not-current"
				}
				if row.Host == "" {
					row.Host = "unknown"
				}
				if row.CLI == "" {
					row.CLI = "unknown"
				}
			}
			rows = append(rows, row)
		}
	}

	for _, name := range roster.Prior {
		if present[name] {
			continue
		}
		row := Seat{ID: name, CLI: "unknown", Host: "unknown", State: "unknown", Rule: "roster.prior-export"}
		if last, ok := history[name]; ok {
			row.At = last.At
			if !last.Ambiguous {
				if last.Host != "" {
					row.Host = last.Host
				}
				if last.Harness != "" {
					row.CLI = last.Harness
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

const rosterHistoryLimit = 10000

type rosterLastSeen struct {
	SourceID  string
	Host      string
	Harness   string
	At        int64
	Ambiguous bool
}

// rememberRosterSeat retains only last-seen metadata, not screen contents or
// mail. Distinct source identities sharing a name stay ambiguous rather than
// assigning one seat another seat's host or harness.
func rememberRosterSeat(history map[string]rosterLastSeen, s Seat) bool {
	switch s.State {
	case "retired", "offline", "gone", "no-runner", "unknown", "collector-stale", "collector-revoked":
		return false
	}
	if !validID(s.ID) || s.At <= 0 || s.Host == "" || s.Host == "unknown" || s.CLI == "" || s.CLI == "none" || s.CLI == "unknown" {
		return false
	}
	if s.At > now()+180 {
		return true
	}
	keys := []string{s.ID}
	if s.Name != "" && s.Name != s.ID && validID(s.Name) {
		keys = append(keys, s.Name)
	}
	incomplete := false
	for _, name := range keys {
		prior, exists := history[name]
		if !exists && len(history) >= rosterHistoryLimit {
			incomplete = true
			continue
		}
		if exists && prior.SourceID != s.ID {
			history[name] = rosterLastSeen{At: max(prior.At, s.At), Ambiguous: true}
			continue
		}
		if prior.Ambiguous {
			prior.At = max(prior.At, s.At)
			history[name] = prior
			continue
		}
		if !exists || s.At >= prior.At {
			history[name] = rosterLastSeen{SourceID: s.ID, Host: s.Host, Harness: s.CLI, At: s.At}
		}
	}
	return incomplete
}
