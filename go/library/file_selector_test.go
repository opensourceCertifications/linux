package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
)

// fixture is an isolated directory tree under t.TempDir(). root is canonical, so
// expected paths can be compared with resolver output directly.
type fixture struct {
	t    *testing.T
	root string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	return &fixture{t: t, root: root}
}

// p returns the absolute fixture path for rel.
func (f *fixture) p(rel string) string { return filepath.Join(f.root, rel) }

// file creates an executable regular file whose content is its own name, so
// distinct files never share content unless a test writes it on purpose.
func (f *fixture) file(rel string) string {
	f.t.Helper()
	return f.fileWith(rel, rel, 0o755)
}

func (f *fixture) fileWith(rel, content string, mode os.FileMode) string {
	f.t.Helper()
	path := f.p(rel)
	f.dir(filepath.Dir(rel))
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		f.t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil { // umask-proof
		f.t.Fatalf("chmod %s: %v", path, err)
	}
	return path
}

func (f *fixture) dir(rel string) string {
	f.t.Helper()
	path := f.p(rel)
	if err := os.MkdirAll(path, 0o755); err != nil { // #nosec G301 -- test fixture under t.TempDir()
		f.t.Fatalf("mkdir %s: %v", path, err)
	}
	return path
}

// symlink creates rel -> target; target is used verbatim (relative or absolute).
func (f *fixture) symlink(target, rel string) string {
	f.t.Helper()
	path := f.p(rel)
	f.dir(filepath.Dir(rel))
	if err := os.Symlink(target, path); err != nil {
		f.t.Fatalf("symlink %s -> %s: %v", path, target, err)
	}
	return path
}

// hardlink creates rel as a hard link to existing, skipping the test where the
// filesystem refuses.
func (f *fixture) hardlink(existingRel, rel string) string {
	f.t.Helper()
	path := f.p(rel)
	f.dir(filepath.Dir(rel))
	if err := os.Link(f.p(existingRel), path); err != nil {
		f.t.Skipf("hard links unsupported here: %v", err)
	}
	return path
}

func (f *fixture) fifo(rel string) string {
	f.t.Helper()
	path := f.p(rel)
	f.dir(filepath.Dir(rel))
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		f.t.Fatalf("mkfifo %s: %v", path, err)
	}
	return path
}

// chmodRestore sets mode on rel and restores 0o755 at cleanup so TempDir removal works.
func (f *fixture) chmodRestore(rel string, mode os.FileMode) {
	f.t.Helper()
	path := f.p(rel)
	if err := os.Chmod(path, mode); err != nil {
		f.t.Fatalf("chmod %s: %v", path, err)
	}
	f.t.Cleanup(func() { _ = os.Chmod(path, 0o755) }) // #nosec G302 -- restores a fixture dir for cleanup
}

// abs maps fixture-relative names to absolute paths.
func (f *fixture) abs(rels ...string) []string {
	out := make([]string, len(rels))
	for i, r := range rels {
		out[i] = f.p(r)
	}
	return out
}

// skipIfRoot skips permission-based tests: root bypasses mode bits.
func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission errors cannot be provoked as root")
	}
}

// rebase prefixes every path in p with root, turning the real policy into one that
// targets a fixture laid out like the real filesystem.
func rebase(p *selectionPolicy, root string) *selectionPolicy {
	re := func(in []string) []string {
		out := make([]string, len(in))
		for i, s := range in {
			out[i] = filepath.Join(root, s)
		}
		return out
	}
	return &selectionPolicy{
		scanDirs:        re(p.scanDirs),
		denyExact:       re(p.denyExact),
		denyPrefixes:    re(p.denyPrefixes),
		platformLibDirs: re(p.platformLibDirs),
	}
}

// mustCollect runs collectCandidates and fails on error.
func mustCollect(t *testing.T, policy *selectionPolicy) (paths []string, skipped []error) {
	t.Helper()
	paths, skipped, err := collectCandidates(policy)
	if err != nil {
		t.Fatalf("collectCandidates: %v", err)
	}
	return paths, skipped
}

func assertSameSet(t *testing.T, got, want []string) {
	t.Helper()
	g := slices.Clone(got)
	w := slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	if !slices.Equal(g, w) {
		t.Fatalf("got  %q\nwant %q", g, w)
	}
}

