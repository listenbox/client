package main

import (
	"context"
	"fmt"
	"image/png"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	s "github.com/listenbox/client/crates/sync-engine"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
)

type desktopHarness struct {
	t        *testing.T
	w        *Workspace
	screen   *ui.Tester
	messages chan func()
}

const (
	firstPodcast = "shw_0000000000000000"
	lastPodcast  = "shw_0000000000000003" // the last team's only one
)

func desktopNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func desktopTest(t *testing.T, config s.Config, start bool) *desktopHarness {
	t.Helper()
	return desktopClientTest(t, s.NewClient(config), start)
}

func desktopClientTest(t *testing.T, client *s.Client, start bool) *desktopHarness {
	t.Helper()
	h := &desktopHarness{t: t, messages: make(chan func(), 4096)}
	h.w = newWorkspace(client, func(apply func()) { h.messages <- apply }, nil)
	if !start {
		h.w.started = true
		h.w.loaded = true
	}
	t.Cleanup(func() { h.w.cancel(); _ = h.w.tasks.Wait(); h.w.reporter.shutdown(); _ = h.w.client.Close() })
	h.screen = ui.NewTester(h.w.view, 1080, 760)
	return h
}

func isolatedDesktop(t *testing.T) *desktopHarness {
	t.Helper()
	config, err := s.LoadConfigIn("", t.TempDir())
	desktopNoError(t, err)
	return desktopTest(t, config, false)
}

func (h *desktopHarness) click(label string) {
	h.t.Helper()
	desktopNoError(h.t, h.screen.Click(label))
}

// logout signs out from the team switcher, as the Dashboard does.
func (h *desktopHarness) logout() {
	h.t.Helper()
	h.click("Switch team")
	h.click("Log out")
}

// capture saves the screen in both appearances when a UI review asks for it.
func (h *desktopHarness) capture(name string) {
	h.t.Helper()
	directory := os.Getenv("LISTENBOX_UI_REVIEW_DIR")
	if directory == "" {
		return
	}
	// #nosec G703 -- The test owns the configured temporary profile and artifact paths.
	desktopNoError(h.t, os.MkdirAll(directory, 0o700))
	for _, dark := range []bool{true, false} {
		h.screen.SetDark(dark)
		h.screen.Frame()
		// #nosec G703 -- The test owns the configured temporary profile and artifact paths.
		file, err := os.Create(filepath.Join(directory, fmt.Sprintf("%s-dark-%t.png", name, dark)))
		desktopNoError(h.t, err)
		desktopNoError(h.t, png.Encode(file, h.screen.Image()))
		desktopNoError(h.t, file.Close())
	}
}

// stageGuard bounds one observable stage of a desktop workflow.
const stageGuard = 3 * time.Second

// wait applies UI messages until condition holds. Each change in the
// workspace's stage restarts the guard, so a loaded host may slow every stage
// while any single stalled stage still fails within stageGuard. Progress ticks
// inside one stage never restart it.
func (h *desktopHarness) wait(condition func() bool) {
	h.t.Helper()
	guard := time.NewTimer(stageGuard)
	defer guard.Stop()
	current := h.stage()
	for !condition() {
		select {
		case apply := <-h.messages:
			apply()
			h.screen.Frame()
			if next := h.stage(); next != current {
				current = next
				guard.Reset(stageGuard)
			}
		case <-guard.C:
			// Transfers advance off the UI thread too; a stage that moved
			// without a message is progress all the same.
			if next := h.stage(); next != current {
				current = next
				guard.Reset(stageGuard)
				continue
			}
			h.t.Fatalf(
				"desktop state gate was not reached: stage=%q error=%s texts=%q",
				current,
				h.w.errorText,
				h.screen.Texts(),
			)
		case <-h.t.Context().Done():
			h.t.Fatal(h.t.Context().Err())
		}
	}
	h.screen.Frame()
}

