package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/attachstore"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/config"
)

func (o *filesOpts) attachCmd() *cobra.Command {
	var kind, caption, group string
	c := o.editCmdVia("attach SLUG PATH", "Point a ticket at a file kept outside git, such as a build's still", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		path, err := filepath.Abs(args[1])
		if err != nil {
			return board.Ticket{}, err
		}
		fi, err := os.Stat(path)
		if err != nil {
			return board.Ticket{}, err
		}
		if attachstore.IsVideo(path) && fi.Size() > attachstore.MaxBytes {
			return board.Ticket{}, fmt.Errorf("%w: %s is %d bytes (limit %d bytes / %d MiB)", attachstore.ErrTooLarge, path, fi.Size(), attachstore.MaxBytes, attachstore.MaxBytes>>20)
		}
		// The board's files are writable here, so this is the host: keep the
		// copy in the data dir as the server would.
		// See REGRESSIONS.md: "Worktree locking, removal, and attachments".
		if err := s.Lockable(); err != nil {
			return board.Ticket{}, err
		}
		kept, err := localAttachments().Keep(o.attachmentBoardKey(context.Background(), s), args[0], path)
		if err != nil {
			return board.Ticket{}, fmt.Errorf("keep %s: %w", path, err)
		}
		a := board.Attachment{Path: kept, Kind: kind, Caption: caption, Group: group}
		if kept != path {
			a.Source = path
		}
		return s.Attach(args[0], a, o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		path, err := filepath.Abs(args[1])
		if err != nil {
			return nil, true, err
		}
		fa := client.FileAttachment{Path: path, Kind: kind, Caption: caption, Group: group, As: o.actor}
		raw, err := c.AttachFile(ctx, id, args[0], fa)
		if err == nil {
			return raw, true, nil
		}
		if missingRoute(err) {
			return nil, false, nil // an older server: attach locally
		}
		if strings.HasPrefix(err.Error(), "403 ") && os.Getenv("KANBAN_SESSION_ID") != "" && attachstore.IsMedia(path) {
			ticketID := serverTicketID(ctx, c, id, args[0])
			f, size, uerr := openUploadableScratchMedia(args[0], ticketID, path)
			if uerr != nil {
				return nil, true, fmt.Errorf("%w (upload skipped: %w)", err, uerr)
			}
			defer func() { _ = f.Close() }()
			upRaw, upErr := c.AttachFileUpload(ctx, id, args[0], fa, f, size)
			if upErr != nil && missingRoute(upErr) {
				return nil, true, err // older server without /attach/upload
			}
			return upRaw, true, upErr
		}
		return raw, true, err
	}, true)
	c.Long = `Point a ticket at a file kept outside git, such as a build's still or clip. An
image (png, jpg, webp, gif) or video clip (mp4, webm) of up to 25 MiB is copied
into the kanban data dir's attachment store (<data dir>/attachments/<board>/<slug>/)
and the ticket records the copy, so it outlives the worktree it was made in;
"source" keeps the path it came from. In a session the server makes the copy, and
images or clips in the worker's own temp folder, agent scratch folder, or the
ticket's shared scratch folder (~/.cache/<project>/scratch/<slug>/ or
~/.cache/<project>/scratch/<ticket-id>/) are uploaded to the server directly.
On success the output prints the stored attachment path and byte size.`
	c.Flags().StringVar(&kind, "kind", "", "what it is, e.g. still or log")
	c.Flags().StringVar(&caption, "caption", "", "a caption")
	c.Flags().StringVar(&group, "group", "", "the version it belongs to, for before/after")
	return c
}

