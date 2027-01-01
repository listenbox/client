package syncengine

// A sync lists its show's YouTube playlist to see what to add, remove,
// retitle and reorder. Listing takes a request per hundred videos, and the
// desktop syncs every podcast hourly, though most hours nothing changed. So
// a sync reads the playlist's first page, which says how many videos the
// playlist holds, and lists the rest only when that page is not the one the
// last complete listing began with, or that listing is a day old. Otherwise
// it goes by that listing and removes nothing: an episode whose video left
// leaves with the next complete listing. A playlist of Shorts alone never
// removes any: YouTube lists only about a hundred of its Shorts.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/listenbox/client/crates/youtubei"
)

// completeListingAge is how old the last complete listing of a playlist may
// be for a sync to go by it.
const completeListingAge = 24 * time.Hour

// playlistSnapshot lists the show's playlist for a sync: all of it, unless
// its first page is the one the last complete listing, less than a day old,
// began with.
func (e *Engine) playlistSnapshot(
	ctx context.Context,
	youtube *YouTube,
	journal *Database,
	origin, slug, collection, playlist string,
) (PlaylistSnapshot, error) {
	head, err := youtube.PlaylistHead(ctx, playlist)
	if err != nil {
		return PlaylistSnapshot{}, err
	}
	if err := validPlaylist(head); err != nil {
		return PlaylistSnapshot{}, err
	}
	first := firstPage(head)
	now := e.clock.Now()
	if first != "" && head.HasContinuation {
		listed, at, err := journal.listing(ctx, origin, slug, collection, first)
		if err != nil {
			return PlaylistSnapshot{}, err
		}
		if age := now.Sub(at); listed != nil && age >= 0 && age < completeListingAge {
			listed.CanRemove = false
			return *listed, nil
		}
	}
	snapshot, err := youtube.CompletePlaylist(ctx, head, nil)
	if err != nil || first == "" {
		return snapshot, err
	}
	return snapshot, journal.listed(ctx, origin, slug, collection, first, snapshot, now)
}

// firstPage identifies what a playlist's first page shows: its title,
// artwork, count, alerts and videos. It is "" when the page shows no count,
// which alone tells a video added past the first page.
func firstPage(head youtubei.Playlist) string {
	if !strings.ContainsAny(head.TotalItems, "0123456789") {
		return ""
	}
	body, err := json.Marshal(struct {
		Title      string                   `json:"title"`
		Thumbnails []youtubei.Thumbnail     `json:"thumbnails"`
		Count      string                   `json:"count"`
		Alerts     []youtubei.PlaylistAlert `json:"alerts"`
		Items      []youtubei.PlaylistItem  `json:"items"`
	}{head.Title, head.Thumbnails, head.TotalItems, head.Alerts, head.Items})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// listing is the show's last complete listing of collection that began with
// first, and when it was made; nil when there is none.
func (db *Database) listing(
	ctx context.Context,
	origin, slug, collection, first string,
) (*PlaylistSnapshot, time.Time, error) {
	var body string
	var at int64
	err := db.readers.QueryRowContext(
		context.WithoutCancel(ctx),
		"SELECT snapshot, listed_at FROM playlist_listings WHERE origin IS ? AND show_slug IS ? "+
			"AND collection_url IS ? AND first_page IS ?",
		origin, slug, collection, first,
	).Scan(&body, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	var snapshot PlaylistSnapshot
	if err := json.Unmarshal([]byte(body), &snapshot); err != nil {
		// An unreadable listing is no listing: the sync lists the playlist.
		return nil, time.Time{}, nil //nolint:nilerr // Listing again replaces it.
	}
	return &snapshot, time.UnixMilli(at), nil
}

// listed keeps the show's complete listing of collection, which began with
// first, made at at.
func (db *Database) listed(
	ctx context.Context,
	origin, slug, collection, first string,
	snapshot PlaylistSnapshot,
	at time.Time,
) error {
	body, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	_, err = db.writer.ExecContext(
		context.WithoutCancel(ctx),
		"INSERT INTO playlist_listings VALUES (?,?,?,?,?,?) ON CONFLICT DO UPDATE SET "+
			"collection_url=excluded.collection_url, first_page=excluded.first_page, "+
			"snapshot=excluded.snapshot, listed_at=excluded.listed_at",
		origin, slug, collection, first, string(body), at.UTC().UnixMilli(),
	)
	return err
}
