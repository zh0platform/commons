// Package testdb gives tests their own PostgreSQL database on the server a withdb runner started: a clone of a
// template that holds what a product's deployment provisions (its logins and its schema). A product describes
// itself once, in a Product, which both its runner and its tests use.
package testdb

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Product describes one product's database: its server's logins and statements, and the template its test databases
// are cloned from. Variables, Logins, Template, Schema and SchemaOwner are required (Check); a zero optional field turns
// its feature off. A runner's own fields (its project, certificate names, Compose files) are withdb's.
type Product struct {
	Variables string   // start of every variable the runner sets but the Keycloak and Compose names, such as "SHOP_TEST_"
	Logins    []string // the server's logins, all with the run's login password
	// PlaintextLogins are the logins the server admits without TLS on the PlaintextPrefix databases; empty: all Logins.
	PlaintextLogins []string
	// Statements run as the administrator after the logins exist: an attribute by ALTER ROLE, a role without login, a
	// grant. They never carry the password.
	Statements  []string
	Template    string                      // the template database every test database is cloned from
	Schema      string                      // the schema created in the template
	SchemaOwner string                      // the login that owns Schema; one of Logins
	Migrate     func(testing.TB, *Database) // the product's migration step for one test database
}

var (
	variableForm = regexp.MustCompile(`^[A-Z][A-Z0-9_]*_$`)
	sqlName      = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
)

// Check reports the first field of the description that a server cannot be provisioned from, by its name.
func (p Product) Check() error {
	switch {
	case !variableForm.MatchString(p.Variables):
		return fmt.Errorf("field Variables %q: upper-case letters, digits and '_', ending in '_'", p.Variables)
	case len(p.Logins) == 0:
		return errors.New("field Logins: at least one login")
	case !slices.Contains(p.Logins, p.SchemaOwner):
		return fmt.Errorf("field SchemaOwner %q: one of Logins", p.SchemaOwner)
	case slices.ContainsFunc(p.PlaintextLogins, func(login string) bool { return !slices.Contains(p.Logins, login) }):
		return fmt.Errorf("field PlaintextLogins %v: each one of Logins", p.PlaintextLogins)
	}
	fields := []struct{ field, name string }{{"Template", p.Template}, {"Schema", p.Schema}}
	for _, login := range p.Logins {
		fields = append(fields, struct{ field, name string }{"Logins", login})
	}
	for _, f := range fields {
		if !sqlName.MatchString(f.name) || f.name == admin {
			return fmt.Errorf("field %s %q: a lowercase SQL name other than %s", f.field, f.name, admin)
		}
	}
	return nil
}

// PlaintextPrefix starts the names of the databases on which the server accepts the product's plaintext logins
// without TLS, for a relay between a test and the server that can drop an answer.
const PlaintextPrefix = "lostcommit_"

// Administrator is the server's superuser, the image's own.
const Administrator = "postgres"

const (
	admin = Administrator
	// cloneLock serializes CREATE DATABASE … TEMPLATE, which fails while another copy of the template runs.
	cloneLock = 7_150_001
	// migrateLock lets one test program of a run make a template's migrated copy while the others wait for it.
	migrateLock = 7_150_002
	// copyInUse, with the copy's name hashed, is held shared by every process that uses a migrated copy, until it ends.
	copyInUse = 7_150_003
)

// Server is where the run's PostgreSQL listens and its two passwords: the administrator's and the logins'.
type Server struct {
	Host, Port, CA, AdminPassword, LoginPassword string
}

// serverFields pairs each field of the Server with the suffix, after the product's Variables, of the variable that
// hands it to the command.
var serverFields = []struct {
	suffix string
	field  func(*Server) *string
}{
	{"DB_HOST", func(s *Server) *string { return &s.Host }},
	{"DB_PORT", func(s *Server) *string { return &s.Port }},
	{"DB_CA", func(s *Server) *string { return &s.CA }},
	{"DB_ADMIN_PASSWORD", func(s *Server) *string { return &s.AdminPassword }},
	{"DB_LOGIN_PASSWORD", func(s *Server) *string { return &s.LoginPassword }},
}

