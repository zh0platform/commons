// Package withdb starts one run's test stack, a PostgreSQL server of its own and, if the product asks, a Keycloak and
// a Chromium, as a Compose project, and runs a command against it. A product's runner program parses its own flags
// into a Product and exits with Run's status:
//
//	os.Exit(withdb.Run(product, command))
//
// A product's runner exits 2 for its own usage error; Run answers 1 when the description, the start or a step before the
// command fails, when a signal came before the command, or when the command could not start, otherwise the command's
// status, raised to at least 1 when the removal fails. Each run removes its project and its folder on every exit it
// makes itself; a run whose runner is killed hard is removed by its cleanup process, and one that is still left is
// named, with the commands that remove it, by the next start of the same product on the same machine. A run never
// removes what another run started. One run per process.
//
// The cleanup process is the runner's own binary started again with WITHDB_REAPER=<stage>:<run> (stages detach and
// reap): withdb's package init runs the stage and exits, so a product's main never runs there, but every package init
// before withdb's runs up to twice more per run; a runner's packages' inits do nothing that must happen once. The
// runner arms it through a pipe that ends with the runner and every Docker call it started; at that end without the
// runner's word that it removed the run itself, it removes the run. A stray stage variable changes nothing (exit 2).
//
// With P the product's Variables, Compose and the product's own Compose files read P+ADMIN_PASSWORD, P+SERVER_CERT,
// P+SERVER_KEY, P+SERVER_SPKI (the server key's pin, as Chromium takes it), P+PG_HBA, P+ROOT (the product's Root) and,
// with Keycloak, KEYCLOAK_REALMS. The command gets P+DB_HOST, P+DB_PORT, P+DB_CA, P+DB_ADMIN_PASSWORD and
// P+DB_LOGIN_PASSWORD; with Keycloak, KEYCLOAK_TEST_URL and KEYCLOAK_TEST_CA; with the browser, P+DEVTOOLS (the address
// and port of Chromium's DevTools, the service chrome, port 9222, whose command list a product's file may give as
// Chromium flags); when the product gives Compose files, also Compose's values, COMPOSE_PROJECT_NAME and COMPOSE_FILE.
// On the host the addresses are the loopback ports Docker published. A runner in a container (/.dockerenv) attaches
// its container to the run's network, named after the run, once the services are healthy, and hands out names there:
// postgres.<run> port 5432, https://idp.test.<run>:8443, chrome's IPv4 address on that network with port 9222, and
// WITHDB_NETWORK=<run> for Address. A product's own Compose file may give the postgres service's
// environment entry P+PG_FLAGS, which replaces the module's server flags (-c log_connections=receipt,setup_durations),
// the last -c of a name winning. The server certificate names 127.0.0.1, ::1, postgres, idp.test and the product's
// Names, each name also as <name>.<run>, and never localhost. Every process the runner starts gets the inherited
// environment without the variables the product refuses, without every COMPOSE_* variable and without every name
// above, so a shell that ran or exported another run's settings cannot point this run at that run's servers.
package withdb

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"embed"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zh0platform/commons/keycloak"
	"github.com/zh0platform/commons/nettest"
	"github.com/zh0platform/commons/testdb"
)

// The services and container ports of the stack.
const (
	postgresService = "postgres"
	postgresPort    = "5432"
	keycloakService = "keycloak"
	keycloakPort    = "8443"
	chromeService   = "chrome"
	chromePort      = "9222"
)

