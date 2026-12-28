package usage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

// AgyConversationsDir returns the directory where the Antigravity CLI keeps
// one SQLite database per conversation, under home. It mirrors
// internal/harness's Antigravity paths.
func AgyConversationsDir(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
}

// errNoAgyConversations reports that the conversations directory holds no
// database modified inside the window; callers show no plan for it.
var errNoAgyConversations = errors.New("agy: no conversations modified in the window")

// ReadAgyDBs reads the Antigravity conversation databases under dir modified
// within the last days and sums the token counts their generation
// records carry. The databases have no cost/token columns: the numbers live
// in protobuf blobs (see harness.ParseAgyGeneration), which Google does not
// document. The total is approximate: a conversation touched inside the window
// contributes all of its generations. The databases are opened read-only. No plan is returned when no conversation was modified in the
// window. The context pair in these records measures conversation context
// against the compaction ceiling, not plan quota, so it is not reported as a
// usage percentage.
func ReadAgyDBs(dir string, now time.Time, days int) (*PlanUsage, error) {
	if days <= 0 {
		days = 7
	}
	if dir == "" {
		return nil, errors.New("agy conversations dir is empty")
	}
	cacheKey := fmt.Sprintf("%s|%d", dir, days)
	usageCacheMu.Lock()
	if entry, ok := agyCache[cacheKey]; ok && now.Before(entry.expires) {
		plan := clonePlan(entry.plan)
		usageCacheMu.Unlock()
		return plan, nil
	}
	usageCacheMu.Unlock()

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	var tok Tokens
	var lastSeen time.Time
	scanned := 0
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".db" {
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().Before(cutoff) {
			continue
		}
		scanned++
		if fi.ModTime().After(lastSeen) {
			lastSeen = fi.ModTime()
		}
		// A locked or corrupt conversation is skipped, not fatal: the
		// others still describe the window.
		dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(2000)",
			filepath.ToSlash(filepath.Join(dir, e.Name())))
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			continue
		}
		readAgyTokens(db, &tok)
		db.Close()
	}
	if scanned == 0 {
		cacheNil(agyCache, cacheKey, now)
		return nil, errNoAgyConversations
	}
	tok.Total = tok.Input + tok.Output + tok.Reasoning + tok.CacheRead + tok.CacheWrite
	seen := now.UTC()
	if !lastSeen.IsZero() {
		seen = lastSeen.UTC()
	}
	plan := &PlanUsage{
		Source:     "agy-db",
		LastSeenAt: &seen,
		WindowDays: days,
		Tokens:     &tok,
	}
	usageCacheMu.Lock()
	agyCache[cacheKey] = cachedPlan{plan: clonePlan(plan), expires: now.Add(cacheTTL)}
	usageCacheMu.Unlock()
	return plan, nil
}

// readAgyTokens adds up one conversation's calls. It reads the start of each
// record, off the multi-megabyte replay payloads, and the whole of the few
// (about one in forty) that keep their usage further in.
func readAgyTokens(db *sql.DB, tok *Tokens) {
	add := func(blob []byte) bool {
		g, ok := harness.ParseAgyGeneration(blob)
		if !ok {
			return false
		}
		tok.Input += g.Input
		tok.CacheRead += g.CacheRead
		tok.CacheWrite += g.CacheWrite
		tok.Output += g.Text
		tok.Reasoning += g.Reasoning
		return true
	}
	rows, err := db.Query(`SELECT idx, substr(data, 1, 8192), length(data) > 8192 FROM gen_metadata ORDER BY idx`)
	if err != nil {
		return
	}
	var deeper []int64
	for rows.Next() {
		var idx int64
		var head []byte
		var more bool
		if err := rows.Scan(&idx, &head, &more); err != nil {
			break
		}
		if !add(head) && more {
			deeper = append(deeper, idx)
		}
	}
	rows.Close()
	for _, idx := range deeper {
		var blob []byte
		if db.QueryRow(`SELECT data FROM gen_metadata WHERE idx = ?`, idx).Scan(&blob) == nil {
			add(blob)
		}
	}
}