// stage is how far the workspace's workflows have come: its loading, import
// and stopping states, the shows that sync and their reports, and each
// transfer's phase across every show. Byte counts are left out.
func (h *desktopHarness) stage() string {
	var stage strings.Builder
	fmt.Fprintf(&stage, "loading=%t creating=%t stopping=%t preparation=%s",
		h.w.loading, h.w.creating, h.w.stopping, h.w.preparation.Stage)
	for _, slug := range slices.Sorted(maps.Keys(h.w.jobs)) {
		fmt.Fprintf(&stage, " job=%s", slug)
	}
	for _, slug := range slices.Sorted(maps.Keys(h.w.reports)) {
		report := h.w.reports[slug]
		fmt.Fprintf(&stage, " report=%s:%d/%d/%d/%d", slug,
			report.Added, report.Removed, report.Unchanged, report.Skipped)
	}
	items := h.w.client.Engine.Downloads.Snapshot()
	slices.SortFunc(items, func(a, b s.Download) int { return strings.Compare(a.ID, b.ID) })
	for _, item := range items {
		fmt.Fprintf(&stage, " %s=%s", item.ID, item.Phase)
	}
	return stage.String()
}

func libraryDesktop(t *testing.T) *desktopHarness {
	t.Helper()
	h := isolatedDesktop(t)
	h.w.authorized = true
	for index := 1; index <= 3; index++ {
		h.w.catalog.Teams = append(
			h.w.catalog.Teams,
			p.ClientTeam{
				Id:   fmt.Sprintf("team_%016x", index),
				Name: fmt.Sprintf("Library %d", index),
			},
		)
	}
	h.w.catalog.ImportTeam = h.w.catalog.Teams[0].Id
	for index := range 8 {
		team := 0
		if index == 3 {
			team = 1
		}
		source := "https://www.youtube.com/playlist?list=PLlibrary"
		h.w.catalog.Shows = append(
			h.w.catalog.Shows,
			p.Show{
				Id:         fmt.Sprintf("shw_%016x", index),
				TeamId:     h.w.catalog.Teams[team].Id,
				Title:      fmt.Sprintf("Podcast %d", index),
				Slug:       fmt.Sprintf("podcast-%d", index),
				Language:   "en",
				SourceKind: p.ShowSourceKindAudio,
				Youtube:    p.YouTubeLinkage{Url: &source},
			},
		)
	}
	h.w.selected = firstPodcast
	// Layout cases use the same actor with cancelled I/O, as the incumbent
	// headless fixtures did. Service behavior is covered by the live cases.
	h.w.cancel()
	h.screen.Frame()
	return h
}

func TestStartupRendersWhileCredentialsAreBlocked(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the incumbent startup regression uses a Unix FIFO")
	}
	directory := t.TempDir()
	auth := filepath.Join(directory, "auth.json")
	desktopNoError(t, credentialFIFO(auth))
	painted := make(chan struct{})
	rendered := make(chan bool, 1)
	go func() {
		observed := false
		select {
		case <-painted:
			observed = true
		case <-time.After(time.Second):
		}
		err := os.WriteFile(auth, []byte("{}"), 0o600)
		rendered <- observed && err == nil
	}()
	config, err := s.LoadConfigIn("", directory)
	desktopNoError(t, err)
	h := desktopTest(t, config, true)
	h.screen.Frame()
	close(painted)
	if !<-rendered {
		t.Fatal("credential I/O blocked the first desktop frame")
	}
	h.wait(func() bool { return h.w.loaded })
}

func TestSidebarResizesWithoutResettingOnNavigation(t *testing.T) {
	t.Parallel()
	h := libraryDesktop(t)
	x := h.w.sidebarWidth
	h.screen.Press(x+2, 400)
	h.screen.Move(x+122, 400)
	h.screen.Release(x+122, 400)
	h.screen.Frame()
	widened := h.w.sidebarWidth
	if widened < x+80 {
		t.Fatalf("divider did not widen: %f", widened)
	}
	h.click("Import from YouTube")
	if h.w.sidebarWidth != widened || !h.w.importOpen {
		t.Fatal("navigation reset the sidebar")
	}
	h.screen.SetSize(840, 600)
	h.screen.Press(widened+2, 400)
	h.screen.Move(1200, 400)
	h.screen.Release(1200, 400)
	h.screen.Frame()
	if h.w.sidebarWidth > maximumSidebar || h.w.sidebarWidth < minimumSidebar {
		t.Fatal("sidebar constraints", h.w.sidebarWidth)
	}
	if directory := os.Getenv("LISTENBOX_UI_REVIEW_DIR"); directory != "" {
		// #nosec G703 -- The test owns the configured temporary profile and artifact paths.
		desktopNoError(t, os.MkdirAll(directory, 0o700))
		h.w.importOpen = false
		h.screen.SetSize(1080, 760)
		for _, dark := range []bool{false, true} {
			h.screen.SetDark(dark)
			// #nosec G703 -- The test owns the configured temporary profile and artifact paths.
			file, err := os.Create(
				filepath.Join(directory, fmt.Sprintf("workspace-dark-%t.png", dark)),
			)
			desktopNoError(t, err)
			desktopNoError(t, png.Encode(file, h.screen.Image()))
			desktopNoError(t, file.Close())
		}
		h.screen.SetDark(false)
		h.w.catalog.Shows[0].HasActiveSubscription = true
		h.w.catalog.Shows[0].Youtube.DestinationStatus = p.YouTubeDestinationStatusActive
		h.screen.Frame()
		// #nosec G703 -- The test owns the configured temporary profile and artifact paths.
		file, err := os.Create(filepath.Join(directory, "workspace-publishing.png"))
		desktopNoError(t, err)
		desktopNoError(t, png.Encode(file, h.screen.Image()))
		desktopNoError(t, file.Close())
	}
}

