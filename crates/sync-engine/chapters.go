package syncengine

// A video's YouTube chapters become its imported episode's chapters twice
// over: baked into the prepared audio.m4a, as a QuickTime
// chapter track and Nero's chpl box, which players read from the file, and
// published through the episode update endpoint as a Podcasting 2.0 JSON
// chapters file (<podcast:chapters>), which players read from the feed. They
// are the chapters the watch page marks on its player bar: the creator's,
// from timestamps in the description, else the ones YouTube made.
//
// The creator's chapters are timestamped lines of the description, which
// the player response an import or a transcript fill-in already has gives:
// they cost no request. YouTube marks them when the timestamps start at
// 0:00, are three or more, and are each at least ten seconds after the one
// before; when the description's do not, only the watch page tells. YouTube
// makes its own chapters days after an upload, if at all, and only the watch
// page has them. So the watch page is asked for a video without the
// creator's chapters once it is two days old, again at two weeks while it
// has none, and never after: a video imported old is asked once.
//
// An import bakes the chapters into the media it prepares, keeps them beside
// it, so a resumed upload asks YouTube nothing, and publishes them with the
// episode. When asking fails the media goes without, and a later sync
// publishes them. Later syncs fill in imported episodes that have none, the
// back catalog too, in playlist order, in turns of the pace caption requests
// take. Chapters the episode already has are never replaced, and ones this
// computer added are not added again once cleared. Media published before
// keeps what it was prepared with.
//
// A computer YouTube takes for a bot gets Google's page for automated queries
// in place of a watch page. That is a rate limit, not an answer about the
// video: like a 429, it pauses this computer's watch page and caption
// requests, and the episode is asked again once the pause ends rather than
// counted as failed.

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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/listenbox/client/crates/packager"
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
	// chapterPass bounds how long one sync fills in chapters; the rest waits
	// for the next sync.
	chapterPass = 10 * time.Minute
	// The watch page is asked for the chapters of a video without the
	// creator's once it is autoChaptersFirst old, again at autoChaptersLast.
	autoChaptersFirst = 2 * day
	autoChaptersLast  = 14 * day
	// YouTube marks the creator's chapters when the description has at
	// least creatorChaptersFewest timestamps, each creatorChapterShortest
	// after the one before.
	creatorChaptersFewest  = 3
	creatorChapterShortest = 10 * time.Second
	httpStatusPrefix       = "status code "
	// creatorMarkers are the player bar's chapters from timestamps in the
	// video's description.
	creatorMarkers = "DESCRIPTION_CHAPTERS"
)

// youtubeChapters are the chapters the video's watch page marks, as the API
// takes them: in strictly increasing start order, titled, within its limits.
func (yt *YouTube) youtubeChapters(ctx context.Context, id string) ([]p.EpisodeChapter, error) {
	if limited := yt.limited.Load(); limited != nil {
		return nil, *limited
	}
	markers, err := yt.engine.ChapterMarkers(ctx, id)
	if err != nil {
		return nil, chaptersFailure(err)
	}
	return episodeChapters(markedChapters(markers)), nil
}

// episodeChapters are marked chapters as the API takes them: in strictly
// increasing start order, titled, within its limits.
func episodeChapters(marked []youtubei.Chapter) []p.EpisodeChapter {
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
	return chapters
}

// A chapter line of a description has a timestamp (m:ss or h:mm:ss) before
// its title, past any bullet or bracket, or after it, each set off by
// spaces, dashes, bars, colons or brackets.
var (
	chapterFirst = regexp.MustCompile(
		`^[^\p{L}\p{N}]*?((?:\d{1,2}:)?\d{1,3}:\d{2})(?:[\s\p{Pd}|:.)\]]+(.*))?$`)
	chapterLast = regexp.MustCompile(
		`^(.*?)[\s\p{Pd}|:(\[]+((?:\d{1,2}:)?\d{1,3}:\d{2})[)\]]?[\s.]*$`)
)

