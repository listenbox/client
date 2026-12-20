package syncengine

// A video's YouTube captions become the transcript of its imported episode:
// the track of what is said in the video's original language, as its
// captioner wrote it, else as YouTube's speech recognition heard it, published
// as WebVTT through the episode update endpoint (Podcasting 2.0
// <podcast:transcript>). A dubbed video lists a speech recognition track per
// audio language; only the original audio's is what was said.
//
// An import reads the captions the playback response it downloads from lists,
// keeps the transcript beside the prepared media, so a resumed upload asks
// YouTube nothing, and publishes it with the episode. Later syncs fill in
// imported episodes that have none, in playlist order, with one player
// request as the session's playback client each. A transcript the episode
// already has is never replaced, and one this computer added is not added
// again once cleared.
//
// Captions weigh nothing next to media, but YouTube rate-limits caption reads
// long before media: a few hundred in a minute draw 429s. So caption requests
// do not scale with throughput as transfers do. Every one this computer makes,
// across all its syncs, waits for a turn of one pace, which quickens while
// YouTube answers and, at a rate limit, slows down and pauses them all,
// longer at each further limit. The pause outlives a restart. A video without
// captions is asked again while they may still come: speech recognition
// follows an upload within hours or days, a captioner rarely months later.

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	p "github.com/listenbox/client/crates/sync-engine/publicapi"
	"github.com/listenbox/client/crates/youtubei"
	"golang.org/x/sync/errgroup"
)

const (
	// maximumTranscriptBytes is the API's limit for an episode transcript.
	maximumTranscriptBytes = 2_000_000
	speechRecognition      = "asr"
	// preparedTranscriptName is the transcript prepared with a package: empty
	// when the video has none.
	preparedTranscriptName = "transcript.vtt"
	// transcriptWorkers overlap one request's latency with the next turn.
	transcriptWorkers = 2
	// transcriptPass bounds how long one sync fills in transcripts; the rest
	// waits for the next sync.
	transcriptPass = 10 * time.Minute

	captionInterval = time.Second
	captionFastest  = 500 * time.Millisecond
	captionSlowest  = 8 * time.Second
	captionQuicken  = 25 * time.Millisecond
	// captionPause is the first pause at a rate limit; each further one
	// doubles it, up to captionLongestPause. captionForgive without a rate
	// limit starts the doubling over.
	captionPause        = 15 * time.Minute
	captionLongestPause = 6 * time.Hour
	captionForgive      = 6 * time.Hour
	// captionSlowdown multiplies the interval at a rate limit.
	captionSlowdown = 2

	// A video without captions is asked again: soon while speech recognition
	// may still come, rarely once it is old.
	day              = 24 * time.Hour
	captionsFresh    = 2 * day
	captionsRecent   = 30 * day
	recheckFresh     = 6 * time.Hour
	recheckRecent    = 3 * day
	recheckOld       = 90 * day
	recheckUndated   = 30 * day
	captionRetry1st  = time.Hour
	captionRetryRate = 3
	captionRetryMost = 7 * day
)

// captionPace gives this computer's caption requests their turns.
type captionPace struct {
	mu                           sync.Mutex
	loaded                       bool
	next, pausedUntil, limitedAt time.Time
	interval                     time.Duration
	strikes                      int
}

// captionsPaused says until when YouTube's rate limit pauses captions.
func captionsPaused(until time.Time) error {
	return fmt.Errorf(
		"%w: YouTube captions and chapters paused until %s",
		ErrRateLimited,
		until.Local().Format("15:04"), //nolint:gosmopolitan // Shown to the person at this computer, in its time zone.
	)
}

