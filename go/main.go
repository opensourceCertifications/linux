// Description: The chaos monitor. It periodically picks a break from ./breaks/{cheap,expensive},
// compiles it with per-run settings baked in (monitor IP, report port, a fresh NaCl public key),
// copies it to the testenv VM over SSH, runs it, and listens for the break's encrypted reports
// (init, chaos_report, error, general, operation_complete). Reports go to stdout and
// /tmp/chaos_reports.log. It also runs the fake NTP server used by the expensive time break.
// Use -break <tier>/<name> to run one specific break once and exit.
package main

import (
	"bufio"
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	//	"golang.org/x/crypto/ssh"
	mon "chaos-agent/library/monitor"
	cryptohelpers "chaos-agent/library/ssh"
	datatypes "chaos-agent/library/types"

	"golang.org/x/crypto/nacl/box"
	// "modernc.org/libc/sys/random"
)

var (
	activeTokens = make(map[string]bool)
	tokenMutex   sync.Mutex
)

func manageToken(token, action string) error {
	tokenMutex.Lock()
	defer tokenMutex.Unlock()

	switch action {
	case "add":
		if activeTokens[token] {
			return fmt.Errorf("token %s already exists", token)
		}
		activeTokens[token] = true
	case "subtract":
		if !activeTokens[token] {
			return fmt.Errorf("token %s does not exist", token)
		}
		delete(activeTokens, token)
	default:
		return fmt.Errorf("unknown action: %s", action)
	}
	return nil
}

func getActiveTokenCount() int {
	tokenMutex.Lock()
	defer tokenMutex.Unlock()
	return len(activeTokens)
}

// scp the binary to the remote host using SSH config
func scpUsingSSHConfig(ctx context.Context, host, localPath, remotePath string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg := filepath.Join(home, ".ssh", "config")

	scpBin, err := exec.LookPath("scp")
	if err != nil {
		return err
	}

	// #nosec G204 -- arguments are not user-controlled; exec.Command does not use a shell
	cmd := exec.CommandContext(ctx, scpBin,
		"-F", cfg,
		localPath,
		fmt.Sprintf("%s:%s", host, remotePath),
	)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// run a remote command using SSH config
func runRemote(ctx context.Context, host, remoteCmd string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg := filepath.Join(home, ".ssh", "config")

	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return err
	}

	// #nosec G204 -- arguments are not user-controlled; exec.Command does not use a shell
	cmd := exec.CommandContext(ctx, sshBin,
		"-F", cfg,
		"-o", "BatchMode=yes",
		host,
		"--",
		remoteCmd,
	)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func pickRandomFile(dir string) (string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*", "*.go"))
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", fmt.Errorf("no .go files found in %s", dir)
	}
	///mathrand.Seed(time.Now().UnixNano())
	n := big.NewInt(int64(len(files)))
	r, err := crand.Int(crand.Reader, n)
	if err != nil {
		return "", fmt.Errorf("failed to generate random index: %w", err)
	}
	return files[r.Int64()], nil
}

var breakNameRE = regexp.MustCompile(`^(cheap|expensive)/[A-Za-z0-9_-]+$`)

// resolveBreak turns a -break value such as "cheap/file_swap" (also accepted:
// "breaks/cheap/file_swap", a trailing "/", or the .go file itself) into the
// break's source file, following the one-.go-file-per-directory convention.
func resolveBreak(name string) (string, error) {
	n := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(name)), "breaks/")
	if strings.HasSuffix(n, ".go") {
		n = filepath.ToSlash(filepath.Dir(n))
	}
	if !breakNameRE.MatchString(n) {
		return "", fmt.Errorf("invalid break %q: want <cheap|expensive>/<name>; available: %s", name, availableBreaks())
	}
	files, err := filepath.Glob(filepath.Join("breaks", n, "*.go"))
	if err != nil {
		return "", err
	}
	if len(files) != 1 {
		return "", fmt.Errorf("break %q: expected exactly one .go file in breaks/%s, found %d; available: %s",
			name, n, len(files), availableBreaks())
	}
	return files[0], nil
}

