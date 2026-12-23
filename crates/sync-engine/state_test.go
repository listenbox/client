package syncengine

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/uuid"
	"github.com/jonboulle/clockwork"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"github.com/tailscale/sqlite"
	"golang.org/x/sync/errgroup"
)

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestMissingUserConfigUsesProductionDefaults(t *testing.T) {
	t.Parallel()
	config, err := LoadConfigIn("", t.TempDir())
	requireNoError(t, err)
	if config.APIOrigin != "https://v1.listenbox.app" ||
		config.DashboardOrigin != "https://web.listenbox.app" {
		t.Fatalf("unexpected defaults: %+v", config)
	}
}

func TestGeneratedConfigDecodesYamlAndNormalizesOrigins(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	requireNoError(
		t,
		os.WriteFile(
			filepath.Join(directory, "config.yaml"),
			[]byte(
				"api_origin: http://localhost:8080/\ndashboard_origin: https://web.listenbox.app/\n",
			),
			0o600,
		),
	)
	config, err := LoadConfigIn("", directory)
	requireNoError(t, err)
	if config.APIOrigin != "http://localhost:8080" ||
		config.DashboardOrigin != "https://web.listenbox.app" {
		t.Fatalf("origins not normalized: %+v", config)
	}
	for _, raw := range []string{
		"api_origin: [one, two]",
		"api_origin: https://example.com/path\ndashboard_origin: https://web.example.com",
		"api_origin: https://example.com\nunknown: true",
		"api_origin: https://example.com:99999\ndashboard_origin: https://example.com",
	} {
		requireNoError(t, os.WriteFile(filepath.Join(directory, "config.yaml"), []byte(raw), 0o600))
		if _, err := LoadConfigIn("", directory); err == nil {
			t.Fatalf("accepted invalid config %q", raw)
		}
	}
}

func cookieExport(value string) string {
	return "# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t0\tSAPISID\t" + value + "\n"
}

func cookieURL() *url.URL { u, _ := url.Parse("https://www.youtube.com/youtubei/v1/player"); return u }

func cookieHeader(t *testing.T, jar *CookieJar) string {
	t.Helper()
	snapshot, err := jar.snapshot()
	requireNoError(t, err)
	return snapshot.header(cookieURL())
}

func TestValidatesExportsWithoutDisclosingValuesOrReplacingGoodState(t *testing.T) {
	t.Parallel()
	jar := NewCookieJar(t.TempDir())
	ctx := t.Context()
	requireNoError(
		t,
		jar.Import(ctx, strings.ReplaceAll(cookieExport("private-value"), "\n", "\r\n")),
	)
	for _, input := range []string{
		`[{"value":"private-value"}]`,
		cookieExport("private-value; other=oops"),
		cookieExport("private-value\rinjected"),
		strings.ReplaceAll(cookieExport("private-value"), netscapeTrue, "maybe"),
		strings.Repeat("x", maxCookieBytes+1),
	} {
		err := jar.Import(ctx, input)
		if err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatalf("invalid export disclosed a value or succeeded: %v", err)
		}
		if got := cookieHeader(t, jar); got != "SAPISID=private-value" {
			t.Fatalf("replaced committed cookies: %s", got)
		}
	}
}

func TestRespectsHostPathSecureExpiryAndHttpOnly(t *testing.T) {
	t.Parallel()
	jar := NewCookieJar(t.TempDir())
	requireNoError(
		t,
		jar.Import(
			t.Context(),
			"# HTTP Cookie File\n#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\tSID\tsecure\nwww.y"+
				"outube.com\tFALSE\t/youtubei\tFALSE\t0\tHOST\tonly\n.youtube.com\tTRUE\t/\tTRUE"+
				"\t1\tOLD\texpired\n.example.com\tTRUE\t/\tTRUE\t0\tOTHER\tignored,elsewhere\n",
		),
	)
	snapshot, err := jar.snapshot()
	requireNoError(t, err)
	for raw, want := range map[string]string{
		cookieURL().String():                "HOST=only; SID=secure",
		"https://m.youtube.com/":            "SID=secure",
		"https://www.youtube.com/youtubeix": "SID=secure",
		"http://m.youtube.com/":             "",
		"https://youtube.com.example.com/":  "",
		"https://media.googlevideo.com/":    "",
	} {
		u, _ := url.Parse(raw)
		if got := snapshot.header(u); got != want {
			t.Fatalf("cookie scope %s: %q, want %q", raw, got, want)
		}
	}
}