const (
	// placeholder starts every variable the embedded Compose files read; the product's Variables replace it.
	placeholder = "WITHDB_"
	// startBound covers bringing the services up on a cold machine. Measured 2026-11-23: downloading the arm64 images
	// takes 35 s (Keycloak, 264 MB) and 28 s (PostgreSQL, 167 MB) one layer after another, a cold Keycloak start about
	// a minute; with extraction about 3 minutes, so 8 leaves more than twice that. Warm: about 3 s, 36 s with Keycloak.
	startBound = 8 * time.Minute
	// healthWait is Compose's own wait for the services' health, inside startBound: a cold Keycloak takes about a
	// minute to be healthy (36 s warm on the CI host), so 4 minutes. Both bounds already held a product's browser runs,
	// which brought up the same Chromium image beside PostgreSQL and Keycloak through the product's own file.
	healthWait = "240"
	// provisionBound covers creating the logins, the template and the schema: under a second measured, a minute for a
	// loaded host.
	provisionBound = time.Minute
	// formsBound covers opening every realm's login form once, Keycloak's first answers to
	// them: 0.3 s measured for two realms on a warm machine (2026-11-29), a minute for a loaded host.
	formsBound = time.Minute
	// removeBound is the fresh bound of the removal, whatever ended the run: removing a project measured 2 to 3 s,
	// with the browser stack's built images under 10 s; 2 minutes for a loaded daemon.
	removeBound = 2 * time.Minute
	// callBound covers a Compose call that only reads (port, ls, logs): measured well under a second.
	callBound = 30 * time.Second
	// pipeWait is how long a Docker call's output pipes stay open after the call ended: the Compose plugin, a child
	// of docker, can hold them, and no other bound ends it. The output read before it is kept.
	pipeWait = 2 * time.Second
	// maxProject keeps a run's name one 63-character DNS label: the owner tag and '-' (9), the process ID (Linux's
	// limit has 7 digits) and '-' (8), and the suffix (8) follow the Project.
	maxProject = 38
)

// The runner's own variables, which no product prefixes: the run's network, on the command of a runner in a container,
// and a cleanup stage with its run's name (reaper.go), on the cleanup process only.
const (
	networkVariable = "WITHDB_NETWORK"
	reaperVariable  = "WITHDB_REAPER"
)

// Address is where this process reaches a service of the run's stack at its container port: by name on the run's
// network when its runner is in a container (it hands the command WITHDB_NETWORK), otherwise published, the answer of
// `docker compose port`. It checks nothing: a wrong service shows in the dial that follows.
func Address(service, port, published string) string {
	if network := os.Getenv(networkVariable); network != "" {
		return net.JoinHostPort(service+"."+network, port)
	}
	return published
}

// hostnameRoot is the root Docker mounts at a container's /etc/hostname: a file in the container's own folder, named
// by its id.
var hostnameRoot = regexp.MustCompile(`/([0-9a-f]{64})/hostname$`)

// ownContainer is the id of the container the runner runs in: empty on the host, where there is no /.dockerenv.
func ownContainer() (string, error) {
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return "", nil
	}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return "", err
	}
	return containerID(string(mounts))
}

// containerID is the id of the container whose mount table mountinfo is (/proc/self/mountinfo): the root of the mount
// at /etc/hostname, never another mount that names an id.
func containerID(mountinfo string) (string, error) {
	for line := range strings.Lines(mountinfo) {
		// The fields are the mount's id, its parent's, the device, the root and the mount point.
		fields := strings.Fields(line)
		if len(fields) > 4 && fields[4] == "/etc/hostname" {
			if found := hostnameRoot.FindStringSubmatch(fields[3]); found != nil {
				return found[1], nil
			}
		}
	}
	return "", errors.New("no container id: /etc/hostname is not mounted from a Docker container's folder")
}

//go:embed compose.postgres.yaml compose.keycloak.yaml compose.chrome.yaml
var embedded embed.FS

// stack is one run's started Compose project.
type stack struct {
	product    Product
	name       string
	folder     string
	container  string    // the runner's container's id; empty on the host
	live       *os.File  // the write end of the cleanup process's liveness pipe, which every Docker call gets
	output     io.Writer // where Docker calls and the services' logs print: standard error; nil, nowhere
	files      []string  // absolute, in order
	base       []string  // the inherited environment every process the runner starts gets
	composeEnv []string  // the run's values for Compose and the product's files
	commandEnv []string  // the run's values for the command

	signals chan os.Signal
	stop    context.Context    // ended by a signal that came before the command
	stopNow context.CancelFunc // ends stop, and with it the Compose call in progress
	mu      sync.Mutex
	command *os.Process // the running command, which receives every signal
	passed  bool        // the command ended with status 0
}

// Product describes one product's test stack: its database (testdb.Product) and what the runner adds. Project and
// Root are required (Check); a zero optional field turns its feature off.
type Product struct {
	testdb.Product
	Project string                 // start of every Compose project and run-folder name, such as "shop-test-"
	Names   []string               // DNS names on the server certificate besides the module's own
	Refused func(name string) bool // inherited variables no process the runner starts may get
	Root    string                 // absolute folder the product's own Compose files resolve from
	Realms  string                 // absolute folder of the Keycloak realm files; empty: no Keycloak
	Files   []string               // the product's own Compose files, after the module's, relative to Root
	Browser bool                   // a Chromium that accepts the server certificate (the service chrome)
	Quiet   bool                   // a failed run prints no service logs
}

