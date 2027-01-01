---
name: Listenbox Desktop
description: One neutral scale does the work; periwinkle appears only where something is happening.
colors:
  periwinkle: "#5165ee"
  periwinkle-on-ink: "#8f9cff"
  white: "#ffffff"
  neutral-50: "#fafafa"
  neutral-100: "#f4f4f4"
  neutral-150: "#efefef"
  neutral-200: "#ebebeb"
  neutral-250: "#e5e5e5"
  neutral-500: "#737373"
  neutral-600: "#525252"
  neutral-700: "#333333"
  neutral-900: "#171717"
  ink-900: "#111111"
  ink-850: "#181818"
  ink-800: "#1c1c1c"
  ink-750: "#202020"
  ink-700: "#242424"
  ink-650: "#2a2a2a"
  ink-600: "#2f2f2f"
  ink-300: "#8a8a8a"
  ink-200: "#a3a3a3"
  ink-100: "#d4d4d4"
  ink-50: "#ededed"
  danger: "#d4483f"
  danger-text: "#ae3e37"
  danger-on-ink: "#ff8a80"
  ok: "#377d40"
  ok-on-ink: "#7fd08a"
typography:
  podcast-title:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "26px"
    fontWeight: 600
    letterSpacing: "-0.025em"
  screen-title:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "22px"
    fontWeight: 600
    letterSpacing: "-0.02em"
  figure:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "16px"
    fontWeight: 600
    letterSpacing: "-0.01em"
    fontFeature: "tnum"
  heading:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "13px"
    fontWeight: 600
  row-title:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "13px"
    fontWeight: 600
  body:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "13px"
    fontWeight: 400
  control:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "13px"
    fontWeight: 500
  small:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "12px"
    fontWeight: 400
  column:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "12px"
    fontWeight: 500
  badge:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "11px"
    fontWeight: 600
  badge-detail:
    fontFamily: "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif"
    fontSize: "10px"
    fontWeight: 700
    letterSpacing: "0.02em"
rounded:
  line: "1px"
  badge-detail: "3px"
  badge: "4px"
  control: "6px"
  cover-small: "6px"
  notice: "8px"
  popover: "10px"
  cover-large: "10px"
  sheet: "12px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "24px"
  xxl: "32px"
  rail-inset: "12px"
  field-inset: "10px"
  section-gap: "28px"
  content-inset: "32px"
components:
  button-primary:
    backgroundColor: "{colors.neutral-900}"
    textColor: "{colors.white}"
    typography: "{typography.control}"
    rounded: "{rounded.control}"
    height: "28px"
    padding: "0 12px"
  button-primary-hover:
    backgroundColor: "{colors.neutral-700}"
  button-primary-dark:
    backgroundColor: "{colors.ink-50}"
    textColor: "{colors.ink-900}"
  button-primary-dark-hover:
    backgroundColor: "{colors.ink-100}"
  button-ghost:
    backgroundColor: "{colors.white}"
    textColor: "{colors.neutral-900}"
    typography: "{typography.control}"
    rounded: "{rounded.control}"
    height: "28px"
    padding: "0 12px"
  button-ghost-hover:
    backgroundColor: "{colors.neutral-100}"
  button-quiet:
    textColor: "{colors.neutral-600}"
    typography: "{typography.control}"
    rounded: "{rounded.control}"
    height: "28px"
    padding: "0 12px"
  field:
    backgroundColor: "{colors.neutral-150}"
    textColor: "{colors.neutral-900}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    height: "28px"
    padding: "0 10px"
  podcast-row:
    typography: "{typography.row-title}"
    rounded: "{rounded.control}"
    padding: "8px"
  podcast-row-hover:
    backgroundColor: "{colors.neutral-100}"
  podcast-row-selected:
    backgroundColor: "{colors.neutral-200}"
  menu-item:
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    height: "28px"
    padding: "0 8px"
  menu-item-highlighted:
    backgroundColor: "{colors.neutral-100}"
  plan-badge:
    backgroundColor: "{colors.neutral-150}"
    textColor: "{colors.neutral-600}"
    typography: "{typography.badge}"
    rounded: "{rounded.badge}"
    height: "18px"
    padding: "0 6px"
  plan-badge-free:
    textColor: "{colors.neutral-500}"
    typography: "{typography.badge}"
    rounded: "{rounded.badge}"
    height: "18px"
    padding: "0 6px"
  episode-row:
    typography: "{typography.body}"
    padding: "10px 0"
  progress-line:
    backgroundColor: "{colors.neutral-150}"
    rounded: "{rounded.line}"
    height: "2px"