func assertNoDuplicates(t *testing.T, got []string) {
	t.Helper()
	seen := make(map[string]struct{}, len(got))
	for _, p := range got {
		if _, dup := seen[p]; dup {
			t.Fatalf("duplicate path %q in %q", p, got)
		}
		seen[p] = struct{}{}
	}
}

func hasErr(errs []error, target error) bool {
	for _, e := range errs {
		if errors.Is(e, target) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// A. Path resolution
// ---------------------------------------------------------------------------

func TestResolveRegularTarget(t *testing.T) {
	f := newFixture(t)
	realFile := f.file("real/bin")
	f.symlink(realFile, "abs")
	f.symlink("real/bin", "rel")
	f.symlink("chain2", "chain1")
	f.symlink("chain3", "chain2")
	f.symlink("real/bin", "chain3")
	f.symlink("real", "linkdir")
	deep := f.file("y/bin")
	f.symlink(f.p("x"), "p1")
	f.dir("x")
	f.symlink("../y", "x/p2")
	f.symlink(f.p("nowhere"), "broken")
	f.symlink("loopB", "loopA")
	f.symlink("loopA", "loopB")
	f.symlink("self", "self")
	f.symlink("real", "dirlink")
	f.fifo("fifo")

	tests := []struct {
		name    string
		path    string
		want    string
		wantErr error // nil means success; errAny means "any error"
	}{
		{name: "regular file", path: realFile, want: realFile},
		{name: "absolute symlink", path: f.p("abs"), want: realFile},
		{name: "relative symlink", path: f.p("rel"), want: realFile},
		{name: "multi-level symlinks", path: f.p("chain1"), want: realFile},
		{name: "symlinked parent dir", path: f.p("linkdir/bin"), want: realFile},
		{name: "multiple symlinked parents", path: f.p("p1/p2/bin"), want: deep},
		{name: "relative input", path: "real/bin", wantErr: errAny},
		{name: "nonexistent", path: f.p("missing"), wantErr: fs.ErrNotExist},
		{name: "broken symlink", path: f.p("broken"), wantErr: errBrokenLink},
		{name: "circular symlink", path: f.p("loopA"), wantErr: errSymlinkLoop},
		{name: "self-referencing symlink", path: f.p("self"), wantErr: errSymlinkLoop},
		{name: "directory", path: f.p("real"), wantErr: errNotRegular},
		{name: "symlink to directory", path: f.p("dirlink"), wantErr: errNotRegular},
		{name: "fifo", path: f.p("fifo"), wantErr: errNotRegular},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, fi, err := resolveRegularTarget(tt.path)
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("resolveRegularTarget(%q) = %q, want error", tt.path, got)
				}
				if tt.wantErr != errAny && !errors.Is(err, tt.wantErr) {
					t.Fatalf("error %v, want errors.Is %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveRegularTarget(%q): %v", tt.path, err)
			}
			if got != tt.want {
				t.Fatalf("resolveRegularTarget(%q) = %q, want %q", tt.path, got, tt.want)
			}
			if !fi.Mode().IsRegular() {
				t.Fatalf("returned info is not a regular file: %v", fi.Mode())
			}
		})
	}
}

// errAny is a sentinel for "some error"; never returned by the code under test.
var errAny = errors.New("any error")

func TestResolveRegularTargetCharDevice(t *testing.T) {
	// /dev/null is a character device on every Linux; we only stat it via a symlink.
	if fi, err := os.Stat("/dev/null"); err != nil || fi.Mode()&fs.ModeCharDevice == 0 {
		t.Skip("/dev/null is not a character device here")
	}
	f := newFixture(t)
	link := f.symlink("/dev/null", "null")
	if _, _, err := resolveRegularTarget(link); !errors.Is(err, errNotRegular) {
		t.Fatalf("char device: error %v, want errNotRegular", err)
	}
}

// ---------------------------------------------------------------------------
// B. Original incident regression: /sbin -> usr/sbin aliasing of unix_chkpwd.
//
// The old resolver Lstat'ed only the final component, so /sbin/unix_chkpwd was
// returned as-is: it did not match a /usr/sbin/unix_chkpwd denylist entry and was
// not de-duplicated against /usr/sbin/unix_chkpwd. Corrupting it cut off monitor
// SSH, Vagrant SSH and console login.
// ---------------------------------------------------------------------------