// MergeAgyPlans overlays Antigravity's quota and screen-limit readings while
// keeping a detected 100% window with a known future reset in force in its
// own quota group. Expired windows are still dropped.
func MergeAgyPlans(reading, screen *PlanUsage, now time.Time) *PlanUsage {
	raw := reading
	if reading != nil && len(reading.AgyGroups) > 0 {
		raw = reading.AgyGroups[""]
	}
	out := mergeAgyWindows(raw, mergeAgyWindows(screen, screen.agyGroup(""), now), now)
	for _, group := range agyGroups {
		if plan := mergeAgyWindows(reading.agyGroup(group), screen.agyGroup(group), now); plan != nil {
			if out == nil {
				out = &PlanUsage{Source: plan.Source}
			}
			out.setAgyGroup(group, plan)
		}
	}
	return out
}

func mergeAgyWindows(base, overlay *PlanUsage, now time.Time) *PlanUsage {
	out := MergePlans(base, overlay, now)
	if out == nil {
		return nil
	}
	for _, kind := range windowKinds {
		if out.window(kind).blocked(now) {
			continue
		}
		for _, src := range []*PlanUsage{base, overlay} {
			w := src.window(kind)
			if !w.blocked(now) || w.ResetsAt == nil || !w.ResetsAt.After(now) {
				continue
			}
			out.initWindows()
			out.setWindow(kind, w)
			if out.Source == "" || out.Source == "agy-usage" || out.Source == "agy-screen" {
				out.Source = w.Source
			}
			if w.AsOf != nil && (out.LastSeenAt == nil || w.AsOf.After(*out.LastSeenAt)) {
				out.LastSeenAt = copyTimePtr(w.AsOf)
			}
			break
		}
	}
	return out
}

// HoldAgyLimits records the exhausted windows of reading, with their known
// resets, in the screen cache, so a later reading that flickers, omits or
// disables a window (or no reading, after a restart) can't lift them early.
// Only ClearAgyScreenLimits does. It returns the cache, created if needed, and
// reports whether it changed.
func HoldAgyLimits(screen, reading *PlanUsage, now time.Time) (*PlanUsage, bool) {
	changed := false
	for _, kind := range []string{"session", "weekly"} {
		w := reading.window(kind)
		if !w.blocked(now) || w.ResetsAt == nil {
			continue
		}
		if screen == nil {
			screen = &PlanUsage{Source: "agy-screen"}
		}
		if cur := screen.window(kind); cur.blocked(now) && cur.ResetsAt != nil && !w.ResetsAt.After(*cur.ResetsAt) {
			continue
		}
		screen.initWindows()
		screen.setWindow(kind, w)
		changed = true
	}
	return screen, changed
}

// ClearAgyScreenLimits drops the screen-detected or held weekly, 5-hour and
// unlabeled limits when reading, taken after all of them were seen, shows quota left
// everywhere: the account's usage was reset early. Their banners are marked
// cleared so a screen still showing one can't arm it again. It reports whether
// screen changed.
func ClearAgyScreenLimits(screen, reading *PlanUsage, now time.Time) bool {
	if screen == nil || reading == nil || reading.agyAllClearAt.IsZero() {
		return false
	}
	screen.initWindows()
	kinds := []string{"session", "weekly", "quota"}
	blocked := false
	for _, kind := range kinds {
		w := screen.window(kind)
		if !w.blocked(now) {
			continue
		}
		// The reading's own time decides: a failed run returns an old one.
		if w.AsOf == nil || !reading.agyAllClearAt.After(*w.AsOf) {
			return false
		}
		blocked = true
	}
	if !blocked {
		return false
	}
	for _, kind := range kinds {
		screen.setWindow(kind, Window{})
	}
	for key, val := range screen.ReachedSeen {
		if strings.HasPrefix(key, "monthly\x00") {
			continue
		}
		if t, screens, ok := parseAgySeen(val); ok {
			screen.ReachedSeen[key] = encodeAgyRecord(agySeenRecord{Screens: screens, Cleared: true}, t)
		}
	}
	return true
}