// captionTurn waits for this computer's next caption request. While YouTube's
// rate limit pauses captions it returns at once with the pause.
func (e *Engine) captionTurn(ctx context.Context, journal *Database) error {
	pace := &e.captions
	pace.mu.Lock()
	if !pace.loaded {
		state, err := journal.captionPace(ctx)
		if err != nil {
			pace.mu.Unlock()
			return err
		}
		pace.loaded = true
		pace.interval = cmp.Or(state.interval, captionInterval)
		pace.pausedUntil, pace.limitedAt, pace.strikes = state.pausedUntil, state.limitedAt, state.strikes
	}
	now := e.clock.Now()
	if now.Before(pace.pausedUntil) {
		pace.mu.Unlock()
		return captionsPaused(pace.pausedUntil)
	}
	turn := pace.next
	if turn.Before(now) {
		turn = now
	}
	pace.next = turn.Add(pace.interval)
	pace.mu.Unlock()
	if wait := turn.Sub(now); wait > 0 {
		timer := e.clock.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.Chan():
		}
	}
	pace.mu.Lock()
	defer pace.mu.Unlock()
	if e.clock.Now().Before(pace.pausedUntil) {
		return captionsPaused(pace.pausedUntil)
	}
	return nil
}

// captionPauseAfter is the pause at a rate limit after strikes earlier ones.
func captionPauseAfter(strikes int) time.Duration {
	pause := captionPause
	for range strikes {
		if pause >= captionLongestPause {
			break
		}
		pause *= captionSlowdown
	}
	return min(pause, captionLongestPause)
}

// captionAnswered tells the pace how YouTube answered a turn's request: an
// answer quickens it, a rate limit slows and pauses it.
func (e *Engine) captionAnswered(ctx context.Context, journal *Database, err error) {
	pace := &e.captions
	now := e.clock.Now()
	pace.mu.Lock()
	switch {
	case err == nil:
		pace.interval = max(captionFastest, pace.interval-captionQuicken)
		forgiven := pace.strikes > 0 && now.Sub(pace.limitedAt) >= captionForgive
		if forgiven {
			pace.strikes = 0
		}
		state := pace.state()
		pace.mu.Unlock()
		if forgiven {
			_ = journal.saveCaptionPace(ctx, state)
		}
	case errors.Is(err, ErrRateLimited) && !now.Before(pace.pausedUntil):
		pace.interval = min(captionSlowest, captionSlowdown*pace.interval)
		pace.pausedUntil = now.Add(captionPauseAfter(pace.strikes))
		pace.limitedAt = now
		pace.strikes++
		pace.next = pace.pausedUntil
		state := pace.state()
		pace.mu.Unlock()
		_ = journal.saveCaptionPace(ctx, state)
	default:
		pace.mu.Unlock()
	}
}

type captionPaceState struct {
	interval               time.Duration
	pausedUntil, limitedAt time.Time
	strikes                int
}

func (pace *captionPace) state() captionPaceState {
	return captionPaceState{
		interval: pace.interval, pausedUntil: pace.pausedUntil,
		limitedAt: pace.limitedAt, strikes: pace.strikes,
	}
}

// prepareTranscript keeps the transcript of what the video says beside its
// prepared media, from the playback response the download used: empty when
// the video has none. When YouTube's captions fail or are paused it keeps
// none, and a later sync adds it.
func (t *videoImport) prepareTranscript(ctx context.Context, media *Media) {
	vtt := ""
	if track, ok := spokenCaptionTrack(media.playback, t.language); ok {
		if t.engine.captionTurn(ctx, t.journal) != nil {
			return
		}
		var err error
		vtt, err = t.youtube.captionTrackTranscript(ctx, track)
		t.engine.captionAnswered(ctx, t.journal, err)
		if err != nil {
			return
		}
	}
	path := filepath.Join(t.directory, preparedTranscriptName)
	if os.WriteFile(path, []byte(vtt), privateFileMode) != nil || durableSync(path) != nil {
		_ = os.Remove(path)
	}
}

// publishPreparedTranscript publishes the transcript prepared with the package
// this upload published, calling transcribed when there was one. Without
// one, or when publishing it fails, a later sync adds it.
func (e *Engine) publishPreparedTranscript(
	ctx context.Context,
	api *API,
	journal *Database,
	directory, episode string,
	published time.Time,
	transcribed func(),
) {
	vtt, err := os.ReadFile(filepath.Join(directory, preparedTranscriptName))
	if episode == "" || err != nil {
		return
	}
	now := e.clock.Now()
	if len(vtt) == 0 {
		_ = journal.captionsChecked(ctx, api.Config.APIOrigin, episode, captionsRecheck(now, published), 0)
		return
	}
	text := string(vtt)
	if api.JSON(
		ctx,
		http.MethodPut,
		"/s/episodes/"+url.PathEscape(episode),
		p.UpdateEpisode{Transcript: &text},
		nil,
	) != nil {
		return
	}
	transcribed()
	_ = journal.captionsChecked(ctx, api.Config.APIOrigin, episode, time.Time{}, 0)
}