func TestOriginalIncidentMergedUsrSbin(t *testing.T) {
	for _, denySpelling := range []string{"usr/sbin/unix_chkpwd", "sbin/unix_chkpwd"} {
		for _, order := range [][]string{{"sbin", "usr/sbin"}, {"usr/sbin", "sbin"}} {
			t.Run(denySpelling+"/scan="+order[0]+","+order[1], func(t *testing.T) {
				f := newFixture(t)
				chkpwd := f.file("usr/sbin/unix_chkpwd")
				eligible := f.file("usr/sbin/eligible_binary")
				f.symlink("usr/sbin", "sbin")

				viaSbin, _, err1 := resolveRegularTarget(f.p("sbin/unix_chkpwd"))
				viaUsr, _, err2 := resolveRegularTarget(f.p("usr/sbin/unix_chkpwd"))
				if err1 != nil || err2 != nil {
					t.Fatalf("resolve: %v / %v", err1, err2)
				}
				if viaSbin != chkpwd || viaUsr != chkpwd {
					t.Fatalf("canonical paths differ: /sbin -> %q, /usr/sbin -> %q, want %q",
						viaSbin, viaUsr, chkpwd)
				}

				policy := &selectionPolicy{
					scanDirs:  f.abs(order...),
					denyExact: f.abs(denySpelling),
				}
				got, _ := mustCollect(t, policy)
				if !slices.Equal(got, []string{eligible}) {
					t.Fatalf("pool = %q, want exactly [%q]", got, eligible)
				}
			})
		}
	}
}

// ---------------------------------------------------------------------------
// C. Denylist protection
// ---------------------------------------------------------------------------

func TestDenylistProtection(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *fixture) (policy *selectionPolicy, want []string)
	}{
		{
			name: "direct reference",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("bin/guard")
				ok := f.file("bin/ok")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyExact: f.abs("bin/guard")}, []string{ok}
			},
		},
		{
			name: "via symlink",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("real/guard")
				f.symlink("../real/guard", "bin/alias")
				ok := f.file("bin/ok")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyExact: f.abs("real/guard")}, []string{ok}
			},
		},
		{
			name: "via symlinked parent dir",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("real/guard")
				ok := f.file("real/ok")
				f.symlink("real", "linkdir")
				return &selectionPolicy{scanDirs: f.abs("linkdir"), denyExact: f.abs("real/guard")}, []string{ok}
			},
		},
		{
			name: "noncanonical deny entry protects canonical target",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("usr/lib64/guard")
				ok := f.file("usr/lib64/ok")
				f.symlink("usr/lib64", "lib64")
				return &selectionPolicy{scanDirs: f.abs("usr/lib64"), denyExact: f.abs("lib64/guard")}, []string{ok}
			},
		},
		{
			name: "multiple aliases cannot bypass",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("bin/guard")
				f.symlink("guard", "bin/a1")
				f.symlink("a1", "bin/a2")
				f.symlink("../bin/a2", "other/a3")
				f.symlink(f.p("bin"), "aliasdir")
				ok := f.file("other/ok")
				return &selectionPolicy{
					scanDirs:  f.abs("aliasdir", "other", "bin"),
					denyExact: f.abs("bin/guard"),
				}, []string{ok}
			},
		},
		{
			name: "noncanonical denied prefix",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("etc/pam.d/sshd")
				f.symlink("pam.d", "etc/pamlink")
				f.symlink("../etc/pam.d/sshd", "bin/viacanon")
				f.symlink("../etc/pamlink/sshd", "bin/vialink")
				ok := f.file("bin/ok")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyPrefixes: f.abs("etc/pamlink")}, []string{ok}
			},
		},
		{
			name: "symlink inside denied prefix protects its target",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("etc/authselect/system-auth")
				f.symlink("../authselect/system-auth", "etc/pam.d/system-auth")
				f.symlink("../etc/authselect/system-auth", "bin/x")
				ok := f.file("bin/ok")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyPrefixes: f.abs("etc/pam.d")}, []string{ok}
			},
		},
		{
			name: "prefix respects directory boundaries",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("etc/pam.d/sshd")
				bak := f.file("etc/pam.d.bak/tool")
				dx := f.file("etc/pam.dx")
				f.symlink("../etc/pam.d.bak/tool", "bin/a")
				f.symlink("../etc/pam.dx", "bin/b")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyPrefixes: f.abs("etc/pam.d")}, []string{bak, dx}
			},
		},
		{
			name: "similar names stay eligible",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("bin/bash")
				want := []string{f.file("bin/bash2"), f.file("bin/bashbug"), f.file("bin/rbash"), f.file("bin/bash.d")}
				return &selectionPolicy{scanDirs: f.abs("bin"), denyExact: f.abs("bin/bash")}, want
			},
		},
		{
			name: "missing optional deny paths are ignored",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.symlink("../nowhere", "dangling-deny")
				ok := f.file("bin/ok")
				return &selectionPolicy{
					scanDirs:        f.abs("bin"),
					denyExact:       f.abs("lib/ld-linux.so.2", "dangling-deny"),
					denyPrefixes:    f.abs("etc/sudoers.d"),
					platformLibDirs: f.abs("lib/x86_64-linux-gnu"),
				}, []string{ok}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			policy, want := tt.setup(f)
			got, _ := mustCollect(t, policy)
			assertSameSet(t, got, want)
		})
	}
}

