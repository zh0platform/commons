//go:build database

package testdb_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/zh0platform/commons/internal/selftest"
	"github.com/zh0platform/commons/testdb"
)

func product(t *testing.T) testdb.Product {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return selftest.Product(root).Product
}

// The test product's provisioning, as a deployment does it: its four logins, the one that bypasses row
// security, the role without login granted with SET and without INHERIT, its schema owned by its migration login, and
// test databases closed to everyone but its logins.
func TestProvisioningMatchesTheProductsDescription(t *testing.T) {
	database := testdb.NewMigrated(t, product(t))
	admin := database.Admin(t)
	ctx := context.Background()
	var bypass, schedulerLogin, inherit, set bool
	var owner string
	if err := admin.QueryRow(ctx, `SELECT
		(SELECT rolbypassrls FROM pg_roles WHERE rolname = $1),
		(SELECT rolcanlogin FROM pg_roles WHERE rolname = $2),
		m.inherit_option, m.set_option,
		(SELECT nspowner::regrole::text FROM pg_namespace WHERE nspname = 'shop')
		FROM pg_auth_members m WHERE m.roleid = $2::regrole AND m.member = $3::regrole`,
		selftest.RecoveryLogin, selftest.SchedulerRole, selftest.MigrateLogin).
		Scan(&bypass, &schedulerLogin, &inherit, &set, &owner); err != nil {
		t.Fatal(err)
	}
	if !bypass || schedulerLogin || inherit || !set || owner != selftest.MigrateLogin {
		t.Errorf("roles: recovery bypasses row security %v, scheduler logs in %v, its grant inherits %v and sets %v, schema owner %s; want true, false, false, true, %s",
			bypass, schedulerLogin, inherit, set, owner, selftest.MigrateLogin)
	}
	var migrated, publicConnects bool
	if err := admin.QueryRow(ctx, `SELECT to_regclass('shop.marker') IS NOT NULL,
		has_database_privilege('public', current_database(), 'CONNECT')`).Scan(&migrated, &publicConnects); err != nil {
		t.Fatal(err)
	}
	if !migrated || publicConnects {
		t.Errorf("migrated %v, CONNECT for PUBLIC %v; want true, false", migrated, publicConnects)
	}
	conn := database.Connect(t, selftest.RuntimeLogin, database.LoginsPassword())
	if err := conn.Ping(ctx); err != nil {
		t.Errorf("the runtime login cannot connect: %v", err)
	}
}

