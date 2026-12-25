package syncengine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/jonboulle/clockwork"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"golang.org/x/sync/errgroup"
)

type Catalog struct {
	Teams      []p.ClientTeam
	ImportTeam string
	Email      string
	Shows      []p.Show
}
type SyncState struct {
	Items      []Download
	LastSynced *time.Time
}
type SyncEvent struct {
	Shows     []p.Show
	Slug      string
	SourceURL string
	Report    Report
	Err       error
	Items     []Download
	Finished  bool
	Failed    int
}
type Client struct {
	Config       Config
	Engine       *Engine
	mu           sync.Mutex
	http, upload *http.Client
	artwork      *artworkHTTP
	youtubeJS    *youtubeJSUpdates
}

const (
	maximumEpisodePageSize = 500
)

func NewClient(config Config) *Client { return &Client{Config: config, Engine: NewEngine(nil)} }
func NewClientWithClock(config Config, clock clockwork.Clock) *Client {
	return &Client{Config: config, Engine: NewEngine(clock)}
}

func (c *Client) Close() error {
	err := c.Engine.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.http != nil {
		c.http.CloseIdleConnections()
		c.upload.CloseIdleConnections()
	}
	return err
}

func (c *Client) API(ctx context.Context) (*API, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.http == nil {
		httpClient, upload, err := NewHTTPClients()
		if err != nil {
			return nil, err
		}
		c.http, c.upload = httpClient, upload
		c.youtubeJS = newYouTubeJSUpdates(c.Config.Directory)
	}
	api, err := NewAPIWithClients(c.Config, c.http, c.upload)
	if err == nil {
		api.Clock, api.youtubeJS, api.slugs = c.Engine.clock, c.youtubeJS, c.Engine.slugs
	}
	return api, err
}
func (c *Client) HasCredentials() bool { return LoadAuth(c.Config) != "" }
func (c *Client) Logout() error {
	if err := Logout(c.Config); err != nil {
		return err
	}
	c.Engine.Downloads.Clear()
	return c.clearCache()
}
func (c *Client) CookieJar() *CookieJar { return NewCookieJar(c.Config.Directory) }
func (c *Client) Login(ctx context.Context, open func(string)) error {
	api, err := c.API(ctx)
	if err != nil {
		return err
	}
	return api.Login(ctx, p.AuthorizationClientDesktop, open)
}

// Catalog lists the account's teams and podcasts, waiting out an outage.
func (c *Client) Catalog(ctx context.Context) (Catalog, error) {
	var catalog Catalog
	err := outlastOutage(ctx, c.Engine.clock, func() error {
		var err error
		catalog, err = c.catalog(ctx)
		return err
	})
	return catalog, err
}

// PublishesToYouTube reports that the show's content flows from Listenbox to
// YouTube: an active publishing destination stops its YouTube import.
func PublishesToYouTube(show p.Show) bool {
	return show.Youtube.DestinationStatus == p.YouTubeDestinationStatusActive
}

// Episodes lists the episodes of the podcast with this ID, waiting out an outage.
func (c *Client) Episodes(ctx context.Context, show string) ([]p.EpisodeListItem, error) {
	api, err := c.API(ctx)
	if err != nil {
		return nil, err
	}
	var episodes []p.EpisodeListItem
	err = outlastOutage(ctx, c.Engine.clock, func() error {
		return api.forShow(ctx, show, func(slug string) error {
			var listErr error
			episodes, listErr = api.Episodes(ctx, slug, maximumEpisodePageSize)
			return listErr
		})
	})
	if err == nil {
		c.saveEpisodes(ctx, show, episodes)
	}
	return episodes, err
}

func (api *API) Episodes(ctx context.Context, slug string, limit int) ([]p.EpisodeListItem, error) {
	var episodes []p.EpisodeListItem
	ids, cursors := make(map[string]bool), make(map[string]bool)
	cursor := ""
	for {
		path := fmt.Sprintf("/s/shows/%s/episodes?limit=%d", url.PathEscape(slug), limit)
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var page p.EpisodePage
		if err := api.JSON(ctx, "GET", path, nil, &page); err != nil {
			return nil, err
		}
		for _, episode := range page.Episodes {
			if !ids[episode.Id] {
				ids[episode.Id] = true
				episodes = append(episodes, episode)
			}
		}
		if page.NextCursor == nil {
			return episodes, nil
		}
		cursor = *page.NextCursor
		if cursor == "" || cursors[cursor] {
			return nil, errors.New("empty or repeated episode list cursor")
		}
		cursors[cursor] = true
	}
}

func (c *Client) SyncState(ctx context.Context, show string) (SyncState, error) {
	var state SyncState
	if !c.HasCredentials() {
		return state, ErrAuthentication
	}
	db, err := c.Engine.Database(ctx, c.Config)
	if err != nil {
		return state, err
	}
	state.Items, err = db.Items(ctx, c.Config.APIOrigin, show)
	if err != nil {
		return state, err
	}
	state.LastSynced, err = db.LastSynced(ctx, c.Config.APIOrigin, show)
	return state, err
}

func (c *Client) Import(
	ctx context.Context,
	source, team string,
	kind p.ShowSourceKind,
	event func(ImportEvent),
) (p.Show, Report, error) {
	api, err := c.API(ctx)
	if err != nil {
		return p.Show{}, Report{}, err
	}
	if _, err := CollectionSource(source); err != nil {
		return p.Show{}, Report{}, err
	}
	return c.Engine.Import(ctx, api, source, team, "", kind, event)
}