// AgyLimit is one quota-limit banner parsed from an Antigravity worker
// screen: "Individual quota reached. ... Resets in 43m45s." An unlabeled
// banner does not identify which window was exhausted, so its Kind is "quota";
// it is only labeled "weekly", "session", or "monthly" when the banner says so.
type AgyLimit struct {
	Kind      string // "quota", "weekly", "session", or "monthly"
	Percent   float64
	ResetIn   time.Duration
	ResetText string
	// ErrorID is the "Error ID" printed under the banner, which names this one
	// occurrence of the limit. Empty when the screen shows none.
	ErrorID string
	// screenHash identifies the observed screen text, so an unchanged stale
	// banner without an ErrorID isn't re-armed as a new limit after its reset.
	screenHash string
}

var (
	agyAnsiSeq   = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)
	agyReachedRe = regexp.MustCompile(`(?is)(?:individual\s+quota\s+reached|usage\s+limit\s+reached|weekly\s+limit\s+(?:reached|hit))[\s\S]{0,240}?\bresets?\s+in\s+((?:\d+\s*[a-z]+\s*)+)`)
	// agyErrorIDRe matches the "Error ID: <uuid>-<n>" line directly under a
	// banner. A narrow terminal wraps the ID anywhere, so whitespace is allowed
	// inside it; the counter only continues onto a line holding nothing else.
	agyErrorIDRe = regexp.MustCompile(`(?i)^[\s.│|]*Error\s*ID\s*:\s*` +
		`((?:[0-9a-f]\s*){8}-\s*(?:(?:[0-9a-f]\s*){4}-\s*){3}(?:[0-9a-f]\s*){11}[0-9a-f]` +
		`(?:\s*-\s*\d+(?:\r?\n[ \t]*\d+[ \t\r]*(?:\n|$))?)?)`)
	agyCountdownRe = regexp.MustCompile(`(?i)(\d+)\s*(d|h|m|s)`)
)

func parseAgyCountdown(text string) time.Duration {
	var d time.Duration
	for _, m := range agyCountdownRe.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1])
		switch strings.ToLower(m[2]) {
		case "d":
			d += time.Duration(n) * 24 * time.Hour
		case "h":
			d += time.Duration(n) * time.Hour
		case "m":
			d += time.Duration(n) * time.Minute
		case "s":
			d += time.Duration(n) * time.Second
		}
	}
	return d
}

// ParseAgyScreen finds Antigravity's quota-limit banner in a worker's screen
// text and returns a 100% reading with the printed countdown. A relative
// countdown is resolved by MergeAgyScreenTracked against the observation time.
func ParseAgyScreen(text string) []AgyLimit {
	cleaned := agyAnsiSeq.ReplaceAllString(text, "")
	sum := sha256.Sum256([]byte(cleaned))
	screenHash := hex.EncodeToString(sum[:])
	matches := agyReachedRe.FindAllStringSubmatchIndex(cleaned, -1)
	out := make([]AgyLimit, 0, len(matches))
	for _, m := range matches {
		kind := "quota"
		lower := strings.ToLower(cleaned[m[0]:m[1]])
		switch {
		case strings.Contains(lower, "5-hour") || strings.Contains(lower, "5 hour") || strings.Contains(lower, "session"):
			kind = "session"
		case strings.Contains(lower, "weekly"):
			kind = "weekly"
		case strings.Contains(lower, "monthly"):
			kind = "monthly"
		}
		reset := strings.Join(strings.Fields(cleaned[m[2]:m[3]]), " ")
		errorID := ""
		if id := agyErrorIDRe.FindStringSubmatch(cleaned[m[1]:]); id != nil {
			errorID = strings.ToLower(strings.Join(strings.Fields(id[1]), ""))
		}
		out = append(out, AgyLimit{
			Kind:       kind,
			Percent:    100,
			ResetIn:    parseAgyCountdown(reset),
			ResetText:  reset,
			ErrorID:    errorID,
			screenHash: screenHash,
		})
	}
	return out
}