// ServerVariables are the names under which a runner hands the Server to its command.
func (p Product) ServerVariables() []string {
	names := make([]string, len(serverFields))
	for i, f := range serverFields {
		names[i] = p.Variables + f.suffix
	}
	return names
}

// ServerEnviron is the Server as NAME=value entries for the command.
func (p Product) ServerEnviron(s Server) []string {
	environ := make([]string, len(serverFields))
	for i, f := range serverFields {
		environ[i] = p.Variables + f.suffix + "=" + *f.field(&s)
	}
	return environ
}

// server reads the Server the runner handed to this process; the error names the first missing variable.
func (p Product) server() (Server, error) {
	var s Server
	for _, f := range serverFields {
		name := p.Variables + f.suffix
		value, ok := os.LookupEnv(name)
		if !ok {
			return Server{}, fmt.Errorf("%s is not set: run this through the product's withdb runner", name)
		}
		*f.field(&s) = value
	}
	return s, nil
}

// Provision creates the product's logins, then its statements, then the template with its schema, as a deployment
// does. It runs with every kind of statement logging off, so no statement that carries the login
// password, failed or not, reaches the server's log, which a failed run prints.
func Provision(ctx context.Context, p Product, s Server) error {
	conn, err := connect(ctx, s, admin, s.AdminPassword, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	// Every setting that can put a statement's text in the log is off for this connection, whatever flags a product
	// gives the server; the transaction sample rate is decided when a transaction starts, so it is set before BEGIN.
	statements := []string{
		"SET log_statement = 'none'",
		"SET log_min_duration_statement = -1",
		"SET log_min_duration_sample = -1",
		"SET log_transaction_sample_rate = 0",
		"SET log_min_error_statement = panic",
		"BEGIN",
	}
	for _, login := range p.Logins {
		statements = append(statements, "CREATE ROLE "+login+" LOGIN PASSWORD '"+s.LoginPassword+"'")
	}
	statements = append(statements, "COMMIT")
	statements = append(statements, p.Statements...)
	statements = append(statements, "CREATE DATABASE "+p.Template+" TEMPLATE template0")
	for _, statement := range statements {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return err
		}
	}
	tmpl, err := connect(ctx, s, admin, s.AdminPassword, p.Template)
	if err != nil {
		return err
	}
	defer func() { _ = tmpl.Close(ctx) }()
	_, err = tmpl.Exec(ctx, "CREATE SCHEMA "+p.Schema+" AUTHORIZATION "+p.SchemaOwner)
	return err
}

// Database is one test's own database.
type Database struct {
	Name    string
	product Product
	server  Server
}

// New clones the template into a database only this test uses, closed like a deployment's (CONNECT for the
// product's logins only), and drops it when the test ends. A missing server is a setup failure, never a skip.
func New(t testing.TB, p Product) *Database {
	t.Helper()
	return newNamed(t, p, "test_")
}

// NewMigrated is New with the product's migration step applied. The step runs once per test binary and template: the
// binary's first test migrates one database and keeps a copy on the run's server, and every later test of that binary,
// in this process or another, clones the copy. A mutated binary migrates with its own code, so no mutant reads another's
// schema. A clone carries the schema and its objects with their grants and statistics, not the database's own settings
// or grants (ALTER DATABASE, GRANT … ON DATABASE), nor when its tables were last analyzed or its activity counters; a
// test that reads those, like a test of the migrations themselves, takes New and calls Migrate.
func NewMigrated(t testing.TB, p Product) *Database {
	t.Helper()
	migrated := p
	migrated.Template = migratedTemplate(t, p)
	return New(t, migrated)
}

// migratedTemplates holds the copies this process has found or made, by template, and per server the connection that
// marks them in use until the process ends.
var migratedTemplates struct {
	lock    sync.Mutex
	names   map[string]string
	holders map[Server]*pgx.Conn
}