func TestMergesConcurrentUpdatesWithoutStaleOverwritesOrResurrection(t *testing.T) {
	t.Parallel()
	jar := NewCookieJar(t.TempDir())
	ctx := t.Context()
	requireNoError(t, jar.Import(ctx, cookieExport("seed")))
	initial, err := jar.snapshot()
	requireNoError(t, err)
	gate := make(chan struct{})
	var group errgroup.Group
	for _, header := range []string{
		"FIRST=one; Domain=youtube.com; Path=/; Secure",
		"SECOND=two; Domain=youtube.com; Path=/; Secure",
	} {
		group.Go(
			func() error { <-gate; return jar.update(ctx, initial, cookieURL(), []string{header}) },
		)
	}
	close(gate)
	requireNoError(t, group.Wait())
	both := cookieHeader(t, jar)
	if !strings.Contains(both, "FIRST=one") || !strings.Contains(both, "SECOND=two") {
		t.Fatal(both)
	}
	update := func(base cookieSnapshot, header string) {
		requireNoError(
			t,
			jar.update(
				ctx,
				base,
				cookieURL(),
				[]string{header + "; Domain=youtube.com; Path=/; Secure"},
			),
		)
	}
	update(initial, "SAPISID=new")
	update(initial, "SAPISID=stale")
	if !strings.Contains(cookieHeader(t, jar), "SAPISID=new") {
		t.Fatal("stale writer replaced a new revision")
	}
	beforeDelete, err := jar.snapshot()
	requireNoError(t, err)
	update(beforeDelete, "SAPISID=; Max-Age=0")
	update(beforeDelete, "SAPISID=resurrected")
	if strings.Contains(cookieHeader(t, jar), "SAPISID=") {
		t.Fatal("stale writer resurrected a removed cookie")
	}
	requireNoError(t, jar.Import(ctx, cookieExport("replacement")))
	update(initial, "SAPISID=late")
	if got := cookieHeader(t, jar); got != "SAPISID=replacement" {
		t.Fatal(got)
	}
	beforeRemove, err := jar.snapshot()
	requireNoError(t, err)
	requireNoError(t, jar.Remove(ctx))
	update(beforeRemove, "SAPISID=late")
	enabled, err := jar.Enabled()
	requireNoError(t, err)
	if enabled {
		t.Fatal("late writer enabled a removed session")
	}
}