// addTranscripts adds the transcripts of the imported episodes still in the
// source that have none and are due, in playlist order, for at most
// transcriptPass. A rate limit stops it until the pause ends; other failures
// are reported and each episode is asked again later, without failing the
// sync.
func (r *syncRun) addTranscripts(ctx context.Context, inventory p.SyncInventory) {
	videos := r.presentOrder()
	checks, err := r.journal.captionChecks(ctx, r.origin)
	if err != nil {
		r.report.TranscriptErr = err
		return
	}
	due := dueTranscripts(inventory, videos, checks, r.engine.clock.Now())
	ask := func(episode p.SyncEpisode, id string) (bool, error) {
		return r.addTranscript(ctx, episode, id, checks[episode.Id].failures)
	}
	added, err := r.pacedPass(ctx, TranscriptPass(), due, videos, transcriptPass, ask)
	r.report.Transcripts += added
	r.report.Chapters += int(r.described.Load())
	r.report.TranscriptErr = err
}

// presentOrder is where each video still in the source is in it, by URL.
func (r *syncRun) presentOrder() map[string]int {
	videos := make(map[string]int, len(r.snapshot.Present))
	for index, video := range r.snapshot.Present {
		videos[video.URL()] = index
	}
	return videos
}

// pacedPass asks YouTube about each due episode's video, in turns of this
// computer's caption pace, for at most pass, and returns how many episodes
// gained something. A rate limit stops it until the pause ends; other
// failures are joined in its error. While it runs, the show's Pass of kind
// counts the episodes asked.
func (r *syncRun) pacedPass(
	ctx context.Context,
	kind PassKind,
	due []p.SyncEpisode,
	videos map[string]int,
	pass time.Duration,
	ask func(episode p.SyncEpisode, id string) (bool, error),
) (int, error) {
	if len(due) == 0 {
		return 0, nil
	}
	r.engine.Downloads.changePass(r.slug, func(running *Pass) bool {
		*running = Pass{Kind: kind, Total: len(due)}
		return true
	})
	defer r.engine.Downloads.changePass(r.slug, func(*Pass) bool { return false })
	deadline := r.engine.clock.Now().Add(pass)
	var group errgroup.Group
	group.SetLimit(transcriptWorkers)
	var outcome transcriptOutcome
	for _, episode := range due {
		if outcome.stopped() || ctx.Err() != nil || !r.engine.clock.Now().Before(deadline) {
			break
		}
		if err := r.engine.captionTurn(ctx, r.journal); err != nil {
			outcome.fail(ctx, err)
			break
		}
		video := r.snapshot.Present[videos[episode.SourceUrl]]
		group.Go(func() error {
			added, err := ask(episode, video.ID)
			r.engine.Downloads.changePass(r.slug, func(running *Pass) bool { running.Done++; return true })
			if err != nil {
				outcome.fail(ctx, fmt.Errorf("%s: %w", episode.SourceUrl, err))
			}
			if added {
				outcome.add()
			}
			return nil
		})
	}
	_ = group.Wait()
	return outcome.added, outcome.err()
}

// transcriptOutcome gathers what a pass filled in and what failed; a rate
// limit stops the pass.
type transcriptOutcome struct {
	mu       sync.Mutex
	added    int
	failures []error
	limited  error
}

func (o *transcriptOutcome) fail(ctx context.Context, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case ctx.Err() != nil:
	case errors.Is(err, ErrRateLimited):
		o.limited = cmp.Or(o.limited, err)
	default:
		o.failures = append(o.failures, err)
	}
}

