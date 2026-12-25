package disk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
)

// homeManager is a made-up Nix store holding what home-manager puts there: a
// files tree whose .keep is itself a link to an empty file. It returns the
// target home-manager's link in the home folder would have.
func (f *fixture) homeManager() (store, hop string) {
	f.t.Helper()
	store = filepath.Join(filepath.Dir(f.home), "store")
	empty := filepath.Join(store, "bbbb-hm_.keep")
	f.write(empty, "")
	hop = filepath.Join(store, "aaaa-home-manager-files", ".cache", ".keep")
	f.mkdir(filepath.Dir(hop))
	f.link(empty, hop)
	f.env.NixStore = store
	return store, hop
}

func (f *fixture) link(target, path string) {
	f.t.Helper()
	f.mkdir(filepath.Dir(path))
	if err := os.Symlink(target, path); err != nil {
		f.t.Fatal(err)
	}
}

func TestHomeManagerKeepAboveIsIgnored(t *testing.T) {
	f := newFixture(t)
	_, hop := f.homeManager()
	f.link(hop, filepath.Join(f.home, ".cache", ".keep"))
	item := f.build("a")
	if res := f.clear(item); !res.Items[0].Removed {
		t.Fatalf("clear = %+v", res.Items)
	}
	if !exists(filepath.Join(f.home, ".cache", ".keep")) {
		t.Fatal("the link is gone")
	}

	// It hides no other .keep, nearer to the item or farther from it.
	for _, dir := range []string{filepath.Join(f.home, ".cache", "builds"), f.home} {
		item := f.build("b")
		marker := filepath.Join(dir, ".keep")
		f.write(marker, "")
		f.refused(item, item, dir+" has a .keep file")
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHomeManagerKeepInItemProtects(t *testing.T) {
	for name, at := range map[string]string{"in the item": ".keep", "below it": "a/b/.keep"} {
		for _, toolMade := range []bool{false, true} {
			// A tool's own files deeper than the first level never count.
			if toolMade && strings.Contains(at, "/") {
				continue
			}
			t.Run(name, func(t *testing.T) {
				f := newFixture(t, board.Clearable{Name: "c", Path: "~/.cache/builds/*", ToolMade: toolMade})
				_, hop := f.homeManager()
				item := f.build("a")
				f.link(hop, filepath.Join(item, at))
				f.refused(item, filepath.Join(item, at), ".keep")
			})
		}
	}
}

// Each differs from home-manager's link in one way.
func TestOtherKeepsAboveStillProtect(t *testing.T) {
	const has, unchecked = "has a .keep file", "cannot be checked"
	cases := map[string]struct {
		setup  func(f *fixture, store, hop, marker string)
		reason string
	}{
		"plain file": {func(f *fixture, _, _, marker string) { f.write(marker, "") }, has},
		"folder":     {func(f *fixture, _, _, marker string) { f.mkdir(marker) }, has},
		"link made by hand to somewhere else": {func(f *fixture, _, _, marker string) {
			other := filepath.Join(f.home, "notes")
			f.write(other, "")
			f.link(other, marker)
		}, has},
		"store path not of home-manager-files": {func(f *fixture, store, _, marker string) {
			f.link(filepath.Join(store, "bbbb-hm_.keep"), marker)
		}, has},
		"reaches home-manager-files by another link": {func(f *fixture, _, hop, marker string) {
			other := filepath.Join(f.home, "notes")
			f.link(hop, other)
			f.link(other, marker)
		}, has},
		"home-manager-files outside the store": {func(f *fixture, _, _, marker string) {
			other := filepath.Join(f.home, "aaaa-home-manager-files", ".keep")
			f.write(other, "")
			f.link(other, marker)
		}, has},
		"leads out of the store": {func(f *fixture, store, _, marker string) {
			outside := filepath.Join(f.home, "notes")
			f.write(outside, "")
			hop := filepath.Join(store, "cccc-home-manager-files", ".keep")
			f.link(outside, hop)
			f.link(hop, marker)
		}, has},
		"parent reference out of home-manager-files": {func(f *fixture, store, _, marker string) {
			f.link(store+"/aaaa-home-manager-files/../bbbb-hm_.keep", marker)
		}, has},
		"relative link": {func(f *fixture, _, hop, marker string) {
			rel, err := filepath.Rel(filepath.Dir(marker), hop)
			if err != nil {
				f.t.Fatal(err)
			}
			f.link(rel, marker)
		}, has},
		"dangling": {func(f *fixture, store, _, marker string) {
			f.link(filepath.Join(store, "dddd-home-manager-files", ".keep"), marker)
		}, unchecked},
		"loop": {func(f *fixture, _, _, marker string) { f.link(marker, marker) }, unchecked},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			store, hop := f.homeManager()
			marker := filepath.Join(f.home, ".cache", ".keep")
			tc.setup(f, store, hop, marker)
			item := f.build("a")
			f.refused(item, item, tc.reason)
			reason := f.clear(item).Items[0].Reason
			if strings.Contains(reason, has) == strings.Contains(reason, unchecked) {
				t.Fatalf("reason %q should say one thing", reason)
			}
		})
	}
}

func TestKeepThatCannotBeLookedUp(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(f.home, "file")
	f.write(file, "")
	err := f.env.keepAbove(file)
	if err == nil || !strings.Contains(err.Error(), "cannot be checked") || strings.Contains(err.Error(), "has a .keep") {
		t.Fatalf("keepAbove = %v", err)
	}
}

// Without a store named, only the real one counts.
func TestHomeManagerKeepNeedsTheRealStore(t *testing.T) {
	f := newFixture(t)
	_, hop := f.homeManager()
	f.env.NixStore = ""
	f.link(hop, filepath.Join(f.home, ".cache", ".keep"))
	item := f.build("a")
	f.refused(item, item, "has a .keep file")
}