// availableBreaks lists every break as "<tier>/<name>", for error messages.
func availableBreaks() string {
	files, _ := filepath.Glob(filepath.Join("breaks", "*", "*", "*.go"))
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, strings.TrimPrefix(filepath.ToSlash(filepath.Dir(f)), "breaks/"))
	}
	if len(names) == 0 {
		return "(none found; run from the go/ directory)"
	}
	return strings.Join(names, ", ")
}

func setupListener(portHint int) (net.Listener, int, error) {
	// 0.0.0.0 means “listen on all IPv4 interfaces”
	addr := net.JoinHostPort("0.0.0.0", strconv.Itoa(portHint)) // portHint usually 0
	fmt.Println("BIND ADDRESS:", addr)

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to open listener on %s: %w", addr, err)
	}

	port := listener.Addr().(*net.TCPAddr).Port
	return listener, port, nil
}

// func handleConn(c net.Conn) {
//	defer func() {
//		if err := c.Close(); err != nil {
//			log.Printf("error closing connection from %s: %v",
//				c.RemoteAddr(), err)
//		}
//	}()
//
//	from := c.RemoteAddr().String()
//	fmt.Printf("\n--- BEGIN message stream from %s ---\n", from)
//
//	// Copy whatever the client sends straight to stdout until it closes the connection.
//	_, _ = io.Copy(os.Stdout, c)
//
//	fmt.Printf("\n--- END message stream from %s ---\n", from)
//}

func parseKey32(b64 string) (*[32]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("base64 decode key: %w", err)
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("key must be 32 bytes, got %d", len(raw))
	}
	var k [32]byte
	copy(k[:], raw)
	return &k, nil
}

func readAndDecryptMessage(c net.Conn, pub, priv *[32]byte) (string, error) {
	defer func() {
		if err := c.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "error closing connection: %v\n", err)
		}
	}()

	r := bufio.NewReader(c)

	for {
		// 1) Read 4-byte length prefix
		var lenBuf [4]byte
		_, err := io.ReadFull(r, lenBuf[:])
		if err != nil {
			if errors.Is(err, io.EOF) {
				return "", fmt.Errorf("read length error from %s: %v", c.RemoteAddr(), err)
			}
		}

		n := binary.BigEndian.Uint32(lenBuf[:])
		if n == 0 || n > 4*1024*1024 {
			return "", fmt.Errorf("bad frame length %d from %s", n, c.RemoteAddr())
		}

		// 2) Read payload bytes (base64 + "\n")
		payload := make([]byte, n)
		_, err = io.ReadFull(r, payload)
		if err != nil {
			return "", fmt.Errorf("read payload error from %s: %v", c.RemoteAddr(), err)
		}

		payload = bytes.TrimSpace(payload) // removes trailing "\n"

		// 3) Decode base64 -> ciphertext
		ct, err := base64.StdEncoding.DecodeString(string(payload))
		if err != nil {
			log.Printf("bad base64 from %s: %v", c.RemoteAddr(), err)
			continue
		}

		// 4) Decrypt
		pt, ok := box.OpenAnonymous(nil, ct, pub, priv)
		if !ok {
			log.Printf("decrypt failed from %s", c.RemoteAddr())
			continue
		}

		// handleChaosMessage closes conn internally (you already defer there).
		return strings.TrimSpace(string(pt)), nil
	}
}

func acceptLoop(listener net.Listener, pubB64, privB64 string) error {
	pub, err := parseKey32(pubB64)
	if err != nil {
		return err
	}
	priv, err := parseKey32(privB64)
	if err != nil {
		return err
	}
	fmt.Println("Waiting for incoming connections...")

	timeout := 30 * time.Second
	connAccepted := make(chan struct{})
	exit := make(chan struct{})

	go startAcceptLoopTimer(listener, timeout, connAccepted, exit)

	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			log.Printf("accept error: %v", err)
			continue
		}
		connAccepted <- struct{}{}
		shouldExit := handleConnection(conn, pub, priv)
		if shouldExit {
			fmt.Println("✅ Operation completed successfully, exiting listener.")
			close(exit)
			return nil
		}
	}
}

