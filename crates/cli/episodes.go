package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	engine "github.com/listenbox/client/crates/sync-engine"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"github.com/spf13/cobra"
)

const (
	episodePageSize    = 100
	descriptionFlag    = "description"
	episodeFlag        = "episode"
	transcriptFlagName = "transcript"
	transcriptFileFlag = "transcript-file"
	fileFlag           = "file"
	publishedAtFlag    = "published-at"
	guidFlag           = "guid"
	maxTranscriptBytes = 2_000_000
	maxGUIDBytes       = 2048
)

func (app *application) episodeCommands() *cobra.Command {
	episodes := &cobra.Command{Use: "episodes", Short: "Manage episodes"}
	list := &cobra.Command{
		Use:  listCommand,
		Args: cobra.NoArgs,
		RunE: app.listEpisodes,
	}
	list.Flags().String(showFlag, "", "Podcast slug")
	list.Flags().Int("limit", episodePageSize, "Episode page size (1–500)")
	_ = list.MarkFlagRequired(showFlag)
	create := &cobra.Command{
		Use:  "create",
		Args: cobra.NoArgs,
		RunE: app.createEpisode,
	}
	for _, name := range []string{
		showFlag, titleFlag, descriptionFlag, transcriptFlagName, transcriptFileFlag, fileFlag,
	} {
		create.Flags().String(name, "", name)
	}
	create.Flags().String("publication", "draft", "draft or publish")
	addOriginFlags(create)
	for _, name := range []string{showFlag, titleFlag, fileFlag} {
		_ = create.MarkFlagRequired(name)
	}
	update := &cobra.Command{
		Use:  "update",
		Args: cobra.NoArgs,
		RunE: app.updateEpisode,
	}
	for _, name := range []string{
		episodeFlag, titleFlag, descriptionFlag, transcriptFlagName, transcriptFileFlag, fileFlag,
	} {
		update.Flags().String(name, "", name)
	}
	addOriginFlags(update)
	_ = update.MarkFlagRequired(episodeFlag)
	publish := &cobra.Command{
		Use:   "publish",
		Short: "Publish a draft",
		Args:  cobra.NoArgs,
		RunE:  app.publishEpisode,
	}
	publish.Flags().String(episodeFlag, "", "Episode ID")
	_ = publish.MarkFlagRequired(episodeFlag)
	deleteCommand := &cobra.Command{
		Use:  "delete",
		Args: cobra.NoArgs,
		RunE: app.deleteEpisode,
	}
	deleteCommand.Flags().String(episodeFlag, "", "Episode ID")
	deleteCommand.Flags().Bool("yes", false, "Confirm deletion")
	_ = deleteCommand.MarkFlagRequired(episodeFlag)
	episodes.AddCommand(list, create, update, publish, deleteCommand)
	return episodes
}

func (app *application) listEpisodes(c *cobra.Command, _ []string) error {
	show, err := showSelector(c)
	if err != nil {
		return err
	}
	limit, _ := c.Flags().GetInt("limit")
	if limit < 1 || limit > 500 {
		return fmt.Errorf("--limit %d must be between 1 and 500", limit)
	}
	episodes, err := app.api.Episodes(c.Context(), show, limit)
	if err != nil {
		return err
	}
	for _, episode := range episodes {
		if err := requireID(episode.Id, "ep_"); err != nil {
			return err
		}
		fmt.Println(episode.Id)
	}
	return nil
}

func (app *application) createEpisode(c *cobra.Command, _ []string) error {
	show, err := showSelector(c)
	if err != nil {
		return err
	}
	title, err := engine.Nonblank(flagString(c, titleFlag))
	if err != nil {
		return err
	}
	transcript, err := transcriptFlag(c)
	if err != nil {
		return err
	}
	publication := p.EpisodePublication(flagString(c, "publication"))
	if publication != p.EpisodePublicationDraft &&
		publication != p.EpisodePublicationPublish {
		return fmt.Errorf("invalid --publication %q", publication)
	}
	publishedAt, guid, err := app.originFlags(c)
	if err != nil {
		return err
	}
	return app.api.CreateEpisode(
		c.Context(),
		engine.EpisodeCreate{
			Show:        show,
			Title:       title,
			Description: optionalFlag(c, descriptionFlag),
			Transcript:  transcript,
			File:        flagString(c, fileFlag),
			Publication: publication,
			PublishedAt: publishedAt,
			GUID:        guid,
		},
		os.Stdout,
		os.Stderr,
	)
}