// ParseAgyTrailingLimit parses the last Antigravity quota-limit banner in text
// and returns the parsed limit plus any text remaining after the banner (and
// any immediately following Error ID line). Callers use the trailing text to
// distinguish a turn that actually ended on a banner from prose quoting one.
func ParseAgyTrailingLimit(text string) (AgyLimit, string, bool) {
	cleaned := agyAnsiSeq.ReplaceAllString(text, "")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	matches := agyReachedRe.FindAllStringSubmatchIndex(cleaned, -1)
	if len(matches) == 0 {
		return AgyLimit{}, "", false
	}
	m := matches[len(matches)-1]
	kind := "quota"
	lower := strings.ToLower(cleaned[m[0]:m[1]])
	switch {
	case strings.Contains(lower, "5-hour") || strings.Contains(lower, "5 hour") || strings.Contains(lower, "session"):
		kind = "session"
	case strings.Contains(lower, "weekly"):
		kind = "weekly"
	case strings.Contains(lower, "monthly"):
		kind = "monthly"
	}
	reset := strings.Join(strings.Fields(cleaned[m[2]:m[3]]), " ")
	tail := cleaned[m[1]:]
	errorID := ""
	if id := agyErrorIDRe.FindStringSubmatchIndex(tail); id != nil {
		errorID = strings.ToLower(strings.Join(strings.Fields(tail[id[2]:id[3]]), ""))
		tail = tail[id[1]:]
	} else {
		tail = strings.TrimLeft(tail, ".! \t\n")
	}
	sum := sha256.Sum256([]byte(cleaned))
	return AgyLimit{
		Kind:       kind,
		Percent:    100,
		ResetIn:    parseAgyCountdown(reset),
		ResetText:  reset,
		ErrorID:    errorID,
		screenHash: hex.EncodeToString(sum[:]),
	}, tail, true
}

// MergeAgyScreen overlays Antigravity screen limit banners onto base.
func MergeAgyScreen(base *PlanUsage, limits []AgyLimit, now time.Time) *PlanUsage {
	merged, _ := MergeAgyScreenTracked(base, limits, now)
	return merged
}

// agySeenKey identifies one Antigravity banner signature: its window and its
// printed countdown text. The "\x00" separator keeps these entries distinct
// from OpenCode's window-keyed reset-text entries in ReachedSeen.
func agySeenKey(kind, resetText string) string {
	return kind + "\x00" + resetText
}

// agyIDMarker starts the signature of a banner known by its Error ID.
const agyIDMarker = "\x00id:"

// agySeenRecord is the cache-only ReachedSeen value for an Antigravity banner
// signature: the absolute reset first computed for it plus every screen
// identity observed showing that banner. Screens are retained after the reset
// as tombstones, so the same unchanged screen still present after the reset
// isn't accepted as a new limit.
type agySeenRecord struct {
	ResetAt string   `json:"reset_at"`
	Screens []string `json:"screens,omitempty"`
	// Cleared marks a banner that a later usage reading disproved. It arms
	// nothing before ResetAt, whatever screen shows it.
	Cleared bool `json:"cleared,omitempty"`
}

func encodeAgySeen(reset time.Time, screens []string) string {
	return encodeAgyRecord(agySeenRecord{Screens: screens}, reset)
}

func encodeAgyRecord(rec agySeenRecord, reset time.Time) string {
	rec.ResetAt = reset.UTC().Format(time.RFC3339Nano)
	raw, _ := json.Marshal(rec)
	return string(raw)
}

func agySeenCleared(raw string) bool {
	var rec agySeenRecord
	return json.Unmarshal([]byte(raw), &rec) == nil && rec.Cleared
}

func parseAgySeen(raw string) (time.Time, []string, bool) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		// Legacy reset-only entry; it predates screen identities.
		return t.UTC(), nil, true
	}
	var rec agySeenRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return time.Time{}, nil, false
	}
	t, err := time.Parse(time.RFC3339Nano, rec.ResetAt)
	if err != nil {
		return time.Time{}, nil, false
	}
	return t.UTC(), rec.Screens, true
}

func agyScreenID(lim AgyLimit) string {
	if lim.screenHash != "" {
		return lim.screenHash
	}
	return "text:" + lim.ResetText
}

