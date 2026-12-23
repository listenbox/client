//nolint:gosmopolitan // Local date rendering belongs at this display boundary.
package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	s "github.com/listenbox/client/crates/sync-engine"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
)

//nolint:lll // Preserve embedded JavaScript, vector assets or independent wire fixtures verbatim.
var (
	podcastIcon = ui.MustParseSVG(
		[]byte(
			`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3 14h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a9 9 0 0 1 18 0v7a2 2 0 0 1-2 2h-1a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h3"/></svg>`,
		),
	)
	refreshIcon = ui.MustParseSVG(
		[]byte(
			`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M20 12a8 8 0 1 1-2.34-5.66L20 8.5"/><path d="M20 3.5v5h-5"/></svg>`,
		),
	)
	plusIcon = ui.MustParseSVG(
		[]byte(
			`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><path d="M12 5v14M5 12h14"/></svg>`,
		),
	)
	listenboxIcon = ui.MustParseSVG(listenboxIconSVG)
	youtubeMark   = ui.MustParseSVG(youtubeSVG)
)

//nolint:cyclop // Keep the immediate-mode frame hierarchy and its actor callbacks together.
func (w *Workspace) view(c *ui.Context) {
	w.start()
	width, _ := c.Size()
	w.sidebarWidth = max(minimumSidebar, min(w.sidebarWidth, min(maximumSidebar, width-minimumWorkspace)))
	for _, target := range w.openURLs {
		c.OpenURL(target)
	}
	w.openURLs = nil
	applyTheme(c)
	if c.Shortcut(ui.Alt, ui.KeyUp) && !w.navigationObserved {
		w.navigate(-1)
	}
	if c.Shortcut(ui.Alt, ui.KeyDown) && !w.navigationObserved {
		w.navigate(1)
	}
	if c.Shortcut(ui.Cmd, ui.KeyR) {
		w.reload(w.syncAll)
	}
	w.navigationObserved = false
	root := ui.Column(c).
		Fill().
		Background(colors(c).window).
		ObserveInput(func(event ui.InputEvent) {
			if event.Kind == ui.InputKeyDown && event.Mods == ui.Alt &&
				(event.Key == ui.KeyUp || event.Key == ui.KeyDown) {
				w.navigationObserved = true
				if event.Key == ui.KeyUp {
					w.navigate(-1)
				} else {
					w.navigate(1)
				}
			}
		})
	root.Children(func() {
		ui.Column(c).Grow(1).MinHeight(0).Disabled(w.stopping).Children(func() {
			if !w.authorized {
				w.signIn(c)
			} else {
				// The divider between the panes is the sidebar's one hairline.
				divided := *c.Theme()
				divided.Border = colors(c).railEdge
				c.SetTheme(&divided)
				ui.Split(c, &w.sidebarWidth, func() { applyTheme(c); w.sidebar(c) }, func() { applyTheme(c); w.content(c) }).
					Grow(1).
					FillWidth().
					SplitReset(initialSidebarWidth)
			}
		})
	})
	w.quitHUD(c)
}

// titleBand is how far a pane's content starts from the window's top: clear
// of the window controls drawn over the hidden title bar, and never closer
// than floor where there are none (full screen).
func titleBand(c *ui.Context, gap, floor float32) float32 {
	bar := c.TitleBar()
	return max(max(bar.Bottom, bar.Height)+gap, floor)
}

// dragBand is the strip over a pane that moves the window, as a title bar
// would, kept clear of the window controls.
func dragBand(c *ui.Context, height float32) ui.Element {
	return ui.Row(c).FillWidth().Height(height).Shrink(0).DragWindow()
}

func (w *Workspace) signIn(c *ui.Context) {
	d := tokens(c)
	ui.Column(c).Fill().Center().Padding(d.xl).Gap(d.md).DragWindow().Children(func() {
		// The sign-in screen leads with the app icon, never a glyph.
		appIcon(c, signInIcon).Label("Listenbox").Margin(0, 0, d.sm, 0)
		typeScreenTitle.set(c, ui.Text(c, "Your podcasts, always in sync")).TextAlign(ui.Center)
		typeBody.set(c, ui.Text(c, "Sign in to import from YouTube and keep your library up to date.")).
			MaxWidth(readableWidth).
			TextAlign(ui.Center).
			TextColor(d.fgSoft)
		if w.errorText != "" {
			typeBody.set(c, ui.Text(c, w.errorText)).MaxWidth(readableWidth).TextAlign(ui.Center).TextColor(d.dangerText)
		}
		ui.Column(c).Gap(d.sm).Margin(d.md, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if w.signingIn {
				typeBody.set(c, ui.Text(c, "Finish signing in your browser.")).TextColor(d.fgSoft)
				ui.Row(c).Gap(d.sm).Children(func() {
					if w.loginURL != "" && button(c, "Reopen sign in").Clicked() {
						c.OpenURL(w.loginURL)
					}
					if button(c, "Cancel sign in").Clicked() {
						w.cancelLogin()
					}
				})
			} else if primaryButton(c, "Sign in to Listenbox").Clicked() {
				w.login()
			}
		})
	})
}