// creatorChapters are the chapters the creator marked in the description
// the way YouTube shows them: from the first line timestamped 0:00, every
// timestamped line, three or more, each at least ten seconds after the one
// before. None when the timestamps break those rules: then only the watch
// page tells what YouTube shows.
func creatorChapters(description string) []p.EpisodeChapter {
	var marked []youtubei.Chapter
	for line := range strings.Lines(description) {
		start, title, ok := chapterLine(strings.TrimSpace(line))
		switch {
		case !ok || len(marked) == 0 && start != 0:
			continue
		case len(marked) > 0 && start-time.Duration(marked[len(marked)-1].StartMS)*time.Millisecond <
			creatorChapterShortest:
			return nil
		}
		marked = append(marked, youtubei.Chapter{Title: title, StartMS: float64(start.Milliseconds())})
	}
	if len(marked) < creatorChaptersFewest {
		return nil
	}
	return episodeChapters(marked)
}

// chapterLine is the start and title of a description's line that is a
// chapter.
func chapterLine(line string) (time.Duration, string, bool) {
	var stamp, title string
	if match := chapterFirst.FindStringSubmatch(line); match != nil {
		stamp, title = match[1], match[2]
	} else if match := chapterLast.FindStringSubmatch(line); match != nil {
		stamp, title = match[2], match[1]
	} else {
		return 0, "", false
	}
	seconds := 0
	for index, part := range strings.Split(stamp, ":") {
		value, err := strconv.Atoi(part)
		if err != nil || index > 0 && value >= secondsPerMinute {
			return 0, "", false
		}
		seconds = seconds*secondsPerMinute + value
	}
	return time.Duration(seconds) * time.Second, title, true
}

// chaptersFailure is why asking YouTube for chapters failed: a rate limit
// when YouTube limited this computer or took it for a bot.
func chaptersFailure(err error) error {
	if errors.Is(err, ErrRateLimited) || strings.Contains(err.Error(), httpStatusPrefix+"429") {
		return fmt.Errorf("%w: chapters", ErrRateLimited)
	}
	return err
}

// markedChapters are the creator's chapters, else the first others the
// player bar marks.
func markedChapters(markers []youtubei.ChapterMarkers) []youtubei.Chapter {
	var marked []youtubei.Chapter
	for _, marker := range markers {
		if len(marker.Chapters) == 0 {
			continue
		}
		if marker.Key == creatorMarkers {
			return marker.Chapters
		}
		if marked == nil {
			marked = marker.Chapters
		}
	}
	return marked
}

// prepareChapters keeps the video's chapters beside its prepared media,
// returning them to bake in: the creator's, from the description, else,
// once YouTube may have made its own, the watch page's. When asking fails it
// keeps none, and a later sync publishes them.
func (t *videoImport) prepareChapters(ctx context.Context, media *Media) []p.EpisodeChapter {
	chapters := creatorChapters(media.Description)
	published := time.UnixMilli(media.PublishedAt)
	if len(chapters) == 0 && t.engine.clock.Now().Sub(published) >= autoChaptersFirst {
		var err error
		if chapters, err = t.youtube.youtubeChapters(ctx, t.video.ID); err != nil {
			return nil
		}
	}
	if chapters == nil {
		chapters = []p.EpisodeChapter{}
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
		_ = journal.chaptersChecked(ctx, api.Config.APIOrigin, episode, chaptersRecheck(now, published), 0, published)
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
	_ = journal.chaptersChecked(ctx, api.Config.APIOrigin, episode, time.Time{}, 0, published)
}

// chaptersRecheck is when to ask the watch page again for the chapters of a
// video that has none: once it is autoChaptersFirst old, again at
// autoChaptersLast, and never after, nor when its publication is unknown.
func chaptersRecheck(now, published time.Time) time.Time {
	switch age := now.Sub(published); {
	case published.IsZero() || age >= autoChaptersLast:
		return time.Time{}
	case age < autoChaptersFirst:
		return published.Add(autoChaptersFirst)
	default:
		return published.Add(autoChaptersLast)
	}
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
		return r.addEpisodeChapters(ctx, episode, id, checks[episode.Id])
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
	check captionCheck,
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
		failures := check.failures + 1
		_ = r.journal.chaptersChecked(
			ctx, r.origin, episode.Id, now.Add(captionRetry(failures)), failures, check.published,
		)
		return false, err
	case len(chapters) == 0:
		return false, r.journal.chaptersChecked(
			ctx, r.origin, episode.Id, chaptersRecheck(now, check.published), 0, check.published,
		)
	}
	return true, r.journal.chaptersChecked(ctx, r.origin, episode.Id, time.Time{}, 0, check.published)
}