func TestTeamPickerScrollsToTheLastTeamWithoutMovingTheLibrary(t *testing.T) {
	t.Parallel()
	h := libraryDesktop(t)
	for index := 4; index <= 32; index++ {
		h.w.catalog.Teams = append(
			h.w.catalog.Teams,
			p.ClientTeam{
				Id:   fmt.Sprintf("team_%016x", index),
				Name: fmt.Sprintf("Library %d with a long name", index),
			},
		)
	}
	h.w.catalog.Shows[3].TeamId = h.w.catalog.Teams[31].Id
	h.screen.Frame()
	h.click("Switch team")
	before, ok := h.screen.Find("Import from YouTube")
	if !ok {
		t.Fatal("missing import control")
	}
	list, ok := h.screen.Find("Team list")
	if !ok {
		t.Fatal("missing team list")
	}
	h.screen.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, 2000)
	h.screen.Frame()
	h.click("Library 32 with a long name")
	if h.w.team != h.w.catalog.Teams[31].Id || h.w.selected != lastPodcast {
		t.Fatal("last team was not selectable", h.w.team, h.w.selected)
	}
	after, ok := h.screen.Find("Import from YouTube")
	if !ok || before != after {
		t.Fatal("team picker moved the library")
	}
	h.click("Switch team")
	h.w.teamList.ScrollTo(0, ui.Start)
	h.screen.Frame()
	h.click("All teams")
	if h.w.team != "" {
		t.Fatal("All teams did not clear the filter")
	}
}

func TestTeamSwitcherShowsEachTeamsPlan(t *testing.T) {
	t.Parallel()
	h := libraryDesktop(t)
	for index, family := range []p.TeamPlanFamily{
		p.TeamPlanFamilyFree, p.TeamPlanFamilyAudio, p.TeamPlanFamilyVideo4k,
	} {
		h.w.catalog.Teams[index].PlanFamily = &family
	}
	shows := func(labels ...string) bool {
		texts := h.screen.Texts()
		for _, label := range labels {
			if !slices.Contains(texts, label) {
				return false
			}
		}
		return true
	}
	// A podcast's facts name its format, Audio or Video, as plans do, so the
	// plans are read with no podcast open.
	h.w.selected = ""
	h.screen.Frame()
	if shows("Free") || shows("Audio") || shows("Video") {
		t.Fatalf("All teams shows a plan: %q", h.screen.Texts())
	}
	h.click("Switch team")
	if !shows("Free", "Audio", "Video", "4K") {
		t.Fatalf("team menu misses a plan: %q", h.screen.Texts())
	}
	h.click("Library 2")
	h.w.selected = ""
	h.screen.Frame()
	if !shows("Audio") || shows("Free") || shows("Video") {
		t.Fatalf("switcher misses the selected team's plan: %q", h.screen.Texts())
	}
}

func TestTeamSwitcherCreatesATeamInTheDashboard(t *testing.T) {
	t.Parallel()
	h := libraryDesktop(t)
	team := h.w.catalog.Teams[1]
	h.w.team = team.Id
	h.screen.Frame()
	h.click("Switch team")
	h.click("Create team")
	urls := h.screen.OpenedURLs()
	if len(urls) != 1 || !strings.HasSuffix(urls[0], "/"+team.Id+"/teams/new") {
		t.Fatal("Create team did not open the selected team's form", urls)
	}
	if h.w.teamPicker {
		t.Fatal("Create team left the switcher open")
	}
}