func agyHasScreen(screens []string, id string) bool {
	return slices.Contains(screens, id)
}

func addAgyScreen(screens []string, id string) ([]string, bool) {
	if agyHasScreen(screens, id) {
		return screens, false
	}
	out := make([]string, len(screens)+1)
	copy(out, screens)
	out[len(screens)] = id
	return out, true
}

// pruneAgySeen drops malformed or legacy entries and expired reset-only
// entries that lack screen identities. Expired records with screens or an
// Error ID are kept as tombstones so the same stale banner cannot re-arm the
// limit.
func pruneAgySeen(seen map[string]string, now time.Time) bool {
	changed := false
	for key, val := range seen {
		if !strings.Contains(key, "\x00") {
			delete(seen, key)
			changed = true
			continue
		}
		t, screens, ok := parseAgySeen(val)
		if !ok || (len(screens) == 0 && !t.After(now) && !strings.Contains(key, agyIDMarker)) {
			delete(seen, key)
			changed = true
		}
	}
	return changed
}

// agyEarliestReset returns the earliest known future reset for kind across
// its active screen window and banner signatures.
func agyEarliestReset(out *PlanUsage, kind string, now time.Time) *time.Time {
	var earliest *time.Time
	if w := out.window(kind); w.blocked(now) && w.ResetsAt != nil && w.ResetsAt.After(now) {
		earliest = copyTimePtr(w.ResetsAt)
	}
	prefix := kind + "\x00"
	for key, val := range out.ReachedSeen {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		t, _, ok := parseAgySeen(val)
		if !ok || !t.After(now) || agySeenCleared(val) {
			continue
		}
		if earliest == nil || t.Before(*earliest) {
			t = t.UTC()
			earliest = &t
		}
	}
	return earliest
}

func agyScreenWindowMatches(cur Window, percent float64, resetText string, resets *time.Time, now time.Time) bool {
	if !cur.blocked(now) || cur.Source != "agy-screen" || cur.Percent == nil || *cur.Percent != percent {
		return false
	}
	if cur.ResetText != resetText {
		return false
	}
	if cur.ResetsAt == nil || resets == nil {
		return cur.ResetsAt == nil && resets == nil
	}
	return cur.ResetsAt.Equal(*resets)
}

// agyTrackScreen records the current screen identity on a seen signature and
// decides whether that banner is active, the same stale screen after its
// reset, or a new occurrence.
func agyTrackScreen(out *PlanUsage, sig, screenID string, now time.Time) (resets *time.Time, stale bool, changed bool) {
	raw, exists := out.ReachedSeen[sig]
	if !exists {
		return nil, false, false
	}
	seenAt, screens, ok := parseAgySeen(raw)
	if !ok {
		return nil, false, false
	}
	if seenAt.After(now) && agySeenCleared(raw) {
		// Remember the screen so it stays stale past the reset too.
		next, added := addAgyScreen(screens, screenID)
		if added {
			out.ReachedSeen[sig] = encodeAgyRecord(agySeenRecord{Screens: next, Cleared: true}, seenAt)
		}
		return nil, true, added
	}
	if seenAt.After(now) {
		// Active signature: keep its first-seen reset. Remember every screen
		// identity that displayed it so none can re-arm after the reset.
		if next, added := addAgyScreen(screens, screenID); added {
			out.ReachedSeen[sig] = encodeAgySeen(seenAt, next)
			return copyTimePtr(&seenAt), false, true
		}
		return copyTimePtr(&seenAt), false, false
	}
	if agyHasScreen(screens, screenID) {
		// Same stale screen is still present after its recorded reset.
		return nil, true, false
	}
	return nil, false, false
}

// agyRememberScreen records that screenID showed the banner sig, which resets
// at reset, and reports whether the record changed.
func agyRememberScreen(out *PlanUsage, sig, screenID string, reset, now time.Time) bool {
	seenAt, screens, ok := parseAgySeen(out.ReachedSeen[sig])
	if !ok || !seenAt.After(now) {
		// New, or an expired signature re-armed by a new screen occurrence.
		out.ReachedSeen[sig] = encodeAgySeen(reset, []string{screenID})
		return true
	}
	next, added := addAgyScreen(screens, screenID)
	if added {
		out.ReachedSeen[sig] = encodeAgySeen(seenAt, next)
	}
	return added
}

