//nolint:mnd // The design system's values live here and nowhere else.
package main

import "github.com/egoist/mygo/ui"

// The desktop's visual world is one neutral scale: near-white and near-black
// do the work, selection is grey, and periwinkle appears only where something
// is happening (a podcast syncing, the progress line, an episode on its way,
// the keyboard focus). The desktop DESIGN.md records it. Every value lives
// here: view code styles with the palette, the type roles and the metrics
// below, and never writes a color, a size, a radius or a shadow of its own.
//
// The roles go on a copy of the window's theme, so MyGo's widgets take them
// and the theme keeps the platform's text size (13 on macOS, 14 on Windows)
// and the user's text scale.

// The light scale: white to near-black, untinted.
var (
	white      = ui.Hex("#ffffff")
	neutral50  = ui.Hex("#fafafa") // the sidebar
	neutral100 = ui.Hex("#f4f4f4") // hover in the sidebar
	neutral150 = ui.Hex("#efefef") // wells: search, tracks, badges, missing artwork
	neutral200 = ui.Hex("#ebebeb") // selection in the sidebar, the sidebar's edge
	neutral250 = ui.Hex("#e5e5e5") // control and popover hairlines
	neutral500 = ui.Hex("#737373") // tertiary text, 4.7:1 on white
	neutral600 = ui.Hex("#525252") // secondary text
	neutral700 = ui.Hex("#333333") // the primary action's hover
	neutral900 = ui.Hex("#171717") // text and the primary action
)

// The dark scale: the same steps, turned over onto near-black.
var (
	ink900 = ui.Hex("#111111") // the content pane
	ink850 = ui.Hex("#181818") // the sidebar
	ink800 = ui.Hex("#1c1c1c") // popovers
	ink750 = ui.Hex("#202020") // hover
	ink700 = ui.Hex("#242424") // wells
	ink650 = ui.Hex("#2a2a2a") // selection, the sidebar's edge
	ink600 = ui.Hex("#2f2f2f") // control and popover hairlines
	ink300 = ui.Hex("#8a8a8a") // tertiary text, 5:1 on the sidebar
	ink200 = ui.Hex("#a3a3a3") // secondary text
	ink100 = ui.Hex("#d4d4d4") // the primary action's hover
	ink50  = ui.Hex("#ededed") // text and the primary action
)

// The brand's one accent and the states.
var (
	periwinkle      = ui.Hex("#5165ee")
	periwinkleLight = ui.Hex("#8f9cff") // the accent on ink
	danger          = ui.Hex("#d4483f")
	dangerOnInk     = ui.Hex("#ff8a80")
	ok              = ui.Hex("#377d40")
	okOnInk         = ui.Hex("#7fd08a")
)

const (
	// dangerTextMix darkens danger toward the text color until it reads at
	// 4.5:1 as text on white and on its own tint.
	dangerTextMix = 0.2
	// dangerTint fills a notice about a failure.
	dangerTint = 0.07
	// selectionTint highlights selected text in the accent.
	selectionTint     = 0.2
	selectionTintDark = 0.32
)

// palette holds one appearance's roles. Roles MyGo's theme lacks live only
// here; the dark appearance swaps the whole set.
type palette struct {
	// window fills the content pane; rail the sidebar, set apart from it by
	// railEdge; sheet popovers, menus and the quit notice.
	window, rail, railEdge, sheet ui.Color
	// fg, fgSoft and fgFaint are primary, secondary and tertiary text; all
	// three read at 4.5:1 or more where they are used.
	fg, fgSoft, fgFaint ui.Color
	// line rules episode rows; edge outlines ghost controls and popovers.
	line, edge ui.Color
	// well fills the search field, progress tracks, badges and missing
	// artwork; hover and selected mark rows and menu items, grey and never
	// the accent.
	well, hover, selected ui.Color
	// primary is the one solid action of a screen (Import, Choose a plan,
	// Sign in), primaryText its label.
	primary, primaryHover, primaryText ui.Color
	// activity is periwinkle: the syncing dot, the progress line, an episode
	// on its way and the focus ring. Nothing else takes it.
	activity ui.Color
	// danger marks what failed, dangerText says it, dangerWell tints a
	// notice; success is what went well.
	danger, dangerText, dangerWell, success ui.Color
	// selection highlights selected text.
	selection ui.Color
	// shadow tints the one elevation the desktop has: what floats over the
	// window.
	shadow ui.Color
	// iconRing outlines the app icon's black tile where the ground is dark
	// enough to swallow it; none in the light appearance.
	iconRing ui.Color
}

