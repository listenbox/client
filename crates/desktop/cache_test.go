package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/jonboulle/clockwork"
	s "github.com/listenbox/client/crates/sync-engine"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
)

// fakeListenbox serves the library endpoints for shows, each with one episode
// titled after the show. While blocked, or for a sync inventory, it holds the
// request open until the client gives up. It cuts the connection partway through
// its answer to requests whose path ends as unreachable says, and once stopped it answers a sync
// inventory that the podcast's sync is over.
type fakeListenbox struct {
	config           s.Config
	blocked, stopped atomic.Bool
	unreachable      atomic.Pointer[string]
	cut              atomic.Int32
}

// cutOff makes requests whose path ends in suffix lose their connection; none
// do when suffix is empty.
func (fake *fakeListenbox) cutOff(suffix string) {
	if suffix == "" {
		fake.unreachable.Store(nil)
		return
	}
	fake.unreachable.Store(&suffix)
}

// interrupts cuts the connection of a request for path, or ends the podcast's
// sync, when the test asked for it.
func (fake *fakeListenbox) interrupts(writer http.ResponseWriter, path string) bool {
	if suffix := fake.unreachable.Load(); suffix != nil && strings.HasSuffix(path, *suffix) {
		fake.cut.Add(1)
		writer.Header().Set("Content-Length", "1024")
		_, _ = writer.Write([]byte("["))
		_ = http.NewResponseController(writer).Flush()
		panic(http.ErrAbortHandler)
	}
	if !fake.stopped.Load() || !strings.HasSuffix(path, "/sync") {
		return false
	}
	writer.WriteHeader(http.StatusLocked)
	return true
}