// testBinary names the running test binary by its content: the same build finds the same copy.
var testBinary = sync.OnceValues(func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	content, err := os.ReadFile(path) //nolint:gosec // the running test binary itself
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:6]), nil
})

// copyName is the migrated copy's name: "migrated_", the binary and the template's own hash; under PostgreSQL's 63 bytes
// whatever the template is called.
var copyName = regexp.MustCompile(`^migrated_[0-9a-f]{12}_[0-9a-f]{8}$`)

// migratedTemplate returns p's migrated copy for this binary, and makes it when none is on the server. Every process
// that uses a copy marks it in use until it ends, whichever process made it; looking for one drops the copies no running
// process uses, so a mutation run leaves those of the binaries still running.
func migratedTemplate(t testing.TB, p Product) string {
	t.Helper()
	migratedTemplates.lock.Lock()
	defer migratedTemplates.lock.Unlock()
	if name, ok := migratedTemplates.names[p.Template]; ok {
		return name
	}
	build, err := testBinary()
	if err != nil {
		t.Fatalf("name the test binary: %v", err)
	}
	sum := sha256.Sum256([]byte(p.Template))
	name := "migrated_" + build + "_" + hex.EncodeToString(sum[:4])
	s, err := p.server()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	conn, err := connect(ctx, s, admin, s.AdminPassword, "postgres")
	if err != nil {
		t.Fatalf("test database server: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	// One process of a binary makes the copy; the others wait here, then find it.
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock("+strconv.Itoa(migrateLock)+")"); err != nil {
		t.Fatalf("make the migrated template: %v", err)
	}
	defer func() { _, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock("+strconv.Itoa(migrateLock)+")") }()
	rows, err := conn.Query(ctx, "SELECT datname FROM pg_database WHERE datname LIKE 'migrated\\_%'")
	if err != nil {
		t.Fatalf("make the migrated template: %v", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("make the migrated template: %v", err)
	}
	found := false
	for _, existing := range names {
		if existing == name {
			found = true
		} else if copyName.MatchString(existing) {
			dropUnused(ctx, t, conn, existing)
		}
	}
	if !found {
		source := New(t, p)
		source.Migrate(t)
		if t.Failed() {
			t.Fatal("the migration step failed, so no migrated template is kept")
		}
		// A template takes no connection while it is copied: the migration step's connections to the source, which
		// only this call uses, end first. The copy takes no connection at all: tests clone it and never use it.
		for _, statement := range []string{
			"ALTER DATABASE " + source.Name + " ALLOW_CONNECTIONS false",
			// With a timeout, pg_terminate_backend waits until the connection has ended.
			"SELECT pg_terminate_backend(pid, 60000) FROM pg_stat_activity WHERE datname = '" + source.Name + "' AND pid <> pg_backend_pid()",
			"SELECT pg_advisory_lock(" + strconv.Itoa(cloneLock) + ")",
			"CREATE DATABASE " + name + " TEMPLATE " + source.Name + " ALLOW_CONNECTIONS false",
			"SELECT pg_advisory_unlock(" + strconv.Itoa(cloneLock) + ")",
		} {
			if _, err := conn.Exec(ctx, statement); err != nil {
				t.Fatalf("make the migrated template: %v", err)
			}
		}
	}
	// Taken before migrateLock is released, so no sweep runs between finding the copy and marking it in use.
	holder := migratedTemplates.holders[s]
	if holder == nil {
		// Never closed: the server ends its session, and so its marks, when this process ends.
		if holder, err = connect(ctx, s, admin, s.AdminPassword, "postgres"); err != nil {
			t.Fatalf("test database server: %v", err)
		}
		if migratedTemplates.holders == nil {
			migratedTemplates.holders = map[Server]*pgx.Conn{}
		}
		migratedTemplates.holders[s] = holder
	}
	if _, err := holder.Exec(ctx, "SELECT pg_advisory_lock_shared($1, hashtext($2))", copyInUse, name); err != nil {
		t.Fatalf("mark the migrated template in use: %v", err)
	}
	if migratedTemplates.names == nil {
		migratedTemplates.names = map[string]string{}
	}
	migratedTemplates.names[p.Template] = name
	return name
}

// dropUnused drops a migrated copy that no running process uses. A hash shared with a copy in use only keeps it longer.
func dropUnused(ctx context.Context, t testing.TB, conn *pgx.Conn, name string) {
	t.Helper()
	var unused bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1, hashtext($2))", copyInUse, name).Scan(&unused); err != nil {
		t.Fatalf("drop an unused migrated template: %v", err)
	}
	if !unused {
		return
	}
	defer func() { _, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1, hashtext($2))", copyInUse, name) }()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
		t.Fatalf("drop an unused migrated template: %v", err)
	}
}