func TestProtectionFailsClosed(t *testing.T) {
	tests := []struct {
		name     string
		rootOnly bool // false: needs a non-root user to provoke EACCES
		setup    func(f *fixture) *selectionPolicy
	}{
		{
			name: "deny entry is a symlink loop",
			setup: func(f *fixture) *selectionPolicy {
				f.symlink("loop", "loop")
				return &selectionPolicy{denyExact: f.abs("loop")}
			},
		},
		{
			name: "deny entry under a regular file (ENOTDIR)",
			setup: func(f *fixture) *selectionPolicy {
				f.file("plainfile")
				return &selectionPolicy{denyExact: f.abs("plainfile/child")}
			},
		},
		{
			name: "relative deny entry",
			setup: func(*fixture) *selectionPolicy {
				return &selectionPolicy{denyExact: []string{"usr/sbin/sshd"}}
			},
		},
		{
			name: "symlink loop inside denied prefix",
			setup: func(f *fixture) *selectionPolicy {
				f.symlink("loop", "etc/pam.d/loop")
				return &selectionPolicy{denyPrefixes: f.abs("etc/pam.d")}
			},
		},
		{
			name:     "unreadable denied prefix",
			rootOnly: true,
			setup: func(f *fixture) *selectionPolicy {
				f.file("etc/sudoers.d/vagrant")
				f.chmodRestore("etc/sudoers.d", 0)
				return &selectionPolicy{denyPrefixes: f.abs("etc/sudoers.d")}
			},
		},
		{
			name:     "unreadable platform lib dir",
			rootOnly: true,
			setup: func(f *fixture) *selectionPolicy {
				f.file("usr/lib64/libc.so.6")
				f.chmodRestore("usr/lib64", 0)
				return &selectionPolicy{platformLibDirs: f.abs("usr/lib64")}
			},
		},
		{
			name:     "deny entry behind unsearchable dir",
			rootOnly: true,
			setup: func(f *fixture) *selectionPolicy {
				f.file("locked/sshd")
				f.chmodRestore("locked", 0)
				return &selectionPolicy{denyExact: f.abs("locked/sshd")}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.rootOnly {
				skipIfRoot(t)
			}
			f := newFixture(t)
			policy := tt.setup(f)
			// An eligible file exists, so only the protection failure can stop selection.
			f.file("bin/ok")
			policy.scanDirs = f.abs("bin")

			got, _, err := pickRandomBinaries(policy)
			if err == nil {
				t.Fatalf("expected protection error, got selection %q", got)
			}
			if got != nil {
				t.Fatalf("selection returned alongside error: %q", got)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// D. Platform dependencies
// ---------------------------------------------------------------------------

func TestIsPlatformBinary(t *testing.T) {
	f := newFixture(t)
	f.dir("usr/lib64")
	f.dir("usr/lib")
	f.symlink("usr/lib64", "lib64")
	f.symlink("usr/lib", "lib")
	pr, err := buildProtection(&selectionPolicy{platformLibDirs: f.abs("lib64", "usr/lib64", "lib")})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		path string
		want bool
	}{
		{"lib64/ld-linux-x86-64.so.2", true},
		{"usr/lib64/ld-linux-x86-64.so.2", true},
		{"lib/ld-linux.so.2", true},
		{"usr/lib64/libc.so.6", true},
		{"lib64/ld-2.34.so", true},
		{"usr/lib64/ld-2.34.so", true},
		{"lib64/libc-2.34.so", true},
		{"usr/lib64/libc-2.34.so", true},
		{"usr/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2", true}, // Debian/Ubuntu
		{"lib/x86_64-linux-gnu/ld-linux-x86-64.so.2", true},
		// Negatives: unrelated libs, lookalike names, right name in wrong dir.
		{"usr/lib64/libcrypt.so.2", false},
		{"usr/lib64/libcrypto.so.3", false},
		{"usr/lib64/libc.so", false}, // linker script, not the runtime
		{"usr/lib64/libc-client.so.2007", false},
		{"usr/lib64/libcap.so.2", false},
		{"usr/lib64/ld-foo.so", false},
		{"usr/lib64/ld.so.conf", false},
		{"usr/bin/ld-2.34.so", false},
		{"usr/bin/libc.so.6", false},
		{"usr/bin/ld", false},
		{"usr/bin/ldd", false},
		{"usr/lib64/x86_64-linux-gnu-ld", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := pr.isPlatformBinary(f.p(tt.path)); got != tt.want {
				t.Fatalf("isPlatformBinary(%s) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// almaFixture lays out the parts of an AlmaLinux 9 merged-/usr root that the
// default policy cares about, plus some ordinary binaries.
func almaFixture(f *fixture) (ordinary []string) {
	for _, l := range [][2]string{{"usr/bin", "bin"}, {"usr/sbin", "sbin"}, {"usr/lib64", "lib64"}, {"usr/lib", "lib"}} {
		f.dir(l[0])
		f.symlink(l[0], l[1])
	}
	for _, p := range []string{
		"usr/sbin/sshd", "usr/sbin/unix_chkpwd", "usr/sbin/unix_update", "usr/sbin/agetty",
		"usr/bin/bash", "usr/bin/scp", "usr/bin/login", "usr/bin/sudo",
		"usr/lib64/ld-linux-x86-64.so.2", "usr/lib64/libc.so.6",
		"usr/lib/systemd/systemd",
	} {
		f.file(p)
	}
	f.symlink("bash", "usr/bin/sh")
	// Real AlmaLinux 9 links: the only bin entries that resolve outside the bin dirs.
	f.symlink("../lib64/ld-linux-x86-64.so.2", "usr/bin/ld.so")
	f.symlink("../lib/systemd/systemd", "usr/sbin/init")
	f.fileWith("etc/passwd", "root:x:0:0", 0o644)
	f.fileWith("etc/sudoers", "root ALL=(ALL) ALL", 0o440)
	f.fileWith("etc/sudoers.d/vagrant", "vagrant ALL=(ALL) NOPASSWD: ALL", 0o440)
	f.fileWith("etc/pam.d/sshd", "auth include password-auth", 0o644)
	return []string{
		f.file("usr/bin/ls"), f.file("usr/bin/bash2"), f.file("usr/bin/ssh"),
		f.file("usr/sbin/sshd-keygen"), f.file("usr/bin/su"), f.file("usr/bin/python3.9"),
		f.p("usr/lib/systemd/systemd"),
	}
}

func TestDefaultPolicyOnAlmaLinuxLayout(t *testing.T) {
	f := newFixture(t)
	ordinary := almaFixture(f)
	policy := defaultPolicy()
	got, _ := mustCollect(t, rebase(&policy, f.root))
	assertSameSet(t, got, ordinary)
}

func TestDefaultPolicyListsInfrastructure(t *testing.T) {
	p := defaultPolicy()
	for _, must := range []string{
		"/usr/sbin/sshd", "/usr/sbin/unix_chkpwd", "/usr/sbin/unix_update",
		"/usr/bin/bash", "/usr/bin/scp", "/usr/bin/login",
		"/lib64/ld-linux-x86-64.so.2", "/lib64/libc.so.6", "/etc/passwd", "/etc/sudoers",
	} {
		if !slices.Contains(p.denyExact, must) {
			t.Errorf("default denyExact lost %s", must)
		}
	}
	for _, must := range []string{"/etc/pam.d", "/etc/sudoers.d"} {
		if !slices.Contains(p.denyPrefixes, must) {
			t.Errorf("default denyPrefixes lost %s", must)
		}
	}
	for _, must := range []string{"/lib64", "/usr/lib64"} {
		if !slices.Contains(p.platformLibDirs, must) {
			t.Errorf("default platformLibDirs lost %s", must)
		}
	}
}

func TestPlatformLibsExcludedEndToEnd(t *testing.T) {
	f := newFixture(t)
	f.dir("usr/lib64")
	f.symlink("usr/lib64", "lib64")
	for _, n := range []string{"ld-linux-x86-64.so.2", "libc.so.6", "ld-2.34.so", "libc-2.34.so", "libcrypt.so.2"} {
		f.file("usr/lib64/" + n)
		f.symlink("../usr/lib64/"+n, "bin/"+n)
	}
	f.file("usr/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2")
	f.symlink("../usr/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2", "bin/deb-ld")
	// Hard link to the loader under an innocent name; only identity can catch it.
	f.hardlink("usr/lib64/ld-linux-x86-64.so.2", "bin/innocent")

	got, _ := mustCollect(t, &selectionPolicy{
		scanDirs:        f.abs("bin"),
		platformLibDirs: f.abs("lib64"), // noncanonical on purpose
	})
	assertSameSet(t, got, f.abs("usr/lib64/libcrypt.so.2"))
}

// ---------------------------------------------------------------------------
// E. Deduplication
// ---------------------------------------------------------------------------

func TestDeduplication(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *fixture) (policy *selectionPolicy, want []string)
	}{
		{
			name: "duplicate scan dirs",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				return &selectionPolicy{scanDirs: f.abs("bin", "bin")}, []string{f.file("bin/a"), f.file("bin/b")}
			},
		},
		{
			name: "symlinks to the same file",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				a := f.file("bin/a")
				f.symlink("a", "bin/b")
				f.symlink(a, "bin/c")
				return &selectionPolicy{scanDirs: f.abs("bin")}, []string{a}
			},
		},
		{
			name: "parent directory alias",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				x := f.file("usr/bin/x")
				f.symlink("usr/bin", "bin")
				return &selectionPolicy{scanDirs: f.abs("bin", "usr/bin")}, []string{x}
			},
		},
		{
			name: "multiple dirs referencing one file",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				x := f.file("dirA/x")
				f.symlink("../dirA/x", "dirB/y")
				f.symlink(x, "dirC/z")
				return &selectionPolicy{scanDirs: f.abs("dirB", "dirC", "dirA")}, []string{x}
			},
		},
		{
			name: "distinct files with identical names",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				return &selectionPolicy{scanDirs: f.abs("dirA", "dirB")},
					[]string{f.file("dirA/tool"), f.file("dirB/tool")}
			},
		},
		{
			name: "distinct files with identical contents",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				return &selectionPolicy{scanDirs: f.abs("bin")}, []string{
					f.fileWith("bin/one", "same bytes", 0o755),
					f.fileWith("bin/two", "same bytes", 0o755),
				}
			},
		},
		{
			name: "hard-linked aliases collapse to one",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				e2 := f.file("sbin/e2fsck")
				f.hardlink("sbin/e2fsck", "sbin/fsck.ext4")
				f.hardlink("sbin/e2fsck", "other/fsck.ext3")
				return &selectionPolicy{scanDirs: f.abs("sbin", "other")}, []string{e2}
			},
		},
		{
			name: "hard-linked alias of protected file, alias scanned first",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("sbin/unix_chkpwd")
				f.hardlink("sbin/unix_chkpwd", "aaa/innocent")
				ok := f.file("aaa/ok")
				return &selectionPolicy{scanDirs: f.abs("aaa", "sbin"), denyExact: f.abs("sbin/unix_chkpwd")}, []string{ok}
			},
		},
		{
			name: "hard-linked alias of protected file, protected dir not scanned",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("sbin/unix_chkpwd")
				f.hardlink("sbin/unix_chkpwd", "bin/innocent")
				ok := f.file("bin/ok")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyExact: f.abs("sbin/unix_chkpwd")}, []string{ok}
			},
		},
		{
			name: "hard-linked alias of file in denied prefix",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.fileWith("etc/pam.d/sshd", "auth", 0o755)
				f.hardlink("etc/pam.d/sshd", "bin/innocent")
				ok := f.file("bin/ok")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyPrefixes: f.abs("etc/pam.d")}, []string{ok}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			policy, want := tt.setup(f)
			got, _ := mustCollect(t, policy)
			assertNoDuplicates(t, got)
			assertSameSet(t, got, want)
		})
	}
}

