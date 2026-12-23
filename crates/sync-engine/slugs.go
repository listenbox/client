package syncengine

import (
	"context"
	"errors"
	"net/http"
	"sync"

	p "github.com/listenbox/client/crates/sync-engine/publicapi"
)

// The API finds a podcast by its slug, which its owner may change at any
// moment, also hours into its first import. Everything on this computer goes
// by the podcast's ID instead: its running sync, its saved downloads and its
// place on screen. Only a request takes the slug, looked up as it is sent.

// showSlugs are the podcasts' slugs by their IDs, as last read.
type showSlugs struct {
	mu   sync.Mutex
	byID map[string]string
}

func (s *showSlugs) learn(shows ...p.Show) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		s.byID = make(map[string]string)
	}
	for _, show := range shows {
		s.byID[show.Id] = show.Slug
	}
}

func (s *showSlugs) of(show string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byID[show]
}

// ShowSlug is the slug the podcast with this ID was last read with.
func (c *Client) ShowSlug(show string) string { return c.Engine.slugs.of(show) }

var errShowGone = errors.New("this podcast was deleted, or you no longer have access to it")

// readSlug asks Listenbox for a podcast's slug.
func (api *API) readSlug(ctx context.Context, show string) (string, error) {
	var shows []p.Show
	if err := api.JSON(ctx, http.MethodGet, "/s/shows", nil, &shows); err != nil {
		return "", err
	}
	api.slugs.learn(shows...)
	for _, listed := range shows {
		if listed.Id == show {
			return listed.Slug, nil
		}
	}
	return "", errShowGone
}

// forShow sends a request about a podcast under its slug. A podcast renamed
// since its slug was read is not found by it: the slug is read again and the
// request sent once more.
func (api *API) forShow(ctx context.Context, show string, send func(slug string) error) error {
	slug := api.slugs.of(show)
	if slug == "" {
		var err error
		if slug, err = api.readSlug(ctx, show); err != nil {
			return err
		}
	}
	err := send(slug)
	failure, answered := errors.AsType[*HTTPError](err)
	if !answered || failure.Status != http.StatusNotFound {
		return err
	}
	renamed, readErr := api.readSlug(ctx, show)
	if readErr != nil || renamed == slug {
		return err
	}
	return send(renamed)
}
