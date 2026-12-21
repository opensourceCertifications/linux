//go:build integration

package library

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIntegrationSelectorOnTestenv checks the real default policy against the real
// AlmaLinux 9 filesystem. It is read-only (selection only, nothing is corrupted), but
// it is still gated to testenv: run it via scripts/selector_integration.sh.
//
//	CHAOS_SELECTOR_INTEGRATION=1 ./selector_integration.test -test.v
func TestIntegrationSelectorOnTestenv(t *testing.T) {
	if os.Getenv("CHAOS_SELECTOR_INTEGRATION") != "1" {
		t.Skip("set CHAOS_SELECTOR_INTEGRATION=1 (and run on testenv) to enable")
	}
	if h, _ := os.Hostname(); h != "testenv" {
		t.Skipf("hostname %q is not testenv; refusing to inspect this machine", h)
	}

	policy := defaultPolicy()
	prot, err := buildProtection(&policy)
	if err != nil {
		t.Fatalf("establish protections: %v", err)
	}

	logProtectedPaths(t, &policy)

	pool, skipped, err := collectCandidates(&policy)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	for _, s := range skipped {
		t.Logf("skipped: %v", s)
	}
	t.Logf("eligible pool: %d files", len(pool))

	// The whole pool, not just a sample, must be free of protected paths and inodes.
	inPool := make(map[string]struct{}, len(pool))
	for _, c := range pool {
		inPool[c] = struct{}{}
		fi, err := os.Stat(c)
		if err != nil {
			t.Fatalf("stat %s: %v", c, err)
		}
		id, err := identityOf(fi)
		if err != nil {
			t.Fatal(err)
		}
		if why, bad := prot.ids[id]; bad {
			t.Errorf("pool contains %s, same inode as protected %s", c, why)
		}
		if prot.protectsPath(c) {
			t.Errorf("pool contains protected path %s", c)
		}
	}
	// Incident regression on the real layout: both spellings of unix_chkpwd.
	for _, p := range []string{"/sbin/unix_chkpwd", "/usr/sbin/unix_chkpwd", "/usr/bin/ld.so", "/sbin/agetty"} {
		if canon, err := filepath.EvalSymlinks(p); err == nil {
			if _, bad := inPool[canon]; bad {
				t.Errorf("pool contains %s (via %s)", canon, p)
			}
		}
	}

	checkSelections(t, inPool, len(pool))
}

// logProtectedPaths reports what the denylist resolves to on this image.
func logProtectedPaths(t *testing.T, policy *selectionPolicy) {
	t.Helper()
	for _, p := range policy.denyExact {
		canon, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Logf("protected %-30s -> (absent: %v)", p, err)
			continue
		}
		fi, err := os.Stat(canon)
		if err != nil {
			t.Fatalf("stat %s: %v", canon, err)
		}
		id, err := identityOf(fi)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("protected %-30s -> %s (dev=%d ino=%d)", p, canon, id.dev, id.ino)
	}
}

// checkSelections draws many real selections and checks each against the pool.
func checkSelections(t *testing.T, inPool map[string]struct{}, poolSize int) {
	t.Helper()
	for range 200 {
		files, err := PickRandomBinaries()
		if err != nil {
			t.Fatalf("PickRandomBinaries: %v", err)
		}
		if len(files) < min(minSelected, poolSize) || len(files) > maxSelected {
			t.Fatalf("selected %d files", len(files))
		}
		seen := make(map[string]struct{}, len(files))
		for _, f := range files {
			if _, ok := inPool[f]; !ok {
				t.Fatalf("selected %s outside the eligible pool", f)
			}
			if _, dup := seen[f]; dup {
				t.Fatalf("selected %s twice", f)
			}
			seen[f] = struct{}{}
		}
	}
}