// agyTrackBanner returns the reset of a banner known by its Error ID, or stale
// when that reset has passed. The reset is fixed at the first sighting, so new
// text on the same screen can't restart the countdown.
//
// A first sighting inherits the record kept under the countdown text, when one
// exists: the banner was seen before its ID was read (by an older server, or
// half drawn). That record's signature is returned so the caller can drop it,
// leaving a later banner with the same countdown free to arm.
func agyTrackBanner(out *PlanUsage, lim AgyLimit, now time.Time) (resets *time.Time, stale, changed bool, inherited string) {
	sig := lim.Kind + agyIDMarker + lim.ErrorID
	if t, _, ok := parseAgySeen(out.ReachedSeen[sig]); ok {
		if !t.After(now) || agySeenCleared(out.ReachedSeen[sig]) {
			return nil, true, false, ""
		}
		return &t, false, false, ""
	}
	var t time.Time
	text := agySeenKey(lim.Kind, lim.ResetText)
	if at, _, ok := parseAgySeen(out.ReachedSeen[text]); ok {
		t, inherited = at, text
	} else if lim.Kind == "quota" {
		// Legacy caches stored unlabeled banners under "weekly".
		legacyText := agySeenKey("weekly", lim.ResetText)
		if at, _, ok := parseAgySeen(out.ReachedSeen[legacyText]); ok {
			t, inherited = at, legacyText
		}
	}
	if inherited != "" && agySeenCleared(out.ReachedSeen[inherited]) {
		out.ReachedSeen[sig] = encodeAgyRecord(agySeenRecord{Cleared: true}, t)
		return nil, true, true, inherited
	}
	if t.IsZero() {
		t = now.Add(lim.ResetIn).UTC()
		if earliest := agyEarliestReset(out, lim.Kind, now); earliest != nil && earliest.Before(t) {
			t = *earliest
		}
		// The account has one reset per window. A banner first seen late
		// reads too long, so bring those down, or they would block again
		// after the real reset.
		for key, val := range out.ReachedSeen {
			if at, _, ok := parseAgySeen(val); ok && strings.HasPrefix(key, lim.Kind+agyIDMarker) && at.After(t) && !agySeenCleared(val) {
				out.ReachedSeen[key] = encodeAgySeen(t, nil)
			}
		}
	}
	out.ReachedSeen[sig] = encodeAgySeen(t, nil)
	if !t.After(now) {
		return nil, true, true, inherited
	}
	return &t, false, true, inherited
}

