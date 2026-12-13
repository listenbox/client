package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"github.com/spf13/cobra"
)

const (
	analyticsMaxDays      = 366
	analyticsSummaryLimit = 10
	analyticsRegionsLimit = 3
	analyticsPercentScale = 100
)

func (app *application) analyticsCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "analytics",
		Short: "Read IAB v2.3-aligned show analytics",
		Args:  cobra.NoArgs,
		RunE:  app.showAnalytics,
	}
	command.Flags().String(showFlag, "", "Podcast slug")
	command.Flags().String("from", "", "Inclusive UTC start date (YYYY-MM-DD)")
	command.Flags().String("to", "", "Exclusive UTC end date (YYYY-MM-DD)")
	command.Flags().Int("days", 0, "Last N UTC days through today (1-366)")
	command.Flags().Bool("json", false, "Output the full analytics payload as JSON")
	_ = command.MarkFlagRequired(showFlag)
	return command
}

func (app *application) showAnalytics(c *cobra.Command, _ []string) error {
	show, err := showSelector(c)
	if err != nil {
		return err
	}
	query, err := analyticsRangeQuery(c, time.Now().UTC())
	if err != nil {
		return err
	}
	path := "/s/shows/" + url.PathEscape(show) + "/analytics"
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var report p.ShowAnalytics
	if err := app.api.JSON(c.Context(), "GET", path, nil, &report); err != nil {
		return err
	}
	asJSON, _ := c.Flags().GetBool("json")
	if asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	printShowAnalytics(report)
	return nil
}

func analyticsRangeQuery(c *cobra.Command, now time.Time) (url.Values, error) {
	from := strings.TrimSpace(flagString(c, "from"))
	to := strings.TrimSpace(flagString(c, "to"))
	days, _ := c.Flags().GetInt("days")
	if days != 0 && (from != "" || to != "") {
		return nil, errors.New("--days cannot be combined with --from or --to")
	}
	query := url.Values{}
	if days != 0 {
		if days < 1 || days > analyticsMaxDays {
			return nil, fmt.Errorf("--days must be between 1 and %d", analyticsMaxDays)
		}
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		tomorrow := today.AddDate(0, 0, 1)
		start := tomorrow.AddDate(0, 0, -days)
		query.Set("from", start.Format(time.DateOnly))
		query.Set("to", tomorrow.Format(time.DateOnly))
		return query, nil
	}
	if (from == "") != (to == "") {
		return nil, errors.New("supply both --from and --to, or omit both")
	}
	if from != "" {
		if _, err := time.Parse(time.DateOnly, from); err != nil {
			return nil, fmt.Errorf("invalid --from date %q; use YYYY-MM-DD", from)
		}
		if _, err := time.Parse(time.DateOnly, to); err != nil {
			return nil, fmt.Errorf("invalid --to date %q; use YYYY-MM-DD", to)
		}
		query.Set("from", from)
		query.Set("to", to)
	}
	return query, nil
}

func printShowAnalytics(report p.ShowAnalytics) {
	partialNote := ""
	if report.CurrentPartialDay {
		partialNote = " (today UTC is partial)"
	}
	fmt.Printf(
		"%s (%s)\nRange: %s inclusive to %s exclusive UTC%s\n",
		report.Show.Title, report.Show.Slug, report.From, report.To, partialNote,
	)
	for _, feed := range report.Feeds {
		printFeedAnalytics(feed)
	}
	fmt.Printf(
		"\nMethodology: %s (IAB v2.3-aligned; Listenbox is not IAB certified.)\n",
		report.MethodologyVersion,
	)
}

func printFeedAnalytics(feed p.ShowAnalyticsFeed) {
	label := "Audio feed"
	if feed.Kind == p.ShowFeedKindVideo {
		label = "Video feed"
	}
	fmt.Printf("\n%s\n", label)
	fmt.Printf(
		"  Downloads:         %d%s\n  Podcast consumers: %d%s\n",
		feed.Downloads, formatDelta(feed.Downloads, feed.PreviousDownloads),
		feed.PodcastConsumers, formatDelta(feed.PodcastConsumers, feed.PreviousPodcastConsumers),
	)
	printAnalyticsEpisodes(feed.Episodes)
	printAnalyticsCountries(feed.Countries, feed.UnattributedCountryDownloads)
	printAnalyticsApps(feed.Apps, feed.UnattributedAppDownloads)
	printAnalyticsDevices(feed.Devices, feed.UnattributedDeviceDownloads)
}

