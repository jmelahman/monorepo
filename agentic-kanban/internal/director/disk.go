package director

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// diskGBBytes is the GB unit used by [disk].warn_free_gb.
const diskGBBytes = int64(1) << 30

type diskMonitor struct {
	mu          sync.Mutex
	known       bool
	low         bool
	breakdown   diskBreakdown
	breakdownAt time.Time
}

// diskBreakdown is the last kanban-owned size breakdown computed by the
// background check-in loop. Status requests read it instead of walking
// worktrees, job logs and caches themselves.
type diskBreakdown struct {
	DoneWorktreesBytes int64
	JobLogsBytes       int64
	CachesBytes        int64
}

// DiskStatus is the free-space sample reported in a director check-in and in
// `kanban director status` when the filesystem is under its warning limit.
type DiskStatus struct {
	Path       string `json:"path,omitempty"`
	FreeBytes  int64  `json:"free_bytes"`
	TotalBytes int64  `json:"total_bytes"`
	LimitBytes int64  `json:"limit_bytes"`
	BelowLimit bool   `json:"below_limit"`
	// DoneWorktreesBytes, JobLogsBytes and CachesBytes are the largest things
	// kanban itself owns on the machine, for a report only. Nothing is deleted.
	// They come from the last breakdown computed at a disk crossing or check-in,
	// with BreakdownAt recording when that walk finished.
	DoneWorktreesBytes int64      `json:"done_worktrees_bytes"`
	JobLogsBytes       int64      `json:"job_logs_bytes"`
	CachesBytes        int64      `json:"caches_bytes"`
	BreakdownAt        *time.Time `json:"breakdown_at,omitempty"`
}

// Summary renders the status as one human-readable line.
func (s DiskStatus) Summary() string {
	return FormatDiskSummary(s.FreeBytes, s.TotalBytes, s.LimitBytes, s.DoneWorktreesBytes, s.JobLogsBytes, s.CachesBytes)
}

// NoticeLine is the line queued for a running director when free space first
// crosses below the limit.
func (s DiskStatus) NoticeLine() string {
	return "[kanban] disk space low: " + s.Summary()
}

// FormatDiskSummary formats free-space numbers and the largest kanban-owned
// categories. Exported so the CLI can print the same line from client types.
func FormatDiskSummary(free, total, limit, doneWorktrees, jobLogs, caches int64) string {
	return fmt.Sprintf("%s free of %s (warn below %s); kanban-owned: Done worktrees %s, job logs %s, caches %s",
		formatDiskBytes(free), formatDiskBytes(total), formatDiskBytes(limit),
		formatDiskBytes(doneWorktrees), formatDiskBytes(jobLogs), formatDiskBytes(caches))
}

func formatDiskBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// DefaultDiskFree reads available and total bytes on the filesystem holding
// path. DiskFree in Config overrides it in tests.
func defaultDiskFree(path string) (free, total int64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	if st.Bsize <= 0 {
		return 0, 0, errors.New("filesystem block size is zero")
	}
	return int64(st.Bavail) * st.Bsize, int64(st.Blocks) * st.Bsize, nil
}

// diskLimitBytes returns the smaller of warnGB and warnPercent of total, or 0
// when both bounds are disabled. Fractional GB is accepted for tests and
// unusual small filesystems.
func diskLimitBytes(total int64, warnGB, warnPercent float64) int64 {
	var limit int64
	add := func(b int64) {
		if b <= 0 {
			return
		}
		if limit == 0 || b < limit {
			limit = b
		}
	}
	if warnGB > 0 {
		add(int64(warnGB * float64(diskGBBytes)))
	}
	if warnPercent > 0 && total > 0 {
		add(int64(float64(total) * warnPercent / 100))
	}
	return limit
}

func (d *Director) diskWarnValues() (float64, float64) {
	if d.cfg.DiskWarnGB != nil || d.cfg.DiskWarnPercent != nil {
		gb, pct := kanbantoml.DefaultDiskWarnFreeGB, kanbantoml.DefaultDiskWarnFreePercent
		if d.cfg.DiskWarnGB != nil && *d.cfg.DiskWarnGB >= 0 {
			gb = *d.cfg.DiskWarnGB
		}
		if d.cfg.DiskWarnPercent != nil && *d.cfg.DiskWarnPercent >= 0 {
			pct = min(*d.cfg.DiskWarnPercent, 100)
		}
		return gb, pct
	}
	return kanbantoml.DefaultDiskWarnFreeGB, kanbantoml.DefaultDiskWarnFreePercent
}

// sampleDisk reads the data filesystem and classifies it against the limit.
// It reports ok=false when no reader is configured or the read fails, so a
// broken statfs never blocks check-ins.
func (d *Director) sampleDisk() (DiskStatus, bool) {
	if d == nil {
		return DiskStatus{}, false
	}
	path := d.cfg.DataDir
	if path == "" {
		path = d.cfg.StateDir
	}
	if path == "" {
		return DiskStatus{}, false
	}
	reader := d.cfg.DiskFree
	if reader == nil {
		// Only use the host reader when production wiring supplied a data
		// directory; unit tests without one stay deterministic.
		if d.cfg.DataDir == "" {
			return DiskStatus{}, false
		}
		reader = defaultDiskFree
	}
	free, total, err := reader(path)
	if err != nil || total <= 0 || free < 0 {
		return DiskStatus{}, false
	}
	gb, pct := d.diskWarnValues()
	limit := diskLimitBytes(total, gb, pct)
	st := DiskStatus{
		Path:       path,
		FreeBytes:  free,
		TotalBytes: total,
		LimitBytes: limit,
		BelowLimit: limit > 0 && free < limit,
	}
	return st, true
}

