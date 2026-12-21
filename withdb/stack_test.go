//go:build stack

package withdb_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/zh0platform/commons/internal/selftest"
	"github.com/zh0platform/commons/withdb"
)

// runBound is how long a run may take to print a line or to end: above the runner's own start bound (8 minutes,
// cold images), provisioning's minute and the removal's two, so a slow start fails with the runner's bound named.
const runBound = 12 * time.Minute

// prefix starts the names of the test product's projects and folders.
var prefix = selftest.Product("/").Project

// The runner as a real process, killed and stopped at each boundary it promises cleanup for, while a second run of
// its own keeps running beside it: each case leaves neither its Compose project nor its folder, and the second run is
// untouched. A hard kill leaves nothing once the run's cleanup process ended; a removal that fails keeps both, and the
// next start names them with the commands that remove them.
func TestRunnerRemovesWhatItStartedAndNothingElse(t *testing.T) {
	runner := buildRunner(t, t.TempDir())
	temp := t.TempDir() // every run's folder lives here, so the test sees exactly its own
	// It outlives every case (runBound each), and ends only by the test's signal.
	beside := start(t, runner, temp, nil, "--", "sh", "-c", "echo ready; exec sleep 3600")
	beside.waitFor(t, "ready")

	t.Run("each boundary", func(t *testing.T) { // returns once its parallel cases ended
		cases(t, runner, temp)
	})
	if !slices.Contains(docker(t, "compose", "ls", "--quiet"), beside.project(t)) { // running, not only listed
		t.Errorf("the run beside, %s, is not running", beside.project(t))
	}
	beside.signal(t, syscall.SIGTERM)
	_ = beside.wait(t)
	assertGone(t, beside)
}