func (o *transcriptOutcome) add() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.added++
}

func (o *transcriptOutcome) stopped() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.limited != nil
}

func (o *transcriptOutcome) err() error {
	return errors.Join(append(o.failures, o.limited)...)
}

// addTranscript asks YouTube for the episode's captions, in a turn the caller
// took, and publishes them. Only a failure that is not a rate limit counts
// against the episode.
func (r *syncRun) addTranscript(
	ctx context.Context,
	episode p.SyncEpisode,
	id string,
	failures int,
) (bool, error) {
	vtt, info, err := r.youtube.transcript(ctx, id, r.before.Show.Language)
	r.engine.captionAnswered(ctx, r.journal, err)
	published, _ := mediaPublication(info, "")
	r.addCreatorChapters(ctx, episode, info.BasicInfo.ShortDescription)
	if err == nil && vtt != "" {
		err = r.api.JSON(
			ctx,
			http.MethodPut,
			"/s/episodes/"+url.PathEscape(episode.Id),
			p.UpdateEpisode{Transcript: &vtt},
			nil,
		)
	}
	now := r.engine.clock.Now()
	switch {
	case errors.Is(err, ErrRateLimited) || ctx.Err() != nil:
		return false, err
	case err != nil:
		failures++
		_ = r.journal.captionsChecked(ctx, r.origin, episode.Id, now.Add(captionRetry(failures)), failures)
		return false, err
	case vtt == "":
		return false, r.journal.captionsChecked(ctx, r.origin, episode.Id, captionsRecheck(now, published), 0)
	}
	return true, r.journal.captionsChecked(ctx, r.origin, episode.Id, time.Time{}, 0)
}

// transcript is the WebVTT of what the video says, or "" when it has no track
// of that, from one player request as the session's playback client, and
// that player response. A video YouTube does not play counts as a failure,
// asked again later.
func (yt *YouTube) transcript(ctx context.Context, id, language string) (string, youtubei.VideoInfo, error) {
	info, reason, err := yt.playerInfo(ctx, id, yt.playbackClient)
	if err != nil {
		return "", info, err
	}
	if reason != "" {
		return "", info, errors.New(reason)
	}
	track, ok := spokenCaptionTrack(info, language)
	if !ok {
		return "", info, nil
	}
	vtt, err := yt.captionTrackTranscript(ctx, track)
	return vtt, info, err
}

// captionTrackTranscript is the track's WebVTT, or "" when it has no cues or
// exceeds the API's limit.
func (yt *YouTube) captionTrackTranscript(ctx context.Context, track youtubei.CaptionTrack) (string, error) {
	status, text, err := yt.engine.CaptionText(ctx, track, "json3")
	switch {
	case err != nil:
		return "", err
	case status == http.StatusTooManyRequests:
		return "", fmt.Errorf("%w: captions", ErrRateLimited)
	case status != http.StatusOK:
		return "", fmt.Errorf("YouTube captions answered HTTP %d", status)
	case text == "":
		return "", errors.New("YouTube sent no captions")
	}
	vtt, err := json3WebVTT([]byte(text))
	if err != nil || len(vtt) > maximumTranscriptBytes {
		return "", err
	}
	return vtt, nil
}

// spokenCaptionTrack picks the track of what is said in the video's original
// language, its captioner's before YouTube's speech recognition. That
// language is the default audio track's when YouTube lists audio tracks (a
// dubbed video), else the only speech recognition track's, else the show's.
// A track in another language is a translation or a dub, not a transcript.
// With no language known, the first captioner's track is.
func spokenCaptionTrack(info youtubei.VideoInfo, language string) (youtubei.CaptionTrack, bool) {
	usable := slices.DeleteFunc(slices.Clone(info.Captions), func(track youtubei.CaptionTrack) bool {
		address, err := url.Parse(track.BaseURL)
		// Forced-narrative tracks caption only what is not otherwise understood.
		return err != nil || track.BaseURL == "" || address.Query().Has("tlang") || track.Kind == "frc"
	})
	recognized := slices.DeleteFunc(slices.Clone(usable), func(track youtubei.CaptionTrack) bool {
		return track.Kind != speechRecognition
	})
	spoken := spokenLanguage(info.Formats, recognized, language)
	for _, track := range usable {
		if track.Kind != speechRecognition && (spoken == "" || baseLanguage(track.LanguageCode) == spoken) {
			return track, true
		}
	}
	for _, track := range recognized {
		if baseLanguage(track.LanguageCode) == spoken {
			return track, true
		}
	}
	return youtubei.CaptionTrack{}, false
}