var projectForm = regexp.MustCompile(`^[a-z][a-z0-9-]*-$`)

// Check reports the first field of the description that a stack cannot be built from, by its name: the database's
// fields (testdb.Product.Check), then the runner's.
func (p Product) Check() error {
	if err := p.Product.Check(); err != nil {
		return err
	}
	switch {
	case !projectForm.MatchString(p.Project):
		return fmt.Errorf("field Project %q: a lowercase letter, then lowercase letters, digits and '-', ending in '-'", p.Project)
	case len(p.Project) > maxProject:
		return fmt.Errorf("field Project %q: at most %d characters, so a run's name stays one DNS label", p.Project, maxProject)
	case slices.ContainsFunc(p.Names, isLocalhost):
		return errors.New(`field Names: "localhost" stays off the certificate, so dialling it is the wrong-name case`)
	case !filepath.IsAbs(p.Root):
		return fmt.Errorf("field Root %q: an absolute folder", p.Root)
	case p.Realms != "" && !filepath.IsAbs(p.Realms):
		return fmt.Errorf("field Realms %q: an absolute folder", p.Realms)
	}
	return nil
}

// isLocalhost says whether a DNS name is localhost as a certificate check reads it: any case, a final dot or not.
func isLocalhost(name string) bool {
	return strings.EqualFold(strings.TrimSuffix(name, "."), "localhost")
}

// errStopped answers a run that a signal stopped before its command.
var errStopped = errors.New("stopped during setup")

// Run checks the product's description, brings up its stack, runs command against it with the run's settings, removes
// the stack and answers the exit status for the product's runner (package documentation). INT and TERM pass to the
// running command; before it, they stop the start. Each error is printed once, each line after "withdb: ", on standard
// error.
func Run(p Product, command []string) int {
	if len(command) == 0 {
		report(errors.New("setup failed: no command to run"))
		return 1
	}
	s, err := startStack(p)
	if err != nil {
		report(err)
		return 1
	}
	status, err := s.run(command)
	if err != nil {
		report(err)
	}
	if err := s.close(); err != nil {
		report(err)
		return max(status, 1)
	}
	return status
}

// report prints an error, each of its lines (a start failure joined with a failed removal is two) after "withdb: ".
func report(err error) {
	_, _ = fmt.Fprintln(os.Stderr, "withdb: "+strings.ReplaceAll(err.Error(), "\n", "\nwithdb: "))
}

// startStack checks the product's description, reports what killed runs of the product left, and brings up the run's
// stack: its folder, authority, server certificate and passwords, the Compose files, the services, healthy, and the
// provisioned server. It catches INT and TERM from then on. When a step fails or a signal arrives it prints the
// services' logs (unless the product is quiet), removes what it started and answers the error; nothing is left to
// close.
func startStack(p Product) (*stack, error) {
	if err := p.Check(); err != nil {
		return nil, fmt.Errorf("setup failed: checking the description: %w", err)
	}
	container, err := ownContainer()
	if err != nil {
		return nil, fmt.Errorf("setup failed: reading the runner's container: %w", err)
	}
	s := &stack{product: p, name: owner(p) + strconv.Itoa(os.Getpid()) + "-" + strings.ToLower(rand.Text()[:8]), container: container}
	temp, err := filepath.Abs(os.TempDir()) // the cleanup process takes it as an absolute, clean folder
	if err != nil {
		return nil, fmt.Errorf("setup failed: %w", err)
	}
	s.folder, s.output = filepath.Join(temp, s.name), os.Stderr
	s.base = inherited(p)
	s.stop, s.stopNow = context.WithCancel(context.Background())
	s.signals = make(chan os.Signal, 1)
	signal.Notify(s.signals, os.Interrupt, syscall.SIGTERM)
	go s.watch()
	reportLeftovers(s.stop, p, s.base, s.container)
	// A stop that came while the cleanup process started ends the run with nothing made.
	if err := s.startCleanup(); err != nil || s.stop.Err() != nil {
		err = s.setupError("starting the cleanup process", callBound, err)
		s.finish()
		return nil, err
	}
	// The folder is this run's only once it made it: a failure here leaves nothing to remove, and nothing is removed.
	if err := os.Mkdir(s.folder, 0o700); err != nil {
		s.finish()
		return nil, fmt.Errorf("setup failed: %w", err)
	}
	// It already catches INT and TERM, has its cleanup process and owns its folder: a test that stops a run during setup
	// waits for this line.
	_, _ = fmt.Fprintf(os.Stderr, "withdb: setting up %s in %s\n", s.name, s.folder)
	if err := s.start(); err != nil {
		if removeErr := s.remove(!p.Quiet); removeErr != nil {
			err = errors.Join(err, removeErr)
		}
		s.finish()
		return nil, err
	}
	return s, nil
}