// sidebar is the library: the team switcher, the import action, the search,
// the podcasts and a footer, on the near-white rail under the window
// controls.
func (w *Workspace) sidebar(c *ui.Context) {
	d := tokens(c)
	ui.Column(c).Fill().MinWidth(minimumSidebar).Background(d.rail).Children(func() {
		dragBand(c, titleBand(c, railTop, railInset))
		ui.Column(c).FillWidth().Padding(0, railInset).Gap(d.sm).Children(func() {
			w.teamSwitcher(c)
			importButton := primaryAction(c, "", w.creating).
				FillWidth().
				Gap(d.sm).
				Label("Import from YouTube")
			importButton.Children(func() {
				ui.Text(c, "Import from YouTube").Grow(1).SingleLine()
				ui.Icon(c, plusIcon).Size(iconMedium, iconMedium)
			})
			if importButton.Clicked() {
				w.importOpen, w.settingsOpen, w.errorText = true, false, ""
				w.importTeam = w.team
				if w.importTeam == "" {
					w.importTeam = w.catalog.ImportTeam
				}
			}
			ui.SearchField(c, &w.filter).
				Placeholder("Find a podcast").
				Label("Find a podcast").
				FillWidth().
				Height(controlHeight).
				Radius(radiusControl).
				Background(d.well).
				Border(0, ui.Transparent)
		})
		w.library(c)
		ui.Toolbar(c, func() {
			if w.loading {
				ui.Spinner(c).Label("Refreshing library…").Margin(0, d.sm)
			} else if iconOnly(c, "Refresh library", refreshIcon).Clicked() {
				w.reload(w.syncAll)
			}
			ui.Spacer(c)
			if quietButton(c, "Settings").Clicked() {
				w.openSettings()
			}
		}).FillWidth().Padding(d.sm, railInset-d.xs).Border(1, d.railEdge).BorderWidth(1, 0, 0, 0).Label("Account")
	})
}

// library lists the visible podcasts with their artwork and sync state.
func (w *Workspace) library(c *ui.Context) {
	d := tokens(c)
	shows := w.visibleShows()
	w.libraryList.Key = func(index int) any { return shows[index].Id }
	ui.List(c, &w.libraryList, len(shows), func(index int) {
		show := shows[index]
		row := ui.Row(c.Key(show.Id)).
			FillWidth().
			Padding(podcastRowPad).
			Gap(d.md).
			Radius(radiusControl).
			AlignItems(ui.Center).
			Label(show.Title)
		chosen := show.Id == w.selected
		switch {
		case chosen:
			row.Background(d.selected)
		case row.Hovered():
			row.Background(d.hover)
		}
		row.Children(func() {
			w.coverView(c, value(show.ImageUrl), coverSmall)
			ui.Column(c).Grow(1).MinWidth(0).Gap(stackGap).Children(func() {
				startAligned(c, typeRowTitle.set(c, ui.Text(c, show.Title)).SingleLine())
				w.libraryStatus(c, show)
			})
		})
		if row.Clicked() {
			w.selectShow(show.Id)
		}
	}).Grow(1).MinHeight(0).Padding(d.md, railInset).Gap(rowGap).Label("Podcast library")
}

// libraryStatus is a podcast's line under its title: a periwinkle dot while
// it syncs, red when its sync failed or recordings were not imported, quiet
// otherwise.
func (w *Workspace) libraryStatus(c *ui.Context, show p.Show) {
	d := tokens(c)
	counts := w.progress(show.Id)
	label, color, active := episodeCount(show.EpisodeCount), d.fgSoft, false
	switch {
	case s.PublishesToYouTube(show):
		label, color = "Publishing to YouTube", d.fgFaint
	case w.paused[show.Id]:
		label, color = "Paused", d.fgFaint
	case w.jobs[show.Id] != nil:
		label, active = "Syncing…", true
		if pass, running := w.passes[show.Id]; running {
			label = passProgress(pass, true)
		} else if counts.total > 0 {
			label = "Syncing · " + percent(w.outlooks[show.Id].Done)
		}
	case w.failures[show.Id].text != "":
		label, color = "Couldn't sync", d.dangerText
	case w.busy[show.Id]:
		label, color = "Syncing in another app", d.fgFaint
	case counts.failed > 0:
		label, color = notImportedCount(counts.failed), d.dangerText
	}
	ui.Row(c).Gap(markGap).AlignItems(ui.Center).Children(func() {
		if active {
			activityMark(c)
		}
		typeSmall.set(c, ui.Text(c, label)).TextColor(color).FontFeatures("tnum").SingleLine()
	})
}

func notImportedCount(count int) string {
	if count == 1 {
		return "1 not imported"
	}
	return fmt.Sprintf("%d not imported", count)
}

// startAligned keeps user content on the interface's start edge. MyGo aligns
// a right-to-left paragraph by its language inside a left-to-right window, so
// a list mixing Hebrew and Latin titles would zigzag between both edges. A
// right-to-left element's End is its left edge; the paragraph still reads in
// the direction of its first strong character.
func startAligned(c *ui.Context, text ui.Element) {
	if c.Direction() == ui.LeftToRight {
		text.Direction(ui.RightToLeft).TextAlign(ui.End)
	}
}

func episodeCount(count int64) string {
	if count == 1 {
		return "1 episode"
	}
	return fmt.Sprintf("%d episodes", count)
}

func (w *Workspace) content(c *ui.Context) {
	d := tokens(c)
	top := titleBand(c, contentTop, contentInset)
	ui.Column(c).Fill().MinWidth(0).Background(d.window).Children(func() {
		// Every page scrolls as a whole, its scroll bar at the pane's edge,
		// and fades out under the strip that moves the window.
		show := w.show()
		switch form := w.settingsOpen || w.importOpen || w.creating; {
		case form:
			ui.Scroll(c).Grow(1).MinHeight(0).MinWidth(0).Children(func() {
				ui.Column(c).FillWidth().Padding(top, contentInset, contentInset, contentInset).Children(func() {
					w.notices(c)
					if w.settingsOpen {
						w.settings(c)
					} else {
						w.importForm(c)
					}
				})
			})
		case show != nil:
			w.podcast(c, *show, top)
		default:
			ui.Column(c).Grow(1).MinHeight(0).MinWidth(0).Padding(top, contentInset, 0, contentInset).Children(func() {
				w.notices(c)
				w.emptyLibrary(c)
			})
		}
		dragBand(c, top).Absolute().Top(0).Left(0).LinearGradient(ui.LinearGradient{
			From: d.window, To: d.window.Alpha(0), Angle: gradientDown, Start: bandFade, End: 1,
		})
	})
}