// spokenLanguage is the language of what the video's speakers say: its
// original audio's, else its only speech recognition track's, else the show's.
func spokenLanguage(formats []youtubei.Format, recognized []youtubei.CaptionTrack, show string) string {
	spoken := originalAudioLanguage(formats)
	if spoken == "" && len(recognized) == 1 {
		spoken = baseLanguage(recognized[0].LanguageCode)
	}
	return cmp.Or(spoken, baseLanguage(show))
}

// originalAudioLanguage is the language of a video's original audio when
// YouTube lists its audio tracks: the default track's ID starts with it, as
// "en" of "en.4". It is "" for a video of one undescribed audio track.
func originalAudioLanguage(formats []youtubei.Format) string {
	for _, format := range formats {
		if format.AudioTrack != nil && format.AudioTrack.AudioIsDefault {
			language, _, _ := strings.Cut(format.AudioTrack.ID, ".")
			if language = baseLanguage(language); language != "und" {
				return language
			}
		}
	}
	return ""
}

// baseLanguage is "en" of "en-US", "en_GB" or "EN".
func baseLanguage(language string) string {
	base, _, _ := strings.Cut(strings.ReplaceAll(language, "_", "-"), "-")
	return strings.ToLower(strings.TrimSpace(base))
}

// captionsRecheck is when to ask again for the captions of a video that has
// none: speech recognition usually follows an upload within hours, sometimes
// days; a captioner may add a track to an old video, rarely.
func captionsRecheck(now, published time.Time) time.Time {
	age := now.Sub(published)
	switch {
	case published.IsZero():
		return now.Add(recheckUndated)
	case age < captionsFresh:
		return now.Add(recheckFresh)
	case age < captionsRecent:
		return now.Add(recheckRecent)
	default:
		return now.Add(recheckOld)
	}
}

// captionRetry is how long an episode whose captions failed waits: an hour,
// tripling with each consecutive failure, up to a week.
func captionRetry(failures int) time.Duration {
	wait := captionRetry1st
	for range failures - 1 {
		if wait >= captionRetryMost {
			break
		}
		wait *= captionRetryRate
	}
	return min(wait, captionRetryMost)
}

// dueTranscripts are the imported episodes of present videos that have no
// transcript and are due to be asked, in playlist order.
func dueTranscripts(
	inventory p.SyncInventory,
	videos map[string]int,
	checks map[string]captionCheck,
	now time.Time,
) []p.SyncEpisode {
	var due []p.SyncEpisode
	for _, episode := range inventory.Episodes {
		_, present := videos[episode.SourceUrl]
		check, checked := checks[episode.Id]
		if present && episode.Imported && !episode.Transcript && (!checked || check.due(now)) {
			due = append(due, episode)
		}
	}
	slices.SortFunc(due, func(a, b p.SyncEpisode) int {
		return cmp.Compare(videos[a.SourceUrl], videos[b.SourceUrl])
	})
	return due
}