// MergeAgyScreenTracked overlays Antigravity screen limit banners and reports
// whether the persisted plan changed. A banner with an Error ID is remembered
// under that ID (see agyTrackBanner). Without one, each banner signature is
// remembered in ReachedSeen with the absolute reset first computed for it and the set of
// screens that displayed it. An active signature is not re-applied (even when
// several stale screen texts alternate), and after its reset the same
// unchanged stale screen remains suppressed; only a banner seen on a new
// screen occurrence is re-armed. New signatures while a limit is active
// inherit the earliest known reset rather than pushing it later.
func MergeAgyScreenTracked(base *PlanUsage, limits []AgyLimit, now time.Time) (*PlanUsage, bool) {
	if base == nil && len(limits) == 0 {
		return nil, false
	}
	out := clonePlan(base)
	if out == nil {
		out = &PlanUsage{Source: "agy-screen"}
	}
	if out.Source == "" {
		out.Source = "agy-screen"
	}
	if out.ReachedSeen == nil {
		out.ReachedSeen = map[string]string{}
	}
	changed := pruneAgySeen(out.ReachedSeen, now)
	var inherited []string
	for _, lim := range limits {
		if lim.Kind == "" {
			lim.Kind = "quota"
		}
		if lim.Percent == 0 {
			lim.Percent = 100
		}
		sig := agySeenKey(lim.Kind, lim.ResetText)
		screenID := agyScreenID(lim)
		byID := lim.ErrorID != "" && lim.ResetIn > 0
		var resets *time.Time
		var stale, seenChanged, fresh bool
		if byID {
			var from string
			resets, stale, seenChanged, from = agyTrackBanner(out, lim, now)
			if from != "" {
				inherited = append(inherited, from)
			}
			// A first sighting applies even while the window is blocked: its
			// reset is never later than the one in force.
			fresh = seenChanged
		} else {
			resets, stale, seenChanged = agyTrackScreen(out, sig, screenID, now)
		}
		changed = changed || seenChanged
		if stale || (!fresh && resets != nil && out.window(lim.Kind).blocked(now)) {
			continue
		}
		if !byID && resets == nil && lim.ResetIn > 0 {
			t := now.Add(lim.ResetIn).UTC()
			resets = &t
		}
		// Do not let an unseen stale text push an active limit's reset
		// later: inherit the earliest known future reset for this window.
		if earliest := agyEarliestReset(out, lim.Kind, now); !byID && earliest != nil && (resets == nil || earliest.Before(*resets)) {
			resets = copyTimePtr(earliest)
		}
		if !byID && resets != nil && agyRememberScreen(out, sig, screenID, *resets, now) {
			changed = true
		}
		p := lim.Percent
		at := now.UTC()
		if agyScreenWindowMatches(out.window(lim.Kind), p, lim.ResetText, resets, now) {
			continue
		}
		out.setWindow(lim.Kind, Window{
			Percent:   &p,
			AsOf:      &at,
			ResetsAt:  resets,
			ResetText: lim.ResetText,
			Source:    "agy-screen",
		})
		changed = true
		if out.LastSeenAt == nil || at.After(*out.LastSeenAt) {
			out.LastSeenAt = &at
		}
	}
	// Only now: several banners may have inherited the same record.
	for _, key := range inherited {
		delete(out.ReachedSeen, key)
	}
	return out, changed
}

// agyUsageJSON is the subset of `agy usage --json` kanban reads: the quota
// groups and their remaining-fraction buckets.
type agyUsageJSON struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string   `json:"id"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
					Disabled          bool     `json:"disabled"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// ParseAgyUsage parses `agy usage --json` into plan windows. Each enabled
// bucket's remaining_fraction is converted to a used percentage; when quota
// groups overlap, the fullest window across groups is reported (the binding
// quota). Disabled buckets are skipped because Antigravity reports the
// 5-hour bucket disabled while a weekly limit is in force. It returns nil
// unless the payload is a successful response; a successful response with
// no enabled buckets also returns nil. Use parseAgyUsage to distinguish an
// unparseable or failed response from a valid empty one.
func ParseAgyUsage(data []byte, now time.Time) *PlanUsage {
	plan, _ := parseAgyUsage(data, now)
	return plan
}