// notices is the failure a page opens with, if there is one.
func (w *Workspace) notices(c *ui.Context) {
	switch show := w.show(); {
	case w.settingsOpen:
	case w.errorText != "":
		w.notice(c, failure{w.errorText, w.upgradeURL, w.signInRequired}, func() { w.errorText = "" })
	case show != nil && !w.importOpen && !w.creating && w.failures[show.Id].text != "":
		// A podcast's sync failure shows on that podcast's page only.
		id := show.Id
		w.notice(c, w.failures[id], func() { delete(w.failures, id) })
	}
}

// notice is a failure above what it concerns: a danger tint, never a card.
func (w *Workspace) notice(c *ui.Context, shown failure, dismiss func()) {
	d := tokens(c)
	ui.Row(c).
		FillWidth().
		Padding(d.md, d.md, d.md, d.lg).
		Gap(d.md).
		Radius(radiusNotice).
		Background(d.dangerWell).
		AlignItems(ui.Center).
		Margin(0, 0, d.xl, 0).
		Children(func() {
			typeBody.set(c, ui.Text(c, shown.text)).Grow(1).MinWidth(0).TextColor(d.dangerText)
			if shown.upgradeURL != "" && button(c, "Upgrade plan").Clicked() {
				c.OpenURL(shown.upgradeURL)
			}
			if shown.signIn && button(c, "Open YouTube settings").Clicked() {
				w.openSettings()
			}
			if button(c, "Dismiss").Clicked() {
				dismiss()
			}
		})
}

func (w *Workspace) emptyLibrary(c *ui.Context) {
	d := tokens(c)
	ui.Column(c).Fill().Center().Gap(d.sm).Padding(0, 0, d.xxl, 0).Children(func() {
		typeScreenTitle.set(c, ui.Text(c, "Your podcast library"))
		typeBody.set(c, ui.Text(c, "Import a YouTube playlist or channel to get started.")).TextColor(d.fgSoft)
		if button(c, "Import a podcast").Margin(d.md, 0, 0, 0).Clicked() {
			w.importOpen = true
			w.importTeam = w.team
		}
	})
}

// coverView is a podcast's artwork; large artwork sits on its soft radial
// ground.
func (w *Workspace) coverView(c *ui.Context, target string, size float32) {
	d := tokens(c)
	radius := float32(radiusCoverSmall)
	if size >= coverLarge {
		radius = radiusCoverLarge
	}
	art := func() {
		if bitmap := w.cover(target); bitmap != nil {
			ui.Image(c, bitmap).Size(size, size).Shrink(0).Radius(radius)
			return
		}
		ui.Box(c).
			Size(size, size).
			Shrink(0).
			Radius(radius).
			Background(d.well).
			Center().
			Children(func() {
				ui.Icon(c, podcastIcon).Size(size*placeholderIcon, size*placeholderIcon).TextColor(d.fgFaint)
			})
	}
	if size < coverLarge {
		art()
		return
	}
	ui.Box(c).Size(size, size).Shrink(0).Children(func() {
		coverGround(c)
		art()
	})
}

// syncCounts is what this session knows of one podcast's imports: how many
// episodes its sync imports, where those are, and earlier, how many a finished
// sync already had.
type syncCounts struct {
	complete, total, unfinished, failed, earlier int
	downloading, preparing, waiting, uploading   int
}

// add counts one of the sync's episodes, at the stage it is in.
func (counts *syncCounts) add(phase s.Phase) {
	counts.total++
	if phase.Active() || phase == s.Queued() {
		counts.unfinished++
	}
	switch phase {
	case s.Complete():
		counts.complete++
	case s.Resolving(), s.Downloading():
		counts.downloading++
	case s.Preparing():
		counts.preparing++
	case s.WaitingToPrepare(), s.WaitingToUpload(), s.Retrying():
		counts.waiting++
	case s.Uploading(), s.Publishing():
		counts.uploading++
	}
}

// progress counts a podcast's recordings in this session's transfers, and
// those not imported in its saved state when it is the one shown.
func (w *Workspace) progress(id string) syncCounts {
	var counts syncCounts
	failed := make(map[string]bool)
	if id == w.selected {
		for _, item := range w.state.Items {
			if item.Reason != "" || item.Error != "" {
				failed[item.SourceURL] = true
			}
		}
	}
	for _, item := range w.items {
		if item.SourceID != id {
			continue
		}
		if item.Earlier {
			counts.earlier++
			continue
		}
		counts.add(item.Phase)
		if item.Reason != "" || item.Error != "" {
			failed[item.SourceURL] = true
		}
	}
	counts.failed = len(failed)
	return counts
}

// podcast is the selected podcast's page, one list that scrolls as a whole:
// its header, then a line for each episode.
func (w *Workspace) podcast(c *ui.Context, show p.Show, top float32) {
	counts := w.progress(show.Id)
	if counts.failed == 0 {
		w.notImported = false
	}
	lines := groupEpisodes(w.rows())
	const header = 1
	w.episodeList.Key = func(index int) any {
		if index < header {
			return "header"
		}
		return lines[index-header].key()
	}
	ui.List(c, &w.episodeList, header+len(lines), func(index int) {
		if index < header {
			ui.Column(c.Key("header")).FillWidth().Children(func() {
				w.notices(c)
				w.podcastHeader(c, show, counts, len(lines) > 0)
			})
			return
		}
		index -= header
		episodeTableLine(c, lines[index], index > 0 && lines[index-1].group == "")
	}).Grow(1).MinHeight(0).MinWidth(0).Padding(top, contentInset, contentInset, contentInset).Label("Episode list")
}