var lightPalette = palette{
	window:       white,
	rail:         neutral50,
	railEdge:     neutral200,
	sheet:        white,
	fg:           neutral900,
	fgSoft:       neutral600,
	fgFaint:      neutral500,
	line:         neutral150,
	edge:         neutral250,
	well:         neutral150,
	hover:        neutral100,
	selected:     neutral200,
	primary:      neutral900,
	primaryHover: neutral700,
	primaryText:  white,
	activity:     periwinkle,
	danger:       danger,
	dangerText:   danger.Mix(neutral900, dangerTextMix),
	dangerWell:   danger.Alpha(dangerTint),
	success:      ok,
	selection:    periwinkle.Alpha(selectionTint),
	shadow:       ui.RGBA(0, 0, 0, 0.16),
}

var darkPalette = palette{
	window:       ink900,
	rail:         ink850,
	railEdge:     ink650,
	sheet:        ink800,
	fg:           ink50,
	fgSoft:       ink200,
	fgFaint:      ink300,
	line:         ink750,
	edge:         ink600,
	well:         ink700,
	hover:        ink750,
	selected:     ink650,
	primary:      ink50,
	primaryHover: ink100,
	primaryText:  ink900,
	activity:     periwinkleLight,
	danger:       dangerOnInk,
	dangerText:   dangerOnInk,
	dangerWell:   dangerOnInk.Alpha(dangerTint),
	success:      okOnInk,
	selection:    periwinkleLight.Alpha(selectionTintDark),
	shadow:       ui.RGBA(0, 0, 0, 0.5),
	iconRing:     ink600,
}

// colors returns the palette of the appearance being built.
func colors(c *ui.Context) *palette {
	if c.Theme().Dark {
		return &darkPalette
	}
	return &lightPalette
}

// design is what view code styles with: the palette of the appearance being
// built and the spacing scale (xs 4 … xxl 32) in the theme's units.
type design struct {
	*palette

	xs, sm, md, lg, xl, xxl float32
}

func tokens(c *ui.Context) design {
	t := c.Theme()
	return design{
		palette: colors(c),
		xs:      t.Space(1),
		sm:      t.Space(2),
		md:      t.Space(3),
		lg:      t.Space(4),
		xl:      t.Space(6),
		xxl:     t.Space(8),
	}
}

// Corners, small and stepped by size.
const (
	radiusControl     = 6 // every control, row and menu item
	radiusBadge       = 4
	radiusBadgeDetail = 3
	radiusCoverSmall  = 6
	radiusCoverLarge  = 10
	radiusPopover     = 10
	radiusNotice      = 8
	radiusSheet       = 12 // the quit notice
	radiusLine        = 1  // the progress line
)

// typeRole is a type role: its size in DIPs at the macOS base of 13, scaled
// with the theme's text size, its weight and its tracking in em.
type typeRole struct {
	size     float32
	weight   int
	tracking float32
}

// baseFontSize is the size type roles are written at.
const baseFontSize = 13

// Two weights do the work, 400 and 600; controls take 500.
var (
	typePodcastTitle = typeRole{26, 600, -0.025} // the selected podcast
	typeScreenTitle  = typeRole{22, 600, -0.02}  // Import, Settings, sign-in and empty screens
	typeHeading      = typeRole{13, 600, 0}      // Episodes, the sync sentence, settings groups
	typeRowTitle     = typeRole{13, 600, 0}      // podcast titles in the sidebar
	typeBody         = typeRole{13, 400, 0}      // episode titles, facts, descriptions
	typeControl      = typeRole{13, 500, 0}      // buttons and the team switcher
	typeSmall        = typeRole{12, 400, 0}      // status lines and details
	typeColumn       = typeRole{12, 500, 0}      // column headers, group labels and fact labels
	typeFigure       = typeRole{16, 600, -0.01}  // a fact's value: episodes, format, dates
	typeBadge        = typeRole{11, 600, 0}      // plan badges
	typeBadgeDetail  = typeRole{10, 700, 0.02}   // the badge's "4K"
)