// diskStatus reports fresh free space with the last stored breakdown. It
// never walks directories: the check-in loop computes the breakdown in the
// background at each crossing and check-in.
func (d *Director) diskStatus() *DiskStatus {
	st, ok := d.sampleDisk()
	if !ok || !st.BelowLimit {
		return nil
	}
	d.disk.mu.Lock()
	b, at := d.disk.breakdown, d.disk.breakdownAt
	d.disk.mu.Unlock()
	st.DoneWorktreesBytes = b.DoneWorktreesBytes
	st.JobLogsBytes = b.JobLogsBytes
	st.CachesBytes = b.CachesBytes
	if !at.IsZero() {
		t := at
		st.BreakdownAt = &t
	}
	return &st
}

// computeDiskBreakdown walks the kanban-owned worktrees, job logs and caches.
// It is only called from the background check-in loop.
func (d *Director) computeDiskBreakdown(ctx context.Context) diskBreakdown {
	return diskBreakdown{
		DoneWorktreesBytes: d.doneWorktreeBytes(ctx),
		JobLogsBytes:       jobLogBytes(d.cfg.DataDir),
		CachesBytes:        d.cacheBytes(ctx),
	}
}

// storeDiskBreakdown computes and stores the breakdown with its timestamp,
// then copies it onto st for a notice.
func (d *Director) storeDiskBreakdown(ctx context.Context, st *DiskStatus, at time.Time) {
	b := d.computeDiskBreakdown(ctx)
	d.disk.mu.Lock()
	d.disk.breakdown = b
	d.disk.breakdownAt = at
	d.disk.mu.Unlock()
	st.DoneWorktreesBytes = b.DoneWorktreesBytes
	st.JobLogsBytes = b.JobLogsBytes
	st.CachesBytes = b.CachesBytes
	t := at
	st.BreakdownAt = &t
}

// checkDisk samples free space once per check-in tick. It emits one notice
// per downward crossing across all directors sharing this server, stays quiet
// while the disk remains low, and re-arms only after it recovers. The
// breakdown is walked only when the warning is first crossed here; while low,
// refreshDiskBreakdown updates it at real check-ins.
func (d *Director) checkDisk(ctx context.Context, targets []int64, now time.Time) {
	if len(targets) == 0 {
		return
	}
	st, ok := d.sampleDisk()
	if !ok {
		return
	}
	d.disk.mu.Lock()
	known, wasLow := d.disk.known, d.disk.low
	crossing := st.BelowLimit && (!known || !wasLow)
	d.disk.known = true
	d.disk.low = st.BelowLimit
	d.disk.mu.Unlock()
	if !crossing {
		return
	}
	d.storeDiskBreakdown(ctx, &st, now)
	line := st.NoticeLine()
	for _, target := range targets {
		d.notices.enqueueLine(ptyID(target), "disk-low", line)
	}
}

// refreshDiskBreakdown recomputes the stored breakdown while the warning is
// active, for a check-in that is actually due.
func (d *Director) refreshDiskBreakdown(ctx context.Context, now time.Time) {
	d.disk.mu.Lock()
	low := d.disk.known && d.disk.low
	d.disk.mu.Unlock()
	if !low {
		return
	}
	st, ok := d.sampleDisk()
	if !ok || !st.BelowLimit {
		return
	}
	d.storeDiskBreakdown(ctx, &st, now)
}

func (d *Director) doneWorktreeBytes(ctx context.Context) int64 {
	if d.cfg.Store == nil {
		return 0
	}
	boards, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		return 0
	}
	seen := map[string]bool{}
	var total int64
	for _, b := range boards {
		if ctx.Err() != nil {
			break
		}
		cols, err := d.cfg.Store.ListColumns(ctx, b.ID)
		if err != nil {
			continue
		}
		doneID := int64(0)
		for _, c := range cols {
			if strings.EqualFold(c.Name, "Done") {
				doneID = c.ID
				break
			}
		}
		if doneID == 0 {
			continue
		}
		tickets, err := d.cfg.Store.ListTickets(ctx, b.ID)
		if err != nil {
			continue
		}
		doneTickets := map[int64]bool{}
		for _, t := range tickets {
			if t.ColumnID == doneID {
				doneTickets[t.ID] = true
			}
		}
		if len(doneTickets) == 0 {
			continue
		}
		sessions, err := d.cfg.Store.ListSessionsByBoard(ctx, b.ID)
		if err != nil {
			continue
		}
		for _, s := range sessions {
			if !doneTickets[s.TicketID] || s.WorktreePath == "" || s.WorktreeCleanedAt != nil {
				continue
			}
			p := filepath.Clean(s.WorktreePath)
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
			if seen[p] {
				continue
			}
			seen[p] = true
			total += dirBytes(ctx, p)
		}
	}
	return total
}

func jobLogBytes(dataDir string) int64 {
	if dataDir == "" {
		return 0
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "jobs"))
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

func (d *Director) cacheBytes(ctx context.Context) int64 {
	var total int64
	if d.cfg.DataDir != "" {
		total += dirBytes(ctx, filepath.Join(d.cfg.DataDir, "sandbox-state"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		total += dirBytes(ctx, filepath.Join(home, ".cache", "kanban"))
	}
	return total
}

// dirBytes sums regular files below path without following symlinks.
func dirBytes(ctx context.Context, path string) int64 {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil //nolint:nilerr // best-effort size walk; skip unreadable entries
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}