// podcastHeader is what a podcast's page has above its episodes: its cover and
// title, its facts, its sync, and the episode table's heading.
func (w *Workspace) podcastHeader(c *ui.Context, show p.Show, counts syncCounts, listed bool) {
	d := tokens(c)
	ui.Row(c).Gap(d.xl).AlignItems(ui.Center).Children(func() {
		w.coverView(c, value(show.ImageUrl), coverLarge)
		ui.Column(c).Grow(1).MinWidth(0).Gap(d.xs).Children(func() {
			startAligned(c, typePodcastTitle.set(c, ui.Text(c, show.Title)).Balance().MaxLines(titleLines))
			ui.Row(c).Wrap().Gap(d.sm).Margin(d.md, 0, 0, 0).Children(func() {
				// Both open the browser; the leading mark names the destination.
				if handoffButton(c, "Manage podcast", func() { appIcon(c, iconMark) }).Clicked() {
					c.OpenURL(w.managementURL())
				}
				if source := value(show.Youtube.Url); source != "" {
					if handoffButton(c, "Open in YouTube", func() { youtubeIcon(c) }).Label("YouTube source").Clicked() {
						c.OpenURL(source)
					}
				}
			})
		})
	})
	w.facts(c, show)
	syncing := w.jobs[show.Id] != nil
	ui.Column(c).FillWidth().Gap(d.md).Margin(sectionGap, 0, 0, 0).Children(func() {
		w.syncStatus(c, show, counts, syncing)
	})
	ui.Column(c).FillWidth().Margin(sectionGap, 0, 0, 0).Children(func() {
		w.episodesHeading(c, show, listed, counts.failed > 0, syncing)
	})
}

// facts is the podcast's figures in one ruled strip of labelled cells: how
// many episodes, their format, the latest release and the last check of
// YouTube.
func (w *Workspace) facts(c *ui.Context, show p.Show) {
	d := tokens(c)
	latest, checked := "None yet", "Not yet"
	if show.LastEpisodeAt != nil {
		latest = dayLabel(time.UnixMilli(*show.LastEpisodeAt))
	}
	if synced := w.lastSynced(show); synced != nil {
		checked = checkedLabel(*synced)
	}
	cells := []struct{ label, value string }{
		{"Episodes", strconv.FormatInt(show.EpisodeCount, 10)},
		{"Format", sourceKindLabel(show.SourceKind)},
		{"Latest", latest},
		{"Checked", checked},
	}
	ui.Row(c).
		FillWidth().
		Margin(d.xl, 0, 0, 0).
		Border(1, d.edge).
		BorderWidth(1, 0, 1, 0).
		Role(ui.RoleGroup).
		Label("Podcast facts").
		Children(func() {
			for index, cell := range cells {
				fact := ui.Column(c).Grow(1).MinWidth(0).Gap(stackGap).Padding(d.md, d.lg)
				if index == 0 {
					// Flush with the content's edge.
					fact.Padding(d.md, d.lg, d.md, 0)
				} else {
					fact.Border(1, d.edge).BorderWidth(0, 0, 0, 1)
				}
				fact.Children(func() {
					typeColumn.set(c, ui.Text(c, cell.label)).TextColor(d.fgFaint).SingleLine()
					typeFigure.set(c, ui.Text(c, cell.value)).FontFeatures("tnum").SingleLine()
				})
			}
		})
}

// checkedLabel is when YouTube was last checked, on this computer's clock:
// the time alone today, with its day otherwise.
func checkedLabel(checked time.Time) string {
	local, now := checked.Local(), time.Now()
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return local.Format("15:04")
	}
	return local.Format("Jan 2, 15:04")
}

// dayLabel is a day on this computer's calendar, its year only when it is
// not this one.
func dayLabel(day time.Time) string {
	local := day.Local()
	if local.Year() == time.Now().Year() {
		return local.Format("Jan 2")
	}
	return local.Format("Jan 2, 2006")
}

// syncStatus is the sync sentence, a detail line under it, its action, and,
// while a sync runs, the progress line over what is moving right now; the rows
// it counts follow it.
func (w *Workspace) syncStatus(c *ui.Context, show p.Show, counts syncCounts, syncing bool) {
	d := tokens(c)
	ui.Row(c).FillWidth().Gap(d.lg).AlignItems(ui.Center).Children(func() {
		switch {
		case !show.HasActiveSubscription:
			w.unpaidStatus(c, show)
		case s.PublishesToYouTube(show):
			w.publishingStatus(c, show)
		case syncing:
			w.syncingStatus(c, show, counts)
		default:
			w.idleStatus(c, show, counts)
		}
	})
	if show.HasActiveSubscription && !s.PublishesToYouTube(show) {
		w.syncProgress(c, show, counts, syncing)
	}
}

// syncProgress is the line under the sync sentence. A finished sync leaves no
// queued or active media, so the line goes and the sentence stays. The line
// is the engine's outlook, which moves with every episode's download,
// preparation and upload; once the imports are in, it follows the running
// pass's episodes.
func (w *Workspace) syncProgress(c *ui.Context, show p.Show, counts syncCounts, syncing bool) {
	pass, passing := w.passes[show.Id]
	switch {
	case syncing && passing:
		progressLine(c, float64(pass.Done)/float64(pass.Total), true, passProgress(pass, false))
	case counts.total > 0 && (syncing || counts.unfinished > 0):
		outlook := w.outlooks[show.Id]
		progressLine(c, outlook.Done, syncing, "Imported episode progress")
		if moving := movingNow(counts, outlook); syncing && moving != "" {
			typeSmall.set(c, ui.Text(c, moving)).TextColor(tokens(c).fgFaint).FontFeatures("tnum")
		}
	case syncing:
		progressLine(c, -1, true, "Syncing with YouTube")
	}
}

// importedSoFar is how many of the sync's episodes are on Listenbox and how
// much of all its work is done. A podcast that finished a sync before counts
// only its new episodes.
func importedSoFar(counts syncCounts, outlook s.Outlook) string {
	noun := ""
	if counts.earlier > 0 {
		noun = " new episodes"
		if counts.total == 1 {
			noun = " new episode"
		}
	}
	return fmt.Sprintf("%d of %d%s imported · %s", counts.complete, counts.total, noun, percent(outlook.Done))
}

// percent rounds down, so 100% means done. Under ten it keeps a tenth: a long
// import's first percent takes minutes, and those are when it must be seen to
// move.
func percent(share float64) string {
	const wholeFrom = 0.1
	if share < wholeFrom {
		return fmt.Sprintf("%.1f%%", math.Floor(share*1000)/10) //nolint:mnd // Tenths of a percent.
	}
	return fmt.Sprintf("%d%%", int(share*100)) //nolint:mnd // A percentage.
}