func TestOptionArrowsNavigateVisiblePodcastsFromFocusedControls(t *testing.T) {
	t.Parallel()
	h := libraryDesktop(t)
	request := h.w.episodeRequest
	h.screen.Key(ui.Alt, ui.KeyUp)
	if h.w.selected != firstPodcast || h.w.episodeRequest != request {
		t.Fatal("Up at the first podcast reloaded it")
	}
	h.screen.Key(ui.Alt|ui.Shift, ui.KeyDown)
	if h.w.selected != firstPodcast {
		t.Fatal("another shortcut navigated")
	}
	h.click("Import from YouTube")
	h.click("YouTube URL")
	h.screen.Key(ui.Alt, ui.KeyDown)
	if h.w.selected != "shw_0000000000000001" || h.w.importOpen {
		t.Fatal("focused input swallowed navigation", h.w.selected, h.w.importOpen)
	}
	for index := 2; index < 8; index++ {
		h.screen.Key(ui.Alt, ui.KeyDown)
		if h.w.selected != fmt.Sprintf("shw_%016x", index) {
			t.Fatal(h.w.selected)
		}
	}
	request = h.w.episodeRequest
	h.screen.Key(ui.Alt, ui.KeyDown)
	if h.w.episodeRequest != request {
		t.Fatal("Down at the end reloaded it")
	}
	h.w.team = h.w.catalog.Teams[1].Id
	h.w.selectShow(lastPodcast)
	h.screen.Frame()
	h.screen.Key(ui.Alt, ui.KeyDown)
	if h.w.selected != lastPodcast {
		t.Fatal("navigation crossed the team filter")
	}
	h.click("Manage podcast")
	urls := h.screen.OpenedURLs()
	if len(urls) == 0 ||
		!strings.HasSuffix(
			urls[len(urls)-1],
			"/"+h.w.catalog.Teams[1].Id+"/shows/"+h.w.catalog.Shows[3].Id,
		) {
		t.Fatal("management link did not follow selection", urls)
	}
}

func TestPublishedEpisodeTitleOpensItsYouTubeVideo(t *testing.T) {
	t.Parallel()
	h := libraryDesktop(t)
	title := "דף יומי: ערכין ד' - " + t.Name()
	video := "https://www.youtube.com/watch?v=" + strings.ToLower(t.Name())
	h.w.episodes = []p.EpisodeListItem{{
		Id:         "ep_" + t.Name(),
		Title:      title,
		Status:     p.EpisodeStatusPublished,
		YoutubeUrl: &video,
	}}
	h.screen.Frame()
	h.click("Open " + title + " on YouTube")
	if urls := h.screen.OpenedURLs(); len(urls) != 1 || urls[0] != video {
		t.Fatal("episode title did not open its video", urls)
	}
}

// importingDesktop is a long first import minutes after it started: nothing is
// on Listenbox yet, and every stage has work.
func importingDesktop(t *testing.T) *desktopHarness {
	t.Helper()
	h := libraryDesktop(t)
	show := &h.w.catalog.Shows[0]
	show.Title, show.SourceKind, show.HasActiveSubscription = "Night Shift Radio", p.ShowSourceKindVideo, true
	stages := []struct {
		phase  s.Phase
		shares s.StageShares
	}{
		{s.Queued(), s.StageShares{}},
		{s.WaitingToPrepare(), s.StageShares{Download: 1}},
		{s.Downloading(), s.StageShares{Download: 0.42}},
		{s.Uploading(), s.StageShares{Download: 1, Prepare: 1, Upload: 0.35}},
		{s.Queued(), s.StageShares{}},
		{s.Preparing(), s.StageShares{Download: 1, Prepare: 0.64}},
		{s.Resolving(), s.StageShares{}},
		{s.Preparing(), s.StageShares{Download: 1, Prepare: 0.08}},
		{s.Downloading(), s.StageShares{Download: 0.87}},
	}
	titles := []string{
		"The last bus out of town", "What the lighthouse keeper heard", "Forty years on the ferry",
		"A baker's three in the morning", "The museum after closing", "Who fixes the station clock",
	}
	for index := range 57 {
		position, duration := int64(index), int64(2100+index*137%3600)
		item := s.Download{
			ID:              fmt.Sprintf("%s/%d", show.Id, index),
			SourceID:        show.Id,
			SourceURL:       fmt.Sprintf("https://www.youtube.com/watch?v=night-%d", index),
			Title:           fmt.Sprintf("%s | Episode %d", titles[index%len(titles)], 57-index),
			DurationSeconds: &duration,
			Position:        &position,
			Phase:           s.Queued(),
		}
		if index < len(stages) {
			item.Phase, item.Shares = stages[index].phase, stages[index].shares
		}
		h.w.items = append(h.w.items, item)
	}
	h.w.outlooks = map[string]s.Outlook{show.Id: {
		Done: 0.047, Left: 200 * time.Minute, AtLeast: true, Receiving: 13_100_000, Sending: 4_200_000,
	}}
	h.w.jobs[show.Id] = func() {}
	return h
}