func startAcceptLoopTimer(listener net.Listener, timeout time.Duration, connAccepted, exit <-chan struct{}) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			fmt.Println("⏰ No messages received in 30 seconds, closing listener.")
			if err := listener.Close(); err != nil {
				fmt.Fprintf(os.Stderr, "error closing connection: %v\n", err)
			}
			return
		case <-connAccepted:
			if !timer.Stop() {
				<-timer.C
			}
			timer.Reset(timeout)
		case <-exit:
			return
		}
	}
}

func handleConnection(conn net.Conn, pub, priv *[32]byte) bool {
	decryptedConn, err := readAndDecryptMessage(conn, pub, priv)
	if err != nil {
		log.Printf("readAndDecryptMessage error: %v", err)
		return false
	}
	return handleChaosMessage(decryptedConn)
}

func compileChaosBinary(ctx context.Context, sourcePath, monitorIP string, port int, encryptionKey string) (string, error) {
	outputPath := "/tmp/break_tool" // fixed path; scp copies it to the same path on testenv
	// ldflags is split on spaces by the go tool, so only a plain IP may go into it
	// (MONITOR_ADDRESS comes from the environment).
	if net.ParseIP(monitorIP) == nil {
		return "", fmt.Errorf("refusing to build: monitor address %q is not an IP address", monitorIP)
	}
	ldflags := fmt.Sprintf(
		"-X=main.MonitorIP=%s -X=main.MonitorPortStr=%s -X=main.EncryptionKey=%s",
		monitorIP, strconv.Itoa(port), encryptionKey,
	)

	// Guardrail 1: only build files under ./breaks and with .go extension
	absSrc, err := filepath.Abs(sourcePath)
	if err != nil {
		return "", fmt.Errorf("abs source: %w", err)
	}
	breaksDir, err := filepath.Abs("breaks")
	if err != nil {
		return "", fmt.Errorf("abs breaks: %w", err)
	}
	if filepath.Ext(absSrc) != ".go" || !strings.HasPrefix(absSrc, breaksDir+string(os.PathSeparator)) {
		return "", fmt.Errorf("refusing to build untrusted source path: %q", absSrc)
	}

	// Guardrail 2: resolve the go tool explicitly
	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("go tool not found: %w", err)
	}

	// Optional: timeout so builds can’t hang this ephemeral service
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	// #nosec G204 G702 -- argv validated: source restricted to ./breaks/*.go, monitorIP parsed as an IP,
	// port is an int, key is base64; explicit tool path; no shell used
	cmd := exec.CommandContext(ctx, goBin, "build", "-o", outputPath, "-ldflags", ldflags, absSrc)

	// Guardrail 3: explicit env (avoid inherited GOFLAGS/-toolexec/etc.)
	cmd.Env = []string{
		"GOOS=linux",
		"GOARCH=amd64",
		"CGO_ENABLED=0",
		"HOME=/tmp",
		// clear potentially dangerous vars
		"GOFLAGS=",
		"GOTOOLCHAIN=local",
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("failed to compile chaos binary: %w", err)
	}
	return outputPath, nil
}