// cases runs each boundary in a run of its own, in parallel: each has its own process ID, project and folder.
func cases(t *testing.T, runner, temp string) {
	statementLog := filepath.Join(t.TempDir(), "statements.yaml")
	if err := os.WriteFile(statementLog, []byte("services:\n  postgres:\n    environment:\n      SHOPTEST_PG_FLAGS: -c log_statement=all -c log_min_duration_statement=0 -c log_transaction_sample_rate=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A product file that gives Chromium a flag with spaces and builds an image of its own, from the image the module
	// already pulled, so the removal of built images is seen.
	browserFile := filepath.Join(t.TempDir(), "browser.yaml")
	if err := os.WriteFile(browserFile, []byte("services:\n  chrome:\n    command: [\"--user-data-dir=/tmp/withdb flag probe\"]\n"+
		"  built:\n    build:\n      context: .\n      dockerfile_inline: \"FROM "+postgresImage(t)+"\"\n"+
		"    entrypoint: [\"sleep\", \"infinity\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(t.TempDir(), "secrets")
	for _, tc := range []struct {
		name   string
		args   []string
		signal func(*testing.T, *run) // sent while the run is going; nil lets it end by itself
		status int
		output []string               // what standard error must hold
		check  func(*testing.T, *run) // after the run ended
	}{
		{name: "command ends", args: []string{"--", "sh", "-c", "exit 3"}, status: 3},
		{name: "command cannot start", args: []string{"--", "/nonexistent/command"}, status: 1,
			output: []string{"no such file"}},
		{name: "interrupt during start", args: []string{"--", "true"}, status: 1,
			signal: func(t *testing.T, r *run) { r.waitForSetup(t); r.signal(t, syscall.SIGINT) },
			output: []string{"stopped during setup"}},
		{name: "terminate during start", args: []string{"--", "true"}, status: 1,
			signal: func(t *testing.T, r *run) { r.waitForSetup(t); r.signal(t, syscall.SIGTERM) },
			output: []string{"stopped during setup"}},
		{name: "terminate during the command", args: []string{"--", "sh", "-c", "echo ready; exec sleep 600"}, status: 1,
			signal: func(t *testing.T, r *run) { r.waitFor(t, "ready"); r.signal(t, syscall.SIGTERM) }},
		{name: "interrupt during the command", args: []string{"--", "sh", "-c", "echo ready; exec sleep 600"}, status: 1,
			signal: func(t *testing.T, r *run) { r.waitFor(t, "ready"); r.signal(t, syscall.SIGINT) }},
		// A browser without any product file: the command gets DevTools' address and no Compose variable, and DevTools
		// answers through that address at once.
		{name: "browser without product files", status: 0, args: []string{"--browser", "--", "sh", "-c",
			`test -z "$COMPOSE_FILE" && test -z "$SHOPTEST_ADMIN_PASSWORD" && curl -fsS --max-time 10 "http://$SHOPTEST_DEVTOOLS/json/version" | grep -q '"Browser"'`}},
		// The command records the run's passwords and finds neither them nor a private key in the run's folder (status 3;
		// 1 when it finds one, or no folder); its failure prints the services' logs, which must not hold them either.
		{name: "failed command, secrets kept out", status: 3,
			args: []string{"--", "sh", "-c", `printf '%s\n%s\n' "$SHOPTEST_DB_ADMIN_PASSWORD" "$SHOPTEST_DB_LOGIN_PASSWORD" > ` + secrets +
				` && set -- "$TMPDIR"/` + prefix + `*-$PPID-* && test -d "$1"` +
				` && ! grep -rqF -e "$SHOPTEST_DB_ADMIN_PASSWORD" -e "$SHOPTEST_DB_LOGIN_PASSWORD" -e "PRIVATE KEY" "$1" && exit 3`},
			check: func(t *testing.T, r *run) {
				recorded, err := os.ReadFile(secrets)
				if err != nil {
					t.Fatal(err)
				}
				for _, secret := range append(strings.Fields(string(recorded)), "PRIVATE KEY") {
					if strings.Contains(r.output(), secret) {
						t.Errorf("standard error holds a password or a private key (output withheld)")
					}
				}
			}},
		// A product file's Chromium flag reaches the running browser as one argument, spaces included; the command reaches
		// a service of its Compose project, one that is no database, where withdb.Service says.
		{name: "browser with a product file", status: 0, args: []string{"--browser", "--compose", browserFile, "--", "sh", "-c",
			`docker compose exec -T chrome cat /proc/1/cmdline | tr '\0' '\n' | grep -qxF -- '--user-data-dir=/tmp/withdb flag probe'` +
				` && want="$SHOPTEST_DEVTOOLS" && { test -z "$WITHDB_NETWORK" || want="chrome.$WITHDB_NETWORK:9222"; }` +
				` && ` + filepath.Join(filepath.Dir(runner), "service") + ` chrome 9222 "$want"`}},
		// A one-off container the command leaves running, its Compose client still attached, is removed with the
		// project (a product file, any, gives the command Compose's settings). The command ends once the container
		// said it runs, through a FIFO; a client that failed closes the FIFO unsaid and the command fails.
		{name: "one-off container left running", status: 0, args: []string{"--compose", statementLog, "--", "sh", "-c",
			`up="$(mktemp -d)/up" && mkfifo "$up" &&` +
				` { docker compose run -T --rm --no-deps --entrypoint sh postgres -c 'echo up; exec sleep 600' >"$up" 2>/dev/null & }` +
				` && read -r said <"$up" && test "$said" = up`},
			// A runner that leaves the one-off behind still has the test remove its project.
			signal: func(t *testing.T, r *run) { r.waitForSetup(t); r.removeAfter(t) }},
		{name: "failed start, statements logged", status: 1,
			args: []string{"--compose", statementLog, "--login", "shop_migrate", "--", "true"},
			output: []string{"setup failed: provisioning", `role "shop_migrate" already exists`,
				"database system is ready to accept connections"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := start(t, runner, temp, nil, tc.args...)
			if tc.signal != nil {
				tc.signal(t, r)
			}
			status := r.wait(t)
			// A failure prints the run's output, except when it holds a password: then nothing of it.
			out := r.output()
			if strings.Contains(out, "PASSWORD '") {
				t.Errorf("output holds a password-carrying statement (output withheld)")
				out = "(withheld)"
			}
			if status != tc.status {
				t.Errorf("exit status %d, want %d; output:\n%s", status, tc.status, out)
			}
			for _, want := range tc.output {
				if !strings.Contains(r.output(), want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			if tc.check != nil {
				tc.check(t, r)
			}
			assertGone(t, r)
		})
	}

	// The command's real environment: an inherited setting of another run and a refused variable do not reach it; the
	// run's own settings and a setting the runner does not manage do.
	t.Run("the command's environment", func(t *testing.T) {
		t.Parallel()
		inherited := []string{"SHOP_TYPO=1", "SHOPTEST_DB_HOST=another-run", "SHOPTEST_DEVTOOLS=another-run", "SHOPTEST_PG_FLAGS=-c fsync=on"}
		r := start(t, runner, temp, inherited, "--", "env")
		status := r.wait(t)
		if status != 0 {
			t.Fatalf("exit %d:\n%s", status, r.output())
		}
		environment := strings.Join(r.stdout(t), "\n") + "\n"
		for _, absent := range []string{"SHOP_TYPO=", "SHOPTEST_DB_HOST=another-run", "SHOPTEST_DEVTOOLS="} {
			if strings.Contains(environment, absent) {
				t.Errorf("the command's environment holds %s", absent)
			}
		}
		for _, present := range []string{"SHOPTEST_PG_FLAGS=-c fsync=on\n", "SHOPTEST_DB_HOST=", "SHOPTEST_DB_CA=-----BEGIN"} {
			if !strings.Contains(environment, present) {
				t.Errorf("the command's environment lacks %s", present)
			}
		}
		assertGone(t, r)
	})

	// A removal step that fails raises a passed command's status to 1 and keeps the folder, which names the project for
	// the next start; the steps after it still run: a failed kill does not keep down from removing the project.
	for _, step := range []string{"kill", "down"} {
		t.Run("failed removal: "+step, func(t *testing.T) {
			t.Parallel()
			r := start(t, runner, temp, []string{failing(t, step)}, "--", "true")
			r.removeAfter(t)
			status := r.wait(t)
			if status != 1 || r.folder() == "" || !strings.Contains(r.output(), "remove it with: ") || !strings.Contains(r.output(), "docker compose -p "+r.project(t)) {
				t.Errorf("a failed %s: exit %d, folder %q, want 1, the folder kept and its removal named:\n%s", step, status, r.folder(), r.output())
			}
			if step == "kill" && listed(t, r.project(t)) {
				t.Errorf("a failed kill kept down from removing %s:\n%s", r.project(t), r.output())
			}
		})
	}

	// A network that a container outside the project still holds, which down leaves with status 0, fails the removal:
	// the status is 1, the folder stays and the network is named (G-1).
	t.Run("network still held", func(t *testing.T) {
		t.Parallel()
		r := start(t, runner, temp, nil, "--compose", statementLog, "--", "sh", "-c", `docker run --detach `+
			`--name "$COMPOSE_PROJECT_NAME-holder" --network "$COMPOSE_PROJECT_NAME" --memory 64m --entrypoint sleep `+
			postgresImage(t)+` infinity`)
		r.removeAfter(t)
		t.Cleanup(func() { // before the removal: the holder holds the network
			if found := setUp.FindStringSubmatch(r.output()); found != nil {
				_ = exec.Command("docker", "rm", "--force", found[1]+"-holder").Run()
			}
		})
		status := r.wait(t)
		project := r.project(t)
		if status != 1 || r.folder() == "" || !strings.Contains(r.output(), "the network "+project+" is still there") {
			t.Errorf("a held network: exit %d, folder %q, want 1, the folder kept and the network named:\n%s", status, r.folder(), r.output())
		}
	})

	// A runner killed hard at each point it promises cleanup for leaves nothing once its cleanup process ended: its
	// Compose up, held until the runner is dead and then let run on; the command; and its own removal, held after kill
	// until the runner is dead. The command's standard error goes elsewhere, so the runner's ends only with the runner,
	// its Docker calls and its cleanup process (G-1).
	for _, point := range []string{"up", "command", "removal"} {
		t.Run("hard kill at the "+point, func(t *testing.T) {
			t.Parallel()
			hold := t.TempDir()
			var inherited []string
			switch point {
			case "up":
				inherited = []string{holding(t, hold, "up", ":")}
			case "removal":
				inherited = []string{holding(t, hold, "down", "exit 1")}
			}
			r := startSettling(t, runner, temp, inherited, "--", "sh", "-c", "exec 2>/dev/null; echo ready; exec sleep 600")
			r.removeAfter(t)
			switch point {
			case "up":
				r.readFIFO(t, filepath.Join(hold, "held"))
			case "command":
				r.waitFor(t, "ready")
			case "removal":
				r.waitFor(t, "ready")
				r.signal(t, syscall.SIGTERM)
				r.readFIFO(t, filepath.Join(hold, "held"))
			}
			project := r.project(t)
			r.signal(t, syscall.SIGKILL)
			if point != "command" {
				r.readFIFO(t, filepath.Join(hold, "release"))
			}
			r.settle(t)
			if !strings.Contains(r.output(), "withdb: removed "+project+" after its runner ended without its cleanup") {
				t.Errorf("the cleanup process did not say it removed the run:\n%s", r.output())
			}
			assertGone(t, r)
		})
	}

	// A cleanup process whose removal fails keeps the folder and names the commands; the next start names the project
	// and folder with them and removes neither (G-2).
	t.Run("kept leftover", func(t *testing.T) {
		t.Parallel()
		killed := startSettling(t, runner, temp, []string{failing(t, "down")}, "--", "sh", "-c", "exec 2>/dev/null; echo ready; exec sleep 600")
		killed.removeAfter(t)
		killed.waitFor(t, "ready")
		project, folder := killed.project(t), killed.folder()
		killed.signal(t, syscall.SIGKILL)
		killed.settle(t)
		if !strings.Contains(killed.output(), "withdb: removing "+project+" failed") || !listed(t, project) {
			t.Fatalf("the cleanup process's failed removal is not named, or removed the project:\n%s", killed.output())
		}
		// The next run ends normally: its cleanup process, told so, ends without acting (G-2).
		next := startSettling(t, runner, temp, nil, "--", "true")
		next.removeAfter(t)
		if status := next.wait(t); status != 0 {
			t.Fatalf("the next run: exit %d:\n%s", status, next.output())
		}
		next.settle(t)
		if strings.Contains(next.output(), "withdb: removed ") {
			t.Errorf("the cleanup process of a run that ended normally removed it:\n%s", next.output())
		}
		want := project + " is left from a run that ended without its cleanup; remove it with: "
		if !strings.Contains(next.output(), want) || !strings.Contains(next.output(), "docker compose -p "+project) ||
			!strings.Contains(next.output(), "rm -rf '"+folder+"'") {
			t.Errorf("the next start does not name the kept run's project and folder:\n%s", next.output())
		}
		if _, err := os.Stat(folder); !listed(t, project) || err != nil {
			t.Errorf("the next start removed %s or its folder (%v), which it did not start", project, err)
		}
	})
}

// Two runners in one container on the default bridge, as qa-linux and the CI fallback start them, at the same time:
// each hands its command its stack's addresses by name on its run's network, where the command logs in over TLS that
// verifies the name and reaches DevTools; one has Keycloak, whose login forms the runner opens there. Both wait until
// both are attached, so neither reaches the other's servers. Afterwards nothing of either run is left (AC1).
func TestRunnersInAContainerReachTheirStacksByName(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	bin, temp, gates := t.TempDir(), t.TempDir(), t.TempDir() // each mounted at its own path, as qa-linux mounts its folders
	arch := docker(t, "version", "--format", "{{.Server.Arch}}")[0]
	linux := []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + arch}
	buildRunner(t, bin, linux...)
	build := exec.Command("go", "test", "-c", "-tags", "database", "-o", filepath.Join(bin, "testdb.test"), "./testdb")
	build.Dir, build.Env = root, append(os.Environ(), linux...)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the database tests: %v\n%s", err, output)
	}
	fifos(t, gates, "one", "two")
	// Only the first runner's product gives a Compose file, so only its command has a project withdb.Service asks.
	productFile := filepath.Join(temp, "product.yaml")
	if err := os.WriteFile(productFile, []byte("services:\n  chrome:\n    labels: [\"withdb.test=service\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Each command is attached once it runs; the gates hold both until the other is too.
	checks := ` && test "$SHOPTEST_DB_HOST" = "postgres.$WITHDB_NETWORK" && test "$SHOPTEST_DB_PORT" = 5432` +
		` && ` + bin + `/testdb.test -test.run '^TestProvisioningMatchesTheProductsDescription$' -test.count=1 >&2` +
		` && wget -qO- "http://$SHOPTEST_DEVTOOLS/json/version" | grep -q '"Browser"'`
	one := `echo >` + gates + `/one && read -r _ <` + gates + `/two` + checks +
		` && ` + bin + `/service chrome 9222 "chrome.$WITHDB_NETWORK:9222"`
	two := `read -r _ <` + gates + `/one && echo >` + gates + `/two` + checks +
		` && test "$KEYCLOAK_TEST_URL" = "https://idp.test.$WITHDB_NETWORK:8443"` +
		` && ! ` + bin + `/service chrome 9222 none 2>` + gates + `/said && grep -q COMPOSE_PROJECT_NAME ` + gates + `/said`
	name := "withdb-in-a-container-" + strings.ToLower(rand.Text()[:8])
	var output bytes.Buffer
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "--force", name).Run() // first: an attached container keeps a run's network
		for _, run := range setUp.FindAllStringSubmatch(output.String(), -1) {
			removeRun(t, run[1])
		}
		// A native engine's root owns what the runners left in temp; the test's own cleanup cannot remove it.
		_ = exec.Command("docker", "run", "--rm", "--memory", "64m", "-v", temp+":/temp", cliImage(t), "sh", "-c", "rm -rf /temp/*").Run()
	})
	ctx, cancel := context.WithTimeout(context.Background(), runBound)
	defer cancel()
	container := exec.CommandContext(ctx, "docker", "run", "--rm", "--name", name, "--memory", "512m",
		"-v", "/var/run/docker.sock:/var/run/docker.sock", "-v", root+":"+root+":ro", "-v", bin+":"+bin+":ro",
		"-v", temp+":"+temp, "-v", gates+":"+gates, "-w", root, "-e", "TMPDIR="+temp, "-e", "ONE="+one, "-e", "TWO="+two,
		cliImage(t), "sh", "-c", bin+`/withdb --browser --compose `+productFile+` -- sh -c "$ONE" & one=$!; `+
			bin+`/withdb --browser --keycloak -- sh -c "$TWO" & two=$!; `+
			`wait $one; first=$?; wait $two; second=$?; echo "statuses $first $second"`)
	container.Stdout, container.Stderr = &output, &output
	if err := container.Run(); err != nil || !strings.Contains(output.String(), "statuses 0 0") {
		t.Errorf("the runners in a container: %v, want both to exit 0:\n%s", err, output.String())
	}
	runs := setUp.FindAllStringSubmatch(output.String(), -1)
	if len(runs) != 2 {
		t.Fatalf("%d runs set up, want 2:\n%s", len(runs), output.String())
	}
	for _, run := range runs {
		assertNothingOf(t, run[2], run[1])
	}
}

// setUp is a runner's setup line: its run's name and folder.
var setUp = regexp.MustCompile(`withdb: setting up (\S+) in (\S+)`)

// removeRun removes a run's project by its name, from a folder that holds no Compose file, and says whether it did.
func removeRun(t *testing.T, project string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	removed := true
	// A test in a container (qa-linux) whose runner was killed attached may still hold the run's network.
	container, err := withdb.OwnContainer()
	if err != nil {
		t.Errorf("read the test's container: %v", err)
	}
	for _, args := range withdb.RemovalCommands(project, container) {
		removal := exec.CommandContext(ctx, "docker", args...)
		removal.Dir = "/"
		if output, err := removal.CombinedOutput(); err != nil && args[0] != "network" {
			t.Errorf("remove the run's project %s (%s): %v\n%s", project, strings.Join(args, " "), err, output)
			removed = false
		}
	}
	return removed
}

// run is one runner process of the test.
type run struct {
	cmd     *exec.Cmd
	temp    string
	mu      sync.Mutex
	stderr  bytes.Buffer
	wrote   chan struct{} // closed and replaced at each write to standard error
	out     []string      // standard output's lines
	lines   chan string
	read    chan struct{} // standard output reached its end
	done    chan struct{}
	settled chan struct{} // a settling run's standard error reached its end
	status  int
}

// buildRunner builds the module's runner, and beside it the check of withdb.Service, into folder, with env added to the build's environment.
func buildRunner(t *testing.T, folder string, env ...string) string {
	t.Helper()
	build := exec.Command("go", "build", "-o", folder, "./internal/selftest/withdb", "./internal/selftest/service")
	build.Dir, build.Env = "..", append(os.Environ(), env...)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the runner: %v\n%s", err, output)
	}
	return filepath.Join(folder, "withdb")
}

// start starts a runner with its folders under temp and the given inherited variables besides the test's own.
func start(t *testing.T, runner, temp string, inherited []string, args ...string) *run {
	t.Helper()
	return launch(t, runner, temp, inherited, false, args)
}

// startSettling is start with the runner's standard error a pipe of the test's own, read as lines arrive, whose end
// (settle) says that the runner, its Docker calls and its cleanup process have ended.
func startSettling(t *testing.T, runner, temp string, inherited []string, args ...string) *run {
	t.Helper()
	return launch(t, runner, temp, inherited, true, args)
}

func launch(t *testing.T, runner, temp string, inherited []string, settling bool, args []string) *run {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	r := &run{temp: temp, lines: make(chan string, 100), wrote: make(chan struct{}), read: make(chan struct{}),
		done: make(chan struct{}), settled: make(chan struct{})}
	r.cmd = exec.Command(runner, args...)
	r.cmd.Dir = root
	r.cmd.Env = append(append(os.Environ(), inherited...), "TMPDIR="+temp)
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // the test ends every process the run left
	stdout, writer, err := os.Pipe()                        // a pipe of the test's own: Wait does not wait for its reader
	if err != nil {
		t.Fatal(err)
	}
	r.cmd.Stdout = writer
	r.cmd.Stderr = &lockedWriter{r: r}
	var stderr, stderrEnd *os.File
	if settling {
		if stderr, stderrEnd, err = os.Pipe(); err != nil {
			t.Fatal(err)
		}
		r.cmd.Stderr = stderrEnd
	}
	// A runner killed hard leaves its command running, which holds the output pipes: Wait stops waiting for them.
	r.cmd.WaitDelay = 2 * time.Second
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	if !settling {
		close(r.settled) // nothing to wait for
	} else {
		_ = stderrEnd.Close()
		go func() {
			_, _ = io.Copy(&lockedWriter{r: r}, stderr)
			close(r.settled)
		}()
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
		_ = stdout.Close()
		if stderr != nil {
			_ = stderr.Close()
		}
	})
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			r.mu.Lock()
			r.out = append(r.out, scanner.Text())
			r.mu.Unlock()
			select {
			case r.lines <- scanner.Text():
			default: // nobody waits for a line of a run that prints many
			}
		}
		close(r.read)
	}()
	go func() {
		_ = r.cmd.Wait()
		r.status = r.cmd.ProcessState.ExitCode()
		close(r.done)
	}()
	return r
}