// timeLeft is how much longer a sync takes, no finer than an estimate is
// worth.
func timeLeft(outlook s.Outlook) string {
	if outlook.Left <= 0 {
		return "estimating time left"
	}
	about := "about "
	if outlook.AtLeast {
		about = "at least "
	}
	const (
		fewMinutes = 10
		coarse     = 5
		half       = 30 * time.Minute
	)
	minutes := int(math.Ceil(outlook.Left.Minutes()))
	halves := outlook.Left.Round(half).Hours()
	switch {
	case minutes <= 1:
		return about + "a minute left"
	case minutes <= fewMinutes:
		return fmt.Sprintf("%s%d minutes left", about, minutes)
	case outlook.Left <= time.Hour-coarse*time.Minute:
		return fmt.Sprintf("%s%d minutes left", about, (minutes+coarse-1)/coarse*coarse)
	case halves <= 1:
		return about + "an hour left"
	}
	return about + strconv.FormatFloat(halves, 'f', -1, 64) + " hours left"
}

// movingNow is what a sync is doing at this moment, stage by stage, so a long
// import is seen to work before its first episode lands.
func movingNow(counts syncCounts, outlook s.Outlook) string {
	var parts []string
	add := func(count int, stage string, speed int64) {
		if count == 0 {
			return
		}
		part := fmt.Sprintf("%d %s", count, stage)
		if speed > 0 {
			part += " at " + s.TransferSpeed(speed)
		}
		parts = append(parts, part)
	}
	add(counts.downloading, "downloading", outlook.Receiving)
	add(counts.preparing, "preparing", 0)
	add(counts.uploading, "uploading", outlook.Sending)
	add(counts.waiting, "waiting", 0)
	return strings.Join(parts, " · ")
}

// passProgress is a running pass's line: what it adds to the episodes, named
// alone in the compact library row, and how many it has asked YouTube about.
func passProgress(pass s.Pass, compact bool) string {
	adding := "Adding transcripts"
	if compact {
		adding = "Transcripts"
	}
	if pass.Kind == s.ChapterPass() {
		adding = "Adding chapters"
		if compact {
			adding = "Chapters"
		}
	}
	return fmt.Sprintf("%s · %d of %d", adding, pass.Done, pass.Total)
}

// syncSentence is the sync status's heading over its quieter detail.
func syncSentence(c *ui.Context, heading, detail string) {
	d := tokens(c)
	ui.Column(c).Grow(1).MinWidth(0).Gap(stackGap).Children(func() {
		typeHeading.set(c, ui.Text(c, heading))
		if detail != "" {
			typeSmall.set(c, ui.Text(c, detail)).TextColor(d.fgFaint).FontFeatures("tnum").MaxWidth(readableWidth)
		}
	})
}

// unpaidStatus is the plan an unpaid podcast needs before its sync uploads
// anything: a new podcast counts the episodes ready to import first.
func (w *Workspace) unpaidStatus(c *ui.Context, show p.Show) {
	heading, detail := "Choose a plan to keep this podcast in sync.", "Your episodes import here once the plan starts."
	if show.EpisodeCount == 0 {
		heading = "Choose a plan to import your episodes."
		if count, known := w.readyEpisodes(show); known && count > 0 {
			heading, detail = readyToImport(count), "Choose a plan to import them."
		}
	}
	syncSentence(c, heading, detail)
	if primaryButton(c, "Choose a plan").Clicked() {
		if target, err := w.client.Config.UpgradeURL(show.TeamId); err == nil {
			if show.SourceKind == p.ShowSourceKindVideo {
				target += "?family=video_hd"
			}
			c.OpenURL(target)
		}
	}
}

func readyToImport(count int) string {
	if count == 1 {
		return "1 episode ready to import"
	}
	return fmt.Sprintf("%d episodes ready to import", count)
}

func (w *Workspace) publishingStatus(c *ui.Context, show p.Show) {
	syncSentence(c, "Publishing to YouTube", "Episodes go from Listenbox to YouTube, so importing from "+
		"YouTube is off. Pause or remove the YouTube destination to import again.")
	if button(c, "Manage publishing").Clicked() {
		if target, err := w.client.Config.PublishingURL(show.TeamId, show.Id); err == nil {
			c.OpenURL(target)
		}
	}
}

func (w *Workspace) syncingStatus(c *ui.Context, show p.Show, counts syncCounts) {
	detail := ""
	if pass, running := w.passes[show.Id]; running {
		// Imports are done; the sync is asking YouTube about each episode.
		detail = passProgress(pass, false)
	} else if counts.total > 0 {
		outlook := w.outlooks[show.Id]
		detail = importedSoFar(counts, outlook)
		if counts.unfinished > 0 {
			detail += " · " + timeLeft(outlook)
		}
	}
	syncSentence(c, "Syncing with YouTube", detail)
	if button(c, "Pause").Clicked() {
		w.pause(show.Id)
	}
}

func (w *Workspace) idleStatus(c *ui.Context, show p.Show, counts syncCounts) {
	heading, detail, action := "Not synced yet", "", syncNowLabel
	switch {
	case w.paused[show.Id]:
		heading, action = "Paused for this session", "Resume"
		if counts.unfinished > 0 {
			detail = importedSoFar(counts, w.outlooks[show.Id])
		}
	case w.busy[show.Id]:
		heading = "Syncing in another Listenbox app"
		detail = "Another Listenbox app on this computer is syncing this podcast. " +
			"This one syncs it again within the hour."
	case w.lastSynced(show) != nil:
		// The facts above say when; this line says what happens next.
		heading = "Syncs hourly while Listenbox is open"
	}
	if w.checking || w.loading {
		detail = "Checking Listenbox…"
	}
	syncSentence(c, heading, detail)
	if button(c, action).Clicked() {
		w.sync(show.Id)
	}
}

