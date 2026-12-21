// Package library provides utility functions for file selection.
// It includes functionality to pick random binaries from common system directories.
package library

import (
	cryptorand "crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// Number of files PickRandomBinaries returns, clamped to the eligible pool size.
const (
	minSelected = 15
	maxSelected = 20
)

// selectionPolicy says where candidates come from and what must never be chosen.
// Paths may be noncanonical (e.g. /lib64 on a merged-/usr system); they are resolved
// once per selection by buildProtection. Tests inject their own policy.
type selectionPolicy struct {
	// scanDirs are read non-recursively for candidates.
	scanDirs []string
	// denyExact files are protected by path (as written and canonical) and by inode.
	denyExact []string
	// denyPrefixes are directories whose contents are protected, including the
	// targets of symlinks inside them and hard-linked aliases of their files.
	denyPrefixes []string
	// platformLibDirs hold the dynamic loader and glibc; versioned names matched by
	// platformLibName inside them are protected (see isPlatformBinary).
	platformLibDirs []string
}

// defaultPolicy is the testenv (AlmaLinux 9, merged /usr) policy.
//
// The exact denylist is the lab's control plane, not a list of "important" tools:
// each entry is something whose corruption cuts off the monitor, Vagrant, the console
// or the candidate's route to root. Ordinary admin tools stay fair game.
func defaultPolicy() selectionPolicy {
	return selectionPolicy{
		scanDirs: []string{"/usr/bin", "/usr/sbin", "/sbin", "/bin"},
		denyExact: []string{
			// Dynamic loader(s); /usr/bin/ld.so links to the 64-bit one on AlmaLinux 9.
			"/lib64/ld-linux-x86-64.so.2",
			"/lib/ld-linux.so.2", // 32-bit interpreter, if present
			// C runtime (glibc)
			"/lib64/libc.so.6",
			// Auth config
			"/etc/passwd",
			"/etc/sudoers",
			// Monitor + Vagrant SSH: sshd re-execs itself per connection; root and
			// vagrant log in with /bin/bash, which also runs the remote command.
			"/usr/sbin/sshd",
			"/usr/bin/bash",
			// pam_unix helpers: corrupting unix_chkpwd killed monitor SSH, Vagrant SSH
			// and console login (the incident behind this file).
			"/usr/sbin/unix_chkpwd",
			"/usr/sbin/unix_update",
			// Legacy-protocol scp server side (scp -O) used to deliver the break.
			"/usr/bin/scp",
			// Console login: getty@/serial-getty@ run /sbin/agetty, which execs login.
			"/usr/sbin/agetty",
			"/usr/bin/login",
			// Vagrant runs privileged provisioning through sudo, and it is the
			// candidate's only route to root from the vagrant user.
			"/usr/bin/sudo",
		},
		denyPrefixes: []string{
			// PAM stack & sudo includes
			"/etc/pam.d",
			"/etc/sudoers.d",
		},
		platformLibDirs: []string{
			"/lib64", "/usr/lib64", "/lib", "/usr/lib",
			// Debian/Ubuntu multiarch
			"/lib/x86_64-linux-gnu", "/usr/lib/x86_64-linux-gnu",
		},
	}
}

// platformLibName matches dynamic loader and glibc file names: ld-linux-x86-64.so.2,
// ld-linux.so.2, ld-2.34.so, libc.so.6, libc-2.34.so. It is only applied inside a
// platform library directory, so unrelated names like ld-foo.so or libc-client.so
// stay eligible.
var platformLibName = regexp.MustCompile(
	`^(?:ld-linux(?:-[a-z0-9_]+(?:-[a-z0-9_]+)*)?\.so\.\d+|ld-\d+\.\d+\.so|libc\.so\.\d+|libc-\d+\.\d+\.so)$`,
)

// debianLoaderSuffix keeps the cross-distro (Debian/Ubuntu) loader protected wherever
// the multiarch directory lives.
const debianLoaderSuffix = "/x86_64-linux-gnu/ld-linux-x86-64.so.2"

// Classes of entries the collector skips. Any other error is unexpected and is
// reported; every failure excludes the entry, none admits it. Regular files without
// an execute bit are also skipped (silently): the command_integrity check only
// validates executables, so corrupting one would go undetected.
var (
	// errNotRegular: directories, symlinks to directories, devices, FIFOs, sockets.
	errNotRegular = errors.New("not a regular file")
	// errBrokenLink: a symlink (possibly in a parent directory) whose target is missing.
	errBrokenLink = errors.New("broken symbolic link")
	// errSymlinkLoop: a cyclic symlink chain.
	errSymlinkLoop = errors.New("symbolic link loop")
	// errNoCandidates: nothing eligible after filtering.
	errNoCandidates = errors.New("no candidate files found in target directories")
)

// fileID is a filesystem identity. CorruptFile writes in place, so every hard-linked
// name of an inode is affected: identity, not path, is what must be protected and
// de-duplicated.
type fileID struct {
	dev, ino uint64
}

func identityOf(fi os.FileInfo) (fileID, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, fmt.Errorf("no device/inode for %s", fi.Name())
	}
	return fileID{dev: st.Dev, ino: st.Ino}, nil
}