type lockedWriter struct{ r *run }

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	close(w.r.wrote)
	w.r.wrote = make(chan struct{})
	return w.r.stderr.Write(p)
}

// stdout is standard output's lines once it reached its end.
func (r *run) stdout(t *testing.T) []string {
	t.Helper()
	select {
	case <-r.read:
	case <-time.After(time.Minute):
		t.Fatal("standard output did not end within a minute")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.out)
}

func (r *run) output() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stderr.String()
}

func (r *run) waitFor(t *testing.T, line string) {
	t.Helper()
	deadline := time.After(runBound)
	for {
		select {
		case got := <-r.lines:
			if got == line {
				return
			}
		case <-r.done:
			t.Fatalf("the run ended before %q:\n%s", line, r.output())
		case <-deadline:
			t.Fatalf("no %q within %v:\n%s", line, runBound, r.output())
		}
	}
}

// waitForSetup waits until the run said it made its folder, which Start does once it catches INT and TERM and before
// it brings the services up.
func (r *run) waitForSetup(t *testing.T) {
	t.Helper()
	const said = "withdb: setting up "
	deadline := time.After(runBound)
	for {
		r.mu.Lock()
		printed, wrote := strings.Contains(r.stderr.String(), said), r.wrote
		r.mu.Unlock()
		if printed {
			return
		}
		select {
		case <-wrote:
		case <-r.done: // standard error is complete once the run ended
			if !strings.Contains(r.output(), said) {
				t.Fatalf("the run ended before %q:\n%s", said, r.output())
			}
		case <-deadline:
			t.Fatalf("no %q within %v:\n%s", said, runBound, r.output())
		}
	}
}