// episodesHeading is the Episodes heading, the Not imported filter and the
// column headers, or what stands in for a list with no episodes.
func (w *Workspace) episodesHeading(c *ui.Context, show p.Show, listed, hasIssues, syncing bool) {
	d := tokens(c)
	ui.Row(c).FillWidth().Gap(d.sm).AlignItems(ui.Center).Height(controlHeight).Children(func() {
		typeHeading.set(c, ui.Text(c, "Episodes"))
		ui.Spacer(c)
		if hasIssues {
			typeBody.set(c, ui.Checkbox(c, &w.notImported, "Not imported"))
			if button(c, "Retry imports").
				Disabled(!show.HasActiveSubscription || syncing || s.PublishesToYouTube(show)).
				Clicked() {
				w.sync(show.Id)
			}
		}
	})
	if !listed {
		empty := "No episodes to show yet."
		if w.checking {
			empty = "Loading episodes…"
		}
		typeBody.set(c, ui.Text(c, empty)).TextColor(d.fgFaint).Margin(d.md, 0, 0, 0)
		return
	}
	ui.Row(c).
		FillWidth().
		Gap(columnGap).
		Padding(d.md, 0, d.sm, 0).
		Border(1, d.edge).
		BorderWidth(0, 0, 1, 0).
		Children(func() {
			column := func(label string) ui.Element {
				return typeColumn.set(c, ui.Text(c, label)).TextColor(d.fgFaint).SingleLine()
			}
			column("Title").Grow(1)
			column("Released").Width(releasedColumn).Shrink(0)
			column("Duration").Width(durationColumn).Shrink(0).TextAlign(ui.End)
		})
}

// episodeLine is one line of the episode table: a group's label with how many
// rows it has, or a row.
type episodeLine struct {
	group string
	count int
	row   episodeRow
}

// key tells the line from the others as they come, go and move.
func (line episodeLine) key() string {
	if line.group != "" {
		return "group:" + line.group
	}
	return line.row.key
}

// The episode table's groups, in their order.
const (
	groupMoving = iota
	groupQueued
	groupNotImported
	groupImported
)

// episodeGroupLabels name the groups in their order.
var episodeGroupLabels = [...]string{
	groupMoving:      "In progress",
	groupQueued:      "Queued",
	groupNotImported: "Not imported",
	groupImported:    "Imported",
}

// episodeGroup is where a row belongs: on its way, waiting for its turn, not
// imported, or on Listenbox. A pause leaves the recordings it stopped partway
// where they were.
func episodeGroup(row episodeRow) int {
	switch {
	case row.reason != "" && !row.phase.Active() || row.phase == s.Failed() || row.phase == s.Skipped():
		return groupNotImported
	case row.phase.Active() || row.partway():
		return groupMoving
	case row.phase == s.Queued():
		return groupQueued
	}
	return groupImported
}

// groupEpisodes leads with the recordings on their way, so what moves is on
// screen however long the queue is, then the queue, then those not imported,
// then the episodes on Listenbox in the API's order. Labels show only when
// there is more than one group.
func groupEpisodes(rows []episodeRow) []episodeLine {
	var groups [len(episodeGroupLabels)][]episodeRow
	for _, row := range rows {
		group := episodeGroup(row)
		groups[group] = append(groups[group], row)
	}
	present := 0
	for _, group := range groups {
		if len(group) > 0 {
			present++
		}
	}
	lines := make([]episodeLine, 0, len(rows)+len(groups))
	for index, group := range groups {
		if len(group) > 0 && present > 1 {
			lines = append(lines, episodeLine{group: episodeGroupLabels[index], count: len(group)})
		}
		for _, row := range group {
			lines = append(lines, episodeLine{row: row})
		}
	}
	return lines
}

// episodeTableLine is a group's label, or an episode: a title that links to its
// YouTube video, with its state beside it, then its release date and its
// duration in their columns.
func episodeTableLine(c *ui.Context, line episodeLine, ruled bool) {
	if line.group == "" {
		episodeTile(c, line.row, ruled)
		return
	}
	d := tokens(c)
	typeColumn.set(c, ui.Text(c.Key(line.key()), fmt.Sprintf("%s · %d", line.group, line.count))).
		TextColor(d.fgFaint).
		FontFeatures("tnum").
		Padding(d.lg, 0, d.xs, 0)
}

// episodeTile is one episode's row, ruled from the row above it.
func episodeTile(c *ui.Context, row episodeRow, ruled bool) {
	d := tokens(c)
	tile := ui.Row(c.Key(row.key)).
		FillWidth().
		Padding(episodeRowPad, 0).
		Gap(columnGap).
		AlignItems(ui.Center)
	if ruled {
		tile.Border(1, d.line).BorderWidth(1, 0, 0, 0)
	}
	tile.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(stackGap).Children(func() {
			episodeTitle(c, row)
			if row.reason != "" {
				startAligned(c, typeSmall.set(c, ui.Text(c, row.reason)).TextColor(d.dangerText))
			}
		})
		ui.Row(c).Width(releasedColumn).Shrink(0).Children(func() {
			episodeReleased(c, row)
		})
		typeBody.set(c, ui.Text(c, duration(row.duration))).
			Width(durationColumn).
			Shrink(0).
			TextAlign(ui.End).
			FontFeatures("tnum").
			TextColor(d.fgSoft)
	})
}

// episodeTitle links an episode's title to its YouTube video when it has one.
func episodeTitle(c *ui.Context, row episodeRow) {
	var title ui.Element
	if row.source != "" {
		title = ui.Link(c, row.title, row.source).
			Label("Open " + row.title + " on YouTube").
			TextColor(tokens(c).fg)
	} else {
		title = ui.Text(c, row.title)
	}
	startAligned(c, typeBody.set(c, title).SingleLine().Shrink(1).MinWidth(0))
}