func TestReadersDoNotWaitForWriterAndIgnoreUncommittedTemporaryFiles(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	jar := NewCookieJar(directory)
	requireNoError(t, jar.Import(t.Context(), cookieExport("committed")))
	lock := flock.New(filepath.Join(directory, "youtube-cookies", "write.lock"))
	requireNoError(t, lock.Lock())
	defer lock.Close()
	requireNoError(
		t,
		os.WriteFile(
			filepath.Join(directory, "youtube-cookies", "incomplete.tmp"),
			[]byte("{"),
			0o600,
		),
	)
	result := make(chan string, 1)
	go func() {
		snapshot, err := jar.snapshot()
		if err != nil {
			result <- err.Error()
			return
		}
		result <- snapshot.header(cookieURL())
	}()
	select {
	case got := <-result:
		if got != "SAPISID=committed" {
			t.Fatal(got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reader blocked on the writer lock")
	}
}

func TestRejectsForeignResponseCookiesAndPersistsRotationAcrossReopen(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	jar := NewCookieJar(directory)
	requireNoError(t, jar.Import(t.Context(), cookieExport("seed")))
	base, err := jar.snapshot()
	requireNoError(t, err)
	requireNoError(
		t,
		jar.update(
			t.Context(),
			base,
			cookieURL(),
			[]string{
				"SAPISID=rotated; Domain=youtube.com; Path=/; Secure; Max-Age=3600",
				"FOREIGN=no; Domain=com; Path=/",
				"OTHER=no; Domain=example.com; Path=/",
			},
		),
	)
	if got := cookieHeader(t, NewCookieJar(directory)); got != "SAPISID=rotated" {
		t.Fatal(got)
	}
}

func TestProcessWriter(t *testing.T) {
	t.Parallel()
	directory := os.Getenv("LISTENBOX_COOKIE_TEST_PROFILE")
	if directory == "" {
		t.Skip("child process for the committed-revision test")
	}
	jar := NewCookieJar(directory)
	base, err := jar.snapshot()
	requireNoError(t, err)
	fmt.Println("COOKIE_WRITER_READY")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	requireNoError(t, err)
	if strings.TrimSpace(line) != "commit" {
		t.Fatal("missing commit gate")
	}
	requireNoError(
		t,
		jar.update(
			t.Context(),
			base,
			cookieURL(),
			[]string{
				"SAPISID=stale-process; Domain=youtube.com; Path=/; Secure",
				"PROCESS=merged; Domain=youtube.com; Path=/; Secure",
			},
		),
	)
}

func TestProcessUpdatesCompareAgainstCommittedRevisions(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	jar := NewCookieJar(directory)
	requireNoError(t, jar.Import(t.Context(), cookieExport("seed")))
	executable, err := os.Executable()
	requireNoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	child := exec.CommandContext(
		ctx,
		executable,
		"-test.run=^TestProcessWriter$",
		"-test.timeout=3s",
	)
	child.Env = append(os.Environ(), "LISTENBOX_COOKIE_TEST_PROFILE="+directory)
	stdout, err := child.StdoutPipe()
	requireNoError(t, err)
	stdin, err := child.StdinPipe()
	requireNoError(t, err)
	child.Stderr = os.Stderr
	requireNoError(t, child.Start())
	ready := make(chan struct{})
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if scanner.Text() == "COOKIE_WRITER_READY" {
				close(ready)
			}
		}
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("child did not establish a cookie snapshot")
	}
	base, err := jar.snapshot()
	requireNoError(t, err)
	requireNoError(
		t,
		jar.update(
			t.Context(),
			base,
			cookieURL(),
			[]string{"SAPISID=new-process; Domain=youtube.com; Path=/; Secure"},
		),
	)
	_, err = fmt.Fprintln(stdin, "commit")
	requireNoError(t, err)
	stdin.Close()
	requireNoError(t, child.Wait())
	header := cookieHeader(t, jar)
	if !strings.Contains(header, "SAPISID=new-process") ||
		!strings.Contains(header, "PROCESS=merged") ||
		strings.Contains(header, "stale-process") {
		t.Fatal(header)
	}
}

func TestReadersSeeCommittedSnapshotsWhileTheOnlyWriterIsBusy(t *testing.T) {
	t.Parallel()
	db, err := OpenDatabase(t.Context(), t.TempDir())
	requireNoError(t, err)
	defer db.Close()
	operation, err := db.Operation(t.Context(), "origin", "show", "video", "playlist")
	requireNoError(t, err)
	tx, err := db.writer.BeginTx(t.Context(), nil)
	requireNoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(t.Context(), "UPDATE transfers SET operation_id='uncommitted'")
	requireNoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var got string
	requireNoError(
		t,
		db.readers.QueryRowContext(ctx, "SELECT operation_id FROM transfers").Scan(&got),
	)
	if got != operation {
		t.Fatalf("reader observed uncommitted work: %q", got)
	}
}

func TestReopeningPreservesCheckpointsAndUnrelatedTables(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	db, err := OpenDatabase(t.Context(), directory)
	requireNoError(t, err)
	operation, err := db.Operation(t.Context(), "origin", "show", "video", "playlist")
	requireNoError(t, err)
	requireNoError(t, withScript(t.Context(), db.writer,
		"CREATE TABLE local_notes (note TEXT); INSERT INTO local_notes VALUES ('keep');"))
	requireNoError(t, db.Close())

	db, err = OpenDatabase(t.Context(), directory)
	requireNoError(t, err)
	defer db.Close()
	got, err := db.Operation(t.Context(), "origin", "show", "video", "playlist")
	requireNoError(t, err)
	if got != operation {
		t.Fatal("reopening replaced the checkpoint identity")
	}
	var note string
	requireNoError(t, db.readers.QueryRowContext(t.Context(), "SELECT note FROM local_notes").Scan(&note))
	if note != "keep" {
		t.Fatal("opening the journal changed an unrelated table")
	}
}