// protection is a selectionPolicy resolved against the live filesystem.
type protection struct {
	paths    map[string]struct{} // denied files, as written and canonical
	ids      map[fileID]string   // denied inodes -> the path that denied them
	prefixes []string            // denied directories, as written and canonical
	libDirs  map[string]struct{} // platform library directories, as written and canonical
}

// buildProtection resolves the policy's denylists once. Entries that do not exist are
// skipped (optional, platform-specific paths); any other failure is returned, because
// losing a protection silently could let the break take down the lab.
func buildProtection(p *selectionPolicy) (*protection, error) {
	pr := &protection{
		paths:   make(map[string]struct{}),
		ids:     make(map[fileID]string),
		libDirs: make(map[string]struct{}),
	}
	for _, path := range p.denyExact {
		if err := pr.addExact(path); err != nil {
			return nil, err
		}
	}
	for _, dir := range p.denyPrefixes {
		if err := pr.addPrefix(dir); err != nil {
			return nil, err
		}
	}
	for _, dir := range p.platformLibDirs {
		if err := pr.addPlatformLibDir(dir); err != nil {
			return nil, err
		}
	}
	return pr, nil
}

// canonicalProtected cleans path and resolves it. ok is false when the path does
// not exist (nothing to resolve); err is set for every other failure.
func canonicalProtected(path string) (clean, canonical string, ok bool, err error) {
	clean = filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return clean, "", false, fmt.Errorf("protected path is not absolute: %s", path)
	}
	canonical, err = filepath.EvalSymlinks(clean)
	if errors.Is(err, fs.ErrNotExist) {
		return clean, "", false, nil
	}
	if err != nil {
		return clean, "", false, fmt.Errorf("resolve protected path %s: %w", clean, err)
	}
	return clean, canonical, true, nil
}

// protectFile records canonical (already resolved) and its inode.
func (pr *protection) protectFile(canonical, reason string) error {
	fi, err := os.Stat(canonical)
	if err != nil {
		return fmt.Errorf("stat protected path %s: %w", canonical, err)
	}
	id, err := identityOf(fi)
	if err != nil {
		return err
	}
	pr.paths[canonical] = struct{}{}
	pr.ids[id] = reason
	return nil
}

func (pr *protection) addExact(path string) error {
	clean, canonical, ok, err := canonicalProtected(path)
	if err != nil {
		return err
	}
	pr.paths[clean] = struct{}{}
	if !ok {
		return nil
	}
	return pr.protectFile(canonical, clean)
}

func (pr *protection) addPrefix(dir string) error {
	clean, canonical, ok, err := canonicalProtected(dir)
	if err != nil {
		return err
	}
	pr.prefixes = append(pr.prefixes, clean)
	if !ok {
		return nil
	}
	if canonical != clean {
		pr.prefixes = append(pr.prefixes, canonical)
	}
	// Protect the inodes inside too (hard-linked aliases), and follow symlinks out of
	// the directory: on EL9 /etc/pam.d/system-auth -> /etc/authselect/system-auth.
	return filepath.WalkDir(canonical, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return fmt.Errorf("walk protected dir %s: %w", canonical, werr)
		}
		if d.IsDir() {
			return nil
		}
		_, target, exists, rerr := canonicalProtected(p)
		if rerr != nil || !exists {
			return rerr // dangling symlinks inside protect nothing
		}
		fi, serr := os.Stat(target)
		if serr != nil {
			return fmt.Errorf("stat protected path %s: %w", target, serr)
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		return pr.protectFile(target, p)
	})
}