// settle waits until a settling run's standard error reached its end.
func (r *run) settle(t *testing.T) {
	t.Helper()
	select {
	case <-r.settled:
	case <-time.After(runBound):
		t.Fatalf("standard error did not end within %v:\n%s", runBound, r.output())
	}
}

// readFIFO reads a FIFO until its writer closed it: it waits for a stand-in docker to write it, or lets one that
// waits to write it go on.
func (r *run) readFIFO(t *testing.T, fifo string) {
	t.Helper()
	read := make(chan error, 1)
	go func() {
		_, err := os.ReadFile(fifo)
		read <- err
	}()
	select {
	case err := <-read:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(runBound):
		t.Fatalf("nothing wrote %s within %v:\n%s", fifo, runBound, r.output())
	}
}

// marker is the part of the run's names that holds its process ID.
func (r *run) marker() string {
	return "-" + strconv.Itoa(r.cmd.Process.Pid) + "-"
}

func (r *run) folder() string {
	matches, _ := filepath.Glob(filepath.Join(r.temp, prefix+"*"+r.marker()+"*"))
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}

// project is the run's Compose project, named like its folder.
func (r *run) project(t *testing.T) string {
	t.Helper()
	folder := r.folder()
	if folder == "" {
		t.Fatalf("the run has no folder:\n%s", r.output())
	}
	return filepath.Base(folder)
}