func (o *filesOpts) detachCmd() *cobra.Command {
	var del bool
	parse := func(s string) (int, error) {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("INDEX must be a number from 0, as files show lists attachments: %q", s)
		}
		return n, nil
	}
	c := o.editCmdVia("detach SLUG INDEX", "Remove a ticket's attachment by its index (from 0); the file is left alone unless --delete", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		n, err := parse(args[1])
		if err != nil {
			return board.Ticket{}, err
		}
		if !del {
			return s.Detach(args[0], n, o.actor)
		}
		if err := s.Lockable(); err != nil {
			return board.Ticket{}, err
		}
		t, att, err := s.DetachAttachment(args[0], n, o.actor)
		if err != nil {
			return t, err
		}
		if _, err := localAttachments().Delete(s, o.attachmentBoardKey(context.Background(), s), att.Path); err != nil {
			return t, fmt.Errorf("detached, but could not delete %s: %w", att.Path, err)
		}
		return t, nil
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		n, err := parse(args[1])
		if err != nil {
			return nil, true, err
		}
		var raw json.RawMessage
		if del {
			raw, err = c.DeleteFileAttachment(ctx, id, args[0], n, o.actor)
		} else {
			raw, err = c.DetachFile(ctx, id, args[0], n, o.actor)
		}
		if err != nil && missingRoute(err) {
			return nil, false, nil
		}
		return raw, true, err
	}, true)
	c.Long = `Remove a ticket's attachment by its index (from 0, as files show lists them).
The file is left where it is. With --delete, a copy in the kanban data dir's
attachment store (<data dir>/attachments/<board>/) is deleted too once no other
attachment on the board names it; a file anywhere else is never deleted.`
	c.Flags().BoolVar(&del, "delete", false, "also delete the attachment store's copy of the file")
	return c
}

// missingRoute reports whether a server answered that it has no such route,
// as one older than the command does.
func missingRoute(err error) bool {
	return strings.Contains(err.Error(), "404 page not found")
}

// localAttachments is the attachment store of the data dir this host's
// server uses ($KANBAN_DATA_DIR, else the default); none when it can't be
// made.
func localAttachments() attachstore.Store {
	cfg, err := config.Load("", "")
	if err != nil {
		return attachstore.Store{}
	}
	return attachstore.New(cfg.DataDir)
}

// serverTicketID fetches the ticket's server-assigned numeric ID so the CLI
// never trusts a worker-set environment variable to pick a scratch folder.
func serverTicketID(ctx context.Context, c *client.Client, boardID int64, slug string) int64 {
	raw, err := c.GetFileTicket(ctx, boardID, slug)
	if err != nil {
		return 0
	}
	var tk struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(raw, &tk); err != nil || tk.ID <= 0 {
		return 0
	}
	return tk.ID
}

// openUploadableScratchMedia opens a regular image or video file in the calling
// worker's own temp/scratch folder for upload to the server. It resolves
// symlinks first, refuses secret locations and anything under the kanban data
// dir (so server-side files such as secrets.key or kanban.db cannot be
// uploaded), and opens the resolved file with O_NOFOLLOW|O_NONBLOCK inside
// os.OpenRoot.
func openUploadableScratchMedia(slug string, ticketID int64, path string) (*os.File, int64, error) {
	if attachstore.IsSecretPath(path) {
		return nil, 0, fmt.Errorf("%s is in a secret location", path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, 0, err
	}
	resolved = filepath.Clean(resolved)
	if attachstore.IsSecretPath(resolved) {
		return nil, 0, fmt.Errorf("%s resolves to a secret location", path)
	}
	cfg, err := config.Load("", "")
	if err == nil && cfg.DataDir != "" && attachstore.Within(cfg.DataDir, resolved) {
		return nil, 0, fmt.Errorf("%s is inside the kanban data directory", path)
	}
	if !isClientScratchPath(slug, ticketID, resolved) {
		return nil, 0, fmt.Errorf("%s is not in an uploadable folder (allowed: %s)", path, allowedScratchFoldersText(slug, ticketID))
	}
	if lfi, lerr := os.Lstat(path); lerr == nil && lfi.Mode()&os.ModeSymlink != 0 && !attachstore.Within(filepath.Dir(path), resolved) {
		return nil, 0, fmt.Errorf("%s is a symlink escaping its directory", path)
	}
	rootFS, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rootFS.Close() }()
	f, err := rootFS.OpenFile(filepath.Base(resolved), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, fmt.Errorf("%s is not a regular file", path)
	}
	if fi.Size() == 0 {
		_ = f.Close()
		return nil, 0, attachstore.ErrEmpty
	}
	if fi.Size() > attachstore.MaxBytes {
		_ = f.Close()
		return nil, 0, fmt.Errorf("%w: %s is %d bytes (limit %d bytes / %d MiB)", attachstore.ErrTooLarge, path, fi.Size(), attachstore.MaxBytes, attachstore.MaxBytes>>20)
	}
	return f, fi.Size(), nil
}

