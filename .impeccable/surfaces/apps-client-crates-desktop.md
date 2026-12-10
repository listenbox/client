---
version: 1
slug: "apps-client-crates-desktop"
primary_target: "apps/client/crates/desktop"
related_targets: []
---

# Listenbox desktop

Mode: Operate. Podcasters with a paid audio or video plan keep their YouTube playlist and Listenbox show aligned. Teams and existing YouTube imports load live. Ordinary shows and destinations are hidden. Shared authorization opens the dashboard in the browser. Work is resumable and the engine owns every checkpoint.

## Direction contract

THESIS: one neutral scale does the work and periwinkle appears only where something is happening; the sync sentence sits directly above the episode rows it counts. It refuses the dashboard-in-a-window it replaces: inset white cards, 44-DIP controls, periwinkle slabs, glows and purple selection.

OWN-WORLD: a near-white sidebar (#fafafa) with one hairline edge beside a white content pane; text in near-black (#171717), #525252 and #737373; hairlines #ebebeb and #e5e5e5; grey selection (#ebebeb), never purple. Hairline ghost controls 28 DIPs tall with 6-DIP corners; one solid near-black primary (Import). System type at 13 DIPs in two weights, tabular figures. Periwinkle at most four times a screen: the syncing dot, the progress fill, the in-progress bar, the focus ring. Artwork sits on a soft radial ground. Dark appearance is the same scale inverted on ink.

STORY: scan the library for state (a periwinkle dot while syncing, red when episodes were not imported, grey when paused), select a podcast, read one sentence of sync status with the rows it counts beneath it, pause or resume, open the Dashboard or YouTube, retry what was not imported.

FIRST VIEWPORT: hidden title bar, the traffic lights over a 264-DIP sidebar: ghost team switcher, black Import action, filled search, 46-DIP podcast rows (30-DIP cover, title 13/600, status 12), footer with Reload and Settings. Content: 104-DIP cover on its radial ground, a 26/600 title, two ghost handoffs; a ruled facts strip of four equal labelled cells (Episodes, Format, Latest, Checked; a 12/500 label over a 16/600 tabular figure, hairlines between them); the sync sentence with a 2-DIP progress line and Pause; then Episodes with sentence-case column headers, an In progress group whose moving rows carry the periwinkle activity dot beside their state, then Not imported and Imported rows on hairlines.

FORM: dealt challenger digital-design-canon-monochrome-product-marketing, chosen by the user over the assigned fifth grounded direction (Cassette Inlay), Impeccable's pick (Braun Panel), Departures Board and the native canon. seed:3f471e5060fa6887.

FINISH: unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance

## Screen concepts

**Hierarchy.** Team, then import action, then podcast, then source and sync status, then episodes. Teams own the library scope; a podcast never becomes the parent of a team. Only `youtube.kind = import` podcasts belong here; ordinary shows and YouTube destinations stay in the web workspace.

**Team switcher.** The Dashboard's switcher: team name and plan badge on the trigger; teams with plan badges and a check, Create team, the signed-in account and Log out in the panel. The desktop library can span every team, so All teams leads the list when there is more than one team. Create team opens the Dashboard's form in the browser.

**Import.** A full-width solid near-black action beneath the switcher, label at the start and a plus at the end. The form names the team that will own the new podcast and locks while creation runs. A source is fixed at creation; there are no Save playlist, Disconnect or Keep syncing controls.

**Podcast.** Cover beside the title, then Manage podcast and Open in YouTube as content-width actions, Listenbox first, each led by its destination's mark: the Listenbox app icon (white mark on its black tile), YouTube's red play mark. Under them, a facts strip names the episode count, format, latest release and when YouTube was last checked; the idle sync sentence says what happens next (hourly sync while the app is open) instead of repeating that time. One sync sentence, with the last YouTube check, Sync now, Pause or Resume, and a thin progress line while a sync runs, sits flat on the pane, not in a card. Loading or failed episode lists never claim a zero count.

**Episodes.** A flat table: title, release date, duration, under sentence-case column headers. Every title with a YouTube video links to it; there is no separate handoff button. Recordings still being imported lead the list as an In progress group, each with its state, then come those not imported with their reasons, then the published rows in the API's order. The Not imported filter appears only while failed or skipped items exist, shows each reason, and its Retry imports action reuses the engine's saved work.

**Sync.** Imports sync on startup and hourly; Sync now asks for another pass. Pause shows Pausing… until work drains, then Resume. Progress totals render only during an active sync; idle state keeps failure and paused notices when recovery is needed. Import failure after creation keeps the podcast resumable; never suggest importing a second podcast to recover the first.

**Navigation.** Option + Up/Down (Alt elsewhere) moves through the visible podcasts, even from a focused field, stopping at the ends. Reload is in the View menu (⌘R / Ctrl+R) and the sidebar footer; Settings and Log out are in the app menu.

**Quitting.** The first ⌘Q shows a centered, nonblocking shortcut hint for two seconds; hold or press again to quit. Shutdown reports draining work in the same place, without dimming the window.

**Empty and error states.** Describe real next steps and never invent activity or podcast content. Errors name the problem and the recovery, above the form they concern.