// The restored copy holds the data, except an unlogged table's rows as a deployment's dump leaves them out, and
// lets only the given logins in.
func TestRestoreLikeInfraClosesTheCopyToTheGivenLogins(t *testing.T) {
	source := testdb.NewMigrated(t, product(t))
	if _, err := source.Admin(t).Exec(context.Background(), `INSERT INTO shop.marker VALUES (1);
		CREATE UNLOGGED TABLE shop.scratch (id int); INSERT INTO shop.scratch VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	restored := source.RestoreLikeInfra(t, selftest.MigrateLogin)
	var markers, scratch int
	var migrateConnects, runtimeConnects bool
	if err := restored.Admin(t).QueryRow(context.Background(), `SELECT (SELECT count(*) FROM shop.marker),
		(SELECT count(*) FROM shop.scratch), has_database_privilege($1, current_database(), 'CONNECT'),
		has_database_privilege($2, current_database(), 'CONNECT')`, selftest.MigrateLogin, selftest.RuntimeLogin).
		Scan(&markers, &scratch, &migrateConnects, &runtimeConnects); err != nil {
		t.Fatal(err)
	}
	if markers != 1 || scratch != 0 || !migrateConnects || runtimeConnects {
		t.Errorf("restored copy: %d marker rows, %d unlogged rows, CONNECT for the given login %v and the runtime login %v; want 1, 0, true, false",
			markers, scratch, migrateConnects, runtimeConnects)
	}
}

// A program on the server is judged by its exit status alone: it gets no rows, so one that never reads its input
// passes and one that fails is still reported. The reason: a row a program does not read breaks the pipe, and a row
// larger than a pipe's buffer does so whatever the timing.
func TestServerProgramsAreJudgedByTheirExitStatus(t *testing.T) {
	conn := testdb.New(t, product(t)).Admin(t)
	ctx := context.Background()
	if err := testdb.RunOnServer(ctx, conn, "test $(wc -c) -eq 0"); err != nil {
		t.Errorf("RunOnServer(a program that fails on any input byte) = %v, want nil", err)
	}
	if err := testdb.RunOnServer(ctx, conn, "false"); err == nil || !strings.Contains(err.Error(), `"false"`) {
		t.Errorf("RunOnServer(false) = %v, want its failure naming the program", err)
	}
	if _, err := conn.Exec(ctx, "COPY (SELECT repeat('x', 1048576)) TO PROGRAM 'true'"); err == nil {
		t.Error("COPY of a 1 MB row to a program that never reads = nil, want a broken pipe")
	}
}

// A test's database and relay end with it: the database is dropped and a connection the relay accepted is closed,
// even one that never sent a byte.
func TestDatabaseAndRelayEndWithTheirTest(t *testing.T) {
	observer := testdb.New(t, product(t)).Admin(t)
	var name string
	var idle net.Conn
	t.Run("owner", func(owner *testing.T) {
		database := testdb.NewPlaintext(owner, product(owner))
		name = database.Name
		idle = dial(t, forwarder(owner, database)) // closed by the outer test, after the owner's cleanup
	})
	assertClosed(t, idle)
	var exists bool
	if err := observer.QueryRow(context.Background(), "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Errorf("database %s still exists after its test ended", name)
	}
}

// A message declaring a length above the relay's cap closes that connection's two sockets; another connection
// through the same relay goes on.
func TestRelayClosesAConnectionWhoseMessageExceedsTheCap(t *testing.T) {
	database := testdb.NewPlaintext(t, product(t))
	relay := forwarder(t, database)
	oversized := dial(t, relay)
	header := binary.BigEndian.AppendUint32(nil, 1<<20+1)
	if _, err := oversized.Write(header); err != nil {
		t.Fatal(err)
	}
	assertClosed(t, oversized)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := plainConnect(relay.Settings(selftest.RuntimeLogin))
	if err != nil {
		t.Fatalf("connect through the relay after an oversized message: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if err := conn.Ping(ctx); err != nil {
		t.Errorf("a query through the relay: %v", err)
	}
}

// Over TCP without TLS the server admits the product's plaintext logins on a plaintext-prefix database and nothing
// else; the login it refuses there still connects with TLS.
func TestPlaintextAdmitsOnlyTheListedLogins(t *testing.T) {
	plaintext := testdb.NewPlaintext(t, product(t))
	ordinary := testdb.New(t, product(t))
	conn, err := plainConnect(plaintext.Settings(selftest.RuntimeLogin))
	if err != nil {
		t.Fatalf("connect a listed login to a plaintext database without TLS: %v", err)
	}
	_ = conn.Close(context.Background())
	for _, c := range []struct {
		database *testdb.Database
		login    string
	}{
		{plaintext, selftest.RecoveryLogin},
		{ordinary, selftest.RuntimeLogin},
	} {
		_, err := plainConnect(c.database.Settings(c.login))
		if refused, ok := errors.AsType[*pgconn.PgError](err); !ok || refused.Code != "28000" {
			t.Errorf("connect %s to %s without TLS = %v, want refused (SQLSTATE 28000)", c.login, c.database.Name, err)
		}
	}
	plaintext.Connect(t, selftest.RecoveryLogin, plaintext.LoginsPassword())
	if _, err := testdb.NewForwarder(t, ordinary); err == nil {
		t.Errorf("NewForwarder(%s) = nil error, want a refusal: a relay is plaintext, so only a plaintext database", ordinary.Name)
	}
}

// An arm that skips one completion lets the first tagged statement through, whichever connection completes it, and
// withholds the second one's answer, on another connection, after its work commits; a completion of another tag
// counts for nothing.
func TestRelayDropsTheAnswerAfterTheSkippedCompletions(t *testing.T) {
	database := testdb.NewPlaintext(t, product(t))
	ctx := context.Background()
	if _, err := database.Admin(t).Exec(ctx, "CREATE TABLE public.relayed (n int); GRANT INSERT ON public.relayed TO "+selftest.RuntimeLogin); err != nil {
		t.Fatal(err)
	}
	relay := forwarder(t, database)
	first, err := plainConnect(relay.Settings(selftest.RuntimeLogin))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close(ctx) }()
	second, err := plainConnect(relay.Settings(selftest.RuntimeLogin))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close(ctx) }()
	relay.DropAnswerAfter("INSERT", 1)
	if _, err := first.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatalf("a completion of another tag: %v, want answered", err)
	}
	if _, err := first.Exec(ctx, "INSERT INTO public.relayed VALUES (1)"); err != nil {
		t.Fatalf("the skipped completion: %v, want answered", err)
	}
	if _, err := second.Exec(ctx, "INSERT INTO public.relayed VALUES (2)"); err == nil {
		t.Fatal("the armed completion was answered, want its answer withheld")
	}
	var rows int
	if err := database.Admin(t).QueryRow(ctx, "SELECT count(*) FROM public.relayed").Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("rows = %d, %v, want both inserts committed", rows, err)
	}
}

// A relay counts the commits sent through it; once armed, it withholds every answer after the next query and leaves
// the connection open, so the client waits until it gives up.
func TestRelayCountsCommitsThenStallsWhenArmed(t *testing.T) {
	relay := forwarder(t, testdb.NewPlaintext(t, product(t)))
	conn, err := plainConnect(relay.Settings(selftest.RuntimeLogin))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	ctx := context.Background()
	for range 2 {
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(ctx, "SELECT 1"); err != nil || relay.Commits() != 2 {
		t.Fatalf("after two commits and a query: Commits() = %d, %v; want 2", relay.Commits(), err)
	}
	relay.StallAfterNextQuery()
	stalled, giveUp := context.WithCancel(ctx)
	defer giveUp()
	answered := make(chan error, 1)
	go func() {
		_, err := conn.Exec(stalled, "SELECT 1")
		answered <- err
	}()
	within, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	select {
	case <-relay.StallHeld():
	case err := <-answered:
		t.Fatalf("a query after the arm = %v before the relay held its answer, want no answer", err)
	case <-within.Done():
		t.Fatal("the relay never reported holding back the server's answer")
	}
	giveUp()
	if err := <-answered; !errors.Is(err, context.Canceled) {
		t.Errorf("a query after the arm = %v, want the client's own cancel, not an answer or a closed connection", err)
	}
}

// WaitForLockWait returns once a connection of the named application waits on a lock.
func TestWaitForLockWaitSeesAWaitingConnection(t *testing.T) {
	database := testdb.New(t, product(t))
	ctx := context.Background()
	holder, waiter := database.Admin(t), database.Admin(t)
	if _, err := holder.Exec(ctx, "CREATE TABLE public.locked (n int)"); err != nil {
		t.Fatal(err)
	}
	tx, err := holder.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE public.locked"); err != nil {
		t.Fatal(err)
	}
	if _, err := waiter.Exec(ctx, "SET application_name = 'waiter'"); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() {
		_, err := waiter.Exec(ctx, "BEGIN; LOCK TABLE public.locked; ROLLBACK")
		waited <- err
	}()
	database.WaitForLockWait(t, "waiter", 1, 10*time.Second)
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-waited; err != nil {
		t.Errorf("the waiter's lock after the holder ended: %v", err)
	}
}

// A command that is not a test gets the run's template on the run's server, named as the product names it.
func TestTemplateDatabaseIsTheRunsTemplate(t *testing.T) {
	p := product(t)
	template, err := testdb.TemplateDatabase(p)
	if err != nil {
		t.Fatal(err)
	}
	settings, test := template.Settings(selftest.MigrateLogin), testdb.New(t, p).Settings(selftest.MigrateLogin)
	if template.Name != p.Template || settings.Database != p.Template || settings.Host != test.Host || settings.Port != test.Port {
		t.Errorf("TemplateDatabase = %s at %s:%d, want %s on the run's server (%s:%d)", template.Name, settings.Host,
			settings.Port, p.Template, test.Host, test.Port)
	}
}

// forwarder is a relay to a plaintext database.
func forwarder(t *testing.T, database *testdb.Database) *testdb.Forwarder {
	t.Helper()
	relay, err := testdb.NewForwarder(t, database)
	if err != nil {
		t.Fatal(err)
	}
	return relay
}

// plainConnect connects without TLS, through a relay or straight to a database.
func plainConnect(settings testdb.Settings) (*pgx.Conn, error) {
	config, err := pgx.ParseConfig(fmt.Sprintf("host=%s port=%d dbname=%s user=%s sslmode=disable",
		settings.Host, settings.Port, settings.Database, settings.Login))
	if err != nil {
		return nil, err
	}
	config.Password = settings.Password
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return pgx.ConnectConfig(ctx, config)
}

func dial(t *testing.T, relay *testdb.Forwarder) net.Conn {
	t.Helper()
	settings := relay.Settings(selftest.RuntimeLogin)
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port)), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// assertClosed waits until the relay's side of conn is closed.
func assertClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, err := conn.Read(make([]byte, 1))
	if timeout, ok := errors.AsType[net.Error](err); err == nil || ok && timeout.Timeout() {
		t.Errorf("read from the relay = %v, want its end (EOF or reset): the relay kept the connection open", err)
	}
}

// NewMigrated runs the migration step once per test program: a later test clones its result, and each clone is the
// test's own, still there after another test's database is dropped.
func TestNewMigratedMigratesOncePerProgram(t *testing.T) {
	p := product(t)
	step, runs := p.Migrate, 0
	p.Migrate = func(tb testing.TB, d *testdb.Database) { runs++; step(tb, d) }
	t.Run("first", func(t *testing.T) {
		database := testdb.NewMigrated(t, p)
		if _, err := database.Admin(t).Exec(context.Background(), "INSERT INTO shop.marker VALUES (1)"); err != nil {
			t.Fatal(err)
		}
	})
	runs = 0
	database := testdb.NewMigrated(t, p)
	var rows int
	if err := database.Admin(t).QueryRow(context.Background(), "SELECT count(*) FROM shop.marker").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if runs != 0 || rows != 0 {
		t.Errorf("second database: migration step ran %d times, %d rows of the first test's; want 0, 0", runs, rows)
	}
}

// Another process of the same test binary, as a mutation tool starts for each test set, finds the binary's migrated
// copy and migrates nothing, and its clone holds the migrated schema. Making a copy drops those of ended programs.
func TestNewMigratedInAnotherProcessOfTheBinaryMigratesNothing(t *testing.T) {
	p := product(t)
	step, runs := p.Migrate, 0
	p.Migrate = func(tb testing.TB, d *testdb.Database) { runs++; step(tb, d) }
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	stale := fmt.Sprintf("migrated_000000000000_00000000_%d", ended.Process.Pid)
	admin := testdb.New(t, p).Admin(t)
	if _, err := admin.Exec(context.Background(), "CREATE DATABASE "+stale); err != nil {
		t.Fatal(err)
	}
	testdb.ForgetMigratedTemplates()
	testdb.NewMigrated(t, p)
	testdb.ForgetMigratedTemplates()
	runs = 0
	database := testdb.NewMigrated(t, p)
	var migrated, staleLeft bool
	if err := database.Admin(t).QueryRow(context.Background(), `SELECT to_regclass('shop.marker') IS NOT NULL,
		EXISTS (SELECT FROM pg_database WHERE datname = $1)`, stale).Scan(&migrated, &staleLeft); err != nil {
		t.Fatal(err)
	}
	if runs != 0 || !migrated || staleLeft {
		t.Errorf("second process: migration step ran %d times, clone migrated %v, ended program's copy left %v; want 0, true, false",
			runs, migrated, staleLeft)
	}
}

// A copy that a running process of its binary uses outlives another binary's sweep, also when the process that made it
// has ended: a mutation tool starts the same binary again and again beside other binaries.
func TestNewMigratedKeepsTheCopyARunningProcessUses(t *testing.T) {
	p := product(t)
	ctx := context.Background()
	admin := testdb.New(t, p).Admin(t)
	t.Cleanup(testdb.ForgetMigratedTemplates)
	testdb.ForgetMigratedTemplates()
	testdb.NewMigrated(t, p)
	if _, err := admin.Exec(ctx, "DROP DATABASE "+testdb.MigratedTemplate(p.Template)+" WITH (FORCE)"); err != nil {
		t.Fatal(err)
	}
	maker := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNewMigratedMigratesOncePerProgram$", "-test.count=1")
	if out, err := maker.CombinedOutput(); err != nil {
		t.Fatalf("the process that makes the copy: %v\n%s", err, out)
	}
	testdb.ForgetMigratedTemplates()
	testdb.NewMigrated(t, p)
	used := testdb.MigratedTemplate(p.Template)
	t.Run("another binary", func(t *testing.T) {
		testdb.SetTestBinary(t, fmt.Sprintf("%012x", time.Now().UnixNano()&0xffffffffffff))
		testdb.ForgetMigratedTemplates()
		testdb.NewMigrated(t, p)
	})
	var left bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", used).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if !left {
		t.Errorf("another binary's sweep dropped %s, the copy this process uses", used)
	}
}

// A migration step that reports an error without stopping keeps no copy: the next test migrates again.
func TestNewMigratedKeepsNoCopyOfAFailedMigration(t *testing.T) {
	p := product(t)
	step := p.Migrate
	p.Migrate = func(tb testing.TB, d *testdb.Database) { step(tb, d); tb.Error("planted") }
	testdb.ForgetMigratedTemplates()
	// A build id of its own each time, so no earlier run of this test left a copy under it.
	testdb.SetTestBinary(t, fmt.Sprintf("%012x", time.Now().UnixNano()&0xffffffffffff))
	if !failsWithin(t, func(tb testing.TB) { testdb.NewMigrated(tb, p) }) {
		t.Fatal("NewMigrated passed after a failed migration step")
	}
	runs := 0
	p.Migrate = func(tb testing.TB, d *testdb.Database) { runs++; step(tb, d) }
	testdb.ForgetMigratedTemplates()
	testdb.NewMigrated(t, p)
	if runs != 1 {
		t.Errorf("after the failed step the migration ran %d times; want 1 (no copy of the failed one)", runs)
	}
}

// failsWithin runs body with a test that records a failure instead of failing t, and reports whether it failed.
func failsWithin(t *testing.T, body func(testing.TB)) bool {
	r := &recorder{TB: t}
	done := make(chan struct{})
	go func() { defer close(done); body(r) }()
	<-done
	return r.failed
}

// recorder is t, but a failure is only recorded; Fatal ends the body's goroutine as it would end a test.
type recorder struct {
	testing.TB
	failed bool
}

func (r *recorder) Error(...any)          { r.failed = true }
func (r *recorder) Errorf(string, ...any) { r.failed = true }
func (r *recorder) Fatal(...any)          { r.failed = true; runtime.Goexit() }
func (r *recorder) Fatalf(string, ...any) { r.failed = true; runtime.Goexit() }
func (r *recorder) Failed() bool          { return r.failed }
