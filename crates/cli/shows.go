package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/listenbox/client/crates/packager"
	engine "github.com/listenbox/client/crates/sync-engine"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"github.com/spf13/cobra"
)

const (
	// contactEmailFlag sets the email published as the RSS itunes:owner; an
	// empty value clears it.
	contactEmailFlag = "contact-email"
	artistFlag       = "artist"
	websiteFlag      = "website"
	explicitFlag     = "explicit"
	categoryFlag     = "category"
	artworkFlag      = "artwork"
	languageFlag     = "language"
	appleFlag        = "apple-podcasts-url"
	spotifyFlag      = "spotify-url"
)

func (app *application) showCommands() *cobra.Command {
	shows := &cobra.Command{Use: "shows", Short: "Manage shows by slug"}
	list := &cobra.Command{
		Use:   listCommand,
		Short: "List podcast slugs",
		Args:  cobra.NoArgs,
		RunE:  app.listShows,
	}
	list.Flags().Bool(jsonFlag, false,
		"Output every podcast's details as JSON, including its artist, website, explicit declaration and Apple categories")
	create := &cobra.Command{
		Use:   "create",
		Short: "Create an audio or video podcast",
		Args:  cobra.NoArgs,
		RunE:  app.createShow,
	}
	create.Flags().String(titleFlag, "", "Podcast title")
	create.Flags().String(slugFlag, "", "Globally unique lowercase podcast slug")
	create.Flags().String("type", "", "audio or video")
	create.Flags().String(languageFlag, "", "Language code, such as en or en-US")
	create.Flags().String(artworkFlag, "", "Square JPEG or PNG artwork file")
	podcastDetailFlags(create)
	for _, name := range []string{titleFlag, slugFlag, "type", languageFlag} {
		_ = create.MarkFlagRequired(name)
	}
	update := &cobra.Command{
		Use:   "update",
		Short: "Change podcast details; omitted details are kept",
		Args:  cobra.NoArgs,
		RunE:  app.updateShow,
	}
	update.Flags().String(showFlag, "", "Podcast slug")
	update.Flags().String(titleFlag, "", "Podcast title")
	update.Flags().String(slugFlag, "", "New podcast slug")
	update.Flags().String(descriptionFlag, "", "Podcast description; an empty value clears it")
	update.Flags().String(languageFlag, "", "Language code, such as en or en-US")
	update.Flags().String(artworkFlag, "", "Square JPEG or PNG artwork file")
	update.Flags().String("image", "", "Same as --artwork")
	update.Flags().String(contactEmailFlag, "", "Contact email for the RSS itunes:owner; an empty value clears it")
	podcastDetailFlags(update)
	_ = update.MarkFlagRequired(showFlag)
	order := &cobra.Command{
		Use:  "order",
		Args: cobra.NoArgs,
		RunE: app.orderEpisodes,
	}
	order.Flags().String(showFlag, "", "Podcast slug")
	order.Flags().StringArray("episode", nil, "Episode ID to move to the front")
	_ = order.MarkFlagRequired(showFlag)
	deleteCommand := &cobra.Command{
		Use:  "delete",
		Args: cobra.NoArgs,
		RunE: app.deleteShow,
	}
	deleteCommand.Flags().String(showFlag, "", "Podcast slug")
	deleteCommand.Flags().Bool("yes", false, "Confirm deletion")
	_ = deleteCommand.MarkFlagRequired(showFlag)
	shows.AddCommand(list, create, update, order, app.analyticsCommand(), deleteCommand)
	return shows
}

func (app *application) listShows(c *cobra.Command, _ []string) error {
	shows, err := app.shows(c.Context())
	if err != nil {
		return err
	}
	if asJSON, _ := c.Flags().GetBool(jsonFlag); asJSON {
		return printJSON(shows)
	}
	for _, show := range shows {
		fmt.Println(show.Slug)
	}
	return nil
}

func (app *application) createShow(c *cobra.Command, _ []string) error {
	body, err := showCreation(c)
	if err != nil {
		return err
	}
	body.Id = "shw_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	body.ImageAssetId, err = app.artworkFile(c.Context(), body.Id, flagString(c, artworkFlag))
	if err != nil {
		return err
	}
	body.TeamId, err = app.api.TeamID(c.Context())
	if err != nil {
		return err
	}
	var show p.Show
	if err := app.api.JSON(c.Context(), "POST", "/s/shows", body, &show); err != nil {
		var conflict *engine.HTTPError
		if errors.As(err, &conflict) && conflict.Status == 409 {
			return fmt.Errorf("slug %q already exists", body.Slug)
		}
		return err
	}
	location, err := app.config.ShowURL(show.TeamId, show.Id)
	if err != nil {
		return err
	}
	fmt.Printf("Created show %q\nOpen in Listenbox: %s\n", show.Slug, location)
	return nil
}