// nolint:cyclop // TODO: split into small handlers (general, report, variable, opComplete)
func handleChaosMessage(plaintext string) bool {
	// Step 1: Decode JSON
	var msg datatypes.ChaosMessage
	if err := json.Unmarshal([]byte(plaintext), &msg); err != nil {
		fmt.Printf("⚠️ Invalid JSON after decryption: %s\n", plaintext)
		return false // can't proceed safely
	}

	// Step 3: Handle based on status
	switch msg.Status {
	case "init":
		fmt.Printf("🚀 Init message received: %s\n", msg.Message)
		if err := manageToken(msg.Token, "add"); err != nil {
			fmt.Printf("Error checking token: %v\n", err)
		}
		return false
	case "operation_complete":
		fmt.Printf("Operation_complete: %s\n", msg.Token)
		if err := manageToken(msg.Token, "subtract"); err != nil {
			fmt.Printf("Error checking token: %v\n", err)
		}
		// If no more active tokens, tell listener to exit
		if getActiveTokenCount() == 0 {
			return true
		}
		return false

	case "chaos_report", "error":
		fmt.Printf("🐛 Chaos Report: %s\n", msg.Message)
		logPath := "/tmp/chaos_reports.log"
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Printf("log open error: %v\n", err)
			return false
		}
		if _, err := f.Write(append([]byte(plaintext), '\n')); err != nil {
			fmt.Printf("log write error: %v\n", err)
		}
		_ = f.Close()
		return false

	case "general":
		fmt.Printf("📢 General: %s\n", msg.Message)
		return false

	default:
		fmt.Printf("⚠️ Unknown message type: %s\n", msg.Status)
		return false
	}
}

// runChaosCycle runs one randomly chosen break from breaksDir.
func runChaosCycle(ctx context.Context, breaksDir string) {
	scriptPath, err := pickRandomFile(breaksDir)
	if err != nil {
		log.Printf("Failed to pick test file: %v", err)
		return
	}
	runBreak(ctx, scriptPath)
}

// runBreak compiles one break, ships it to testenv, runs it, and waits for its reports.
// Cancelling ctx (Ctrl-C) closes the listener and kills scp/ssh, so it returns promptly.
func runBreak(ctx context.Context, scriptPath string) {
	fmt.Printf("🎯 Selected test script: %s\n", scriptPath)

	publicKey, privatKey, err := cryptohelpers.GenerateKeys()
	if err != nil {
		log.Printf("Failed to generate keys: %s", err)
		return
	}
	fmt.Println("PRIVATE KEY:\n", string(privatKey))
	fmt.Println("PUBLIC KEY:\n", string(publicKey))

	monitorAddr := os.Getenv("MONITOR_ADDRESS")
	if monitorAddr == "" {
		log.Printf("MONITOR_ADDRESS not set")
		return
	}

	port, wait, closeListener, err := startReportListener(ctx, publicKey, privatKey)
	if err != nil {
		log.Printf("Failed to setup listener: %s", err)
		return
	}
	defer closeListener()

	localBin, err := compileChaosBinary(ctx, scriptPath, monitorAddr, port, publicKey)
	if err != nil {
		log.Printf("error when compling binary: %s", err)
		return
	}
	fmt.Println("COMPILED BINARY AT:", localBin)

	const remoteBin = "/tmp/break_tool"

	if err := scpUsingSSHConfig(ctx, "testenv", localBin, remoteBin); err != nil {
		log.Printf("scp failed: %v", err)
		return
	}

	start := time.Now()
	if err := runRemote(ctx, "testenv", remoteBin); err != nil {
		log.Printf("remote run failed: %v", err)
		return
	}
	log.Printf("remote run finished in %s", time.Since(start))

	// Wait for the accept loop to finish (operation_complete, 30 s idle timeout, or Ctrl-C).
	wait()
}

// startReportListener opens the TCP listener the break reports to and starts the accept loop.
// wait blocks until the loop ends; closeListener (also triggered by ctx cancellation) stops it.
func startReportListener(ctx context.Context, pub, priv string) (port int, wait, closeListener func(), err error) {
	listener, port, err := setupListener(0)
	if err != nil {
		return 0, nil, nil, err
	}
	var once sync.Once
	closeListener = func() {
		once.Do(func() {
			if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				fmt.Fprintf(os.Stderr, "error closing listener: %v\n", err)
			}
		})
	}
	loopDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			closeListener()
		case <-loopDone:
		}
	}()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(loopDone)
		if err := acceptLoop(listener, pub, priv); err != nil {
			log.Printf("accept loop stopped: %v", err)
		}
	}()

	fmt.Println("LISTENING ON PORT:", port)
	return port, wg.Wait, closeListener, nil
}