// ---------------------------------------------------------------------------
// F. Collector error handling
// ---------------------------------------------------------------------------

func TestCollectorErrorHandling(t *testing.T) {
	tests := []struct {
		name        string
		rootOnly    bool
		setup       func(f *fixture) (policy *selectionPolicy, want []string)
		wantErr     error // errNoCandidates, errAny, or nil
		wantSkipped error // a skipped entry must match this, if set
		quiet       bool  // no skipped entries expected
	}{
		{
			name: "regular files",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				return &selectionPolicy{scanDirs: f.abs("bin")}, []string{f.file("bin/a"), f.file("bin/b")}
			},
			quiet: true,
		},
		{
			name: "subdirectories, links to dirs and special files are ignored quietly",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.dir("bin/subdir")
				f.file("bin/subdir/nested") // non-recursive scan
				f.symlink("subdir", "bin/dirlink")
				f.fifo("bin/fifo")
				return &selectionPolicy{scanDirs: f.abs("bin")}, []string{f.file("bin/a")}
			},
			quiet: true,
		},
		{
			name: "non-executable regular files are ignored",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.fileWith("bin/README", "docs", 0o644)
				return &selectionPolicy{scanDirs: f.abs("bin")}, []string{
					f.file("bin/a"),
					f.fileWith("bin/group-exec", "x", 0o710),
					f.fileWith("bin/other-exec", "x", 0o701),
				}
			},
			quiet: true,
		},
		{
			name: "broken symlinks are skipped and reported",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.symlink("nowhere", "bin/broken")
				return &selectionPolicy{scanDirs: f.abs("bin")}, []string{f.file("bin/a")}
			},
			wantSkipped: errBrokenLink,
		},
		{
			name: "cyclic symlinks are skipped and reported",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.symlink("loop2", "bin/loop1")
				f.symlink("loop1", "bin/loop2")
				return &selectionPolicy{scanDirs: f.abs("bin")}, []string{f.file("bin/a")}
			},
			wantSkipped: errSymlinkLoop,
		},
		{
			name: "eligible and protected together",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("bin/sshd")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyExact: f.abs("bin/sshd")}, []string{f.file("bin/a")}
			},
			quiet: true,
		},
		{
			name: "empty directory",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.dir("bin")
				return &selectionPolicy{scanDirs: f.abs("bin")}, nil
			},
			wantErr: errNoCandidates,
		},
		{
			name: "only protected files",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("bin/sshd")
				return &selectionPolicy{scanDirs: f.abs("bin"), denyExact: f.abs("bin/sshd")}, nil
			},
			wantErr: errNoCandidates,
		},
		{
			name: "missing scan dir alongside a valid one",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				return &selectionPolicy{scanDirs: f.abs("nope", "bin")}, []string{f.file("bin/a")}
			},
			wantSkipped: fs.ErrNotExist,
		},
		{
			name: "only a missing scan dir",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				return &selectionPolicy{scanDirs: f.abs("nope")}, nil
			},
			wantErr: errNoCandidates,
		},
		{
			name: "overlapping directories",
			setup: func(f *fixture) (*selectionPolicy, []string) {
				a := f.file("usr/bin/a")
				b := f.file("usr/sbin/b")
				f.symlink("usr/bin", "bin")
				f.symlink("usr/sbin", "sbin")
				f.symlink("../bin/a", "usr/sbin/a-link")
				return &selectionPolicy{scanDirs: f.abs("usr/bin", "usr/sbin", "sbin", "bin")}, []string{a, b}
			},
			quiet: true,
		},
		{
			name:     "unreadable scan dir is an error",
			rootOnly: true,
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("bin/a")
				f.file("locked/b")
				f.chmodRestore("locked", 0)
				return &selectionPolicy{scanDirs: f.abs("bin", "locked")}, nil
			},
			wantErr: errAny,
		},
		{
			name:     "unexpected per-entry error is skipped and reported",
			rootOnly: true,
			setup: func(f *fixture) (*selectionPolicy, []string) {
				f.file("locked/target")
				f.chmodRestore("locked", 0o600) // readable listing, not searchable
				f.symlink("../locked/target", "bin/through-locked")
				return &selectionPolicy{scanDirs: f.abs("bin")}, []string{f.file("bin/a")}
			},
			wantSkipped: fs.ErrPermission,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.rootOnly {
				skipIfRoot(t)
			}
			f := newFixture(t)
			policy, want := tt.setup(f)
			got, skipped, err := collectCandidates(policy)
			switch {
			case tt.wantErr == errAny:
				if err == nil || errors.Is(err, errNoCandidates) {
					t.Fatalf("error = %v, want a filesystem error", err)
				}
				return
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
				return
			case err != nil:
				t.Fatalf("collectCandidates: %v", err)
			}
			assertSameSet(t, got, want)
			if tt.quiet && len(skipped) != 0 {
				t.Fatalf("unexpected skipped entries: %v", skipped)
			}
			if tt.wantSkipped != nil && !hasErr(skipped, tt.wantSkipped) {
				t.Fatalf("skipped = %v, want one matching %v", skipped, tt.wantSkipped)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// G. Random selection
// ---------------------------------------------------------------------------

func TestPickRandomBinariesSelectionSizes(t *testing.T) {
	for _, n := range []int{0, 1, 14, 15, 16, 19, 20, 21, 100} {
		t.Run("pool="+strconv.Itoa(n), func(t *testing.T) {
			f := newFixture(t)
			f.dir("bin")
			pool := make([]string, n)
			for i := range pool {
				pool[i] = f.file("bin/tool" + strconv.Itoa(i))
			}
			// Noise that must never be selected.
			f.file("bin/sshd")
			f.symlink("tool0", "bin/alias-of-tool0")
			f.symlink("nowhere", "bin/broken")
			f.fileWith("bin/notes.txt", "x", 0o644)
			policy := &selectionPolicy{scanDirs: f.abs("bin"), denyExact: f.abs("bin/sshd")}

			if n == 0 {
				got, _, err := pickRandomBinaries(policy)
				if !errors.Is(err, errNoCandidates) || got != nil {
					t.Fatalf("got %q, %v; want nil, errNoCandidates", got, err)
				}
				return
			}
			lo, hi := min(minSelected, n), min(maxSelected, n)
			// Repetition widens coverage of random outcomes; every assertion holds for
			// every valid outcome, so this cannot flake.
			for range 25 {
				got, _, err := pickRandomBinaries(policy)
				if err != nil {
					t.Fatal(err)
				}
				if len(got) < lo || len(got) > hi {
					t.Fatalf("selected %d, want %d..%d", len(got), lo, hi)
				}
				assertNoDuplicates(t, got)
				for _, p := range got {
					if !slices.Contains(pool, p) {
						t.Fatalf("selected %q not in eligible pool", p)
					}
				}
			}
		})
	}
}

func TestSelectRandomLeavesPoolIntact(t *testing.T) {
	pool := []string{"a", "b", "c", "d"}
	orig := slices.Clone(pool)
	if _, err := selectRandom(pool, 1, 2); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pool, orig) {
		t.Fatalf("pool mutated: %q", pool)
	}
	if _, err := selectRandom(pool, 3, 2); err == nil {
		t.Fatal("invalid range accepted")
	}
}

// ---------------------------------------------------------------------------
// H. Random helpers
// ---------------------------------------------------------------------------

func TestRandIntInclusive(t *testing.T) {
	tests := []struct {
		low, high int
		wantErr   bool
	}{
		{15, 20, false},
		{7, 7, false},
		{-3, 3, false},
		{0, 1, false},
		{5, 4, true},
		{0, -1, true},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.low)+".."+strconv.Itoa(tt.high), func(t *testing.T) {
			for range 200 {
				got, err := randIntInclusive(tt.low, tt.high)
				if tt.wantErr {
					if err == nil {
						t.Fatalf("randIntInclusive(%d, %d) = %d, want error", tt.low, tt.high, got)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if got < tt.low || got > tt.high {
					t.Fatalf("randIntInclusive(%d, %d) = %d out of range", tt.low, tt.high, got)
				}
			}
		})
	}
}

func TestShuffleStringsCrypto(t *testing.T) {
	many := make([]string, 50)
	for i := range many {
		many[i] = "s" + strconv.Itoa(i)
	}
	tests := []struct {
		name string
		in   []string
	}{
		{"nil", nil},
		{"empty", []string{}},
		{"single", []string{"only"}},
		{"two", []string{"a", "b"}},
		{"duplicates", []string{"x", "x", "y"}},
		{"fifty", many},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := slices.Clone(tt.in)
			if err := shuffleStringsCrypto(a); err != nil {
				t.Fatal(err)
			}
			if len(a) != len(tt.in) {
				t.Fatalf("length changed: %d -> %d", len(tt.in), len(a))
			}
			want := slices.Clone(tt.in)
			slices.Sort(a)
			slices.Sort(want)
			if !slices.Equal(a, want) {
				t.Fatalf("elements changed: %q -> %q", want, a)
			}
		})
	}
}