// episodeReleased fills the Released column: a recording's state over its
// progress while it is on its way, an episode's state when it is not
// published, and otherwise its release date.
func episodeReleased(c *ui.Context, row episodeRow) {
	d := tokens(c)
	if state := row.state(); state != "" {
		ui.Column(c).Grow(1).MinWidth(0).Gap(stageLift).Children(func() {
			typeSmall.set(c, ui.Text(c, state)).TextColor(d.fgSoft).FontFeatures("tnum").SingleLine()
			if row.phase.Active() || row.partway() {
				stageProgress(c, row)
			}
		})
		return
	}
	if row.published != nil {
		typeBody.set(c, ui.Text(c, time.UnixMilli(*row.published).Local().Format("Jan 2, 2006"))).
			FontFeatures("tnum").
			TextColor(d.fgSoft).
			SingleLine()
	}
}

// stageProgress is a recording's way to Listenbox in three parts: its
// download, its preparation and its upload. It is periwinkle while the
// recording moves and grey while it waits for its turn.
func stageProgress(c *ui.Context, row episodeRow) {
	moving := row.moving()
	ui.Row(c).FillWidth().Gap(stageGap).Children(func() {
		for _, stage := range []struct {
			label string
			share float64
		}{
			{"downloaded", row.shares.Download},
			{"prepared", row.shares.Prepare},
			{"uploaded", row.shares.Upload},
		} {
			progressLine(c, stage.share, moving, row.title+" "+stage.label).Width(0).Grow(1)
		}
	})
}

// moving is whether a recording is being worked on now, and not waiting for
// its next stage, a retry or its turn.
func (row episodeRow) moving() bool {
	switch row.phase {
	case s.Resolving(), s.Downloading(), s.Preparing(), s.Uploading(), s.Publishing():
		return true
	default:
		return false
	}
}

// partway is whether a recording that waits for its turn has work saved.
func (row episodeRow) partway() bool {
	return row.phase == s.Queued() && row.shares != (s.StageShares{})
}

// phaseLabels say where a recording on its way is.
var phaseLabels = map[s.Phase]string{
	s.Queued():           "Queued",
	s.Resolving():        "Checking",
	s.Downloading():      "Downloading",
	s.WaitingToPrepare(): "Waiting to prepare",
	s.Preparing():        "Preparing",
	s.WaitingToUpload():  "Waiting to upload",
	s.Uploading():        "Uploading",
	s.Publishing():       "Publishing",
	s.Retrying():         "Retrying",
}

// state is what a row says beside its title: where a recording is on its
// way, or an episode's status when it is not published.
func (row episodeRow) state() string {
	label, moving := phaseLabels[row.phase]
	if share, measured := row.share(); measured {
		return fmt.Sprintf("%s · %d%%", label, int(share*100)) //nolint:mnd // A percentage.
	}
	if moving {
		return label
	}
	if row.phase != (s.Phase{}) {
		return ""
	}
	if row.status != "" && row.status != string(p.EpisodeStatusPublished) {
		return strings.ToUpper(row.status[:1]) + row.status[1:]
	}
	return ""
}

// share is how much of the stage it is in a recording is through, once that
// is known.
func (row episodeRow) share() (float64, bool) {
	share := 0.0
	switch row.phase {
	case s.Downloading():
		share = row.shares.Download
	case s.Preparing():
		share = row.shares.Prepare
	case s.Uploading():
		share = row.shares.Upload
	}
	return share, share > 0
}

func sourceKindLabel(kind p.ShowSourceKind) string {
	if kind == p.ShowSourceKindVideo {
		return "Video"
	}
	return "Audio"
}

// pageHeading is a screen's title over a line that says what it is for.
func pageHeading(c *ui.Context, title, purpose string) {
	d := tokens(c)
	ui.Column(c).Gap(d.xs).Children(func() {
		typeScreenTitle.set(c, ui.Text(c, title))
		if purpose != "" {
			typeBody.set(c, ui.Text(c, purpose)).TextColor(d.fgSoft)
		}
	})
}

// section is one part of a flat page: a hairline over it, its heading, then
// its fields.
func section(c *ui.Context, heading string, content func()) {
	d := tokens(c)
	ui.Column(c).
		FillWidth().
		Gap(d.md).
		Padding(d.xl, 0, 0, 0).
		Margin(d.xl, 0, 0, 0).
		Border(1, d.line).
		BorderWidth(1, 0, 0, 0).
		Children(func() {
			if heading != "" {
				typeHeading.set(c, ui.Text(c, heading))
			}
			content()
		})
}

func (w *Workspace) importForm(c *ui.Context) {
	ui.Column(c).FillWidth().MaxWidth(formWidth).Children(func() {
		pageHeading(c, "Import from YouTube", "Create a podcast from a playlist or channel.")
		w.importFields(c)
	})
}

// channelScopeText tells the creator which of a channel's recordings the
// pasted channel URL imports, before they start the import.
func channelScopeText(scope s.ChannelScope) string {
	switch scope {
	case s.ChannelUploads:
		return "Imports every upload on this channel: videos, Shorts and finished livestreams. " +
			"To leave out Shorts and livestreams, paste the channel's /videos URL instead."
	case s.ChannelVideos:
		return "Imports this channel's videos. Shorts and livestreams are left out."
	case s.ChannelShorts:
		return "Importing only a channel's Shorts isn't available yet. Paste the channel URL to " +
			"import every upload, or its /videos URL to leave out Shorts."
	case s.NotChannel:
	}
	return ""
}