func allowedScratchFoldersText(slug string, ticketID int64) string {
	folders := []string{
		"$TMPDIR",
		"/tmp",
		"~/.gemini/<app>/brain/<id>/scratch/",
		fmt.Sprintf("~/.cache/<project>/scratch/%s/", slug),
	}
	if ticketID > 0 {
		folders = append(folders, fmt.Sprintf("~/.cache/<project>/scratch/%d/", ticketID))
	}
	return strings.Join(folders, ", ")
}

// isClientScratchPath reports whether resolved (already symlink-resolved) lies
// under the worker's own temp directory (os.TempDir(), /tmp — private tmpfs
// inside bwrap), an agent scratch folder (~/.gemini/<app>/brain/<id>/scratch),
// or the ticket's shared scratch folder (~/.cache/<project>/scratch/<slug> or
// ~/.cache/<project>/scratch/<ticket-id>).
// Paths inside $HOME outside those scratch folders are rejected even if $HOME
// itself lives under /tmp.
func isClientScratchPath(slug string, ticketID int64, resolved string) bool {
	home, homeErr := os.UserHomeDir()
	if homeErr == nil && home != "" {
		if isGeminiScratchPath(home, resolved) || isTicketScratchPath(home, slug, ticketID, resolved) {
			return true
		}
		if attachstore.Within(home, resolved) {
			return false
		}
	}
	for _, tmp := range []string{os.TempDir(), "/tmp"} {
		if tmp != "" && attachstore.Within(tmp, resolved) {
			return true
		}
	}
	return false
}

func evalSymlinksOrClean(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	return filepath.Clean(p)
}

func isTicketScratchPath(home, slug string, ticketID int64, resolved string) bool {
	validSlug := board.ValidSlug(slug)
	if !validSlug && ticketID <= 0 {
		return false
	}
	cacheRoot := evalSymlinksOrClean(filepath.Join(home, ".cache"))
	rel, err := filepath.Rel(cacheRoot, resolved)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	// Expect <project>/scratch/<slug-or-ticket-id>/<file...>
	if len(parts) < 4 || parts[1] != "scratch" {
		return false
	}
	for _, p := range parts[:3] {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	if validSlug && parts[2] == slug {
		return true
	}
	if ticketID > 0 && parts[2] == strconv.FormatInt(ticketID, 10) {
		return true
	}
	return false
}

func isGeminiScratchPath(home, resolved string) bool {
	geminiRoot := filepath.Join(home, ".gemini")
	rel, err := filepath.Rel(geminiRoot, resolved)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	// Expect <app>/brain/<conv-id>/scratch/<file...>
	if len(parts) < 5 || parts[1] != "brain" || parts[3] != "scratch" {
		return false
	}
	for _, p := range parts[:4] {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	return true
}

// attachmentBoardKey names the board's directory in the attachment store: its
// server id when the server knows the board, as the server names it, else its
// name.
func (o *filesOpts) attachmentBoardKey(ctx context.Context, s *board.Store) string {
	if _, id, ok := o.serverBoard(ctx); ok {
		return strconv.FormatInt(id, 10)
	}
	if b, err := s.Board(); err == nil && b.Name != "" {
		return "files-" + attachstore.Key(b.Name)
	}
	return "files"
}