func (s *stack) start() error {
	server, err := s.writeFiles()
	if err != nil {
		return fmt.Errorf("setup failed: %w", err)
	}
	ctx, cancel := context.WithTimeout(s.stop, startBound)
	defer cancel()
	up := []string{}
	for _, file := range s.files {
		up = append(up, "--file", file)
	}
	up = append(up, "up", "--detach", "--wait", "--wait-timeout", healthWait)
	if _, err := s.compose(ctx, up...); err != nil {
		return s.setupError("bringing up", startBound, err)
	}
	if s.container != "" {
		// Docker refuses a container on the host network, and one whose product file renamed the default network finds
		// no network of the run's name: either fails the start with Docker's message.
		ctx, cancel := context.WithTimeout(s.stop, callBound)
		defer cancel()
		if _, err := s.docker(ctx, "network", "connect", s.name, s.container); err != nil {
			return s.setupError("attaching to the run's network", callBound, err)
		}
		s.commandEnv = append(s.commandEnv, network.in(s.product)+"="+s.name)
	}
	host, port, err := s.address(postgresService, postgresService, postgresPort)
	if err != nil {
		return s.setupError("reading a port", callBound, err)
	}
	server.Host, server.Port = host, port
	// A bound of its own, not what is left of the start's, so an expired one is named truthfully.
	provisionCtx, cancelProvision := context.WithTimeout(s.stop, provisionBound)
	defer cancelProvision()
	if err := testdb.Provision(provisionCtx, s.product.Product, server); err != nil {
		return s.setupError("provisioning", provisionBound, err)
	}
	s.commandEnv = append(s.commandEnv, s.product.ServerEnviron(server)...)
	if s.product.Realms != "" {
		host, port, err := s.address(keycloakService, keycloakAlias, keycloakPort)
		if err != nil {
			return s.setupError("reading a port", callBound, err)
		}
		address := "https://" + net.JoinHostPort(host, port)
		formsCtx, cancelForms := context.WithTimeout(s.stop, formsBound)
		defer cancelForms()
		if err := openLoginForms(formsCtx, address, server.CA, s.product.Realms); err != nil {
			return s.setupError("opening the realms' login forms", formsBound, err)
		}
		s.commandEnv = append(s.commandEnv, keycloakURL.in(s.product)+"="+address, keycloakCA.in(s.product)+"="+server.CA)
	}
	if s.product.Browser {
		host, port, err := s.address(chromeService, chromeService, chromePort)
		if err != nil {
			return s.setupError("reading a port", callBound, err)
		}
		if s.container != "" {
			// DevTools refuses a Host header that is neither an IP address nor localhost; socat listens on IPv4 only.
			ctx, cancel := context.WithTimeout(s.stop, callBound)
			defer cancel()
			found, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
			if err != nil {
				return s.setupError("looking up chrome's address", callBound, err)
			}
			host = found[0].String()
		}
		s.commandEnv = append(s.commandEnv, devTools.in(s.product)+"="+net.JoinHostPort(host, port))
	}
	if len(s.product.Files) > 0 {
		// The command addresses the stack with plain docker compose, over the same files in the same order.
		s.commandEnv = append(s.commandEnv, s.composeEnv...)
		s.commandEnv = append(s.commandEnv,
			"COMPOSE_PROJECT_NAME="+s.name, "COMPOSE_FILE="+strings.Join(s.files, string(os.PathListSeparator)))
	}
	if s.stop.Err() != nil {
		return errStopped
	}
	return nil
}