func printAnalyticsEpisodes(episodes []p.ShowAnalyticsEpisode) {
	if len(episodes) == 0 {
		return
	}
	fmt.Println("  Top episodes:")
	limit := min(len(episodes), analyticsSummaryLimit)
	for index, episode := range episodes[:limit] {
		fmt.Printf(
			"    %2d. %6d downloads (%d consumers)  %s [%s]\n",
			index+1, episode.Downloads, episode.PodcastConsumers, episode.Title, episode.EpisodeId,
		)
	}
	if len(episodes) > limit {
		fmt.Printf("    ... and %d more (use --json for full list)\n", len(episodes)-limit)
	}
}

func printAnalyticsCountries(countries []p.ShowAnalyticsCountry, unattributed int64) {
	if len(countries) == 0 && unattributed == 0 {
		return
	}
	fmt.Println("  Countries:")
	limit := min(len(countries), analyticsSummaryLimit)
	for _, country := range countries[:limit] {
		suffix := formatTopRegions(country.Regions)
		fmt.Printf(
			"    %s: %d downloads (%d consumers)%s\n",
			country.CountryCode, country.Downloads, country.PodcastConsumers, suffix,
		)
	}
	if len(countries) > limit {
		fmt.Printf("    ... and %d more countries (use --json for all)\n", len(countries)-limit)
	}
	if unattributed > 0 {
		fmt.Printf("    Unattributed (no country metadata): %d downloads\n", unattributed)
	}
}

func formatTopRegions(regions []p.ShowAnalyticsRegion) string {
	if len(regions) == 0 {
		return ""
	}
	limit := min(len(regions), analyticsRegionsLimit)
	parts := make([]string, 0, limit)
	for _, region := range regions[:limit] {
		parts = append(parts, fmt.Sprintf("%s (%d)", region.Region, region.Downloads))
	}
	return " — " + strings.Join(parts, ", ")
}

func printAnalyticsApps(apps []p.ShowAnalyticsApp, unattributed int64) {
	if len(apps) == 0 && unattributed == 0 {
		return
	}
	fmt.Println("  Listening apps:")
	limit := min(len(apps), analyticsSummaryLimit)
	for _, app := range apps[:limit] {
		fmt.Printf("    %s: %d downloads (%d consumers)\n", app.App, app.Downloads, app.PodcastConsumers)
	}
	if len(apps) > limit {
		fmt.Printf("    ... and %d more apps (use --json for all)\n", len(apps)-limit)
	}
	if unattributed > 0 {
		fmt.Printf("    Unattributed (no app metadata): %d downloads\n", unattributed)
	}
}

func printAnalyticsDevices(devices []p.ShowAnalyticsDevice, unattributed int64) {
	if len(devices) == 0 && unattributed == 0 {
		return
	}
	fmt.Println("  Devices:")
	for _, device := range devices {
		fmt.Printf(
			"    %s: %d downloads (%d consumers)\n",
			deviceCategoryLabel(device.Device), device.Downloads, device.PodcastConsumers,
		)
	}
	if unattributed > 0 {
		fmt.Printf("    Unattributed (no device metadata): %d downloads\n", unattributed)
	}
}

func deviceCategoryLabel(category p.ShowAnalyticsDeviceCategory) string {
	switch category {
	case p.ShowAnalyticsDeviceCategoryMobile:
		return "Mobile"
	case p.ShowAnalyticsDeviceCategoryComputer:
		return "Computer"
	case p.ShowAnalyticsDeviceCategorySmartSpeaker:
		return "Smart speaker"
	case p.ShowAnalyticsDeviceCategorySmartTv:
		return "Smart TV"
	case p.ShowAnalyticsDeviceCategoryWatch:
		return "Watch"
	case p.ShowAnalyticsDeviceCategoryAuto:
		return "Auto"
	default:
		return string(category)
	}
}

func formatDelta(current, previous int64) string {
	if previous == 0 {
		return ""
	}
	diff := current - previous
	pct := (diff * analyticsPercentScale) / previous
	if diff > 0 {
		return fmt.Sprintf(" (+%d%% vs prior %d)", pct, previous)
	}
	return fmt.Sprintf(" (%d%% vs prior %d)", pct, previous)
}
