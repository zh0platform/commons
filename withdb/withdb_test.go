package withdb_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
		"SHOPTEST_PG_HBA", "SHOPTEST_DEVTOOLS", "KEYCLOAK_TEST_URL", "KEYCLOAK_REALMS", "WITHDB_NETWORK", "WITHDB_REAPER"} {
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

// A product dials its own Compose service where the command's addresses point: by name on the run's network when the
// runner is in a container (WITHDB_NETWORK), at the published address otherwise.
func TestAddressFollowsTheRunsNetwork(t *testing.T) {
	for _, c := range []struct{ network, want string }{
		{"", "127.0.0.1:49153"},
		{"shop-test-1a2b3c4d-42-abcdefgh", "app.shop-test-1a2b3c4d-42-abcdefgh:8080"},
	} {
		t.Setenv("WITHDB_NETWORK", c.network)
		if got := withdb.Address("app", "8080", "127.0.0.1:49153"); got != c.want {
			t.Errorf("with WITHDB_NETWORK=%q, Address(app, 8080, 127.0.0.1:49153) = %q, want %q", c.network, got, c.want)
		}
	}
}

// A runner in a container knows its container by the 64-hex id in the root of the mount at /etc/hostname, never by
// another mount that names an id, and refuses an /etc/hostname that is not Docker's.
func TestContainerIDIsReadFromTheHostnameMount(t *testing.T) {
	id, other := strings.Repeat("c0", 32), strings.Repeat("b1", 32)
	line := func(root, at string) string {
		return "258 248 254:1 " + root + " " + at + " rw,relatime - ext4 /dev/vda1 rw\n"
	}
	docker := line("/home/me/"+other+"/hostname", "/data/hostname") + line("/docker/containers/"+id+"/hosts", "/etc/hosts") +
		line("/docker/containers/"+id+"/hostname", "/etc/hostname")
	if got, err := withdb.ContainerID(docker); got != id || err != nil {
		t.Errorf("ContainerID(Docker's mounts) = %q, %v; want %q", got, err, id)
	}
	for name, mounts := range map[string]string{
		"a bind mount at /etc/hostname": line("/home/me/hostname", "/etc/hostname"),
		"no /etc/hostname":              line("/docker/containers/"+id+"/hosts", "/etc/hosts"),
	} {
		if got, err := withdb.ContainerID(mounts); err == nil {
			t.Errorf("ContainerID(%s) = %q, want an error", name, got)
		}
	}
}

// A cleanup process acts only for a run of this machine's form, under an absolute clean temporary folder, and only once
// its runner armed it with that run's line: a stray stage variable never removes anything.
func TestReapActsOnlyForItsOwnArmedRun(t *testing.T) {
	product := selftest.Product(t.TempDir())
	prefix := withdb.Owner(product)
	name := prefix + "4194304-abcdefgh"
	longest := strings.Repeat("s", 38-len(product.Project)) + name // a 38-character Project, a 7-digit process ID
	for _, run := range []string{name, longest} {
		if err := withdb.CheckRun(run, "/tmp"); err != nil {
			t.Errorf("checkRun(%s, /tmp) = %v, want nil", run, err)
		}
	}
	tag := prefix[len(product.Project) : len(prefix)-1]
	another := "00000000"
	if tag == another {
		another = "11111111"
	}
	otherOwner := product.Project + another + "-"
	for _, c := range []struct{ name, temp string }{
		{prefix + "41943040-abcdefgh", "/tmp"},              // a process ID no system gives
		{otherOwner + "42-abcdefgh", "/tmp"},                // another machine's
		{"../" + name, "/tmp"},                              // not a run name
		{strings.Repeat("s", 38) + name, "/tmp"},            // past one DNS label
		{name, "tmp"}, {name, "/tmp/"}, {name, "/a/../tmp"}, // not an absolute clean folder
	} {
		if err := withdb.CheckRun(c.name, c.temp); err == nil {
			t.Errorf("checkRun(%q, %q) = nil, want an error", c.name, c.temp)
		}
	}
	if err := withdb.ReadArming(strings.NewReader("withdb-reap:"+name+"\nrest"), name); err != nil {
		t.Errorf("readArming(its own line) = %v, want nil", err)
	}
	for _, input := range []string{"", "withdb-reap:" + name, "withdb-reap:" + name + "x\n", "withdb-reap:" + prefix + "1-abcdefgh\n"} {
		if err := withdb.ReadArming(strings.NewReader(input), name); err == nil {
			t.Errorf("readArming(%q) = nil, want an error", input)
		}
	}
}

// A stray stage variable changes nothing: the binary of any process that imports withdb exits 2 with one line before
// it starts a stage, and never reads its standard input for a run it cannot check.
func TestAStrayCleanupStageExitsWithNothingDone(t *testing.T) {
	name := withdb.Owner(selftest.Product(t.TempDir())) + "4194304-abcdefgh"
	for _, c := range []struct {
		value, temp string
		pipes       bool
	}{
		{"", "/tmp", false}, {"bogus", "/tmp", false}, {"detach", "/tmp", false}, {"detach:", "/tmp", false},
		{"detach:foo", "/tmp", true}, {"reap:foo", "/tmp", true},
		{"detach:" + name, "/tmp", false}, // not started by a runner: no pipes
		{"reap:" + name, "tmp", true},     // a temporary folder the run cannot have
	} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
		cmd.WaitDelay = time.Second // a started stage's child holds standard error
		cmd.Env = append(os.Environ(), "WITHDB_REAPER="+c.value, "TMPDIR="+c.temp)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if c.pipes { // a silent, open writer on both: a stage that read before checking would wait forever
			in, inEnd, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			ready, readyEnd, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = inEnd.Close(); _ = ready.Close() })
			cmd.Stdin, cmd.ExtraFiles = in, []*os.File{readyEnd}
		}
		_ = cmd.Run()
		for _, f := range cmd.ExtraFiles {
			_ = f.Close()
		}
		lines := strings.Count(stderr.String(), "\n")
		if code := cmd.ProcessState.ExitCode(); code != 2 || lines != 1 || stdout.Len() != 0 {
			t.Errorf("WITHDB_REAPER=%q: exit %d, %d error lines %q, output %q; want 2, one line, none",
				c.value, code, lines, stderr.String(), stdout.String())
		}
	}
}

