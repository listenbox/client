package syncengine

// A video's YouTube chapters become its imported episode's chapters twice
// over: baked into the prepared audio.m4a, as a QuickTime
// chapter track and Nero's chpl box, which players read from the file, and
// published through the episode update endpoint as a Podcasting 2.0 JSON
// chapters file (<podcast:chapters>), which players read from the feed. They
// are the chapters the watch page marks on its player bar: the creator's,
// from timestamps in the description, else the ones YouTube made.
//
// An import asks for them once its media is downloaded, bakes them into the
// media it prepares, keeps them beside it, so a resumed upload asks YouTube
// nothing, and publishes them with the episode. When asking fails the media
// goes without, and a later sync publishes them. Later syncs fill in imported
// episodes that have none, the back catalog too, in playlist order, with one
// watch page request each, in turns of the pace caption requests take. A
// video without chapters is asked again while they may still come: YouTube
// makes its own within days of an upload. Chapters the episode already has
// are never replaced, and ones this computer added are not added again once
// cleared. Media published before keeps what it was prepared with.

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	a "github.com/asticode/go-astiav"
	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"github.com/listenbox/client/crates/youtubei"
)

const (
	// preparedChaptersName are the chapters prepared with a package: an empty
	// list when the video has none, no file when asking YouTube failed.
	preparedChaptersName = "chapters.json"
	// The API's limits for an episode's chapters.
	maximumChapters      = 1000
	maximumChapterTitle  = 500
	maximumChapterStart  = math.MaxInt32
	chapterTitleFallback = "Chapter %d"
	// bakedChapterTitleBytes is as much of a title as Nero's chpl box keeps.
	bakedChapterTitleBytes = 255
	// chapterPass bounds how long one sync fills in chapters; the rest waits
	// for the next sync.
	chapterPass = 10 * time.Minute
	// chaptersUnknownAge is when to ask again for the chapters of a video
	// whose publication this computer does not know.
	chaptersUnknownAge = 30 * day
	httpStatusPrefix   = "status code "
	// creatorChapters are the player bar's chapters from timestamps in the
	// video's description.
	creatorChapters = "DESCRIPTION_CHAPTERS"
)

// youtubeChapters are the chapters the video's watch page marks, as the API
// takes them: in strictly increasing start order, titled, within its limits.
func (yt *YouTube) youtubeChapters(ctx context.Context, id string) ([]p.EpisodeChapter, error) {
	if limited := yt.limited.Load(); limited != nil {
		return nil, *limited
	}
	markers, err := yt.engine.ChapterMarkers(ctx, id)
	if err != nil {
		if strings.Contains(err.Error(), httpStatusPrefix+"429") {
			return nil, fmt.Errorf("%w: chapters", ErrRateLimited)
		}
		return nil, err
	}
	marked := markedChapters(markers)
	chapters := make([]p.EpisodeChapter, 0, len(marked))
	for _, chapter := range marked {
		start := int64(math.Round(chapter.StartMS))
		if len(chapters) == maximumChapters || start < 0 || start > maximumChapterStart ||
			len(chapters) > 0 && start <= chapters[len(chapters)-1].StartMilliseconds {
			continue
		}
		title := strings.Join(strings.Fields(strings.ToValidUTF8(strings.ReplaceAll(chapter.Title, "\x00", ""), "")), " ")
		if title == "" {
			title = fmt.Sprintf(chapterTitleFallback, len(chapters)+1)
		}
		if runes := []rune(title); len(runes) > maximumChapterTitle {
			title = strings.TrimSpace(string(runes[:maximumChapterTitle]))
		}
		chapters = append(chapters, p.EpisodeChapter{StartMilliseconds: start, Title: title})
	}
	return chapters, nil
}

// markedChapters are the creator's chapters, else the first others the
// player bar marks.
func markedChapters(markers []youtubei.ChapterMarkers) []youtubei.Chapter {
	var marked []youtubei.Chapter
	for _, marker := range markers {
		if len(marker.Chapters) == 0 {
			continue
		}
		if marker.Key == creatorChapters {
			return marker.Chapters
		}
		if marked == nil {
			marked = marker.Chapters
		}
	}
	return marked
}