// Migrate applies the product's migration step to this database.
func (d *Database) Migrate(t testing.TB) {
	t.Helper()
	if d.product.Migrate == nil {
		t.Fatal("the product has no migration step (Product.Migrate)")
	}
	d.product.Migrate(t, d)
}

// NewPlaintext is New for a database the server also accepts without TLS, for a relay that can drop an answer.
func NewPlaintext(t testing.TB, p Product) *Database {
	t.Helper()
	return newNamed(t, p, PlaintextPrefix)
}

// TemplateDatabase is the run's template, for a command that is not a test (a development server, a seeder). It is
// not dropped.
func TemplateDatabase(p Product) (*Database, error) {
	s, err := p.server()
	if err != nil {
		return nil, err
	}
	return &Database{Name: p.Template, product: p, server: s}, nil
}

func newNamed(t testing.TB, p Product, prefix string) *Database {
	t.Helper()
	s, err := p.server()
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	d := &Database{Name: prefix + hex.EncodeToString(raw), product: p, server: s}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := connect(ctx, s, admin, s.AdminPassword, "postgres")
	if err != nil {
		t.Fatalf("test database server: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	t.Cleanup(func() { d.drop(t) })
	statements := []string{
		"SELECT pg_advisory_lock(" + strconv.Itoa(cloneLock) + ")",
		"CREATE DATABASE " + d.Name + " TEMPLATE " + p.Template,
		"SELECT pg_advisory_unlock(" + strconv.Itoa(cloneLock) + ")",
		"REVOKE ALL ON DATABASE " + d.Name + " FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + d.Name + " TO " + strings.Join(p.Logins, ", "),
	}
	for _, statement := range statements {
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatalf("create test database: %v", err)
		}
	}
	return d
}

func (d *Database) drop(t testing.TB) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := connect(ctx, d.server, admin, d.server.AdminPassword, "postgres")
	if err != nil {
		t.Errorf("drop %s: %v", d.Name, err)
		return
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+d.Name+" WITH (FORCE)"); err != nil {
		t.Errorf("drop %s: %v", d.Name, err)
	}
}

// RestoreLikeInfra dumps this database and restores it the way a deployment's restore does: pg_dump in custom
// format without the rows of unlogged tables, a target created closed from template0 (CONNECT for the given logins
// only), pg_restore in one transaction with owners and grants. The programs run inside the server's container and get
// no rows, so only their exit status decides; one that fails fails the test, naming it. The copy is dropped when the
// test ends.
func (d *Database) RestoreLikeInfra(t testing.TB, logins ...string) *Database {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := connect(ctx, d.server, admin, d.server.AdminPassword, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	target := &Database{Name: "restored_" + d.Name, product: d.product, server: d.server}
	dump := "/tmp/" + d.Name + ".dump"
	t.Cleanup(func() { target.drop(t) })
	if err := runOnServer(ctx, conn, "pg_dump --format=custom --no-unlogged-table-data --file="+dump+" --dbname="+d.Name); err != nil {
		t.Fatalf("restore: %v", err)
	}
	statements := []string{
		"CREATE DATABASE " + target.Name + " OWNER " + admin + " TEMPLATE template0 ALLOW_CONNECTIONS false",
		"REVOKE ALL ON DATABASE " + target.Name + " FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + target.Name + " TO " + strings.Join(logins, ", "),
		"ALTER DATABASE " + target.Name + " ALLOW_CONNECTIONS true",
	}
	for _, statement := range statements {
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatalf("restore: %v", err)
		}
	}
	if err := runOnServer(ctx, conn, "pg_restore --single-transaction --exit-on-error --dbname="+target.Name+" "+dump); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if err := runOnServer(ctx, conn, "rm -f "+dump); err != nil {
		t.Fatalf("remove the dump: %v", err)
	}
	return target
}