func (pr *protection) addPlatformLibDir(dir string) error {
	clean, canonical, ok, err := canonicalProtected(dir)
	if err != nil {
		return err
	}
	pr.libDirs[clean] = struct{}{}
	if !ok {
		return nil
	}
	pr.libDirs[canonical] = struct{}{}
	entries, err := os.ReadDir(canonical)
	if err != nil {
		return fmt.Errorf("read platform lib dir %s: %w", canonical, err)
	}
	// Protect the inodes of loader/glibc files so a hard link elsewhere cannot alias them.
	for _, e := range entries {
		if !platformLibName.MatchString(e.Name()) {
			continue
		}
		_, target, exists, rerr := canonicalProtected(filepath.Join(canonical, e.Name()))
		if rerr != nil {
			return rerr
		}
		if exists {
			if err := pr.protectFile(target, filepath.Join(clean, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// withinDir reports whether path is dir or lies under it, respecting path-component
// boundaries (/etc/pam.d does not contain /etc/pam.d.bak/x).
func withinDir(path, dir string) bool {
	if dir == "/" {
		return true
	}
	return path == dir || strings.HasPrefix(path, dir+"/")
}

// isPlatformBinary reports whether path is a dynamic loader or glibc file.
func (pr *protection) isPlatformBinary(path string) bool {
	if strings.HasSuffix(path, debianLoaderSuffix) {
		return true
	}
	if _, ok := pr.libDirs[filepath.Dir(path)]; !ok {
		return false
	}
	return platformLibName.MatchString(filepath.Base(path))
}

// protectsPath applies the path-based rules (exact, prefix, platform) to one path.
func (pr *protection) protectsPath(path string) bool {
	path = filepath.Clean(path)
	if _, ok := pr.paths[path]; ok {
		return true
	}
	for _, dir := range pr.prefixes {
		if withinDir(path, dir) {
			return true
		}
	}
	return pr.isPlatformBinary(path)
}

// protects reports whether a candidate, found at original and resolving to canonical
// with identity id, is off limits.
func (pr *protection) protects(original, canonical string, id fileID) bool {
	if _, ok := pr.ids[id]; ok {
		return true
	}
	return pr.protectsPath(original) || pr.protectsPath(canonical)
}

// resolveRegularTarget resolves an absolute path (symlinks in the final component and
// in parent directories) to its canonical path, and requires a regular file there.
// The returned info describes the canonical file. Errors wrap errNotRegular,
// errBrokenLink, errSymlinkLoop or fs.ErrNotExist when they apply.
func resolveRegularTarget(startPath string) (canonical string, info os.FileInfo, err error) {
	if !filepath.IsAbs(startPath) {
		return "", nil, fmt.Errorf("path is not absolute: %s", startPath)
	}
	// Classify with the kernel first: EvalSymlinks reports loops as a plain string error.
	fi, err := os.Stat(startPath)
	switch {
	case errors.Is(err, syscall.ELOOP):
		return "", nil, fmt.Errorf("%s: %w", startPath, errSymlinkLoop)
	case errors.Is(err, fs.ErrNotExist):
		if _, lerr := os.Lstat(startPath); lerr == nil {
			return "", nil, fmt.Errorf("%s: %w", startPath, errBrokenLink)
		}
		return "", nil, fmt.Errorf("stat %s: %w", startPath, err)
	case err != nil:
		return "", nil, fmt.Errorf("stat %s: %w", startPath, err)
	}
	if !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s (mode %s): %w", startPath, fi.Mode().Type(), errNotRegular)
	}

	resolvedPath, err := filepath.EvalSymlinks(startPath)
	if err != nil {
		return "", nil, fmt.Errorf("resolve symlinks %s: %w", startPath, err)
	}
	// Stat the canonical path again so the identity matches the path we return.
	fi, err = os.Stat(resolvedPath)
	if err != nil {
		return "", nil, fmt.Errorf("stat %s: %w", resolvedPath, err)
	}
	if !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s: %w", resolvedPath, errNotRegular)
	}
	return resolvedPath, fi, nil
}

// candidatePool accumulates unique, unprotected, eligible files across scan dirs.
type candidatePool struct {
	prot    *protection
	seen    map[fileID]struct{}
	paths   []string
	skipped []error // broken/cyclic links and unexpected per-entry failures, for logging
}

func newCandidatePool(prot *protection) *candidatePool {
	return &candidatePool{prot: prot, seen: make(map[fileID]struct{})}
}

// consider evaluates one directory entry. Ineligible entries are dropped; broken or
// cyclic links and unexpected errors are dropped and recorded. Nothing that fails
// a check is ever admitted.
func (cp *candidatePool) consider(candidatePath string) {
	resolved, fi, err := resolveRegularTarget(candidatePath)
	if err != nil {
		if !errors.Is(err, errNotRegular) {
			cp.skipped = append(cp.skipped, err)
		}
		return
	}
	id, err := identityOf(fi)
	if err != nil {
		cp.skipped = append(cp.skipped, err)
		return
	}
	if _, dup := cp.seen[id]; dup {
		return // same file via another name, symlink, parent alias or hard link
	}
	cp.seen[id] = struct{}{}
	if cp.prot.protects(candidatePath, resolved, id) {
		return
	}
	if fi.Mode().Perm()&0o111 == 0 {
		return // not executable: see the error-class comment above
	}
	cp.paths = append(cp.paths, resolved)
}

// collectDir scans one directory (non-recursively). A missing directory is recorded
// and skipped; any other failure to read it is returned.
func (cp *candidatePool) collectDir(directory string) error {
	dirEntries, err := os.ReadDir(directory)
	if errors.Is(err, fs.ErrNotExist) {
		cp.skipped = append(cp.skipped, fmt.Errorf("scan dir %s: %w", directory, err))
		return nil
	}
	if err != nil {
		return fmt.Errorf("read dir %s: %w", directory, err)
	}
	for _, entry := range dirEntries {
		cp.consider(filepath.Join(directory, entry.Name()))
	}
	return nil
}

// collectCandidates returns the eligible pool for policy plus the skipped-entry report.
func collectCandidates(policy *selectionPolicy) (paths []string, skipped []error, err error) {
	prot, err := buildProtection(policy)
	if err != nil {
		return nil, nil, fmt.Errorf("establish protections: %w", err)
	}
	cp := newCandidatePool(prot)
	for _, dir := range policy.scanDirs {
		if err := cp.collectDir(dir); err != nil {
			return nil, cp.skipped, fmt.Errorf("collector: %w", err)
		}
	}
	if len(cp.paths) == 0 {
		return nil, cp.skipped, errNoCandidates
	}
	return cp.paths, cp.skipped, nil
}

// selectRandom returns a crypto-shuffled sample of pool sized in [low, high], clamped
// to len(pool). pool is not modified.
func selectRandom(pool []string, low, high int) ([]string, error) {
	k, err := randIntInclusive(low, high)
	if err != nil {
		return nil, fmt.Errorf("rng failure: %w", err)
	}
	k = min(k, len(pool))
	shuffled := append([]string(nil), pool...)
	if err := shuffleStringsCrypto(shuffled); err != nil {
		return nil, fmt.Errorf("shuffle: %w", err)
	}
	return shuffled[:k], nil
}

func pickRandomBinaries(policy *selectionPolicy) (files []string, skipped []error, err error) {
	pool, skipped, err := collectCandidates(policy)
	if err != nil {
		return nil, skipped, err
	}
	files, err = selectRandom(pool, minSelected, maxSelected)
	return files, skipped, err
}

// PickRandomBinaries selects between 15 and 20 unique executable files reachable
// from /usr/bin, /usr/sbin, /sbin and /bin, returned as canonical paths (symlinks
// resolved, hard links collapsed). Lab infrastructure (loader, glibc, SSH, PAM,
// console login, sudo) is never returned. Skipped entries are logged to stderr.
func PickRandomBinaries() ([]string, error) {
	policy := defaultPolicy()
	files, skipped, err := pickRandomBinaries(&policy)
	for _, s := range skipped {
		log.Printf("file selector: skipped %v", s)
	}
	return files, err
}

// randIntInclusive returns a cryptographically-strong random int in [low, high].
func randIntInclusive(low, high int) (int, error) {
	if high < low {
		return 0, fmt.Errorf("invalid range %d..%d", low, high)
	}
	span := high - low + 1
	nBig, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(span)))
	if err != nil {
		return 0, err
	}
	return low + int(nBig.Int64()), nil
}

// shuffleStringsCrypto shuffles a slice of strings in place using crypto/rand.
func shuffleStringsCrypto(a []string) error {
	for i := len(a) - 1; i > 0; i-- {
		r, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return err
		}
		j := int(r.Int64())
		a[i], a[j] = a[j], a[i]
	}
	return nil
}