func (r *run) signal(t *testing.T, signal syscall.Signal) {
	t.Helper()
	if err := r.cmd.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}
}

func (r *run) wait(t *testing.T) int {
	t.Helper()
	select {
	case <-r.done:
		return r.status
	case <-time.After(runBound):
		t.Fatalf("the run did not end within %v:\n%s", runBound, r.output())
		return 0
	}
}

// removeAfter removes the run's project and folder, left behind on purpose or by a regression, when the test ends,
// whether or not the test got past its waits: it kills the runner, lets its cleanup process end, and removes the run
// its setup line named, if any. A failed removal fails the test and keeps the folder, which names the project.
func (r *run) removeAfter(t *testing.T) {
	t.Cleanup(func() {
		_ = syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
		select {
		case <-r.settled:
		case <-time.After(runBound):
		}
		found := setUp.FindStringSubmatch(r.output())
		if found == nil {
			return
		}
		folder := found[2]
		if !removeRun(t, found[1]) {
			return
		}
		if err := os.RemoveAll(folder); err != nil {
			t.Errorf("remove the killed run's folder: %v", err)
		}
	})
}

// assertGone checks that the run left neither its project, nor a volume of it, nor its folder.
func assertGone(t *testing.T, r *run) {
	t.Helper()
	assertNothingOf(t, r.folder(), r.marker())
}