// setupError names the failed step, or the signal or the step's bound that ended it.
func (s *stack) setupError(step string, bound time.Duration, err error) error {
	switch {
	case s.stop.Err() != nil:
		return errStopped
	// A pipe's read deadline (the cleanup process's ready byte) is the step's bound too.
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return fmt.Errorf("setup failed: %s: no answer within %v: %w", step, bound, err)
	}
	return fmt.Errorf("setup failed: %s: %w", step, err)
}

// writeFiles makes the run's secrets and writes the module's Compose files, with the product's prefix, into the run's
// folder. The secrets reach Compose only through its environment, never a file. It answers the server's authority and
// passwords; its address comes once it runs.
func (s *stack) writeFiles() (testdb.Server, error) {
	p := s.product
	authority, err := nettest.NewAuthority()
	if err != nil {
		return testdb.Server{}, err
	}
	var names []string
	for _, name := range append([]string{postgresService, keycloakAlias}, p.Names...) {
		names = append(names, name, name+"."+s.name)
	}
	certPEM, keyPEM, err := authority.ServerCertificate(names...)
	if err != nil {
		return testdb.Server{}, err
	}
	pin, err := publicKeyPin(certPEM)
	if err != nil {
		return testdb.Server{}, err
	}
	server := testdb.Server{CA: authority.PEM(), AdminPassword: rand.Text(), LoginPassword: rand.Text()}
	for _, value := range []struct {
		variable runnerVariable
		value    string
	}{
		{adminPassword, server.AdminPassword}, {serverCert, certPEM}, {serverKey, keyPEM},
		{serverPin, pin}, {pgHBA, hba(p)}, {root, p.Root},
	} {
		s.composeEnv = append(s.composeEnv, value.variable.in(p)+"="+value.value)
	}
	files := []string{"compose.postgres.yaml"}
	if p.Realms != "" {
		files = append(files, "compose.keycloak.yaml")
		s.composeEnv = append(s.composeEnv, realms.in(p)+"="+p.Realms)
	}
	if p.Browser {
		files = append(files, "compose.chrome.yaml")
	}
	for _, name := range files {
		content, err := embedded.ReadFile(name)
		if err != nil {
			return testdb.Server{}, err
		}
		path := filepath.Join(s.folder, name)
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(content), placeholder, p.Variables)), 0o600); err != nil {
			return testdb.Server{}, err
		}
		s.files = append(s.files, path)
	}
	for _, file := range p.Files {
		if !filepath.IsAbs(file) {
			file = filepath.Join(p.Root, file)
		}
		s.files = append(s.files, file)
	}
	return server, nil
}

// runnerVariable is a variable the runner sets besides the server's (testdb.Product.ServerVariables). Every one is in
// runnerVariables, which inherited drops, so no variable the runner sets can be missing from the filter.
type runnerVariable int

const (
	adminPassword runnerVariable = iota // Compose's and the product's files'
	serverCert
	serverKey
	serverPin
	pgHBA
	root
	devTools // the command's: the address of Chromium's DevTools
	keycloakURL
	keycloakCA
	realms  // Compose's: the realm folder
	network // the command's: the run's network, for Address
	reaper  // the cleanup process's: its stage and run
	runnerVariableCount
)

// runnerVariables are their names, after the product's prefix where prefixed.
var runnerVariables = [runnerVariableCount]struct {
	name     string
	prefixed bool
}{
	adminPassword: {"ADMIN_PASSWORD", true},
	serverCert:    {"SERVER_CERT", true},
	serverKey:     {"SERVER_KEY", true},
	serverPin:     {"SERVER_SPKI", true},
	pgHBA:         {"PG_HBA", true},
	root:          {"ROOT", true},
	devTools:      {"DEVTOOLS", true},
	keycloakURL:   {keycloak.URLVariable, false},
	keycloakCA:    {keycloak.CAVariable, false},
	realms:        {"KEYCLOAK_REALMS", false},
	network:       {networkVariable, false},
	reaper:        {reaperVariable, false},
}

// in is the variable's name for a product.
func (v runnerVariable) in(p Product) string {
	if runnerVariables[v].prefixed {
		return p.Variables + runnerVariables[v].name
	}
	return runnerVariables[v].name
}

// runnerNames are the names of every variable the runner sets: the server's, then runnerVariables'.
func runnerNames(p Product) []string {
	names := p.ServerVariables()
	for v := range runnerVariableCount {
		names = append(names, v.in(p))
	}
	return names
}