---

# Design System: Listenbox Desktop

## Overview

**Creative North Star: "The Monochrome Instrument"**

The desktop app is a quiet native instrument for watching YouTube imports land
on Listenbox. One untinted neutral scale, near-white to near-black, carries
every surface, every line of text and the one solid action. Selection is grey.
Periwinkle is not a brand coat; it is a signal, and it appears only where
something is happening: a podcast syncing, the progress line, an episode on its
way, the keyboard focus. A still screen is almost entirely black, white and
grey, so the moment periwinkle shows up, it means work is in flight.

This world replaces the earlier projection of the web Dashboard into a window
(inset white cards, 44-DIP controls, periwinkle actions and purple selection).
The desktop now owns its own world. It keeps only the brand's pinned
constraints from the monorepo's [root DESIGN.md](../../../../DESIGN.md): the
operating system's UI font and nothing else, the unchanged Listenbox app icon
(white mark on its black tile), and periwinkle as the single accent. Everything
else here (scale, shape, density, depth) belongs to the desktop, and this file
is normative for it.

Density is desktop density: 13-DIP system type, 28-DIP controls, 6-DIP
corners, hairlines instead of cards. The content sits flat on the pane; the
hierarchy comes from type weight, rules and position, not containers.

**Key Characteristics:**
- One neutral scale in two appearances; dark mode is the same steps turned over onto ink.
- Periwinkle only for activity: the dot, the progress line, the focus ring, selected-text tint.
- One solid near-black primary per screen; everything else is a hairline ghost or a quiet text button.
- Grey selection, never the accent.
- Flat content on hairlines; one shadow, only for what floats over the window.
- Hidden title bar: the sidebar and the content run up under the window controls.

## Colors

An untinted grey ramp with a single periwinkle signal and two state hues.

### Primary
- **Signal Periwinkle** (periwinkle): the activity color in the light appearance. The syncing dot in a podcast row, the 2-DIP fill of a sync's and an episode's progress while it moves, the focus ring, and selected text at 20% alpha. Nothing else takes it.
- **Signal Periwinkle on Ink** (periwinkle-on-ink): the same role in the dark appearance, lightened so it reads on ink; selected text takes it at 32% alpha.

