package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/attachstore"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/deploy"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/errreport"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/github"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/secrets"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/usagerecord"
	"github.com/jmelahman/kanban/internal/workrecord"
	"github.com/jmelahman/kanban/web"
)

// version and commit are populated at build time via -ldflags -X (see
// .goreleaser.yaml, hatch_build.py and internal/deploy). Falls back to
// runtime/debug VCS info for dev builds without ldflags.
var (
	version = ""
	commit  = ""
)

// BuildInfo describes the running binary.
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

// Build returns the build metadata for the running binary, falling back to
// runtime/debug VCS info when ldflags weren't set.
func Build() BuildInfo {
	if version != "" || commit != "" {
		v := version
		if v == "" {
			v = commit
			if len(v) > 8 {
				v = v[:8]
			}
		}
		return BuildInfo{Version: v, Commit: commit}
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		var rev string
		var modified bool
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				modified = s.Value == "true"
			}
		}
		if rev != "" {
			short := rev
			if len(short) > 7 {
				short = short[:7]
			}
			if modified {
				short += "-dirty"
			}
			return BuildInfo{Version: short, Commit: rev}
		}
	}
	return BuildInfo{Version: "dev"}
}

// restartExitCode is EX_TEMPFAIL (75), a non-zero exit code returned after a
// self-deploy or rollback swaps the binary so systemd's Restart=on-failure
// restarts the service with the new executable.
const restartExitCode = 75

// defaultAddr binds loopback by default: the API has no authentication, so a
// direct `kanban serve` must not expose a shell to the LAN by accident.
const defaultAddr = "127.0.0.1:7474"

// HTTP server timeouts, kept as vars so tests can shorten them. There is
// deliberately no WriteTimeout: SSE (/api/events) and hijacked WebSocket
// connections are long-lived. ReadTimeout bounds slow request bodies (gorilla
// clears the hijacked connection deadline for WebSockets); IdleTimeout
// reclaims quiet keep-alive connections.
var (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	idleTimeout       = 120 * time.Second
)

type restartError struct{}

func (restartError) Error() string { return "restarting server after deploy" }
func (restartError) ExitCode() int { return restartExitCode }