func (app *application) updateEpisode(c *cobra.Command, _ []string) error {
	episode := flagString(c, episodeFlag)
	if err := requireID(episode, "ep_"); err != nil {
		return err
	}
	title := optionalFlag(c, titleFlag)
	if title != nil {
		value, err := engine.Nonblank(*title)
		if err != nil {
			return err
		}
		title = &value
	}
	transcript, err := transcriptFlag(c)
	if err != nil {
		return err
	}
	publishedAt, guid, err := app.originFlags(c)
	if err != nil {
		return err
	}
	body := p.UpdateEpisode{
		Title:       title,
		Description: optionalFlag(c, descriptionFlag),
		Transcript:  transcript,
		PublishedAt: publishedAt,
		Guid:        guid,
	}
	file := flagString(c, fileFlag)
	if body == (p.UpdateEpisode{}) && file == "" {
		return errors.New("episodes update requires at least one metadata field or --file")
	}
	if body != (p.UpdateEpisode{}) {
		if err := app.api.JSON(
			c.Context(),
			"PUT",
			"/s/episodes/"+url.PathEscape(episode),
			body,
			nil,
		); err != nil {
			return err
		}
		fmt.Printf("Updated episode %q\n", episode)
	}
	if file == "" {
		return nil
	}
	return app.api.ReplaceRecording(c.Context(), episode, file, os.Stdout, os.Stderr)
}

func (app *application) publishEpisode(c *cobra.Command, _ []string) error {
	episode := flagString(c, episodeFlag)
	if err := requireID(episode, "ep_"); err != nil {
		return err
	}
	if err := app.api.JSON(
		c.Context(),
		"POST",
		"/s/episodes/"+url.PathEscape(episode)+"/publication",
		nil,
		nil,
	); err != nil {
		return err
	}
	fmt.Printf("Published episode %q\n", episode)
	return nil
}

// addOriginFlags adds what an episode keeps from the podcast's previous host.
func addOriginFlags(c *cobra.Command) {
	c.Flags().String(publishedAtFlag, "", "Original publication date with its timezone, such as 2019-03-05T10:00:00Z")
	c.Flags().String(guidFlag, "", "Episode's GUID in the podcast's old RSS feed")
}

// originFlags checks both before a recording is uploaded for nothing.
func (app *application) originFlags(c *cobra.Command) (*int64, *string, error) {
	var publishedAt *int64
	if value := optionalFlag(c, publishedAtFlag); value != nil {
		date, err := time.Parse(time.RFC3339, *value)
		if err != nil {
			return nil, nil, fmt.Errorf(
				"--%s %q must be a date and time with a timezone, such as 2019-03-05T10:00:00Z or 2019-03-05T10:00:00-05:00",
				publishedAtFlag, *value,
			)
		}
		if !date.Before(app.api.Clock.Now()) || date.UnixMilli() <= 0 {
			return nil, nil, fmt.Errorf("--%s %q must be in the past, after 1970", publishedAtFlag, *value)
		}
		millis := date.UnixMilli()
		publishedAt = &millis
	}
	guid := optionalFlag(c, guidFlag)
	if guid != nil && (*guid == "" || len(*guid) > maxGUIDBytes || strings.ContainsFunc(*guid, unicode.IsControl)) {
		return nil, nil, fmt.Errorf(
			"--%s must be 1 to %d bytes without control characters", guidFlag, maxGUIDBytes,
		)
	}
	return publishedAt, guid, nil
}

func transcriptFlag(c *cobra.Command) (*string, error) {
	inlineSet := c.Flags().Changed(transcriptFlagName)
	fileSet := c.Flags().Changed(transcriptFileFlag)
	if inlineSet && fileSet {
		return nil, errors.New("use either --transcript or --transcript-file, not both")
	}
	if !inlineSet && !fileSet {
		return nil, nil
	}
	var value string
	if fileSet {
		var err error
		value, err = readTranscriptFile(flagString(c, transcriptFileFlag))
		if err != nil {
			return nil, err
		}
	} else {
		value = flagString(c, transcriptFlagName)
	}
	if err := validateTranscriptText(value); err != nil {
		return nil, err
	}
	return &value, nil
}

func readTranscriptFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("read --transcript-file %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("--transcript-file %q must be a regular file", path)
	}
	if info.Size() > maxTranscriptBytes {
		return "", fmt.Errorf(
			"--transcript-file %q exceeds the %d-byte limit",
			path,
			maxTranscriptBytes,
		)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read --transcript-file %q: %w", path, err)
	}
	return string(raw), nil
}

func validateTranscriptText(value string) error {
	if !utf8.ValidString(value) {
		return errors.New("transcript must be valid UTF-8")
	}
	if strings.IndexByte(value, 0) >= 0 {
		return errors.New("transcript must not contain NUL bytes")
	}
	if len(value) > maxTranscriptBytes {
		return fmt.Errorf("transcript exceeds the %d-byte limit", maxTranscriptBytes)
	}
	return nil
}

func (app *application) deleteEpisode(c *cobra.Command, _ []string) error {
	episode := flagString(c, episodeFlag)
	if err := requireID(episode, "ep_"); err != nil {
		return err
	}
	if err := mustConfirm(c); err != nil {
		return err
	}
	var created struct {
		Run string `json:"episode_deletion_run_id"`
	}
	if err := app.api.JSON(
		c.Context(),
		"POST",
		"/s/episodes/"+episode+"/deletions",
		nil,
		&created,
	); err != nil {
		return err
	}
	return app.deleteEvents(
		c.Context(),
		"/s/episode-deletions/"+created.Run+"/events",
		episodeDeletion(episode),
	)
}