// parseAgyUsage returns ok=false when data is not a successful `agy usage
// --json` response (malformed JSON, a non-SUCCESS status, or a missing groups
// shape), and ok=true with a nil plan when the response is valid but has no
// enabled quota buckets.
func parseAgyUsage(data []byte, now time.Time) (*PlanUsage, bool) {
	var out agyUsageJSON
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, false
	}
	if !strings.EqualFold(strings.TrimSpace(out.Status), "SUCCESS") || out.Command.Data.Groups == nil {
		return nil, false
	}
	at := now.UTC()
	plan := &PlanUsage{Source: "agy-usage", LastSeenAt: &at, agyCLI: true}
	complete := map[AgyGroup]bool{}
	allClear := true
	for _, group := range out.Command.Data.Groups {
		groupID := agyGroupName(group.Name)
		// Bucket IDs are stable even when the CLI changes a display name.
		reported := map[AgyGroup]map[string]bool{}
		free := map[AgyGroup]map[string]bool{}
		blockedForClear := map[AgyGroup]bool{}
		for _, bucket := range group.Buckets {
			id := agyBucketGroup(bucket.ID)
			if id == "" {
				id = groupID
			}
			if reported[id] == nil {
				reported[id], free[id] = map[string]bool{}, map[string]bool{}
			}
			kind := agyWindowKind(bucket.Window)
			if kind == "" || bucket.Disabled || bucket.RemainingFraction == nil {
				if kind == "session" && bucket.Disabled {
					reported[id]["disabled-session"] = true
				}
				allClear = false
				blockedForClear[id] = true
				continue
			}
			reported[id][kind] = true
			used := math.Round(min(max((1-*bucket.RemainingFraction)*100, 0), 100)*100) / 100
			free[id][kind] = used <= 100-agyClearMinPercent
			allClear = allClear && free[id][kind]
			blockedForClear[id] = blockedForClear[id] || !free[id][kind]
			var reset *time.Time
			if t, err := time.Parse(time.RFC3339Nano, bucket.ResetTime); err == nil {
				reset = new(t.UTC())
			}
			scoped := plan.agyGroup(id)
			if scoped == nil {
				scoped = &PlanUsage{Source: "agy-usage", LastSeenAt: &at}
				plan.setAgyGroup(id, scoped)
			}
			w := Window{Percent: &used, ResetsAt: reset, AsOf: &at, Source: "agy-usage"}
			agyKeepFullest(plan, kind, w)
			agyKeepFullest(scoped, kind, w)
		}
		for id, windows := range reported {
			p := plan.agyGroup(id)
			weeklyBlocked := p.window("weekly").blocked(now) && p.window("weekly").ResetsAt != nil
			complete[id] = windows["weekly"] && (windows["session"] || (windows["disabled-session"] && weeklyBlocked))
			if !blockedForClear[id] && free[id]["weekly"] && free[id]["session"] {
				p.agyAllClearAt = at
			}
		}
	}
	if len(plan.AgyGroups) == 0 {
		return nil, true
	}
	if complete[AgyGemini] && complete[AgyClaudeGPT] && plan.agyGroup("") == nil {
		plan.agyCompleteAt = at
		if allClear {
			plan.agyAllClearAt = at
		}
	}
	return plan, true
}

// RunAgyUsage runs `<bin> usage --json` and parses the account quota with
// parseAgyUsage. The result (including nil from a valid response with no
// enabled buckets) is cached for agyUsageCacheTTL so header polling doesn't
// spawn the CLI on every request. A failed run or unparseable/non-SUCCESS
// output keeps the last successful reading so a transient network error
// doesn't erase a detected limit before its reset.
func RunAgyUsage(ctx context.Context, bin string, now time.Time) *PlanUsage {
	if bin == "" {
		return nil
	}
	cacheKey := "usage:" + bin
	usageCacheMu.Lock()
	prev, hadPrev := agyUsageCache[cacheKey]
	if hadPrev && now.Before(prev.expires) {
		plan := clonePlan(prev.plan)
		usageCacheMu.Unlock()
		return plan
	}
	usageCacheMu.Unlock()

	runCtx, cancel := context.WithTimeout(ctx, agyUsageTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(runCtx, bin, "usage", "--json")
	cmd.Stdout = &out
	plan := (*PlanUsage)(nil)
	if err := cmd.Run(); err == nil {
		if parsed, ok := parseAgyUsage(out.Bytes(), now); ok {
			plan = parsed
		} else if hadPrev {
			plan = clonePlan(prev.plan)
		}
	} else if ctx.Err() != nil {
		// Don't cache a cancelled run as a fresh sample.
		return clonePlan(prev.plan)
	} else if hadPrev {
		plan = clonePlan(prev.plan)
	}
	usageCacheMu.Lock()
	agyUsageCache[cacheKey] = cachedPlan{plan: clonePlan(plan), expires: now.Add(agyUsageCacheTTL)}
	usageCacheMu.Unlock()
	return plan
}

// agyClearMinPercent is the share of every bucket that must remain before a
// reading lifts a limit early: an exhausted bucket flickers between 0% and 1%.
const agyClearMinPercent = 5

const (
	agyUsageTimeout  = 15 * time.Second
	agyUsageCacheTTL = time.Minute
)