func TestInvalidCheckpointRollsBackPendingSchema(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	db, err := OpenDatabase(t.Context(), directory)
	requireNoError(t, err)
	operation, err := db.Operation(t.Context(), "origin", "show", "video", "playlist")
	requireNoError(t, err)
	requireNoError(t, db.Close())
	uri, err := databaseFileURI(filepath.Join(directory, "sync.sqlite"))
	requireNoError(t, err)
	raw := sql.OpenDB(sqlite.Connector(uri, nil, nil))
	defer raw.Close()
	requireNoError(t, withScript(t.Context(), raw,
		"DROP TABLE sync_completions; INSERT INTO parts VALUES('absent-operation',0,1);"))
	if invalid, err := OpenDatabase(t.Context(), directory); err == nil {
		invalid.Close()
		t.Fatal("accepted an orphaned checkpoint")
	} else if !strings.Contains(err.Error(), "foreign key") {
		t.Fatal("schema initialization failed before its foreign-key validation", err)
	}
	var count int
	requireNoError(t, raw.QueryRowContext(t.Context(),
		"SELECT count(*) FROM sqlite_master WHERE name IS 'sync_completions'").Scan(&count))
	if count != 0 {
		t.Fatal("failed schema initialization left a pending table")
	}
	_, err = raw.ExecContext(t.Context(), "DELETE FROM parts WHERE operation_id IS 'absent-operation'")
	requireNoError(t, err)
	db, err = OpenDatabase(t.Context(), directory)
	requireNoError(t, err)
	defer db.Close()
	got, err := db.Operation(t.Context(), "origin", "show", "video", "playlist")
	requireNoError(t, err)
	if got != operation {
		t.Fatal("schema initialization replaced a valid checkpoint")
	}
}

func TestDisplayedSpeedUsesRecentTrafficAndExpiresWhenStalled(t *testing.T) {
	t.Parallel()
	now := time.Now()
	rate := trafficRate{since: now, lastProgress: now}
	rate.record(10000, now.Add(time.Second))
	if got := rate.current(now.Add(time.Second)); got != 10000 {
		t.Fatal(got)
	}
	rate.record(1000, now.Add(2*time.Second))
	if got := rate.current(now.Add(2 * time.Second)); got != 1000 {
		t.Fatal(got)
	}
	if got := rate.current(now.Add(5 * time.Second)); got != 0 {
		t.Fatal(got)
	}
}

func TestAutomaticScanWaitUsesSharedClockAndCancelsPromptly(t *testing.T) {
	t.Parallel()
	clock := clockwork.NewFakeClock()
	engine := NewEngine(clock)
	defer engine.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan bool, 1)
	go func() { result <- engine.NextScan(ctx) }()
	guard, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	requireNoError(t, clock.BlockUntilContext(guard, 2))
	clock.Advance(time.Hour)
	select {
	case next := <-result:
		if !next {
			t.Fatal("hourly scan was cancelled")
		}
	case <-guard.Done():
		t.Fatal("hourly scan did not wake")
	}
	go func() { result <- engine.NextScan(ctx) }()
	cancel()
	select {
	case next := <-result:
		if next {
			t.Fatal("cancelled hourly wait succeeded")
		}
	case <-guard.Done():
		t.Fatal("hourly wait ignored cancellation")
	}
}

func TestAllShowsUseOneHourlyClockAndSkipMissedTicks(t *testing.T) {
	t.Parallel()
	clock := clockwork.NewFakeClock()
	engine := NewEngine(clock)
	defer engine.Close()
	guard, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	clock.Advance(25 * time.Second)
	result := make(chan bool, 2)
	go func() { result <- engine.NextScan(guard) }()
	go func() { result <- engine.NextScan(guard) }()
	requireNoError(t, clock.BlockUntilContext(guard, 3))
	clock.Advance(time.Hour - 25*time.Second)
	for range 2 {
		select {
		case next := <-result:
			if !next {
				t.Fatal("shared scan cancelled")
			}
		case <-guard.Done():
			t.Fatal("shows did not share the hourly deadline")
		}
	}
	clock.Advance(2*time.Hour + 25*time.Second)
	go func() { result <- engine.NextScan(guard) }()
	requireNoError(t, clock.BlockUntilContext(guard, 2))
	select {
	case <-result:
		t.Fatal("missed tick was replayed")
	default:
	}
	clock.Advance(time.Hour - 25*time.Second)
	select {
	case next := <-result:
		if !next {
			t.Fatal("next scan cancelled")
		}
	case <-guard.Done():
		t.Fatal("next hourly scan did not wake")
	}
}