// assertNothingOf checks that neither the folder (none: "") nor a project, volume, network or built image whose name
// holds marker is left.
func assertNothingOf(t *testing.T, folder, marker string) {
	t.Helper()
	if _, err := os.Stat(folder); folder != "" && err == nil {
		t.Errorf("the run left its folder %s", folder)
	}
	// Compose lists a project by its containers: a volume, network or built image left without one is found by the
	// project label Compose gives it, and named after the project.
	left := docker(t, "compose", "ls", "--all", "--quiet")
	for _, kind := range []struct{ object, name string }{{"volume", "{{.Name}}"}, {"network", "{{.Name}}"}, {"image", "{{.Repository}}"}} {
		left = append(left, docker(t, kind.object, "ls", "--format", kind.name, "--filter", "label=com.docker.compose.project")...)
	}
	for _, name := range left {
		if strings.HasPrefix(name, prefix) && strings.Contains(name, marker) {
			t.Errorf("the run left %s", name)
		}
	}
}

// failing is a PATH whose docker fails only Compose's step (kill, down) and passes everything else to the real one.
func failing(t *testing.T, step string) string {
	return standIn(t, step, "echo '"+step+" refused' >&2; exit 1")
}

// holding is a PATH whose docker holds the first Compose call of step in it: it writes the FIFO held, then the FIFO
// release, then runs then (":" goes on to the real docker); every other call, and every later one of step,
// passes to the real one.
func holding(t *testing.T, gates, step, then string) string {
	fifos(t, gates, "held", "release")
	return standIn(t, step, "if mkdir '"+filepath.Join(gates, "once")+"' 2>/dev/null; then echo held >'"+
		filepath.Join(gates, "held")+"'; echo >'"+filepath.Join(gates, "release")+"'; "+then+"; fi")
}