// A leftover known only by its folder is named with its project's commands too, since its network may be all that is
// left; in a container, the disconnect of this container comes first, joined so that a gone network stops nothing.
func TestALeftoverIsNamedWithEveryCommandThatRemovesIt(t *testing.T) {
	name, folder := "shop-test-1a2b3c4d-42-abcdefgh", "/tmp/shop-test-1a2b3c4d-42-abcdefgh"
	project := "docker compose -p " + name + " kill --remove-orphans; docker compose -p " + name +
		" down --volumes --remove-orphans --rmi local"
	for _, c := range []struct {
		container      string
		project, other bool
		want           string
	}{
		{"", true, true, name + " is left from a run that ended without its cleanup; remove it with: " + project +
			" && rm -rf '" + folder + "'"},
		{"c0ffee", false, true, "the folder " + folder + " is left from a run that ended without its cleanup; remove it with: " +
			"docker network disconnect --force " + name + " c0ffee; " + project + " && rm -rf '" + folder + "'"},
		{"c0ffee", true, false, name + " is left from a run that ended without its cleanup; remove it with: " +
			"docker network disconnect --force " + name + " c0ffee; " + project},
	} {
		if got := withdb.Leftover(name, folder, c.container, c.project, c.other); got != "withdb: "+c.want {
			t.Errorf("leftover(container %q, project %v, folder %v) = %q, want %q", c.container, c.project, c.other, got, "withdb: "+c.want)
		}
	}
}