// TestJournalFindsDownloadsSavedUnderASlug upgrades a journal that keeps
// podcasts under their slugs: unfinished downloads resume under the podcast's
// ID, also when it was renamed since, and nobody else's are taken.
func TestJournalFindsDownloadsSavedUnderASlug(t *testing.T) {
	t.Parallel()
	const origin = "https://api.test"
	source := func(id string) string { return "https://www.youtube.com/playlist?list=PL" + id }
	show := func(id, slug, playlist string) p.Show {
		linked := source(playlist)
		return p.Show{Id: "shw_" + id, Slug: slug, Youtube: p.YouTubeLinkage{Url: &linked}}
	}
	db, err := OpenDatabase(t.Context(), t.TempDir())
	requireNoError(t, err)
	defer db.Close()
	operation := func(key, playlist string) string {
		id, err := db.Operation(t.Context(), origin, key, "https://www.youtube.com/watch?v=saved", source(playlist))
		requireNoError(t, err)
		return id
	}
	kept, renamed := operation("kept-slug", "kept"), operation("old-slug", "renamed")
	shared, unknown := operation("gone-slug", "shared"), operation("someone-elses", "unknown")
	for range 2 {
		requireNoError(t, db.adoptShows(t.Context(), origin,
			show("kept", "kept-slug", "kept"), show("renamed", "new-slug", "renamed"),
			show("one", "one", "shared"), show("two", "two", "shared"),
		))
	}
	for _, resumed := range []struct{ key, playlist, saved string }{
		{"shw_kept", "kept", kept},
		{"shw_renamed", "renamed", renamed},
		{"gone-slug", "shared", shared},
		{"someone-elses", "unknown", unknown},
	} {
		if found := operation(resumed.key, resumed.playlist); found != resumed.saved {
			t.Errorf("%s lost its saved download: %s, not %s", resumed.key, found, resumed.saved)
		}
	}
}

// TestLibraryRefreshDeletesWhatNoImportNeeds leaves an unfinished import its
// files and deletes the rest: those of a podcast that left the library, and
// folders no import owns.
func TestLibraryRefreshDeletesWhatNoImportNeeds(t *testing.T) {
	t.Parallel()
	config := Config{Directory: t.TempDir(), APIOrigin: "https://api.test"}
	client := NewClient(config)
	defer client.Close()
	db, err := client.Engine.Database(t.Context(), config)
	requireNoError(t, err)
	saved := func(show string) string {
		operation, err := db.Operation(t.Context(), config.APIOrigin, show, "https://www.youtube.com/watch?v=saved", "")
		requireNoError(t, err)
		directory, err := db.Directory(operation)
		requireNoError(t, err)
		return directory
	}
	kept, deleted := saved("shw_kept"), saved("shw_deleted")
	unowned, foreign := filepath.Join(db.root, uuid.NewString()), filepath.Join(db.root, "someone's notes")
	for _, directory := range []string{kept, deleted, unowned, foreign} {
		requireNoError(t, os.MkdirAll(directory, 0o700))
		requireNoError(t, os.WriteFile(filepath.Join(directory, "source-video"), []byte("video"), 0o600))
	}
	before := client.savedShows(t.Context())
	// Imported while the library was loading, so the library misses it.
	started := saved("shw_started")
	requireNoError(t, os.MkdirAll(started, 0o700))
	client.discardLeftovers(t.Context(), before, []p.Show{{Id: "shw_kept"}})
	for directory, want := range map[string]bool{
		kept: true, started: true, foreign: true, deleted: false, unowned: false,
	} {
		if _, err := os.Stat(directory); (err == nil) != want {
			t.Errorf("%s is on the disk: %t, want %t", filepath.Base(directory), err == nil, want)
		}
	}
	if left := client.savedShows(t.Context()); slices.Contains(left, "shw_deleted") || len(left) != 2 {
		t.Errorf("the journal keeps imports of %q", left)
	}
}