// prepareChapters asks YouTube for the video's chapters and keeps them beside
// its prepared media, returning them to bake in. When asking fails it keeps
// none, and a later sync publishes them.
func (t *videoImport) prepareChapters(ctx context.Context) []p.EpisodeChapter {
	chapters, err := t.youtube.youtubeChapters(ctx, t.video.ID)
	if err != nil {
		return nil
	}
	body, err := json.Marshal(chapters)
	path := filepath.Join(t.directory, preparedChaptersName)
	if err != nil || os.WriteFile(path, body, privateFileMode) != nil || durableSync(path) != nil {
		_ = os.Remove(path)
		return nil
	}
	return chapters
}

// preparedChapters are the chapters prepared with the package in directory,
// and whether asking YouTube for them succeeded.
func preparedChapters(directory string) ([]p.EpisodeChapter, bool) {
	body, err := os.ReadFile(filepath.Join(directory, preparedChaptersName))
	if err != nil {
		return nil, false
	}
	var chapters []p.EpisodeChapter
	if json.Unmarshal(body, &chapters) != nil {
		return nil, false
	}
	return chapters, true
}

// publishPreparedChapters publishes the chapters prepared with the package
// this upload published, calling chaptered when there were some. Without
// them, or when publishing fails, a later sync adds them.
func (e *Engine) publishPreparedChapters(
	ctx context.Context,
	api *API,
	journal *Database,
	directory, episode string,
	published time.Time,
	chaptered func(),
) {
	chapters, ok := preparedChapters(directory)
	if episode == "" || !ok {
		return
	}
	now := e.clock.Now()
	if len(chapters) == 0 {
		_ = journal.chaptersChecked(ctx, api.Config.APIOrigin, episode, chaptersRecheck(now, published), 0)
		return
	}
	if api.JSON(
		ctx,
		http.MethodPut,
		"/s/episodes/"+url.PathEscape(episode),
		p.UpdateEpisode{Chapters: &chapters},
		nil,
	) != nil {
		return
	}
	chaptered()
	_ = journal.chaptersChecked(ctx, api.Config.APIOrigin, episode, time.Time{}, 0)
}

// chaptersRecheck is when to ask again for the chapters of a video that has
// none: YouTube makes its own within days of an upload; a creator may add
// timestamps to an old video's description, rarely.
func chaptersRecheck(now, published time.Time) time.Time {
	if published.IsZero() {
		return now.Add(chaptersUnknownAge)
	}
	return captionsRecheck(now, published)
}

// addChapters adds the chapters of the imported episodes still in the source
// that have none and are due, in playlist order, for at most chapterPass. A
// rate limit stops it until the pause ends; other failures are reported and
// each episode is asked again later, without failing the sync.
func (r *syncRun) addChapters(ctx context.Context, inventory p.SyncInventory) {
	videos := r.presentOrder()
	checks, err := r.journal.chapterChecks(ctx, r.origin)
	if err != nil {
		r.report.ChapterErr = err
		return
	}
	due := dueChapters(inventory, videos, checks, r.engine.clock.Now())
	ask := func(episode p.SyncEpisode, id string) (bool, error) {
		return r.addEpisodeChapters(ctx, episode, id, checks[episode.Id].failures)
	}
	added, err := r.pacedPass(ctx, ChapterPass(), due, videos, chapterPass, ask)
	r.report.Chapters += added
	r.report.ChapterErr = err
}

// dueChapters are the imported episodes of present videos that have no
// chapters and are due to be asked, in playlist order.
func dueChapters(
	inventory p.SyncInventory,
	videos map[string]int,
	checks map[string]captionCheck,
	now time.Time,
) []p.SyncEpisode {
	var due []p.SyncEpisode
	for _, episode := range inventory.Episodes {
		_, present := videos[episode.SourceUrl]
		check, checked := checks[episode.Id]
		if present && episode.Imported && !episode.Chapters && (!checked || check.due(now)) {
			due = append(due, episode)
		}
	}
	slices.SortFunc(due, func(a, b p.SyncEpisode) int {
		return cmp.Compare(videos[a.SourceUrl], videos[b.SourceUrl])
	})
	return due
}