// importFields is the import form: the source, its format, the owning team,
// preparation progress and the actions.
//
//nolint:cyclop,funlen // Render the import form and its mutually exclusive preparation states together.
func (w *Workspace) importFields(c *ui.Context) {
	d := tokens(c)
	section(c, "Source", func() {
		textField(c, &w.importSource).
			Label("YouTube URL").
			Placeholder("Paste a playlist or channel URL").
			FillWidth().
			Disabled(w.creating)
		switch scope := s.ChannelImportScope(w.importSource); scope {
		case s.ChannelUploads, s.ChannelVideos:
			typeSmall.set(c, ui.Text(c, channelScopeText(scope))).TextColor(d.fgSoft)
		case s.ChannelShorts:
			typeSmall.set(c, ui.Text(c, channelScopeText(scope))).TextColor(d.dangerText)
		case s.NotChannel:
		}
	})
	section(c, "Format", func() {
		ui.Row(c).Gap(d.xl).Children(func() {
			ui.Radio(c, &w.importKind, p.ShowSourceKindAudio, "Audio").Disabled(w.creating)
			ui.Radio(c, &w.importKind, p.ShowSourceKindVideo, "Video").Disabled(w.creating)
		})
	})
	section(c, "Import into team", func() {
		ui.Scroll(c).MaxHeight(menuListHeight).Gap(d.sm).Children(func() {
			for _, team := range w.catalog.Teams {
				ui.Radio(c.Key(team.Id), &w.importTeam, team.Id, team.Name).Disabled(w.creating)
			}
		})
	})
	if w.creating {
		heading := "Checking your plan…"
		switch w.preparation.Stage {
		case "reading_playlist", "scanning_playlist":
			heading = "Reading your YouTube playlist…"
		case "checking_storage":
			heading = "Checking video storage…"
		case "creating_podcast":
			heading = "Creating your podcast…"
		}
		section(c, "", func() {
			typeHeading.set(c, ui.Text(c, heading))
			progressLine(c, -1, true, heading)
			if scan := w.preparation.Scan; scan != nil {
				typeSmall.set(c, ui.Textf(c, "%d videos · %s estimated", scan.Videos, duration(&scan.EstimatedSeconds))).
					FontFeatures("tnum").
					TextColor(d.fgSoft)
				if scan.UnknownDurations > 0 {
					typeSmall.set(c, ui.Textf(c, "%d videos have an unknown duration", scan.UnknownDurations)).
						TextColor(d.fgSoft)
				}
			}
			if remaining := w.preparation.VideoRemainingSeconds; remaining != nil {
				typeSmall.set(c, ui.Textf(c, "%s of video storage available", duration(remaining))).
					FontFeatures("tnum").
					TextColor(d.fgSoft)
			}
		})
	}
	ui.Row(c).Gap(d.sm).Margin(d.xl, 0, 0, 0).Children(func() {
		if primaryAction(c, "Import",
			w.creating || strings.TrimSpace(w.importSource) == "" || w.importTeam == "").
			Clicked() {
			w.importShow()
		}
		if button(c, "Cancel import").Clicked() {
			if w.importCancel != nil {
				w.importCancel()
			}
			w.importOpen, w.creating = false, false
		}
	})
}

func (w *Workspace) settings(c *ui.Context) {
	ui.Column(c).FillWidth().MaxWidth(formWidth).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			typeScreenTitle.set(c, ui.Text(c, "Settings")).Grow(1)
			if button(c, "Done").Disabled(w.cookieBusy).Clicked() {
				w.settingsOpen = false
			}
		})
		section(c, "YouTube", func() { w.cookieSettings(c) })
		if updatesSupported() {
			section(c, "Updates", func() { w.updateSettings(c) })
		}
	})
}

// cookieSettings is the YouTube section: why cookies, the guide, the editor
// and its actions.
func (w *Workspace) cookieSettings(c *ui.Context) {
	d := tokens(c)
	ui.Column(c).Gap(d.xs).Children(func() {
		typeBody.set(c, ui.Text(c, "If YouTube asks you to sign in, add cookies from a private browser session "+
			"to continue importing.")).TextColor(d.fgSoft)
		typeBody.set(c, ui.Text(c, "Cookies stay on this computer and are shared with the Listenbox CLI. "+
			"Keep them private, like a password.")).TextColor(d.fgSoft)
	})
	if button(c, "How to export YouTube cookies").AlignSelf(ui.Start).Clicked() {
		c.OpenURL(s.CookieGuideURL)
	}
	ui.Column(c).FillWidth().Gap(d.xs).Margin(d.sm, 0, 0, 0).Children(func() {
		typeHeading.set(c, ui.Text(c, "YouTube cookies"))
		label := "Paste a Netscape cookies.txt export, including the header line."
		if w.cookieSaved {
			label = "A session is saved. Pasting a new export replaces it."
		}
		typeSmall.set(c, ui.Text(c, label)).TextColor(d.fgSoft)
	})
	ui.TextArea(c.Key(w.cookieEditor), &w.cookieInput).
		Placeholder("Paste the complete Netscape cookies.txt export here").
		Label("YouTube cookies").
		FillWidth().
		Height(cookieEditor).
		Radius(radiusControl).
		Background(d.well).
		Border(0, ui.Transparent).
		Padding(d.sm, fieldInset).
		Disabled(w.cookieBusy)
	if w.cookieError != "" {
		typeSmall.set(c, ui.Text(c, w.cookieError)).TextColor(d.dangerText)
	}
	if w.cookieMessage != "" {
		typeSmall.set(c, ui.Text(c, w.cookieMessage)).TextColor(d.fgSoft)
	}
	ui.Row(c).Gap(d.sm).Children(func() {
		if primaryAction(c, "Save cookies", w.cookieBusy).Clicked() {
			w.saveCookies(false)
		}
		if button(c, "Remove cookies").
			Disabled(w.cookieBusy || (!w.cookieSaved && w.cookieError == "")).
			Clicked() {
			w.saveCookies(true)
		}
	})
}

// quitHUD covers the window while a confirmed quit drains admitted work.
func (w *Workspace) quitHUD(c *ui.Context) {
	if !w.stopping {
		return
	}
	d := tokens(c)
	ui.Overlay(c, func() {
		ui.Box(c).Fill().Center().Children(func() {
			floating(c, ui.Column(c).
				Width(hudWidth).
				Padding(d.xl).
				Gap(d.xs).
				Radius(radiusSheet)).
				Children(func() {
					typeHeading.set(c, ui.Text(c, "Finishing up…"))
					typeBody.set(c, ui.Text(c, "Saving progress and stopping active work.")).TextColor(d.fgSoft)
				})
		})
	})
}