### Neutral (light appearance)
- **White** (white): the content pane, popovers, ghost buttons, the primary action's label.
- **Sidebar Mist** (neutral-50): the sidebar.
- **Hover Grey** (neutral-100): pointer hover on rows, menu items and ghost or quiet buttons.
- **Well Grey** (neutral-150): wells (the search and text fields, the progress track, paid plan badges, missing artwork, the artwork's radial ground) and the hairlines between episode rows.
- **Selection Grey** (neutral-200): the selected podcast row and pressed controls; also the sidebar's one edge and the footer rule.
- **Control Edge** (neutral-250): ghost control and popover hairlines, the facts strip's rules and the column-header rule.
- **Faint Graphite** (neutral-500): tertiary text (column headers, group labels, fact labels, details, placeholders); 4.7:1 on white.
- **Soft Graphite** (neutral-600): secondary text (podcast status lines, episode states, quiet buttons, badge text).
- **Pressed Graphite** (neutral-700): the primary action's hover.
- **Near-Black** (neutral-900): text and the primary action.

### Neutral (dark appearance)
- **Ink** (ink-900): the content pane, and the primary action's label.
- **Ink Sidebar** (ink-850): the sidebar.
- **Ink Sheet** (ink-800): popovers, menus and the quit notice.
- **Ink Hover** (ink-750): hover, and the hairlines between episode rows.
- **Ink Well** (ink-700): wells.
- **Ink Selection** (ink-650): the selected row and the sidebar's edge.
- **Ink Edge** (ink-600): control and popover hairlines; also the ring that keeps the app icon's black tile from melting into ink.
- **Ink Faint / Soft / Text** (ink-300, ink-200, ink-50): tertiary, secondary and primary text; ink-50 is also the primary action, ink-100 its hover.

### States
- **Danger** (danger, danger-on-ink): edges and marks of what failed. As light-appearance text it darkens 20% toward near-black (danger-text) so it reads at 4.5:1 on white and on its own tint; a failure notice is filled with danger at 7% alpha.
- **OK** (ok, ok-on-ink): what went well.

### Named Rules
**The Signal Rule.** Periwinkle means something is happening. It marks the activity dot, the progress fill, the focus ring and selected text, and nothing else: never an action, a selection, a badge, a heading or a link.

**The Grey Selection Rule.** The selected podcast is Selection Grey (ink-650 on dark) with unchanged text. Selection is never purple.

**The Same Scale Rule.** The dark appearance swaps every role to its ink step; it is never a translucent overlay on the light palette.

## Typography

**Font:** the operating system's UI font (San Francisco on macOS, Segoe UI on Windows), with no other family.

**Character:** two weights do the work, 400 and 600, with 500 for controls, column headers and labels. Every role is written at the macOS base of 13 and scales with the platform text size (14 on Windows) and the user's text scale.

### Hierarchy
- **Podcast title** (600, 26, -0.025em): the selected podcast's name; wraps to two lines.
- **Screen title** (600, 22, -0.02em): Import, Settings, sign-in and empty screens.
- **Figure** (600, 16, -0.01em, tabular): a fact's value in the facts strip.
- **Heading** (600, 13): Episodes, the sync sentence, settings groups.
- **Row title** (600, 13): podcast titles in the sidebar and the team switcher.
- **Body** (400, 13): episode titles, descriptions, menu items.
- **Control** (500, 13): buttons and the team switcher.
- **Small** (400, 12): status lines, details, episode states.
- **Column** (500, 12): column headers, episode group labels, fact labels, menu headings.
- **Badge** (600, 11) and **badge detail** (700, 10, +0.02em): plan badges and Video 4K's "4K".

### Named Rules
**The Tabular Rule.** Counts, dates, times, durations, byte totals and version numbers set tabular figures, so columns and changing counters do not jitter.

**The Start Edge Rule.** User content (podcast and episode titles, team names, YouTube reasons) arrives in any script. It keeps the interface's start edge, and each paragraph reads in the direction of its first strong character, so a list mixing Hebrew and Latin titles keeps one edge.

## Layout

The window opens at 1080 × 760 DIPs (minimum 840 × 600) with a hidden title bar. Two panes run to the window's top: a resizable sidebar (264 DIPs, 240 to 420, always leaving the content at least 400) and the content pane, split by the sidebar's one hairline. The traffic lights sit over the sidebar; each pane keeps a draggable band above its content that clears the window controls by 16 DIPs and moves the window as a title bar would.

**Sidebar**, inset 12: the ghost team switcher, a full-width near-black Import from YouTube action (label at the start, plus at the end), a filled search, then the podcast list (rows padded 8, a 30-DIP cover, title over status, 1 DIP between rows), and a footer of Reload (icon-only) and Settings (quiet) above a hairline.

**Content**, inset 32: a 104-DIP cover on its radial ground beside the podcast title and two content-width handoff actions; then a 24-DIP gap to the facts strip; then 28 DIPs to the sync sentence; then 28 to Episodes. All of it scrolls together, header and episodes, as every page does: nothing is pinned, the scroll bar sits at the pane's edge outside the inset, and the page fades out under the strip that moves the window. Readable text caps at 520 DIPs, forms at 560.

**Spacing scale:** 4, 8, 12, 16, 24, 32 (xs to xxl), from the theme's spacing unit.

## Elevation & Depth

Flat by default. The window, sidebar, facts strip, sync sentence and episode table carry no shadow; structure comes from hairlines and the sidebar's slightly darker ground. Large artwork sits on a soft radial ground of Well Grey fading to clear, reaching 68 DIPs to the sides and 38 above and below; that is a ground, not a shadow.

### Shadow Vocabulary
- **Float** (`0 12px 32px -8px`, black at 16% light, 50% dark, with a 1-DIP edge hairline on a sheet fill): popovers, menus and the quit notice. It is the only shadow.

### Named Rules
**The One Shadow Rule.** Only what floats over the window casts a shadow, and it is always the Float shadow. Controls, cards, rows and artwork never do.

## Shapes

Small corners stepped by size: 6 DIPs for every control, row and menu item and small covers; 4 for badges (3 for the 4K chip); 8 for inline notices; 10 for popovers and large covers; 12 for the quit notice; 1 for the progress line. The activity dot is a 6-DIP circle. The app icon's tile keeps its own corner (22% of its size). No control is a capsule.

## Components

### Buttons
- **Shape:** 28 DIPs tall, 6-DIP corners, 12-DIP sides; every control shares this shape and view code never sizes or rounds one itself. Icon-only buttons are 28-DIP squares with a 16-DIP icon, an accessible label and a tooltip.
- **Primary:** solid near-black with a white label (on ink: ink-50 with an ink label), hover one step lighter. A screen has one: Import from YouTube, Sign in, Choose a plan. A disabled primary dims; there is no glow or accent shadow.
- **Ghost:** the window's face, a Control Edge hairline, text color; hover fills grey. Pause, Retry imports, the team switcher.
- **Quiet:** borderless, Soft Graphite text, grey on hover. The sidebar footer.
- **Handoff:** a ghost action that leaves the app, led by its destination's 14-DIP mark: the Listenbox app icon unchanged (ringed by Ink Edge on dark), YouTube's red play mark. Manage podcast comes first.
- **Focus:** a periwinkle ring offset 2 DIPs. Controls never move on hover.

### Inputs / Fields
- **Style:** a well: Well Grey fill, no border, 6-DIP corners, 10-DIP sides, 28 tall.
- **Focus:** the periwinkle focus ring.

### Navigation (sidebar library)
- Podcast rows: 30-DIP cover, 13/600 title, 12/400 status line. Hover is Hover Grey, selected is Selection Grey.
- Status line: "N episodes" in Soft Graphite; "Syncing · 18%", then "Transcripts · 120 of 349" or "Chapters · 4 of 9" once the imports are in, led by the periwinkle dot; "Couldn't sync" and "N not imported" in danger text; "Paused", "Syncing in another app" and "Publishing to YouTube" in Faint Graphite.
- Option + Up/Down (Alt elsewhere) moves through the visible podcasts.

### Team switcher menu
A ghost trigger with the team name and plan badge. The panel floats (280 DIPs wide, 10-DIP corners, Float shadow): All teams first when there is more than one, each team with its badge and a check, 28-DIP items highlighted grey (Log out highlights in a danger tint), separators in the row-hairline grey, headings in the column role. The list scrolls after seven items.

### Plan badge
18 DIPs tall, 4-DIP corners, 11/600. Paid plans sit on a well in Soft Graphite; Free is a Control Edge hairline in Faint Graphite. Video 4K sets "4K" in a 10/700 chip filled with its text color at 20%. Badges stay neutral, never periwinkle.

### Facts strip (signature)
Four equal labelled cells (Episodes, Format, Latest, Checked) between top and bottom Control Edge rules, with vertical hairlines between cells. Each cell is a 12/500 Faint Graphite label over a 16/600 tabular figure, padded 12 by 16; the first cell is flush with the content's edge.

### Sync sentence (signature)
One 13/600 sentence of sync status with a 12/400 Faint Graphite detail under it and its action (Pause, Resume, Sync now) at the end, flat on the pane. While a sync runs, a 2-DIP periwinkle progress line on a well track spans the width beneath it; it slides when the total is not known yet. The detail says how many episodes are on Listenbox, how much of all the work is done and how long the rest takes ("4 of 57 imported · 18% · about 3 hours left"). The percentage and the line weigh every episode by its length and each of its stages (download, preparation, upload) by the time it usually takes, so both move from the first minute, long before an episode lands; under ten percent it keeps a tenth. The time left shows from the start, guessed from how long each stage usually takes, and follows the sync's own speed as it is measured. It is an estimate and may move every few seconds: never hold it back until it is certain. Under the line, a 12/400 Faint Graphite line names what moves right now, stage by stage ("6 downloading at 13 MB/s · 2 preparing · 1 uploading at 4.2 MB/s · 9 waiting"). A paused sync keeps its count, percentage and line, in Faint Graphite. Once the imports are in, the detail and the line follow the episodes asked for their transcripts, then their chapters ("Adding transcripts · 120 of 349"), so a long pass never rests on a full line. When idle, the sentence says what happens next, not when YouTube was last checked; the facts strip already says that. A podcast another Listenbox app on this computer is syncing says so quietly; that is not a failure.

### Episode table (signature)
A flat table under the Episodes heading: Title (growing), Released (136 DIPs), Duration (72, end-aligned, tabular), 16-DIP gaps, sentence-case 12/500 column headers above a Control Edge rule. Rows are 13/400 titles padded 10 vertically, ruled from the row above in the row-hairline grey. When more than one group exists, rows group under 12/500 Faint Graphite labels in this order: **In progress**, **Queued**, **Not imported**, **Imported**, each with its count ("Queued · 50"), so what moves is on screen however long the queue is. A recording on its way shows its state in the Released column in Soft Graphite with how far that stage is (Downloading · 42%, Preparing · 64%, Uploading · 35%, Waiting to prepare), over a 2-DIP line in three equal parts, 2 DIPs apart: downloaded, prepared, uploaded. The line is periwinkle while the recording moves and Faint Graphite while it waits or is paused; a recording not started has none. An imported episode joins Imported as soon as it lands, not when the sync ends. The Not imported filter and Retry imports appear only while failed or skipped items exist.

### Notices
An inline failure notice is a danger-tinted fill (7%) with 8-DIP corners and danger text, above the form or podcast it concerns: a podcast's sync failure shows on that podcast's page only. The quit notice is a centered, nonblocking floating sheet (12-DIP corners, 280 wide, Float shadow) that never dims the window.

## Do's and Don'ts

### Do:
- **Do** build every screen in MyGo's native `ui` package and open web flows (the Dashboard, YouTube) in the user's browser.
- **Do** take every color, size, radius, metric and shadow from `design.go`; view code styles only with its palette, type roles, metrics and component helpers.
- **Do** keep text and placeholders at 4.5:1 or more and the focus ring at 3:1 or more against what they sit on, in both appearances and in hover, pressed, selected and focus states.
- **Do** follow the system light/dark appearance with the full ink palette.
- **Do** keep user content on the interface's start edge for mixed scripts and right-to-left titles.
- **Do** show the periwinkle dot beside a syncing podcast's status, and nowhere else; an episode's stage line shows its own movement.
- **Do** keep one solid near-black primary per screen and make every other action a ghost or quiet button.

### Don't:
- **Don't** render any screen in a webview or imitate a browser page inside the window.
- **Don't** use periwinkle for actions, selection, badges, headings or fills; it is reserved for activity and focus.
- **Don't** select in purple; selection is grey.
- **Don't** wrap sections in cards; the sync sentence, facts and episodes sit flat on the pane on hairlines.
- **Don't** add a shadow to anything that does not float over the window, and don't use any shadow but Float.
- **Don't** use a typeface other than the system UI font, or change the Listenbox app icon.
- **Don't** make controls taller than 28 DIPs, round them past 6, or turn them into capsules.