// json3WebVTT writes YouTube's json3 captions as WebVTT, a cue per line.
// Speech recognition keeps a line up while the next one is said; here each
// ends as the next begins. Its appended line breaks and empty lines are no
// cues.
func json3WebVTT(raw []byte) (string, error) {
	var captions struct {
		Events []struct {
			Start    int64 `json:"tStartMs"`
			Duration int64 `json:"dDurationMs"`
			Append   int   `json:"aAppend"`
			Segments []struct {
				Text string `json:"utf8"`
			} `json:"segs"`
		} `json:"events"`
	}
	if err := json.Unmarshal(raw, &captions); err != nil {
		return "", fmt.Errorf("read YouTube captions: %w", err)
	}
	type cue struct {
		start, end int64
		text       string
	}
	var cues []cue
	for _, event := range captions.Events {
		var text strings.Builder
		for _, segment := range event.Segments {
			text.WriteString(segment.Text)
		}
		if lines := captionLines(text.String()); event.Append == 0 && lines != "" {
			cues = append(cues, cue{
				start: max(event.Start, 0),
				end:   max(event.Start, 0) + max(event.Duration, 0),
				text:  lines,
			})
		}
	}
	slices.SortStableFunc(cues, func(a, b cue) int { return cmp.Compare(a.start, b.start) })
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	var vtt strings.Builder
	vtt.WriteString("WEBVTT\n")
	for index, current := range cues {
		if index+1 < len(cues) && cues[index+1].start > current.start {
			current.end = min(current.end, cues[index+1].start)
		}
		current.end = max(current.end, current.start+1)
		fmt.Fprintf(
			&vtt,
			"\n%s --> %s\n%s\n",
			vttTime(current.start),
			vttTime(current.end),
			escape.Replace(current.text),
		)
	}
	if len(cues) == 0 {
		return "", nil
	}
	return vtt.String(), nil
}

// captionLines is a caption's text without its empty lines, each line's
// spaces collapsed.
func captionLines(text string) string {
	var lines []string
	for line := range strings.Lines(strings.ReplaceAll(text, "\x00", "")) {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func vttTime(milliseconds int64) string {
	at := time.Duration(milliseconds) * time.Millisecond
	return fmt.Sprintf(
		"%02d:%02d:%02d.%03d",
		at/time.Hour,
		at%time.Hour/time.Minute,
		at%time.Minute/time.Second,
		at%time.Second/time.Millisecond,
	)
}

// captionCheck is when this computer asks next for an episode's captions or
// chapters: never again (zero) once it added them, how many times in a row
// asking failed, and, for chapters, when the video was published, if known.
type captionCheck struct {
	next, published time.Time
	failures        int
	asked           bool
}

func (check captionCheck) due(now time.Time) bool {
	return !check.asked || (!check.next.IsZero() && !now.Before(check.next))
}

// captionChecks are the origin's episodes this computer has asked captions for.
func (db *Database) captionChecks(ctx context.Context, origin string) (map[string]captionCheck, error) {
	rows, err := db.readers.QueryContext(
		context.WithoutCancel(ctx),
		"SELECT episode_id, next_at, failures FROM caption_checks WHERE origin IS ?",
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

// captionsChecked records when to ask next for the episode's captions: never
// when next is zero.
func (db *Database) captionsChecked(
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
		"INSERT INTO caption_checks VALUES (?,?,?,?) ON CONFLICT DO UPDATE SET "+
			"next_at=excluded.next_at, failures=excluded.failures",
		origin,
		episode,
		at,
		failures,
	)
	return err
}

func (db *Database) captionPace(ctx context.Context) (captionPaceState, error) {
	var state captionPaceState
	var interval, paused, limited int64
	err := db.readers.QueryRowContext(
		context.WithoutCancel(ctx),
		"SELECT interval_ms, paused_until, limited_at, strikes FROM caption_pace WHERE id = 1",
	).Scan(&interval, &paused, &limited, &state.strikes)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.interval = time.Duration(interval) * time.Millisecond
	state.pausedUntil, state.limitedAt = time.UnixMilli(paused), time.UnixMilli(limited)
	return state, nil
}

func (db *Database) saveCaptionPace(ctx context.Context, state captionPaceState) error {
	_, err := db.writer.ExecContext(
		context.WithoutCancel(ctx),
		"INSERT INTO caption_pace VALUES (1,?,?,?,?) ON CONFLICT DO UPDATE SET "+
			"interval_ms=excluded.interval_ms, paused_until=excluded.paused_until, "+
			"limited_at=excluded.limited_at, strikes=excluded.strikes",
		state.interval.Milliseconds(),
		state.pausedUntil.UTC().UnixMilli(),
		state.limitedAt.UTC().UnixMilli(),
		state.strikes,
	)
	return err
}