// A Docker call returns, with the output read so far, although a child of docker still holds its output after docker
// ended, as the Compose plugin can: the call gives the pipe up PipeWait after its end.
func TestACallEndsAlthoughAChildHoldsItsOutput(t *testing.T) {
	bin := t.TempDir()
	held := filepath.Join(bin, "held")
	docker := "#!/bin/sh\ntail -f /dev/null &\necho $! > held\necho said\n" // held: in the call's folder, bin
	dockerIn(t, bin, docker)
	t.Cleanup(func() {
		if pid, err := os.ReadFile(held); err == nil {
			if child, err := strconv.Atoi(strings.TrimSpace(string(pid))); err == nil {
				_ = syscall.Kill(child, syscall.SIGKILL)
			}
		}
	})
	answered := make(chan []byte, 1)
	go func() {
		output, err := withdb.Compose(t.Context(), bin, "ps")
		if err != nil {
			t.Errorf("the call failed: %v; docker ended with status 0", err)
		}
		answered <- output
	}()
	select {
	case output := <-answered:
		if string(output) != "said\n" {
			t.Errorf("the call answered %q, want the output read before its end, %q", output, "said\n")
		}
	case <-time.After(withdb.PipeWait + 5*time.Second):
		t.Fatalf("the call has not returned %v after docker ended; a child holds its output", withdb.PipeWait+5*time.Second)
	}
}

// A login form whose answer breaks off is not opened: the realm's first form is not ready (G-7).
func TestAFormThatBreaksOffIsNotOpened(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "<html>")
		if connection, _, err := http.NewResponseController(w).Hijack(); err == nil {
			_ = connection.Close()
		}
	}))
	t.Cleanup(server.Close)
	if err := withdb.OpenForm(t.Context(), server.Client(), server.URL); err == nil {
		t.Error("openForm(an answer that breaks off) = nil, want its read error")
	}
}

// dockerIn puts a stand-in for docker into folder and the folder first on PATH.
func dockerIn(t *testing.T, folder, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(folder, "docker"), []byte(script), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", folder+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Service asks Compose for a published address outside a container and answers the service's name in one, only for a
// command of a run whose product gives Compose files; what Docker says about a failure is in the error.
func TestServiceAnswersOnlyInARunsComposeProject(t *testing.T) {
	bin := t.TempDir()
	docker := "#!/bin/sh\necho \"$SAYS\" >&2\ntest \"$*\" = 'compose port store 9000' && printf \"$ANSWER\" && exit \"$STATUS\"\n"
	dockerIn(t, bin, docker)
	ended, end := context.WithCancel(t.Context())
	end()
	for name, c := range map[string]struct {
		ctx                                    context.Context
		project, network, answer, says, status string
		want                                   string
		wrong                                  []string // what the error holds
	}{
		"published":                 {project: "shop", answer: `127.0.0.1:49153\n`, status: "0", want: "127.0.0.1:49153"},
		"in a container":            {project: "shop", network: "shop-1", status: "1", want: "store.shop-1:9000"},
		"no project":                {answer: "127.0.0.1:49153", status: "0", wrong: []string{"COMPOSE_PROJECT_NAME"}},
		"no project, in one":        {network: "shop-1", wrong: []string{"COMPOSE_PROJECT_NAME"}},
		"not published":             {project: "shop", answer: ":0", status: "0", wrong: []string{"store", "9000", `":0"`}},
		"two addresses":             {project: "shop", answer: `127.0.0.1:1\n127.0.0.1:2`, status: "0", wrong: []string{"127.0.0.1:2"}},
		"no number":                 {project: "shop", answer: "127.0.0.1:http", status: "0", wrong: []string{"127.0.0.1:http"}},
		"no such service":           {project: "shop", says: "no such service: store", status: "1", wrong: []string{"store", "9000", "exit status 1", "no such service: store"}},
		"the caller's context over": {ctx: ended, project: "shop", status: "0", wrong: []string{context.Canceled.Error()}},
	} {
		for variable, value := range map[string]string{"COMPOSE_PROJECT_NAME": c.project, "WITHDB_NETWORK": c.network,
			"ANSWER": c.answer, "SAYS": c.says, "STATUS": c.status} {
			t.Setenv(variable, value)
		}
		if c.ctx == nil {
			c.ctx = t.Context()
		}
		got, err := withdb.Service(c.ctx, "store", "9000")
		if got != c.want || (err == nil) != (c.wrong == nil) {
			t.Errorf("%s: %q, %v; want %q", name, got, err, c.want)
		}
		for _, want := range c.wrong {
			if err != nil && !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the error %q lacks %q", name, err, want)
			}
		}
	}
}