// keycloakAlias is Keycloak's name on the stack's network (compose.keycloak.yaml), on the server certificate.
const keycloakAlias = "idp.test"

// hba allows TLS for every login, and plaintext only for the product's plaintext logins (all its logins when it lists
// none) on the lost-commit tests' databases, which the relay reaches on loopback. The image's own health check uses
// the server's socket.
func hba(p Product) string {
	plaintext := p.PlaintextLogins
	if len(plaintext) == 0 {
		plaintext = p.Logins
	}
	return "local all " + testdb.Administrator + " trust\n" +
		"hostssl all all 0.0.0.0/0 scram-sha-256\n" +
		"hostssl all all ::/0 scram-sha-256\n" +
		`hostnossl "/^` + testdb.PlaintextPrefix + `" ` + strings.Join(plaintext, ",") + " 0.0.0.0/0 scram-sha-256\n"
}

// publicKeyPin is the base64 SHA-256 of a PEM certificate's public key, the form Chromium's
// --ignore-certificate-errors-spki-list takes.
func publicKeyPin(certPEM string) (string, error) {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return "", errors.New("the server certificate is not PEM")
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(certificate.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:]), nil
}

// address is the host and port at which the runner and the command reach a service's container port: its name on the
// run's network for a runner in a container, otherwise the loopback port Docker published.
func (s *stack) address(service, name, port string) (string, string, error) {
	if s.container != "" {
		return name + "." + s.name, port, nil
	}
	ctx, cancel := context.WithTimeout(s.stop, callBound)
	defer cancel()
	answer, err := s.compose(ctx, "port", service, port)
	if err != nil {
		return "", "", fmt.Errorf("compose port %s: %w", service, err)
	}
	host, published, err := net.SplitHostPort(strings.TrimSpace(string(answer)))
	if err != nil {
		return "", "", fmt.Errorf("compose port %s answered %q", service, answer)
	}
	return host, published, nil
}

// run runs the command with the run's settings, which win over every inherited variable, and passes every INT and
// TERM the runner receives on to it. The command's lifetime has no bound of its own: the caller's (a CI job's timeout)
// applies. It answers the command's status, at least 1 when it did not end with 0; a command skipped by a signal that
// came first, or one that could not start, is an error with status 1.
func (s *stack) run(command []string) (int, error) {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = slices.Concat(s.base, s.commandEnv)
	s.mu.Lock()
	if s.stop.Err() != nil {
		s.mu.Unlock()
		return 1, errStopped
	}
	if err := cmd.Start(); err != nil {
		s.mu.Unlock()
		return 1, err
	}
	s.command = cmd.Process
	s.mu.Unlock()
	err := cmd.Wait()
	s.mu.Lock()
	s.command = nil
	s.mu.Unlock()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return max(exit.ExitCode(), 1), nil
	}
	if err != nil {
		return 1, err
	}
	s.passed = true
	return 0, nil
}

// close prints the services' logs unless a command passed or the product is quiet, removes the project with its
// volumes, orphans and locally built images, and the run's folder, under a fresh bound, and stops catching signals.
// It answers an error naming the project and the commands that remove it when the removal fails.
func (s *stack) close() error {
	err := s.remove(!s.passed && !s.product.Quiet)
	s.finish()
	return err
}

// remove prints the logs if asked and removes the project and the folder.
func (s *stack) remove(withLogs bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), removeBound)
	defer cancel()
	if withLogs {
		logsCtx, cancelLogs := context.WithTimeout(ctx, callBound)
		logs, _ := s.compose(logsCtx, "logs", "--no-color")
		cancelLogs()
		_, _ = s.output.Write(logs)
	}
	// The folder goes only once the project is gone: it is what the next start finds a leftover by. Every step runs,
	// so a failed kill still leaves down to remove what it can. The removal passes only once Docker answers that no
	// network of the run's name is left: down leaves one a container is still attached to and exits 0.
	var failed error
	for _, args := range removalCommands(s.name, s.container) {
		if _, err := s.docker(ctx, args...); err != nil && args[0] != "network" {
			failed = errors.Join(failed, err)
		}
	}
	if failed == nil {
		failed = s.networkGone(ctx)
	}
	if failed != nil {
		return fmt.Errorf("removing %s failed: %w; remove it with: %s", s.name, failed, removal(s.name, s.folder, s.container))
	}
	if err := os.RemoveAll(s.folder); err != nil {
		return fmt.Errorf("removing the folder of %s failed: %w; remove it with: rm -rf %s", s.name, err, quoted(s.folder))
	}
	return nil
}