// addCreatorChapters publishes the creator's chapters from the description
// of a player response a transcript fill-in already has, for an episode
// without chapters, sparing it the watch page.
func (r *syncRun) addCreatorChapters(ctx context.Context, episode p.SyncEpisode, description string) {
	chapters := creatorChapters(description)
	if episode.Chapters || len(chapters) == 0 || r.api.JSON(
		ctx,
		http.MethodPut,
		"/s/episodes/"+url.PathEscape(episode.Id),
		p.UpdateEpisode{Chapters: &chapters},
		nil,
	) != nil {
		return
	}
	r.described.Add(1)
	_ = r.journal.chaptersChecked(ctx, r.origin, episode.Id, time.Time{}, 0, time.Time{})
}

// mediaChapters are the chapters to bake into prepared media.
func mediaChapters(chapters []p.EpisodeChapter) []packager.Chapter {
	baked := make([]packager.Chapter, 0, len(chapters))
	for _, chapter := range chapters {
		baked = append(baked, packager.Chapter{
			Start: time.Duration(chapter.StartMilliseconds) * time.Millisecond, Title: chapter.Title,
		})
	}
	return baked
}

// chapterChecks are the origin's episodes this computer has asked chapters
// for.
func (db *Database) chapterChecks(ctx context.Context, origin string) (map[string]captionCheck, error) {
	rows, err := db.readers.QueryContext(
		context.WithoutCancel(ctx),
		"SELECT episode_id, next_at, failures, published_at FROM chapter_checks WHERE origin IS ?",
		origin,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	checks := make(map[string]captionCheck)
	for rows.Next() {
		var episode string
		var next, published sql.NullInt64
		check := captionCheck{asked: true}
		if err := rows.Scan(&episode, &next, &check.failures, &published); err != nil {
			return nil, err
		}
		if next.Valid {
			check.next = time.UnixMilli(next.Int64)
		}
		if published.Valid {
			check.published = time.UnixMilli(published.Int64)
		}
		checks[episode] = check
	}
	return checks, rows.Err()
}

// chaptersChecked records when to ask next for the episode's chapters, never
// when next is zero, and when its video was published, if known.
func (db *Database) chaptersChecked(
	ctx context.Context,
	origin, episode string,
	next time.Time,
	failures int,
	published time.Time,
) error {
	var at, publishedAt any
	if !next.IsZero() {
		at = next.UTC().UnixMilli()
	}
	if !published.IsZero() {
		publishedAt = published.UTC().UnixMilli()
	}
	_, err := db.writer.ExecContext(
		context.WithoutCancel(ctx),
		"INSERT INTO chapter_checks (origin,episode_id,next_at,failures,published_at) VALUES (?,?,?,?,?) "+
			"ON CONFLICT DO UPDATE SET next_at=excluded.next_at, failures=excluded.failures, "+
			"published_at=COALESCE(excluded.published_at, chapter_checks.published_at)",
		origin,
		episode,
		at,
		failures,
		publishedAt,
	)
	return err
}