func TestLongImportShowsEveryStageBeforeItsFirstEpisodeLands(t *testing.T) {
	t.Parallel()
	h := importingDesktop(t)
	known := h.w.outlooks[firstPodcast]
	h.w.outlooks[firstPodcast] = s.Outlook{Done: 0.004}
	h.screen.Frame()
	if !h.screen.HasText("0 of 57 imported · 0.4% · estimating time left") {
		t.Fatalf("a sync nothing has timed yet promises a time: %q", h.screen.Texts())
	}
	h.w.outlooks[firstPodcast] = known
	h.screen.Frame()
	h.capture("importing-start")
	texts := h.screen.Texts()
	order := -1
	for _, text := range []string{
		"Syncing · 4.7%",
		"0 of 57 imported · 4.7% · at least 3.5 hours left",
		"3 downloading at 13 MB/s · 2 preparing · 1 uploading at 4.2 MB/s · 1 waiting",
		"In progress · 7",
		"Waiting to prepare",
		"Downloading · 42%",
		"Uploading · 35%",
		"Preparing · 64%",
		"Queued · 50",
	} {
		index := slices.Index(texts, text)
		if index <= order {
			t.Fatalf("%q is missing or out of order: %q", text, texts)
		}
		order = index
	}
}

// The podcast's page scrolls as a whole: its header leaves with its episodes,
// and its scroll bar stays clear of their durations.
func TestPodcastPageScrollsAsOne(t *testing.T) {
	t.Parallel()
	h := importingDesktop(t)
	h.screen.Frame()
	page, ok := h.screen.Find("Episode list")
	if !ok {
		t.Fatal("the podcast page is absent")
	}
	duration, ok := h.screen.Find("Duration")
	if !ok || duration.X+duration.W > page.X+page.W-contentInset {
		t.Fatalf("durations reach under the scroll bar: %+v in %+v", duration, page)
	}
	h.screen.Scroll(page.X+page.W/2, page.Y+page.H/2, 0, 340)
	h.screen.Frame()
	h.capture("importing-scrolled")
	// What scrolled out of the page has no size left on the screen.
	if pause, shown := h.screen.Find("Pause"); shown && pause.H > 0 {
		t.Fatalf("the header stayed in place while its episodes scrolled: %+v in %+v", pause, page)
	}
	h.screen.Scroll(page.X+page.W/2, page.Y+page.H/2, 0, 100000)
	h.screen.Frame()
	last := h.w.items[len(h.w.items)-1].Title
	if !h.screen.HasText(last) || h.screen.HasText("Manage podcast") {
		t.Fatalf("the page does not scroll to its last episode: %q", h.screen.Texts())
	}
}

func TestLongImportKeepsLandedAndPausedWorkInView(t *testing.T) {
	t.Parallel()
	h := importingDesktop(t)
	// The first episode lands: it stays in view until the library lists it.
	h.w.items[3].Phase = s.Complete()
	h.w.items[3].Attempt = 1
	h.w.items[3].Shares = s.StageShares{Download: 1, Prepare: 1, Upload: 1}
	h.w.outlooks[firstPodcast] = s.Outlook{Done: 0.12, Left: 170 * time.Minute, Receiving: 12_800_000}
	h.screen.Frame()
	h.capture("importing-first-landed")
	if !h.screen.HasText("1 of 57 imported · 12% · about 3 hours left") {
		t.Fatalf("landed episode is not counted: %q", h.screen.Texts())
	}
	landed := slices.ContainsFunc(groupEpisodes(h.w.rows()), func(line episodeLine) bool {
		return line.group == "Imported" && line.count == 1
	})
	if !landed {
		t.Fatalf("landed episode left the list: %q", h.screen.Texts())
	}

	delete(h.w.jobs, firstPodcast)
	h.w.paused[firstPodcast] = true
	for index := range h.w.items {
		if h.w.items[index].Phase.Active() {
			h.w.items[index].Phase = s.Queued()
			if h.w.items[index].Shares.Prepare < 1 {
				h.w.items[index].Shares.Prepare = 0
			}
		}
	}
	h.screen.Frame()
	h.capture("importing-paused")
	if !h.screen.HasText("1 of 57 imported · 12%") || !h.screen.HasText("In progress · 5") ||
		h.screen.HasText("Downloading · 42%") {
		t.Fatalf("paused import lost its progress or still moves: %q", h.screen.Texts())
	}
}