// standIn is a PATH whose docker runs body for a call that names step and passes every call on to the real docker.
func standIn(t *testing.T, step, body string) string {
	t.Helper()
	dockerPath, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	// The real docker cannot be made to fail or hold one step on demand; this stand-in does it for that step only.
	script := "#!/bin/sh\ncase \" $* \" in *\" " + step + " \"*) " + body + ";; esac\nexec '" + dockerPath + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(folder, "docker"), []byte(script), 0o500); err != nil {
		t.Fatal(err)
	}
	return "PATH=" + folder + string(os.PathListSeparator) + os.Getenv("PATH")
}

// fifos makes FIFOs of the given names in dir.
func fifos(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := syscall.Mkfifo(filepath.Join(dir, name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// postgresImage is the module's PostgreSQL image, read from its Compose file, so a built image costs no download.
func postgresImage(t *testing.T) string {
	return imageIn(t, "compose.postgres.yaml", "image: ")
}

// cliImage is the Docker CLI image qa-linux takes its docker and Compose from.
func cliImage(t *testing.T) string {
	return strings.Fields(imageIn(t, "../cmd/qa-linux/Dockerfile", "FROM "))[0]
}

// imageIn is what follows start on the first line of a file that starts with it.
func imageIn(t *testing.T, file, start string) string {
	t.Helper()
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(content)) {
		if image, ok := strings.CutPrefix(strings.TrimSpace(line), start); ok {
			return image
		}
	}
	t.Fatalf("%s names no image", file)
	return ""
}

func listed(t *testing.T, project string) bool {
	t.Helper()
	return slices.Contains(docker(t, "compose", "ls", "--all", "--quiet"), project)
}

// docker runs a listing and answers its lines.
func docker(t *testing.T, args ...string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		t.Fatalf("docker %s: %v", strings.Join(args, " "), err)
	}
	return strings.Fields(string(output))
}
