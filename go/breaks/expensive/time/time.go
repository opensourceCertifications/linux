// Description: Expensive break that adds the monitor as a preferred runtime NTP source in chrony
// (and takes the existing sources offline). The monitor serves skewed time on that source, so
// testenv's clock drifts. The change is in-memory only and disappears when chronyd restarts.
// Reports its actions to the monitor over the standard encrypted message channel.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"chaos-agent/library"
)

// Injected at build time by the monitor via -ldflags -X (see compileChaosBinary in go/main.go).
var (
	MonitorIP      string
	MonitorPortStr string
	MonitorPort    int
	EncryptionKey  string
	Token          string
)

var hostnameRE = regexp.MustCompile(`^[a-zA-Z0-9.-]+$`)

func init() {
	if MonitorPortStr != "" {
		p, err := strconv.Atoi(MonitorPortStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid MonitorPortStr %q: %v\n", MonitorPortStr, err)
		} else {
			MonitorPort = p
		}
	}
	var err error
	Token, err = library.GenerateToken(16)
	if err != nil {
		log.Fatalf("failed to generate token: %v", err)
	}
	library.SendMessage(MonitorIP, MonitorPort, "init", Token, Token, EncryptionKey)
}

func report(status, msg string) {
	library.SendMessage(MonitorIP, MonitorPort, status, msg, Token, EncryptionKey)
}

// fail reports the error, then still sends operation_complete so the monitor
// releases this token immediately instead of waiting for its accept timeout.
func fail(msg string) {
	fmt.Fprintln(os.Stderr, "chrony_add_source:", msg)
	report("error", msg)
	report("operation_complete", "failed")
	os.Exit(1)
}

func validateTarget(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return errors.New("MonitorIP is empty")
	}
	if ip := net.ParseIP(s); ip != nil {
		return nil
	}
	if hostnameRE.MatchString(s) {
		return nil
	}
	return fmt.Errorf("MonitorIP looks invalid/unsafe: %q", s)
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- no shell; args are controlled and MonitorIP is validated
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

func main() {
	if err := validateTarget(MonitorIP); err != nil {
		fail(err.Error())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Runtime add: in-memory only, gone after chronyd restart
	if out, err := run(ctx, "chronyc", "offline"); err != nil {
		report("chaos_report", fmt.Sprintf("chronyc offline failed (continuing): %v: %s", err, strings.TrimSpace(out)))
	}
	out, err := run(ctx, "chronyc", "add", "server", MonitorIP, "iburst", "prefer")
	if err != nil && !strings.Contains(out, "already present") {
		fail(fmt.Sprintf("chronyc add failed: %v: %s", err, strings.TrimSpace(out)))
	}

	msg := fmt.Sprintf("added runtime chrony server %s (prefer); other sources set offline", MonitorIP)
	fmt.Println("chrony_add_source:", msg)
	report("chaos_report", msg)

	// Debug aid during development: chrony's view of sources after the change.
	if out2, err2 := run(ctx, "chronyc", "sources", "-v"); err2 == nil {
		fmt.Println(out2)
	}

	report("operation_complete", "complete")
}