func TestRenamedPodcastKeepsItsRunningSync(t *testing.T) {
	t.Parallel()
	h := importingDesktop(t)
	renamed := h.w.catalog
	renamed.Shows = slices.Clone(renamed.Shows)
	renamed.Shows[0].Slug = "night-shift-radio"
	h.w.applyCatalog(renamed)
	h.screen.Frame()
	if !h.screen.HasText("0 of 57 imported · 4.7% · at least 3.5 hours left") || !h.screen.HasText("Pause") ||
		h.screen.HasText("Sync now") {
		t.Fatalf("a rename lost the running sync: %q", h.screen.Texts()[:60])
	}
}

func TestSignInCancelRemainsClickableInANarrowWindow(t *testing.T) {
	t.Parallel()
	h := isolatedDesktop(t)
	ctx, cancel := context.WithCancel(h.w.ctx)
	defer cancel()
	h.w.signingIn, h.w.loginCancel = true, cancel
	h.screen.SetSize(480, 600)
	rect, ok := h.screen.Find("Cancel sign in")
	if !ok || rect.X < 0 || rect.X+rect.W > 480 {
		t.Fatalf("Cancel is outside the narrow window: %+v", rect)
	}
	h.click("Cancel sign in")
	if ctx.Err() == nil || h.w.signingIn {
		t.Fatal("Cancel did not cancel the authorization owner")
	}
}

// A podcast created without a plan asks for one, and the plan the browser
// starts begins its import as soon as the library learns of it.
func TestUnpaidPodcastAsksForAPlanThenImports(t *testing.T) {
	t.Parallel()
	h := libraryDesktop(t)
	h.w.catalog.Shows[0].TeamId = "team_fedcba9876543210"
	h.screen.Frame()
	if !slices.Contains(h.screen.Texts(), "Choose a plan to import your episodes.") {
		t.Fatalf("unpaid podcast does not ask for a plan: %q", h.screen.Texts())
	}
	h.click("Choose a plan")
	urls := h.screen.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://web.listenbox.app/team_fedcba9876543210/upgrade" {
		t.Fatal(urls)
	}
	if directory := os.Getenv("LISTENBOX_UI_REVIEW_DIR"); directory != "" {
		h.w.ready[h.w.catalog.Shows[0].Id] = 42
		h.screen.SetSize(1080, 760)
		h.screen.Frame()
		// #nosec G703 -- The test owns the configured temporary profile and artifact paths.
		desktopNoError(t, os.MkdirAll(directory, 0o700))
		// #nosec G703 -- The test owns the configured temporary profile and artifact paths.
		file, err := os.Create(filepath.Join(directory, "desktop-ready-to-import.png"))
		desktopNoError(t, err)
		desktopNoError(t, png.Encode(file, h.screen.Image()))
		desktopNoError(t, file.Close())
	}
	paid := h.w.catalog
	paid.Shows = slices.Clone(paid.Shows)
	paid.Shows[0].HasActiveSubscription = true
	h.w.applyCatalog(paid)
	h.screen.Frame()
	if _, syncing := h.w.jobs[paid.Shows[0].Id]; !syncing || slices.Contains(h.screen.Texts(), "Choose a plan") {
		t.Fatalf("the paid podcast did not start importing: jobs=%v texts=%q", h.w.jobs, h.screen.Texts())
	}
}

func admittedDesktopWork(t *testing.T, h *desktopHarness) (chan struct{}, chan struct{}) {
	t.Helper()
	started, cancelled, commit := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h.w.launch(
		func(ctx context.Context) func() { close(started); <-ctx.Done(); close(cancelled); <-commit; return nil },
	)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("work was not admitted")
	}
	return cancelled, commit
}