// set gives text its role's size, weight and tracking.
func (r typeRole) set(c *ui.Context, text ui.Element) ui.Element {
	size := c.Theme().Rem(r.size / baseFontSize)
	text.FontSize(size).FontWeight(r.weight)
	if r.tracking != 0 {
		text.LetterSpacing(size * r.tracking)
	}
	return text
}

// Component metrics.
const (
	controlHeight    = 28  // every control: buttons, fields, the team switcher
	controlInset     = 12  // a button's sides
	fieldInset       = 10  // a field's sides
	iconButton       = 28  // a square, icon-only button
	railInset        = 12  // inside the sidebar
	railTop          = 16  // above the sidebar's first control, below the window controls
	contentInset     = 32  // around the content pane
	contentTop       = 16  // above the content, below the window controls
	bandFade         = 0.4 // how far down that strip a page is hidden before it fades in
	gradientDown     = 180 // a gradient's angle from top to bottom
	sectionGap       = 28  // between the header, the sync sentence and Episodes
	podcastRowPad    = 8
	episodeRowPad    = 10
	coverSmall       = 30
	coverLarge       = 104
	coverGlow        = 68 // how far the artwork's radial ground reaches beyond it
	coverGlowLift    = 38
	activityDot      = 6
	progressHeight   = 2
	stageGap         = 2   // between a recording's stages in its progress
	stageLift        = 5   // between a recording's state and its progress
	releasedColumn   = 136 // a date, or the state of a recording on its way
	durationColumn   = 72
	columnGap        = 16
	badgeHeight      = 18
	badgeInset       = 6
	badgeDetailInset = 3
	badgeDetailFill  = 0.2 // Video 4K's resolution chip, of its text
	markGap          = 6   // between an activity dot and its label
	stackGap         = 2   // between a title and the line under it
	rowGap           = 1   // between rows of a list or a menu
	menuWidth        = 280
	menuItemHeight   = 28
	menuListHeight   = 196 // seven items before the team list scrolls
	hudWidth         = 280
	readableWidth    = 520
	formWidth        = 560
	iconSmall        = 14
	iconMedium       = 16
	iconMark         = 14 // a destination mark leading a handoff action
	signInIcon       = 56
	minimumSidebar   = 240
	maximumSidebar   = 420
	minimumWorkspace = 400
	cookieEditor     = 160
	titleLines       = 2   // the podcast title wraps to two lines
	placeholderIcon  = 0.4 // missing artwork's headphones, of the cover's size
	focusRingOffset  = 2
	appIconCorner    = 0.22 // the app icon tile's corner, of its size
)

// applyTheme puts the roles and metrics on a copy of the window's theme. The
// theme's accent is the primary action's near-black, so MyGo's primary
// buttons, check boxes and radio buttons stay in the neutral scale; the
// periwinkle activity color rings the focus.
func applyTheme(c *ui.Context) {
	p := colors(c)
	theme := *c.Theme()
	theme.Radius = radiusControl
	theme.Background, theme.Surface = p.window, p.window
	theme.SurfaceHover, theme.SurfacePressed = p.hover, p.selected
	theme.Text, theme.TextMuted, theme.Border = p.fg, p.fgFaint, p.edge
	theme.Accent, theme.AccentHover, theme.AccentPressed = p.primary, p.primaryHover, p.primaryHover
	theme.AccentText, theme.InactiveAccent = p.primaryText, p.primary
	theme.Danger, theme.Success = p.danger, p.success
	theme.Focus, theme.FocusRingOffset = p.activity, focusRingOffset
	theme.Selection = p.selection
	c.SetTheme(&theme)
}

// floating gives what floats over the window, a popover, a menu or the quit
// notice, the desktop's one shadow and a hairline.
func floating(c *ui.Context, e ui.Element) ui.Element {
	d := tokens(c)
	return e.Background(d.sheet).Border(1, d.edge).Shadow(0, 12, 32, -8, d.shadow)
}

// Every control shares one shape: controlHeight tall, radiusControl round,
// its content inset by controlInset. View code never sizes or rounds a
// control itself.