// addEpisodeChapters asks YouTube for the episode's chapters, in a turn the
// caller took, and publishes them. Only a failure that is not a rate limit
// counts against the episode.
func (r *syncRun) addEpisodeChapters(
	ctx context.Context,
	episode p.SyncEpisode,
	id string,
	failures int,
) (bool, error) {
	chapters, err := r.youtube.youtubeChapters(ctx, id)
	r.engine.captionAnswered(ctx, r.journal, err)
	if err == nil && len(chapters) > 0 {
		err = r.api.JSON(
			ctx,
			http.MethodPut,
			"/s/episodes/"+url.PathEscape(episode.Id),
			p.UpdateEpisode{Chapters: &chapters},
			nil,
		)
	}
	now := r.engine.clock.Now()
	switch {
	case errors.Is(err, ErrRateLimited) || ctx.Err() != nil:
		return false, err
	case err != nil:
		failures++
		_ = r.journal.chaptersChecked(ctx, r.origin, episode.Id, now.Add(captionRetry(failures)), failures)
		return false, err
	case len(chapters) == 0:
		return false, r.journal.chaptersChecked(ctx, r.origin, episode.Id, chaptersRecheck(now, time.Time{}), 0)
	}
	return true, r.journal.chaptersChecked(ctx, r.origin, episode.Id, time.Time{}, 0)
}

// MediaChapter is a chapter to bake into prepared media.
type MediaChapter struct {
	Start time.Duration
	Title string
}

// mediaChapters are the chapters to bake into prepared media.
func mediaChapters(chapters []p.EpisodeChapter) []MediaChapter {
	baked := make([]MediaChapter, 0, len(chapters))
	for _, chapter := range chapters {
		baked = append(baked, MediaChapter{
			Start: time.Duration(chapter.StartMilliseconds) * time.Millisecond, Title: chapter.Title,
		})
	}
	return baked
}

// addMediaChapters marks chapters on an MP4 output before its header: the
// muxer writes them as a QuickTime chapter track and a chpl box. Each ends
// where the next starts, the last where the media does; ones starting past
// its end are left out.
func addMediaChapters(out *mediaOutput, chapters []MediaChapter, duration time.Duration) error {
	chapters = slices.DeleteFunc(slices.Clone(chapters), func(chapter MediaChapter) bool {
		return chapter.Start < 0 || duration > 0 && chapter.Start >= duration
	})
	for index, chapter := range chapters {
		end := duration
		if index+1 < len(chapters) {
			end = chapters[index+1].Start
		}
		end = max(end, chapter.Start+time.Millisecond)
		marked, err := out.format.NewChapter()
		if err != nil {
			return err
		}
		marked.SetID(int64(index + 1))
		marked.SetTimeBase(a.NewRational(1, int(time.Second/time.Millisecond)))
		marked.SetStart(chapter.Start.Milliseconds())
		marked.SetEnd(end.Milliseconds())
		metadata := a.NewDictionary()
		if err := metadata.Set("title", bakedChapterTitle(chapter.Title), 0); err != nil {
			metadata.Free()
			return err
		}
		// The format context owns and frees its chapters' metadata.
		marked.SetMetadata(metadata)
	}
	return nil
}

// bakedChapterTitle is as much of a title as every MP4 chapter box keeps,
// whole characters only.
func bakedChapterTitle(title string) string {
	for len(title) > bakedChapterTitleBytes {
		_, size := utf8.DecodeLastRuneInString(title)
		title = title[:len(title)-size]
	}
	return title
}

// chapterChecks are the origin's episodes this computer has asked chapters
// for.
func (db *Database) chapterChecks(ctx context.Context, origin string) (map[string]captionCheck, error) {
	rows, err := db.readers.QueryContext(
		context.WithoutCancel(ctx),
		"SELECT episode_id, next_at, failures FROM chapter_checks WHERE origin IS ?",
		origin,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	checks := make(map[string]captionCheck)
	for rows.Next() {
		var episode string
		var next sql.NullInt64
		check := captionCheck{asked: true}
		if err := rows.Scan(&episode, &next, &check.failures); err != nil {
			return nil, err
		}
		if next.Valid {
			check.next = time.UnixMilli(next.Int64)
		}
		checks[episode] = check
	}
	return checks, rows.Err()
}

// chaptersChecked records when to ask next for the episode's chapters: never
// when next is zero.
func (db *Database) chaptersChecked(
	ctx context.Context,
	origin, episode string,
	next time.Time,
	failures int,
) error {
	var at any
	if !next.IsZero() {
		at = next.UTC().UnixMilli()
	}
	_, err := db.writer.ExecContext(
		context.WithoutCancel(ctx),
		"INSERT INTO chapter_checks VALUES (?,?,?,?) ON CONFLICT DO UPDATE SET "+
			"next_at=excluded.next_at, failures=excluded.failures",
		origin,
		episode,
		at,
		failures,
	)
	return err
}