func Root() *cobra.Command {
	var addr string
	var dataDir string
	var worktreesDir string
	var configPath string
	var inMemory bool

	cmd := &cobra.Command{
		Use:   "kanban",
		Short: "Kanban board for managing AI agent sessions",
		Long: `Kanban board for managing AI agent sessions.

Each ticket on a board can run a coding agent in its own sandbox and git
worktree. "kanban serve" runs the server and web UI, and "kanban files" edits
a repo's .board/ directly. The other commands work with a running server from
your terminal, using the one at --server.

Environment variables, which an explicitly passed flag overrides:

- KANBAN_URL: --server
- KANBAN_API_URL: --server, if KANBAN_URL is unset (set inside sessions)
- KANBAN_BACKEND_URL: web --backend
- KANBAN_CONFIG: serve --config
- KANBAN_DATA_DIR: serve --data-dir
- KANBAN_WORKTREES_DIR: serve --worktrees-dir
- KANBAN_AGENTS_BIN: directory of pinned agent CLIs (claude, agy, opencode, codex)
- KANBAN_BOARD_COMMIT: 0 stops serve committing .board/ changes to git
- KANBAN_API_BASE: the URL sessions call the API at (default: loopback)
- KANBAN_ALLOWED_HOSTS: comma-separated extra Host names (besides loopback) for a reverse proxy`,
		Version: Build().Version,
	}

	serve := &cobra.Command{
		Use:   "serve",
		Short: "Start the kanban HTTP server",
		Long: `Start the kanban server, which hosts the web UI and HTTP API and runs agent
sessions in bubblewrap sandboxes. Open the --addr address in a browser to use
the UI. The database and worktrees live under --data-dir.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := applyConfigPath(configPath); err != nil {
				return err
			}
			return run(addr, dataDir, worktreesDir, inMemory)
		},
	}
	serve.Flags().StringVar(&addr, "addr", defaultAddr, "HTTP listen address")
	serve.Flags().StringVar(&dataDir, "data-dir", "", "Override data directory (default: $KANBAN_DATA_DIR or XDG)")
	serve.Flags().StringVar(&worktreesDir, "worktrees-dir", "", "Override default parent directory for new board worktrees (default: $KANBAN_WORKTREES_DIR or <data-dir>/worktrees)")
	serve.Flags().StringVar(&configPath, "config", "", "Override user-level kanban config path (default: $KANBAN_CONFIG or $XDG_CONFIG_HOME/kanban/config.toml)")
	serve.Flags().BoolVar(&inMemory, "in-memory", false, "Use an ephemeral in-memory SQLite database; all data is discarded on shutdown")

	cmd.AddCommand(serve)

	var holdSpec string
	ptyHold := &cobra.Command{
		Use:    "_pty-hold",
		Hidden: true,
		Short:  "Internal PTY holder process for persistent sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return ptyhold.Run(holdSpec)
		},
	}
	ptyHold.Flags().StringVar(&holdSpec, "spec", "", "path to JSON launch spec")
	cmd.AddCommand(ptyHold)

	cmd.AddCommand(newWebCmd())
	cmd.AddCommand(newManCmd())
	cmd.AddCommand(newSkillCmd())

	addClientCommands(cmd)
	cmd.AddCommand(evalCmd(), progressCmd())

	return cmd
}

// applyConfigPath publishes the requested user-config path via $KANBAN_CONFIG
// so kanbantoml.UserPath() (called from many sites) picks it up without
// threading the override through every caller. The flag wins over a
// pre-existing env var; an empty flag leaves the env alone.
func applyConfigPath(p string) error {
	if p == "" {
		return nil
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return fmt.Errorf("resolve --config path: %w", err)
	}
	return os.Setenv("KANBAN_CONFIG", abs)
}

// resolveSandboxStateDir picks where restricted-profile sandboxes keep state.
// Persistent servers use <data-dir>/sandbox-state; --in-memory uses an
// ephemeral temp directory removed by the returned cleanup during shutdown.
func resolveSandboxStateDir(dataDir string, inMemory bool) (string, func(), error) {
	if !inMemory {
		return filepath.Join(dataDir, "sandbox-state"), func() {}, nil
	}
	dir, err := os.MkdirTemp("", "kanban-sandbox-state-")
	if err != nil {
		return "", nil, fmt.Errorf("create ephemeral sandbox state dir: %w", err)
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// recordWork rebuilds the records of past work, then counts tokens until ctx
// ends. Tokens are counted by attempt, so past attempts come first.
func recordWork(ctx context.Context, store *db.Store, sessions *session.Manager, directors *director.Director, usage *usagerecord.Recorder) {
	workrecord.RunLogged(ctx, store, sessions.AttemptModels)
	directors.LogConversations(ctx)
	usage.Run(ctx)
}

func run(addr, dataDirOverride, worktreesDirOverride string, inMemory bool) error {
	cfg, err := config.Load(dataDirOverride, worktreesDirOverride)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	session.SetAllowedHosts(cfg.AllowedHosts())

	// Apply the persisted commit-signing preference before any merge/commit ops.
	if g := kanbantoml.Load("").Git; g != nil && g.SignCommits != nil {
		git.SetCommitSigning(*g.SignCommits)
	}

	dbPath := cfg.DBPath()
	if inMemory {
		log.Printf("WARNING: --in-memory set; using ephemeral SQLite, all data is lost on shutdown")
		dbPath = ":memory:"
	}
	store, err := db.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	defer store.Close()
	warnForeignWorkTrees(store)

	// Board env var values are encrypted at rest. The key lives next to the
	// DB; --in-memory keeps its "no on-disk state" promise with an ephemeral
	// key (the encrypted rows die with the process anyway).
	var envKey []byte
	if inMemory {
		envKey, err = secrets.NewRandomKey()
	} else {
		envKey, err = secrets.LoadOrCreateKey(filepath.Join(cfg.DataDir, "secrets.key"))
	}
	if err != nil {
		return fmt.Errorf("secrets key: %w", err)
	}
	envBox, err := secrets.NewBox(envKey)
	if err != nil {
		return fmt.Errorf("secrets cipher: %w", err)
	}
	store.SetEnvCipher(envBox)

	hookRunner := hooks.NewRunner(store)
	sessionMgr := session.NewManager(store, hookRunner)
	apiBase := buildAPIBase(addr)
	if v := os.Getenv("KANBAN_API_BASE"); v != "" {
		apiBase = v
	}
	log.Printf("session callback api base: %s", apiBase)
	sessionMgr.SetAPIBase(apiBase)
	sandboxStateDir, cleanupSandboxState, err := resolveSandboxStateDir(cfg.DataDir, inMemory)
	if err != nil {
		return err
	}
	defer cleanupSandboxState()
	sessionMgr.SetSandboxStateDir(sandboxStateDir)
	sessionMgr.SetBeforeWorktreeRemoval(attachstore.New(cfg.DataDir).RescueBoard)
	if !inMemory {
		sessionMgr.SetPTYDir(filepath.Join(cfg.DataDir, "ptys"))
	}

	bus := api.NewEventBus()

	// Repo boards are also kept as .board/ files in their repos; the syncer
	// carries edits between those and the database both ways.
	syncOpts := filesync.Options{}
	if os.Getenv("KANBAN_BOARD_COMMIT") != "0" {
		syncOpts.Commit = filesync.GitCommit
	}
	syncer := filesync.New(store, bus, syncOpts)
	bus.OnPublish(syncer.Kick)
	syncCtx, syncCancel := context.WithCancel(context.Background())
	defer syncCancel()

	errCfg := errreport.ResolveConfig("")
	var decisionAsker systemone.Asker
	if errCfg.DecisionBackend != "" {
		a, err := systemone.FromConfig(errCfg.DecisionBackend, errCfg.DecisionEndpoint, errCfg.DecisionAccountID, errCfg.DecisionModel)
		if err != nil {
			log.Printf("decision: model disabled: %v", err)
		} else {
			decisionAsker = a
		}
	}
	// Share one decision client across every call site so single-request local
	// kev servers serialize cleanly without queued calls colliding.
	errCfgNoBackend := errCfg
	errCfgNoBackend.DecisionBackend = ""
	reporter := errreport.New(store, errCfgNoBackend)
	if decisionAsker != nil {
		reporter.SetDecisionModel(decisionAsker)
	}
	triageAsker := decisionAsker
	reporter.SetSourceMaps(web.DistFS())
	if err := reporter.AdoptBoard(context.Background()); err != nil {
		log.Printf("errreport: %v", err)
	}
	if errCfg.Enabled {
		log.Printf("error-reporting enabled, board=%q", errCfg.BoardName)
	}

	jobsDir := filepath.Join(cfg.DataDir, "jobs")
	if inMemory {
		if jobsDir, err = os.MkdirTemp("", "kanban-jobs-"); err != nil {
			return err
		}
		defer os.RemoveAll(jobsDir)
	}
	jobQueue, err := jobs.Load(jobsDir, bus, inMemory)
	if err != nil {
		return fmt.Errorf("open jobs: %w", err)
	}
	defer jobQueue.Close()

	decisionConfig := kanbantoml.Load("").Decision
	checkinProgressing := decisionConfig.CheckinProgressing()
	permissionThreshold := decisionConfig.PermissionMinProbability()
	capacityAlerts := decisionConfig.CapacityAlerts()
	idleCooldown, readyStall := decisionConfig.IdleCooldown(), decisionConfig.ReadyStall()
	finishedTimeout := decisionConfig.FinishedCallTimeout()
	checkinTimeout := decisionConfig.CheckinCallTimeout()
	checkinTotalTimeout := decisionConfig.CheckinTotalLimit()
	diskWarnGB, diskWarnPercent := kanbantoml.Load("").Disk.WarnFreeValues()
	directors := director.New(director.Config{
		Store:                store,
		Sessions:             sessionMgr,
		Decision:             decisionAsker,
		ScoreTimeout:         &finishedTimeout,
		CheckinTimeout:       &checkinTimeout,
		CheckinTotalTimeout:  &checkinTotalTimeout,
		CheckinProgressing:   &checkinProgressing,
		PermissionThreshold:  &permissionThreshold,
		CapacityAlerts:       &capacityAlerts,
		IdleCapacityCooldown: &idleCooldown,
		ReadyStallAfter:      &readyStall,
		Bus:                  bus,
		DataDir:              cfg.DataDir,
		DiskWarnGB:           &diskWarnGB,
		DiskWarnPercent:      &diskWarnPercent,
		StateDir:             filepath.Join(cfg.DataDir, "director"),
		APIBase:              apiBase,
		ServerVersion: func() director.ServerVersion {
			build := Build()
			return director.ServerVersionFor(build.Version, build.Commit, deploy.ResolveBinPath(cfg.DataDir))
		},
	})
	// SRE alerts go through the staff-session API. The compiler enforces
	// *director.Director.SendStaff; delivery is asynchronous inside the
	// reporter so a slow agent terminal never blocks error intake.
	reporter.SetStaffSender(directors)
	if errCfg.Enabled && errCfg.NotifyStaff != "" {
		log.Printf("error alerts target staff=%q board=%q", errCfg.NotifyStaff, errCfg.NotifyBoard)
	}

	usage := usagerecord.New(store, sessionMgr)

	restartCh := make(chan struct{}, 1)
	mux := api.NewMux(api.Deps{
		Context:       syncCtx,
		Store:         store,
		Sessions:      sessionMgr,
		Hooks:         hookRunner,
		Config:        cfg,
		Bus:           bus,
		Build:         api.BuildInfo(Build()),
		Reporter:      reporter,
		Jobs:          jobQueue,
		Director:      directors,
		Usage:         usage,
		Triage:        triageAsker,
		DecisionModel: errCfg.DecisionModel,
		Deploy: &api.DeployConfig{
			RequestRestart: func() {
				select {
				case restartCh <- struct{}{}:
				default:
				}
			},
		},
		Kick:        syncer.Kick,
		Sync:        syncer.Sync,
		ForgetBoard: syncer.ForgetBoard,
		Reboard:     syncer.Reboard,
		Syncer:      syncer,
	})

	if !inMemory {
		// Recover after NewMux wires the session manager's watchers and
		// activity reconciler, so recovered PTYs get permission/rollout
		// watchers and startup reconciliation.
		// See REGRESSIONS.md: "Server restart reconciles worker activity and idle prompts".
		if n := sessionMgr.Recover(context.Background()); n > 0 {
			log.Printf("recovered %d running session PTY(s)", n)
		}
		// After Recover, so a worker that kept running already has its attempt.
		go recordWork(syncCtx, store, sessionMgr, directors, usage)
		go func() {
			if err := syncer.Run(syncCtx); err != nil {
				log.Printf("filesync: %v", err)
			}
		}()
	}

	// After NewMux and Recover, so a job that ended while the server was down
	// still notifies its recovered worker.
	jobQueue.Resume()

	root := mux

	// Every request inherits this context, so cancelling it on shutdown ends
	// the long-lived SSE streams and activity long-polls that Shutdown would
	// otherwise wait out. Mirrors runWeb.
	baseCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	pollerCtx, pollerCancel := context.WithCancel(context.Background())
	defer pollerCancel()
	go github.NewPoller(store, bus, 30*time.Second).Start(pollerCtx)

	// Unencrypted HTTP/2 (h2c) lets clients that opt in (curl
	// --http2-prior-knowledge, Go's http2.Transport, or a TLS-terminating
	// proxy upstream) multiplex over one connection. Browsers don't
	// negotiate HTTP/2 over plain HTTP, so the web frontend stays on
	// HTTP/1.1 unless fronted by a TLS proxy.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := newServeHTTPServer(
		addr,
		recoverPanics(reporter, logRequests(compressResponses(root))),
		protocols,
		baseCtx,
	)

	warnNonLoopback(addr)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	go func() {
		log.Printf("kanban listening on %s", addr)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()
	// The listener is bound, so the directors' CLI calls reach the server.
	// Starting them is slow (sandboxes, agents), so it runs in the
	// background and never holds up or fails the launch.
	autostartCtx, cancelAutostart := context.WithCancel(context.Background())
	defer cancelAutostart()
	go autostartDirectors(autostartCtx, directors, sessionMgr, inMemory)
	go directors.RunCheckins(autostartCtx)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	restarting := false
	select {
	case <-stop:
		log.Println("shutting down")
	case <-restartCh:
		restarting = true
		log.Println("restarting server to load newly deployed binary")
	}

	cancelAutostart()
	cancelRequests()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		return err
	}
	if restarting {
		return restartError{}
	}
	return nil
}

// autostartDirectors resumes the boards' directors after launch. A panic is
// logged rather than taking the server down. --in-memory starts from an empty
// database, so the director state under the data dir names boards this server
// doesn't have: it's skipped.
func autostartDirectors(ctx context.Context, directors *director.Director, sessions *session.Manager, inMemory bool) {
	if inMemory {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("director: autostart panicked: %v", rec)
		}
	}()
	directors.Autostart(ctx)
	if sessions != nil {
		// After directors are running, reconcile recovered workers so a turn
		// that went idle while the server was down sends one missed notice.
		// See REGRESSIONS.md: "Server restart reconciles worker activity and idle prompts".
		sessions.ReconcileActivity(ctx, 0)
	}
}

func newServeHTTPServer(addr string, handler http.Handler, protocols *http.Protocols, baseCtx context.Context) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		Protocols:         protocols,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijack not supported")
	}
	return hj.Hijack()
}

// isLoopbackListenAddr reports whether addr binds only loopback. An empty
// host (":7474", "0.0.0.0:7474", "[::]:7474") binds all interfaces and is not
// loopback.
func isLoopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// warnNonLoopback logs a prominent warning when the unauthenticated server or
// web proxy listens beyond loopback.
func warnNonLoopback(addr string) {
	if !isLoopbackListenAddr(addr) {
		log.Printf("WARNING: listening on %s (non-loopback); the API has no authentication and anyone who can reach it gets shell access", addr)
	}
}

// buildAPIBase returns the base URL sessions call the kanban API at.
// Sandboxes share the host's network, so it's the listen port on loopback.
func buildAPIBase(addr string) string {
	port := "7474"
	if _, p, err := net.SplitHostPort(addr); err == nil && p != "" {
		port = p
	}
	return "http://" + net.JoinHostPort("127.0.0.1", port)
}

// recoverPanics is the outermost middleware. It catches panics from any
// downstream handler so the process survives, logs the trace, files a ticket
// via the reporter (no-op when disabled), and writes a 500 response. The
// panic-survival behavior is unconditional; only ticket creation is gated by
// the reporter being enabled.
func recoverPanics(reporter *errreport.Reporter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			stack := string(debug.Stack())
			log.Printf("panic recovered: %v\n%s", rec, stack)
			reporter.Report(r.Context(), "panic",
				fmt.Sprintf("panic: %v", rec), stack,
				map[string]string{"path": r.URL.Path, "method": r.Method})
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		h.ServeHTTP(rec, r)
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, rec.status, time.Since(start))
	})
}

// warnForeignWorkTrees logs a warning for each board whose checkout git would
// not act on, typically because core.worktree was set in the repository's
// shared config. Landing refuses such a board until it is fixed.
func warnForeignWorkTrees(store *db.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	boards, err := store.ListBoards(ctx)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, b := range boards {
		if b.RepoPath == "" || seen[b.RepoPath] {
			continue
		}
		seen[b.RepoPath] = true
		if err := git.CheckWorkTree(b.RepoPath); err != nil {
			log.Printf("WARNING: board %q: %v", b.Name, err)
		}
	}
}
