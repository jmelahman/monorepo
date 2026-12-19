package git

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func TestLandSignsRebasedCommit(t *testing.T) {
	key := landSigningKey(t)
	repo := initBareishRepo(t)
	mustGit(t, repo, "config", "user.name", "Ada")
	mustGit(t, repo, "config", "user.email", "ada@example.com")
	writeAndCommit(t, repo, "main", "common.txt", "common", "common")
	mustGit(t, repo, "switch", "-c", "ticket")
	writeAndCommit(t, repo, "ticket", "ticket.txt", "ticket", "ticket")
	ticketTip := strings.TrimSpace(mustGitOut(t, repo, "rev-parse", "HEAD"))
	mustGit(t, repo, "switch", "main")
	writeAndCommit(t, repo, "main", "base.txt", "base", "base advanced")
	baseTip := strings.TrimSpace(mustGitOut(t, repo, "rev-parse", "HEAD"))
	mustGit(t, repo, "config", "commit.gpgsign", "true")
	mustGit(t, repo, "config", "gpg.format", "ssh")
	mustGit(t, repo, "config", "user.signingkey", "key::"+key)
	SetCommitSigning(true)
	t.Cleanup(func() { SetCommitSigning(false) })

	// Land has its own writable temp area. Git must create the inline key
	// and the signing payload there even if the ambient temp path is gone.
	tempDir := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(tempDir, "missing"))
	result, err := Land(repo, "ticket", "main", LandOptions{TempDir: tempDir})
	if err != nil {
		t.Fatal(err)
	}
	if result.MasterSHA == ticketTip || len(result.Commits) != 1 {
		t.Fatalf("expected one replayed commit, got %+v", result)
	}
	if parent := strings.TrimSpace(mustGitOut(t, repo, "rev-parse", "main^")); parent != baseTip {
		t.Fatalf("landed commit parent = %s, want %s", parent, baseTip)
	}
	if raw := mustGitOut(t, repo, "cat-file", "commit", "main"); !strings.Contains(raw, "\ngpgsig -----BEGIN SSH SIGNATURE-----\n") {
		t.Fatalf("landed commit has no SSH signature:\n%s", raw)
	}
	if entries, err := os.ReadDir(tempDir); err != nil || len(entries) != 0 {
		t.Fatalf("land temp entries = %v, err = %v; want empty", entries, err)
	}
}

func landSigningKey(t *testing.T) string {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	// A short path is needed to fit the Unix socket address limit.
	dir, err := os.MkdirTemp("", "land-agent-") //nolint:usetesting // t.TempDir can be too long for a Unix socket.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "agent.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = agent.ServeAgent(keyring, conn)
			_ = conn.Close()
		}
	}()
	t.Setenv("SSH_AUTH_SOCK", sock)
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
}