// runOnServer runs program inside the server's container, through COPY TO PROGRAM as the server's administrator. The
// program gets no rows: one that exits without reading its input could otherwise fail the COPY with a broken pipe, so
// its exit status alone decides.
func runOnServer(ctx context.Context, conn *pgx.Conn, program string) error {
	_, err := conn.Exec(ctx, "COPY (SELECT WHERE false) TO PROGRAM '"+program+"'")
	return err
}

// WaitForLockWait waits until at least waiters connections of the given application name wait on a lock here. Only
// the administrator sees another login's wait state. Connecting and every look end at within, so a server that stops
// answering fails the test there too.
func (d *Database) WaitForLockWait(t testing.TB, application string, waiters int, within time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), within)
	defer cancel()
	fail := func(err error) {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatalf("fewer than %d %s connections waited on a lock within %v", waiters, application, within)
		}
		t.Fatal(err)
	}
	conn, err := connect(ctx, d.server, admin, d.server.AdminPassword, d.Name)
	if err != nil {
		fail(err)
	}
	defer func() { _ = conn.Close(context.Background()) }() // closing a read-only inspection loses nothing
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		var waiting int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = $1 AND application_name = $2 AND wait_event_type = 'Lock'`, d.Name, application).Scan(&waiting); err != nil {
			fail(err)
		}
		if waiting >= waiters {
			return
		}
		select {
		case <-ctx.Done():
			fail(ctx.Err())
		case <-tick.C:
		}
	}
}

// Settings are the plain connection settings of one login on a database; an empty CA means plaintext.
type Settings struct {
	Host     string
	Port     int
	Database string
	Login    string
	Password string
	CA       string // the authority's certificate, PEM
}

// Settings connect a login to this database with TLS, verified against the run's authority.
func (d *Database) Settings(login string) Settings {
	port, _ := strconv.Atoi(d.server.Port)
	return Settings{
		Host: d.server.Host, Port: port, Database: d.Name, Login: login,
		Password: d.server.LoginPassword, CA: d.server.CA,
	}
}

// Admin connects to this database as the server's administrator, for test setup and inspection only.
func (d *Database) Admin(t testing.TB) *pgx.Conn {
	t.Helper()
	return d.Connect(t, admin, d.server.AdminPassword)
}

// Connect opens a direct connection as any login, closed when the test ends.
func (d *Database) Connect(t testing.TB, login, password string) *pgx.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := connect(ctx, d.server, login, password, d.Name)
	if err != nil {
		t.Fatalf("connect %s: %v", login, err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// LoginsPassword is the logins' password, for a test that creates a login of its own.
func (d *Database) LoginsPassword() string {
	return d.server.LoginPassword
}

func connect(ctx context.Context, s Server, login, password, database string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig("sslmode=disable")
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(s.Port, 10, 16)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(s.CA)) {
		return nil, errors.New("no test authority")
	}
	cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.Database = s.Host, uint16(port), login, password, database
	cfg.TLSConfig = &tls.Config{RootCAs: roots, ServerName: s.Host, MinVersion: tls.VersionTLS12}
	cfg.Fallbacks = nil
	return pgx.ConnectConfig(ctx, cfg)
}