// showCreation validates the create flags; the caller adds the IDs and artwork.
func showCreation(c *cobra.Command) (p.CreateShow, error) {
	title, err := engine.Nonblank(flagString(c, titleFlag))
	if err != nil {
		return p.CreateShow{}, err
	}
	slug, err := engine.Slug(flagString(c, slugFlag))
	if err != nil {
		return p.CreateShow{}, err
	}
	language, err := packager.Language(flagString(c, languageFlag))
	if err != nil {
		return p.CreateShow{}, err
	}
	kind := p.ShowSourceKind(flagString(c, "type"))
	if kind != p.ShowSourceKindAudio && kind != p.ShowSourceKindVideo {
		return p.CreateShow{}, fmt.Errorf("invalid --type %q; use audio or video", kind)
	}
	details, err := podcastDetails(c)
	if err != nil {
		return p.CreateShow{}, err
	}
	return p.CreateShow{
		Title:            title,
		Slug:             slug,
		SourceKind:       kind,
		Language:         language,
		ApplePodcastsUrl: optionalFlag(c, appleFlag),
		SpotifyUrl:       optionalFlag(c, spotifyFlag),
		Artist:           details.artist,
		WebsiteUrl:       details.website,
		ItunesExplicit:   details.explicit,
		ItunesCategories: details.categories,
	}, nil
}

func (app *application) updateShow(c *cobra.Command, _ []string) error {
	show, err := showSelector(c)
	if err != nil {
		return err
	}
	body, err := showUpdateMetadata(c)
	if err != nil {
		return err
	}
	path := flagString(c, artworkFlag)
	if path == "" {
		path = flagString(c, "image")
	}
	if path != "" {
		image, err := app.updatedShowArtwork(c.Context(), show, path)
		if err != nil {
			return err
		}
		body.ImageAssetId = image
	}
	if body == (p.UpdateShow{}) {
		return errors.New("shows update requires at least one podcast detail")
	}
	if err := app.api.JSON(
		c.Context(),
		"PUT",
		"/s/shows/"+url.PathEscape(show),
		body,
		nil,
	); err != nil {
		return err
	}
	fmt.Printf("Updated show %q\n", show)
	return nil
}

func (app *application) orderEpisodes(c *cobra.Command, _ []string) error {
	show, err := showSelector(c)
	if err != nil {
		return err
	}
	ids, _ := c.Flags().GetStringArray("episode")
	for _, id := range ids {
		if err := requireID(id, "ep_"); err != nil {
			return err
		}
	}
	var result p.EpisodeOrder
	if len(ids) == 0 {
		err = app.api.JSON(
			c.Context(),
			"GET",
			"/s/shows/"+show+"/episode-order",
			nil,
			&result,
		)
	} else {
		result, err = app.api.SetOrder(c.Context(), show, nil, ids)
	}
	if err != nil {
		return err
	}
	for _, id := range result.EpisodeIds {
		fmt.Println(id)
	}
	return nil
}

func (app *application) deleteShow(c *cobra.Command, _ []string) error {
	show, err := showSelector(c)
	if err != nil {
		return err
	}
	if err := mustConfirm(c); err != nil {
		return err
	}
	var created struct {
		Run string `json:"show_deletion_run_id"`
	}
	if err := app.api.JSON(
		c.Context(),
		"POST",
		"/s/shows/"+show+"/deletions",
		nil,
		&created,
	); err != nil {
		return err
	}
	return app.deleteEvents(
		c.Context(),
		"/s/show-deletions/"+created.Run+"/events",
		showDeletion(show),
	)
}