// startFakeNTP starts the skewed NTP server and the nft redirect that the expensive time
// break relies on. The returned teardown removes the nft rules; always call it.
func startFakeNTP(ctx context.Context, cancel context.CancelFunc) (func(), error) {
	monitorIP := "192.168.56.10"
	testenvIP := "192.168.56.11"
	fakePort := 9123

	n, err := crand.Int(crand.Reader, big.NewInt(5)) // 0..4
	if err != nil {
		log.Printf("crypto/rand failed, defaulting offset=0: %v", err)
		n = big.NewInt(2) // => 0 seconds after -2
	}
	offset := time.Duration(int(n.Int64())-2) * time.Second // -2..+2
	fmt.Printf("Starting fake NTP server with offset %s\n", offset)

	go func() {
		if err := mon.ServeFakeNTP(ctx, fmt.Sprintf(":%d", fakePort), offset); err != nil {
			fmt.Println("fake ntp error:", err)
			cancel()
		}
	}()
	// Install nft redirect/SNAT so queries to monitor:123 hit our fake server
	if err := mon.SetupNTPRedirect(ctx, monitorIP, testenvIP, fakePort); err != nil {
		return func() {}, fmt.Errorf("failed to setup nft redirect: %w", err)
	}
	return func() {
		if err := mon.TeardownNTPRedirect(context.Background()); err != nil {
			fmt.Println("failed to teardown nft redirect:", err)
		} else {
			fmt.Println("nft NTP redirect removed")
		}
	}, nil
}

// sleepCtx sleeps for d, returning false early if ctx is cancelled.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// randomSecs returns base + a crypto-random number of seconds in [0, spread].
func randomSecs(base, spread int64) int64 {
	n, err := crand.Int(crand.Reader, big.NewInt(spread+1))
	if err != nil {
		log.Printf("crypto/rand failed, using base interval: %v", err)
		return base
	}
	return base + n.Int64()
}

// runLoop is the normal exam behaviour: cheap breaks every 60–120 s, an expensive break
// every 300–420 s of accumulated sleep. Returns when ctx is cancelled.
func runLoop(ctx context.Context) {
	longIntervalSecs := randomSecs(300, 120)
	counter := int64(0)

	fmt.Print("ASDFrunning break")
	runChaosCycle(ctx, "./breaks/expensive")
	fmt.Print("ASDFfinished")

	for ctx.Err() == nil {
		runChaosCycle(ctx, "./breaks/cheap")

		shortSleepSecs := randomSecs(60, 60)
		fmt.Printf("✅ Long interval %s", time.Duration(longIntervalSecs)*time.Second)
		fmt.Printf("Sleeping for %d seconds...\n", shortSleepSecs)
		if !sleepCtx(ctx, time.Duration(shortSleepSecs)*time.Second) {
			return
		}
		counter += shortSleepSecs

		if counter >= longIntervalSecs {
			fmt.Println("✅ Long interval reached, running additional chaos cycle")
			runChaosCycle(ctx, "./breaks/expensive")
			counter = 0
			longIntervalSecs = randomSecs(300, 120)
			fmt.Printf("Next long interval set to %d seconds\n", longIntervalSecs)
		}
	}
}

func main() {
	breakName := flag.String("break", "",
		"run one specific break once and exit, e.g. -break cheap/file_swap (default: random loop)")
	flag.Parse()

	var scriptPath string
	if *breakName != "" {
		var err error
		if scriptPath, err = resolveBreak(*breakName); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}

	// Ctrl-C / SIGTERM cancel ctx so deferred cleanup (nft teardown) runs.
	// A second Ctrl-C exits immediately.
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()
	go func() {
		<-sigCtx.Done()
		stop()
		fmt.Println("\n🛑 Stopping: cleaning up (Ctrl-C again to force quit)...")
	}()

	teardown, err := startFakeNTP(ctx, cancel)
	defer teardown()
	if err != nil {
		fmt.Println(err)
		return
	}

	if scriptPath != "" {
		runBreak(ctx, scriptPath)
		return
	}
	runLoop(ctx)
}
