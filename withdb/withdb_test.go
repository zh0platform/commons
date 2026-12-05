package withdb_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zh0platform/commons/internal/selftest"
	"github.com/zh0platform/commons/testdb"
	"github.com/zh0platform/commons/withdb"
)

// A description a stack cannot be built from, or an empty command, is refused before the stack, with status 1 and its
// own one line: a failed start would answer 1 too, with another message.
func TestRunRefusesBeforeTheStack(t *testing.T) {
	product := selftest.Product(t.TempDir())
	broken := product
	broken.Project = "Not-A-Prefix"
	for name, c := range map[string]struct {
		product withdb.Product
		command []string
		printed string
	}{
		"a bad description": {broken, []string{"true"}, "withdb: setup failed: checking the description: field Project"},
		"an empty command":  {product, nil, "withdb: setup failed: no command to run\n"},
	} {
		var status int
		printed := stderrOf(t, func() { status = withdb.Run(c.product, c.command) })
		if status != 1 || !strings.HasPrefix(printed, c.printed) || strings.Count(printed, "\n") != 1 {
			t.Errorf("Run(%s) = %d, printed %q; want 1 and one line starting %q", name, status, printed, c.printed)
		}
	}
}

// stderrOf is what run printed on standard error: Run is a runner's entry point, and its errors are its output.
func stderrOf(t *testing.T, run func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	os.Stderr = writer
	t.Cleanup(func() { os.Stderr = original })
	run()
	os.Stderr = original
	_ = writer.Close()
	printed, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(printed)
}

// A product that lists no plaintext logins keeps every login, by name, on the plaintext-prefix databases only (the
// database test pins a listed set against the real server).
func TestPlaintextRuleNamesItsLogins(t *testing.T) {
	product := selftest.Product(t.TempDir())
	product.PlaintextLogins = nil
	want := `hostnossl "/^` + testdb.PlaintextPrefix + `" ` + strings.Join(product.Logins, ",") + " 0.0.0.0/0 scram-sha-256"
	rules := withdb.HBA(product)
	lines := strings.Split(rules, "\n")
	if !slices.Contains(lines, want) || strings.Count(rules, "hostnossl") != 1 || !slices.Contains(lines, "local all "+testdb.Administrator+" trust") {
		t.Errorf("hba(no plaintext logins) = %q, want the one plaintext rule %q and the administrator's socket", rules, want)
	}
}

// A shell that ran another run of the product, or exported its settings or Compose's own, must not point this run's
// processes at that run's servers or change which services Compose starts; a setting the runner does not manage
// passes through. The names the runner sets are the ones it filters (runnerNames); the test pins that the known ones
// are among them and that none lacks its name in the table.
func TestInheritedDropsRunnerSettingsComposeAndRefusedVariables(t *testing.T) {
	product := selftest.Product(t.TempDir())
	names := slices.Concat(withdb.RunnerNames(product), []string{"COMPOSE_PROFILES", "COMPOSE_FILE", "PGHOST", "SHOP_TYPO"})
	for _, name := range []string{"SHOPTEST_DB_CA", "SHOPTEST_ADMIN_PASSWORD", "SHOPTEST_SERVER_CERT", "SHOPTEST_SERVER_SPKI",
		"SHOPTEST_PG_HBA", "SHOPTEST_DEVTOOLS", "KEYCLOAK_TEST_URL", "KEYCLOAK_REALMS"} {
		if !slices.Contains(names, name) {
			t.Fatalf("the runner's names %v lack %s", names, name)
		}
	}
	// A variable added to the enumeration without a name in the table would be the bare prefix.
	if slices.Contains(names, product.Variables) {
		t.Fatalf("the runner's names %v hold the bare prefix: a variable has no name in the table", names)
	}
	for _, name := range names {
		t.Setenv(name, "another-run")
	}
	t.Setenv("SHOPTEST_PG_FLAGS", "-c fsync=on")
	environment := withdb.Inherited(product)
	for _, entry := range environment {
		if strings.HasSuffix(entry, "=another-run") {
			t.Errorf("inherited(product) keeps %s", entry)
		}
	}
	if !slices.Contains(environment, "SHOPTEST_PG_FLAGS=-c fsync=on") {
		t.Error("inherited(product) lost SHOPTEST_PG_FLAGS, a setting the runner does not manage")
	}
}

// A process in a container beside the stack reaches a published port at the host the variable names, on the same
// port; without the variable, at the loopback address Docker published it on.
func TestPublishedAddressFollowsTheNamedHost(t *testing.T) {
	for _, c := range []struct{ host, address, want string }{
		{"", "127.0.0.1:5432", "127.0.0.1:5432"},
		{"host.docker.internal", "127.0.0.1:5432", "host.docker.internal:5432"},
		{"host.docker.internal", "[::1]:8443", "host.docker.internal:8443"},
	} {
		t.Setenv(withdb.PublishedHostVariable, c.host)
		if got := withdb.Published(c.address); got != c.want {
			t.Errorf("with %s=%q, Published(%q) = %q, want %q", withdb.PublishedHostVariable, c.host, c.address, got, c.want)
		}
	}
}

// A login form whose answer breaks off is not opened: the realm's first form is not ready (G-7).
func TestAFormThatBreaksOffIsNotOpened(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "<html>")
		controller := http.NewResponseController(w)
		_ = controller.Flush() // the answer starts, then breaks off
		connection, _, err := controller.Hijack()
		if err == nil {
			_ = connection.Close()
		}
	}))
	t.Cleanup(server.Close)
	if err := withdb.OpenForm(t.Context(), server.Client(), server.URL); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("openForm(an answer that breaks off) = %v, want its read error", err)
	}
}

// A Docker call the context ended returns although a child of it still holds its output, as Compose, run by docker
// as a plugin, can: Wait gives the pipe up after PipeWait.
func TestACallEndsAlthoughAChildHoldsItsOutput(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := withdb.Command(ctx, "sh", "-c", `sleep 60 & echo $! > "$1"; wait`, "sh", pidFile)
	t.Cleanup(func() {
		if pid, err := os.ReadFile(pidFile); err == nil {
			if child, err := strconv.Atoi(strings.TrimSpace(string(pid))); err == nil {
				_ = syscall.Kill(child, syscall.SIGKILL)
			}
		}
	})
	ended := make(chan error, 1)
	go func() {
		_, err := cmd.Output()
		ended <- err
	}()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for pid, _ := os.ReadFile(pidFile); !strings.HasSuffix(string(pid), "\n"); pid, _ = os.ReadFile(pidFile) {
		select { // the child holds the output once the shell wrote its pid
		case <-poll.C:
		case err := <-ended:
			t.Fatalf("the call ended before its child started: %v", err)
		}
	}
	cancel()
	start := time.Now()
	err := <-ended
	if took := time.Since(start); err == nil || took > withdb.PipeWait+10*time.Second {
		t.Errorf("a call whose child holds its output returned %v after %v, want an error after about %v", err, took, withdb.PipeWait)
	}
}