// SourceVideos counts the videos show's YouTube source holds for import, without importing any.
func (c *Client) SourceVideos(ctx context.Context, show p.Show) (int, error) {
	api, err := c.API(ctx)
	if err != nil {
		return 0, err
	}
	return c.Engine.SourceVideos(ctx, api, show)
}

// Sync syncs the podcast with this ID with its YouTube source, waiting out an outage.
func (c *Client) Sync(ctx context.Context, show string) (Report, error) {
	api, err := c.API(ctx)
	if err != nil {
		return Report{}, err
	}
	var report Report
	err = outlastOutage(ctx, c.Engine.clock, func() error {
		var err error
		report, err = c.Engine.Once(ctx, api, show)
		return err
	})
	return report, err
}

func (c *Client) SyncYouTube(
	ctx context.Context,
	show string,
	watch bool,
	event func(SyncEvent),
) error {
	if watch {
		defer c.WatchYouTubeJS(ctx)()
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		failed, err := c.syncYouTubeShows(ctx, show, event)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if !watch {
			if failed > 0 {
				return fmt.Errorf(
					"%d show(s) could not finish syncing; see the failures above",
					failed,
				)
			}
			return nil
		}
		if !c.Engine.NextScan(ctx) {
			return nil
		}
	}
}

func (c *Client) catalog(ctx context.Context) (Catalog, error) {
	var catalog Catalog
	api, err := c.API(ctx)
	if err != nil {
		return catalog, err
	}
	if api.Credential == "" {
		return catalog, ErrAuthentication
	}
	saved := c.savedShows(ctx)
	var account p.APIKeyWhoami
	group, groupCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		return api.JSON(
			groupCtx,
			"GET",
			"/s/teams?writable_only=true&include_plan_family=true",
			nil,
			&catalog.Teams,
		)
	})
	group.Go(func() error {
		// An imported show that now publishes to YouTube stays visible with its
		// direction explained instead of vanishing.
		var shows []p.Show
		if err := api.JSON(groupCtx, "GET", "/s/shows", nil, &shows); err != nil {
			return err
		}
		c.Engine.slugs.learn(shows...)
		for _, show := range shows {
			// Connecting a destination links the show too: a publishing show
			// belongs here only if a desktop app has imported it before.
			if show.Youtube.Url != nil &&
				(!PublishesToYouTube(show) || show.Youtube.LastCheckedAt != nil) {
				catalog.Shows = append(catalog.Shows, show)
			}
		}
		return nil
	})
	group.Go(func() error { return api.JSON(groupCtx, "GET", "/s/whoami", nil, &account) })
	if err := group.Wait(); err != nil {
		return catalog, err
	}
	catalog.Email = account.Email
	for _, team := range catalog.Teams {
		if catalog.ImportTeam == "" || team.Id == account.TeamId {
			catalog.ImportTeam = team.Id
		}
	}
	c.saveCatalog(ctx, catalog)
	c.adoptShows(ctx, catalog.Shows)
	c.discardLeftovers(ctx, saved, catalog.Shows)
	return catalog, nil
}

func (c *Client) syncYouTubeShows(
	ctx context.Context,
	show string,
	event func(SyncEvent),
) (int, error) {
	api, err := c.API(ctx)
	if err != nil {
		return 0, err
	}
	shows, err := youtubeSyncShows(ctx, api, show)
	if err != nil {
		return 0, err
	}
	c.Engine.Downloads.Clear()
	if event != nil {
		event(SyncEvent{Shows: shows})
	}
	var group errgroup.Group
	var resultMu sync.Mutex
	failed := 0
	for _, candidate := range shows {
		group.Go(func() error {
			report, items, err := c.syncYouTubeShow(ctx, api, candidate)
			resultMu.Lock()
			defer resultMu.Unlock()
			if err != nil && ctx.Err() == nil {
				failed++
			}
			if event != nil {
				event(
					SyncEvent{
						Slug:      candidate.Slug,
						SourceURL: stringValue(candidate.Youtube.Url),
						Report:    report,
						Err:       err,
						Items:     items,
					},
				)
			}
			return nil
		})
	}
	_ = group.Wait()
	if event != nil {
		event(SyncEvent{Finished: true, Failed: failed})
	}
	return failed, nil
}

func (c *Client) syncYouTubeShow(
	ctx context.Context,
	api *API,
	candidate p.Show,
) (Report, []Download, error) {
	report, err := c.Engine.Once(ctx, api, candidate.Id)
	var items []Download
	for _, item := range c.Engine.Downloads.Snapshot() {
		if item.SourceID == candidate.Id &&
			(item.Phase == Failed() || item.Phase == Skipped()) {
			items = append(items, item)
		}
	}
	return report, items, err
}

func youtubeSyncShows(ctx context.Context, api *API, show string) ([]p.Show, error) {
	var listed []p.Show
	if err := api.JSON(
		ctx,
		"GET",
		"/s/shows?youtube_imports_only=true",
		nil,
		&listed,
	); err != nil {
		return nil, err
	}
	api.slugs.learn(listed...)
	var shows []p.Show
	for _, candidate := range listed {
		if (show != "" && candidate.Slug == show) ||
			(show == "" && candidate.HasActiveSubscription) {
			shows = append(shows, candidate)
		}
	}
	if show != "" && len(shows) == 0 {
		//nolint:staticcheck // Preserve existing end-user guidance.
		return nil, fmt.Errorf(
			"No accessible YouTube import with slug %q",
			show,
		)
	}
	return shows, nil
}