func showUpdateMetadata(c *cobra.Command) (p.UpdateShow, error) {
	title := optionalFlag(c, titleFlag)
	if title != nil {
		value, err := engine.Nonblank(*title)
		if err != nil {
			return p.UpdateShow{}, err
		}
		title = &value
	}
	slug := optionalFlag(c, slugFlag)
	if slug != nil {
		value, err := engine.Slug(*slug)
		if err != nil {
			return p.UpdateShow{}, err
		}
		slug = &value
	}
	language := optionalFlag(c, languageFlag)
	if language != nil {
		value, err := packager.Language(*language)
		if err != nil {
			return p.UpdateShow{}, err
		}
		language = &value
	}
	details, err := podcastDetails(c)
	if err != nil {
		return p.UpdateShow{}, err
	}
	return p.UpdateShow{
		Title:            title,
		Slug:             slug,
		Description:      optionalFlag(c, descriptionFlag),
		Language:         language,
		ApplePodcastsUrl: optionalFlag(c, appleFlag),
		SpotifyUrl:       optionalFlag(c, spotifyFlag),
		ContactEmail:     optionalFlag(c, contactEmailFlag),
		Artist:           details.artist,
		WebsiteUrl:       details.website,
		ItunesExplicit:   details.explicit,
		ItunesCategories: details.categories,
	}, nil
}

// podcastDetailFlags adds the details podcast apps and directories show, which
// create and update share.
func podcastDetailFlags(command *cobra.Command) {
	flags := command.Flags()
	flags.String(artistFlag, "", "Podcast author shown in podcast apps (RSS itunes:author)")
	flags.String(websiteFlag, "", "Podcast website, an http or https URL; an empty value clears it")
	flags.Bool(explicitFlag, false, "Declare explicit content; --explicit=false declares the podcast clean")
	flags.StringArray(categoryFlag, nil,
		`Apple Podcasts category as "Category" or "Category/Subcategory", such as `+
			`"Religion & Spirituality/Christianity". Repeat it in order, primary first; `+
			`the list replaces the current categories, and --category "" clears them`)
	flags.String(appleFlag, "", "Apple Podcasts show URL; an empty value clears it")
	flags.String(spotifyFlag, "", "Spotify show URL; an empty value clears it")
}

type showDetails struct {
	artist, website *string
	explicit        *bool
	categories      *[]p.ApplePodcastCategory
}

// podcastDetails reads the supplied detail flags. The server checks categories
// against Apple's list and names the valid choices.
func podcastDetails(c *cobra.Command) (showDetails, error) {
	details := showDetails{artist: optionalFlag(c, artistFlag), website: optionalFlag(c, websiteFlag)}
	if c.Flags().Changed(explicitFlag) {
		explicit, err := c.Flags().GetBool(explicitFlag)
		if err != nil {
			return showDetails{}, err
		}
		details.explicit = &explicit
	}
	if !c.Flags().Changed(categoryFlag) {
		return details, nil
	}
	values, err := c.Flags().GetStringArray(categoryFlag)
	if err != nil {
		return showDetails{}, err
	}
	categories := []p.ApplePodcastCategory{}
	if len(values) == 1 && strings.TrimSpace(values[0]) == "" {
		details.categories = &categories
		return details, nil
	}
	for _, value := range values {
		category, subcategory, nested := strings.Cut(value, "/")
		category, subcategory = strings.TrimSpace(category), strings.TrimSpace(subcategory)
		if category == "" || nested && subcategory == "" {
			return showDetails{}, fmt.Errorf(
				`invalid --category %q; use "Category" or "Category/Subcategory", `+
					`such as "Religion & Spirituality/Christianity"`, value)
		}
		pair := p.ApplePodcastCategory{Category: category}
		if nested {
			pair.Subcategory = &subcategory
		}
		categories = append(categories, pair)
	}
	details.categories = &categories
	return details, nil
}

func (app *application) updatedShowArtwork(
	ctx context.Context,
	slug, path string,
) (*string, error) {
	listed, err := app.shows(ctx)
	if err != nil {
		return nil, err
	}
	id := ""
	for _, existing := range listed {
		if existing.Slug == slug {
			id = existing.Id
		}
	}
	if id == "" {
		return nil, fmt.Errorf("show %q not found", slug)
	}
	image, err := app.api.UploadArtworkFile(ctx, id, path)
	if err != nil {
		return nil, err
	}
	return &image, nil
}

func (app *application) artworkFile(ctx context.Context, id, path string) (*string, error) {
	if path == "" {
		return nil, nil
	}
	image, err := app.api.UploadArtworkFile(ctx, id, path)
	if err != nil {
		return nil, err
	}
	return &image, nil
}