func newFakeListenbox(t *testing.T, shows []p.Show) *fakeListenbox {
	t.Helper()
	team := p.ClientTeam{Id: "team_" + strings.Repeat("a", 16), Name: "Library"}
	fake := &fakeListenbox{}
	reply := func(writer http.ResponseWriter, value any) {
		writer.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(writer).Encode(value); err != nil {
			t.Error(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		path := request.URL.Path
		if fake.interrupts(writer, path) {
			return
		}
		if fake.blocked.Load() || strings.HasSuffix(path, "/sync") {
			<-request.Context().Done()
			return
		}
		switch {
		case path == "/s/teams":
			reply(writer, []p.ClientTeam{team})
		case path == "/s/shows":
			reply(writer, shows)
		case path == "/s/whoami":
			reply(writer, p.APIKeyWhoami{Email: "host@example.com", TeamId: team.Id})
		case strings.HasSuffix(path, "/episodes"):
			slug := strings.TrimSuffix(strings.TrimPrefix(path, "/s/shows/"), "/episodes")
			reply(writer, p.EpisodePage{Episodes: []p.EpisodeListItem{{
				Id: "ep_" + slug, Title: slug + " episode", Status: p.EpisodeStatusPublished,
			}}})
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)
	directory := t.TempDir()
	desktopNoError(t, os.WriteFile(
		filepath.Join(directory, "auth.json"),
		[]byte(`{"api_key":"lb_test_`+strings.ToLower(t.Name())+`"}`),
		0o600,
	))
	config, err := s.LoadConfigIn("", directory)
	desktopNoError(t, err)
	config.APIOrigin, config.DashboardOrigin = server.URL, server.URL
	fake.config = config
	return fake
}

func syncedShow(slug string, checked *time.Time) p.Show {
	source := "https://www.youtube.com/playlist?list=PL" + slug
	show := p.Show{
		Id: "shw_" + slug, TeamId: "team_" + strings.Repeat("a", 16), Title: slug, Slug: slug,
		Language: "en", SourceKind: p.ShowSourceKindAudio, HasActiveSubscription: true,
		Youtube: p.YouTubeLinkage{Url: &source},
	}
	if checked != nil {
		millis := checked.UnixMilli()
		show.Youtube.LastCheckedAt = &millis
	}
	return show
}

func (h *desktopHarness) hasTextPrefix(prefix string) bool {
	return slices.ContainsFunc(h.screen.Texts(), func(text string) bool { return strings.HasPrefix(text, prefix) })
}

func TestRestartRendersCachedPodcastsWhileListenboxIsChecked(t *testing.T) {
	t.Parallel()
	checked := time.Now().Add(-5 * time.Minute)
	listenbox := newFakeListenbox(t, []p.Show{
		syncedShow("podcast-a", &checked),
		syncedShow("podcast-b", &checked),
	})
	first := desktopTest(t, listenbox.config, true)
	shows := func(h *desktopHarness, title string) func() bool {
		return func() bool {
			return !h.w.loading && len(h.w.episodes) == 1 && h.w.episodes[0].Title == title
		}
	}
	first.wait(shows(first, "podcast-a episode"))
	first.screen.Key(ui.Alt, ui.KeyDown)
	first.wait(shows(first, "podcast-b episode"))
	first.w.cancel()
	_ = first.w.tasks.Wait()
	desktopNoError(t, first.w.client.Close())

	listenbox.blocked.Store(true)
	second := desktopTest(t, listenbox.config, true)
	second.wait(func() bool { return len(second.w.episodes) == 1 })
	second.screen.Key(ui.Alt, ui.KeyDown)
	second.wait(func() bool { return second.w.selected == "shw_podcast-b" && len(second.w.episodes) == 1 })
	synced := second.w.lastSynced(*second.w.show())
	if !second.screen.HasText("podcast-b episode") || synced == nil ||
		!second.screen.HasText(checkedLabel(*synced)) || second.screen.HasText("Not yet") ||
		!second.screen.HasText("Checking Listenbox…") || second.hasTextPrefix("Not synced") {
		t.Fatalf("switching podcasts did not render the cache while checking: %q", second.screen.Texts())
	}
}

// outageDesktop is a launched desktop whose clock the test owns. Two waits are
// always on it: the progress sampler's and the hourly scan's.
func outageDesktop(t *testing.T, listenbox *fakeListenbox) (*desktopHarness, *clockwork.FakeClock, func()) {
	t.Helper()
	clock := clockwork.NewFakeClockAt(time.Now())
	h := desktopClientTest(t, s.NewClientWithClock(listenbox.config, clock), true)
	// lost returns once work that lost its connection waits to try again.
	lost := func() {
		t.Helper()
		guard, stop := context.WithTimeout(t.Context(), stageGuard)
		defer stop()
		if err := clock.BlockUntilContext(guard, 3); err != nil {
			t.Fatalf("nothing waits for the connection after %d lost: error=%q failures=%v",
				listenbox.cut.Load(), h.w.errorText, h.w.failures)
		}
	}
	return h, clock, lost
}

func TestSyncWaitsOutALostConnection(t *testing.T) {
	t.Parallel()
	stale := time.Now().Add(-2 * time.Hour)
	listenbox := newFakeListenbox(t, []p.Show{syncedShow("podcast-a", &stale)})
	listenbox.cutOff("/sync")
	listenbox.stopped.Store(true)
	h, clock, lost := outageDesktop(t, listenbox)
	h.wait(func() bool { return h.w.jobs["shw_podcast-a"] != nil })
	lost()
	clock.Advance(time.Second)
	lost()
	listenbox.cutOff("")
	clock.Advance(2 * time.Second)
	h.wait(func() bool { return len(h.w.jobs) == 0 && !h.w.loading })
	if listenbox.cut.Load() < 2 || len(h.w.failures) != 0 || h.w.errorText != "" || h.screen.HasText("Couldn't sync") {
		t.Fatalf("a connection back within seconds failed the sync: lost=%d failures=%v texts=%q",
			listenbox.cut.Load(), h.w.failures, h.screen.Texts())
	}
}

func TestLibraryTellsOfALongOutageOnlyUntilItEnds(t *testing.T) {
	t.Parallel()
	recent := time.Now().Add(-5 * time.Minute)
	listenbox := newFakeListenbox(t, []p.Show{syncedShow("podcast-a", &recent)})
	var reports atomic.Int32
	kaput := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reports.Add(1) }))
	t.Cleanup(kaput.Close)
	listenbox.config.KaputOrigin = kaput.URL
	listenbox.cutOff("/s/shows")
	h, clock, lost := outageDesktop(t, listenbox)
	h.wait(func() bool { return h.w.loading })
	for after := time.Second; after <= 64*time.Second; after *= 2 {
		if h.w.errorText != "" {
			t.Fatalf("an outage was told before it was waited out: %q", h.w.errorText)
		}
		lost()
		clock.Advance(after)
	}
	offline := "Couldn't connect. Check your internet connection and sync again."
	h.wait(func() bool { return h.w.errorText == offline })
	listenbox.cutOff("")
	h.w.refreshCatalog(nil)
	h.wait(func() bool { return len(h.w.catalog.Shows) == 1 && !h.w.loading })
	if h.w.errorText != "" || h.screen.HasText(offline) {
		t.Fatalf("the outage is still told after Listenbox answered: %q", h.screen.Texts())
	}
	h.w.reporter.shutdown()
	if reports.Load() != 0 {
		t.Fatal("the person's lost connection was reported as the app's fault")
	}
}

func TestLaunchSyncsOnlyPodcastsDueForASync(t *testing.T) {
	t.Parallel()
	recent, stale := time.Now().Add(-5*time.Minute), time.Now().Add(-2*time.Hour)
	listenbox := newFakeListenbox(t, []p.Show{
		syncedShow("podcast-recent", &recent),
		syncedShow("podcast-stale", &stale),
		syncedShow("podcast-new", nil),
	})
	h := desktopTest(t, listenbox.config, true)
	h.wait(func() bool { return len(h.w.jobs) >= 2 })
	h.screen.Frame()
	if len(h.w.jobs) != 2 || h.w.jobs["shw_podcast-stale"] == nil || h.w.jobs["shw_podcast-new"] == nil {
		t.Fatalf("launch synced the wrong podcasts: %v", h.w.jobs)
	}
}