func TestConfirmedQuitWaitsForAdmittedWorkToDrain(t *testing.T) {
	t.Parallel()
	h := isolatedDesktop(t)
	cancelled, commit := admittedDesktopWork(t, h)
	defer func() {
		select {
		case <-commit:
		default:
			close(commit)
		}
	}()
	h.w.stop(false)
	h.screen.Frame()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("Quit did not cancel admitted work")
	}
	if !h.w.stopping || h.w.terminated || !h.screen.HasText("Finishing up…") {
		t.Fatal("Quit did not wait for the commit")
	}
	close(commit)
	h.wait(func() bool { return h.w.terminated })
}

func TestLogoutWaitsForAdmittedWorkToDrain(t *testing.T) {
	t.Parallel()
	h := isolatedDesktop(t)
	cancelled, commit := admittedDesktopWork(t, h)
	defer func() {
		select {
		case <-commit:
		default:
			close(commit)
		}
	}()
	h.w.stop(true)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("logout did not cancel admitted work")
	}
	if !h.w.stopping {
		t.Fatal("logout did not wait for the owned commit")
	}
	close(commit)
	h.wait(func() bool { return !h.w.stopping })
	if h.w.client.HasCredentials() || len(h.w.catalog.Shows) > 0 {
		t.Fatal("logout retained account state")
	}
	if _, err := os.Stat(
		filepath.Join(h.w.client.Config.Directory, "sync.sqlite"),
	); !os.IsNotExist(
		err,
	) {
		t.Fatal("authentication opened the journal")
	}
}

func TestLibrarySharesArtworkRequests(t *testing.T) {
	t.Parallel()
	h := isolatedDesktop(t)
	var requests atomic.Int64
	entered, release := make(chan struct{}, 1), make(chan struct{})
	raw, err := os.ReadFile("tests/fixtures/podcast.png")
	desktopNoError(t, err)
	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			requests.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			select {
			case <-release:
				writer.Header().Set("Content-Type", "image/png")
				_, _ = writer.Write(raw)
			case <-request.Context().Done():
			}
		}),
	)
	defer func() {
		h.w.cancel()
		_ = h.w.tasks.Wait()
		server.Close()
	}()
	for range 12 {
		h.w.cover(server.URL)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("artwork request did not start")
	}
	if requests.Load() != 1 {
		t.Fatal("library duplicated artwork requests", requests.Load())
	}
	close(release)
	h.wait(func() bool { return h.w.artwork[server.URL] != nil })
	h.w.clearArtwork()
	for range 12 {
		h.w.cover(server.URL)
	}
	h.wait(func() bool { return h.w.artwork[server.URL] != nil })
	if requests.Load() != 2 {
		t.Fatal("reload did not refresh stale artwork", requests.Load())
	}
}

func TestYoutubeSettingsValidateSaveForgetAndLinkToGuide(t *testing.T) {
	t.Parallel()
	h := isolatedDesktop(t)
	h.w.authorized = true
	h.w.openSettings()
	h.wait(func() bool { return !h.w.cookieBusy })
	h.click("How to export YouTube cookies")
	if urls := h.screen.OpenedURLs(); len(urls) != 1 || urls[0] != s.CookieGuideURL {
		t.Fatal(urls)
	}
	h.click("YouTube cookies")
	h.screen.Type("private-value")
	h.click("Save cookies")
	h.wait(func() bool { return !h.w.cookieBusy })
	if h.w.cookieError == "" || strings.Contains(h.w.cookieError, "private-value") {
		t.Fatal("invalid export was accepted or disclosed a value")
	}
	h.w.cookieInput = "# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t0\tSAPISID\tprivate-value\n"
	h.screen.Frame()
	h.click("Save cookies")
	h.wait(func() bool { return !h.w.cookieBusy })
	if !h.w.cookieSaved || h.w.cookieInput != "" || h.w.cookieError != "" {
		t.Fatal("valid export was not saved")
	}
	h.click("YouTube cookies")
	h.screen.Key(ui.Cmd, ui.KeyZ)
	if strings.Contains(h.w.cookieInput, "private-value") {
		t.Fatal("Undo recovered saved secrets")
	}
	h.click("Remove cookies")
	h.wait(func() bool { return !h.w.cookieBusy })
	enabled, err := h.w.client.CookieJar().Enabled()
	desktopNoError(t, err)
	if enabled || h.w.cookieSaved {
		t.Fatal("removal retained YouTube credentials")
	}
}