// primaryButton is the solid near-black action; a screen has one.
func primaryButton(c *ui.Context, label string) ui.Element {
	return primaryAction(c, label, false)
}

func primaryAction(c *ui.Context, label string, disabled bool) ui.Element {
	return typeControl.set(c, control(c, ui.PrimaryButton(c, label))).Disabled(disabled)
}

// button is a ghost: the window's face, a hairline, the text color.
func button(c *ui.Context, label string) ui.Element {
	return typeControl.set(c, control(c, ui.Button(c, label)))
}

// quietButton is a borderless action, as in the sidebar's footer.
func quietButton(c *ui.Context, label string) ui.Element {
	d := tokens(c)
	e := button(c, label).Border(0, ui.Transparent).Background(ui.Transparent).TextColor(d.fgSoft)
	if e.Hovered() {
		e.Background(d.hover)
	}
	return e
}

// iconOnly is a quiet square button showing one icon, named by its label
// and tooltip.
func iconOnly(c *ui.Context, label string, icon *ui.SVG) ui.Element {
	return quietButton(c, "").
		Label(label).
		Tooltip(label).
		Size(iconButton, iconButton).
		Padding(0).
		Center().
		Children(func() { ui.Icon(c, icon).Size(iconMedium, iconMedium) })
}

// handoffButton is a ghost action that leaves the app, led by the mark of
// where it goes: YouTube in its platform colors, Listenbox as its app icon.
func handoffButton(c *ui.Context, label string, mark func()) ui.Element {
	d := tokens(c)
	e := button(c, "").Label(label).Gap(d.sm)
	e.Children(func() {
		mark()
		ui.Text(c, label).SingleLine()
	})
	return e
}

// appIcon is the Listenbox app icon, unchanged; on a dark ground a hairline
// keeps its black tile from melting into the window.
func appIcon(c *ui.Context, size float32) ui.Element {
	d := tokens(c)
	icon := ui.Image(c, listenboxIcon).Size(size, size).Shrink(0)
	if d.iconRing != (ui.Color{}) {
		icon.Radius(size*appIconCorner).Border(1, d.iconRing)
	}
	return icon
}

// youtubeIcon is YouTube's mark in its platform colors.
func youtubeIcon(c *ui.Context) {
	ui.Image(c, youtubeMark).Size(iconMark, iconMark).Shrink(0)
}

// textField is a well: filled, borderless until focused.
func textField(c *ui.Context, value *string) ui.Element {
	d := tokens(c)
	return control(c, ui.TextInput(c, value)).Background(d.well).Border(0, ui.Transparent).Padding(0, fieldInset)
}

// control gives an element the shared control shape.
func control(_ *ui.Context, e ui.Element) ui.Element {
	return e.Height(controlHeight).Radius(radiusControl).Padding(0, controlInset)
}

// activityMark is the periwinkle dot of something happening.
func activityMark(c *ui.Context) {
	ui.Box(c).Size(activityDot, activityDot).Shrink(0).Radius(activityDot).Background(tokens(c).activity)
}

// progressLine is the thin line of a sync, periwinkle while it runs and grey
// at rest; a negative ratio slides while the total is not known yet.
func progressLine(c *ui.Context, ratio float64, moving bool, label string) ui.Element {
	d := tokens(c)
	color := d.fgFaint
	if moving {
		color = d.activity
	}
	return ui.Progress(c, ratio).
		FillWidth().
		Height(progressHeight).
		Radius(radiusLine).
		TextColor(color).
		Background(d.well).
		Label(label)
}

// coverGround is the soft radial ground large artwork sits on.
func coverGround(c *ui.Context) ui.Element {
	d := tokens(c)
	return ui.Box(c).
		Absolute().
		Top(-coverGlowLift).
		Left(-coverGlow).
		Size(coverLarge+2*coverGlow, coverLarge+2*coverGlowLift).
		ZIndex(-1). // under the artwork, over the pane
		PassThrough().
		RadialGradient(ui.RadialGradient{
			Radius: coverLarge,
			Stops:  []ui.GradientStop{{Color: d.well, At: 0}, {Color: d.well.Alpha(0), At: 1}},
		})
}