// networkGone answers nil only when Docker lists no network of the run's name.
func (s *stack) networkGone(ctx context.Context) error {
	listed, err := s.docker(ctx, "network", "ls", "--filter", "name="+s.name, "--format", "{{.Name}}")
	if err != nil {
		return fmt.Errorf("listing the run's network: %w", err)
	}
	if slices.Contains(strings.Fields(string(listed)), s.name) {
		return fmt.Errorf("the network %s is still there", s.name)
	}
	return nil
}

// removal is the commands that remove a run's project, which need no Compose file, and its folder by hand.
func removal(name, folder, container string) string {
	return projectRemoval(name, container) + " && rm -rf " + quoted(folder)
}

// projectRemoval is the commands that remove a run's project by its name, joined so that a network already gone stops
// nothing.
func projectRemoval(name, container string) string {
	var commands []string
	for _, args := range removalCommands(name, container) {
		commands = append(commands, "docker "+strings.Join(args, " "))
	}
	return strings.Join(commands, "; ")
}

// removalCommands are the Docker calls that remove a run's project, which need no Compose file: for a runner in a
// container, the disconnect of that container first, whose failure (a network already gone) is none; then kill,
// which ends every container, a one-off one (compose run) included, which down leaves running with the network and
// volumes it holds; then down, with the project's volumes, orphans and the images Compose built for it.
func removalCommands(name, container string) [][]string {
	var commands [][]string
	if container != "" {
		commands = append(commands, []string{"network", "disconnect", "--force", name, container})
	}
	return append(commands,
		[]string{"compose", "-p", name, "kill", "--remove-orphans"},
		[]string{"compose", "-p", name, "down", "--volumes", "--remove-orphans", "--rmi", "local"})
}

// quoted is a path as one shell word.
func quoted(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// command is a call bound to ctx that gives up its output pipes pipeWait after it ended: docker runs Compose as a
// plugin, a child that can keep them after docker ended or was killed, and Wait would wait for it.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = pipeWait
	return cmd
}

// output runs a command made by command and answers its standard output. A call that ended with status 0 while a
// child still held its pipes succeeded: its output read before pipeWait is kept.
func output(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return out, err
}

// compose runs one Compose command on the project.
func (s *stack) compose(ctx context.Context, args ...string) ([]byte, error) {
	return s.docker(ctx, append([]string{"compose", "--project-name", s.name}, args...)...)
}

// docker runs one Docker command from the product's root, in the run's Compose environment.
func (s *stack) docker(ctx context.Context, args ...string) ([]byte, error) {
	cmd := command(ctx, "docker", args...)
	if s.live != nil {
		cmd.ExtraFiles = []*os.File{s.live} // the cleanup process waits for every Docker call the runner started
	}
	cmd.Dir, cmd.Env, cmd.Stderr = s.product.Root, slices.Concat(s.base, s.composeEnv), s.output
	answer, err := output(cmd)
	if err != nil && ctx.Err() != nil {
		// A process the context killed reports only "signal: killed": the context says why.
		err = fmt.Errorf("%w (%w)", err, ctx.Err())
	}
	return answer, err
}

// watch passes every INT and TERM to the running command; before the command, it marks the run stopped and ends the
// Compose call in progress.
func (s *stack) watch() {
	for received := range s.signals {
		s.mu.Lock()
		if s.command != nil {
			_ = s.command.Signal(received)
		} else {
			s.stopNow()
		}
		s.mu.Unlock()
	}
}

// finish ends the run's own part: it tells the cleanup process the removal ran (release), stops catching signals and
// ends the Compose call in progress.
func (s *stack) finish() {
	s.release()
	signal.Stop(s.signals)
	close(s.signals)
	s.stopNow()
}

// inherited is the runner's environment without the variables the product refuses, without Compose's own and
// without every name the runner sets, so a shell that ran or exported another run's settings cannot point this run
// at that run's servers.
func inherited(p Product) []string {
	names := runnerNames(p)
	var kept []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		refused := p.Refused != nil && p.Refused(name)
		if !refused && !strings.HasPrefix(name, "COMPOSE_") && !slices.Contains(names, name) {
			kept = append(kept, entry)
		}
	}
	return kept
}
