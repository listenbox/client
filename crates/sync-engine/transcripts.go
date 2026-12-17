package syncengine

// A video's YouTube captions become the transcript of its imported episode:
// the track of what is said, as its captioner wrote it, else as YouTube's
// speech recognition heard it, published as WebVTT through the episode update
// endpoint (Podcasting 2.0 <podcast:transcript>).
//
// An import reads the captions the playback response it downloads from lists,
// keeps the transcript beside the prepared media, so a resumed upload asks
// YouTube nothing, and publishes it with the episode. Later syncs fill in
// imported episodes that have none, with one player request as the session's
// playback client. A transcript the episode already has is never replaced, and
// one that was added and later cleared is not added again by this computer. A
// video with no such track is asked again a week later: speech recognition
// comes after upload.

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
	transcriptRecheck = 7 * 24 * time.Hour
	transcriptWorkers = 4
	// maximumTranscriptBytes is the API's limit for an episode transcript.
	maximumTranscriptBytes = 2_000_000
	speechRecognition      = "asr"
	// preparedTranscriptName is the transcript prepared with a package: empty
	// when the video has none.
	preparedTranscriptName = "transcript.vtt"
)

// prepareTranscript keeps the transcript of what the video says beside its
// prepared media, from the playback response the download used. When YouTube's
// captions fail it keeps none, and a later sync adds it.
func (t *videoImport) prepareTranscript(ctx context.Context, media *Media) {
	vtt, err := t.youtube.captionsTranscript(ctx, media.playback.Captions, t.language)
	if err != nil {
		return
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
	transcribed func(),
) {
	vtt, err := os.ReadFile(filepath.Join(directory, preparedTranscriptName))
	if episode == "" || err != nil {
		return
	}
	if len(vtt) > 0 {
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
	}
	_ = journal.transcriptChecked(ctx, api.Config.APIOrigin, episode, e.clock.Now(), len(vtt) > 0)
}

// addTranscripts adds the transcripts of the imported episodes still in the
// source that have none. Failures leave the episode for the next sync and are
// reported, without failing the sync.
func (r *syncRun) addTranscripts(ctx context.Context, inventory p.SyncInventory) {
	present := make(map[string]string, len(r.snapshot.Present))
	for _, video := range r.snapshot.Present {
		present[video.URL()] = video.ID
	}
	now := r.engine.clock.Now()
	var group errgroup.Group
	group.SetLimit(transcriptWorkers)
	var mu sync.Mutex
	var failures []error
	fail := func(err error) {
		if ctx.Err() == nil {
			mu.Lock()
			failures = append(failures, err)
			mu.Unlock()
		}
	}
	for _, episode := range inventory.Episodes {
		id, ok := present[episode.SourceUrl]
		if !ok || !episode.Imported || episode.Transcript {
			continue
		}
		due, err := r.journal.transcriptDue(ctx, r.origin, episode.Id, now)
		if err != nil {
			fail(err)
			break
		}
		if !due {
			continue
		}
		group.Go(func() error {
			added, err := r.addTranscript(ctx, episode, id, now)
			if err != nil {
				fail(fmt.Errorf("%s: %w", episode.SourceUrl, err))
				return nil
			}
			if added {
				mu.Lock()
				r.report.Transcripts++
				mu.Unlock()
			}
			return nil
		})
	}
	_ = group.Wait()
	r.report.TranscriptErr = errors.Join(failures...)
}

func (r *syncRun) addTranscript(
	ctx context.Context,
	episode p.SyncEpisode,
	id string,
	now time.Time,
) (bool, error) {
	vtt, err := r.youtube.transcript(ctx, id, r.before.Show.Language)
	if err != nil {
		return false, err
	}
	if vtt != "" {
		if err := r.api.JSON(
			ctx,
			http.MethodPut,
			"/s/episodes/"+url.PathEscape(episode.Id),
			p.UpdateEpisode{Transcript: &vtt},
			nil,
		); err != nil {
			return false, err
		}
	}
	return vtt != "", r.journal.transcriptChecked(ctx, r.origin, episode.Id, now, vtt != "")
}

// transcript is the WebVTT of what the video says, or "" when it has no track
// of that, from one player request as the session's playback client.
func (yt *YouTube) transcript(ctx context.Context, id, language string) (string, error) {
	info, reason, err := yt.playerInfo(ctx, id, yt.playbackClient)
	if err != nil || reason != "" {
		return "", err
	}
	return yt.captionsTranscript(ctx, info.Captions, language)
}

// captionsTranscript is the WebVTT of the track of what is said among the
// tracks a player response lists, or "" when there is none.
func (yt *YouTube) captionsTranscript(
	ctx context.Context,
	tracks []youtubei.CaptionTrack,
	language string,
) (string, error) {
	track, ok := spokenCaptionTrack(tracks, language)
	if !ok {
		return "", nil
	}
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

// spokenCaptionTrack picks the track of what is said: in the language speech
// recognition heard, else the show's, its captioner's before YouTube's own.
// A captioner's track in another language is a translation, not a
// transcript. With neither language known, the first captioner's track is.
func spokenCaptionTrack(tracks []youtubei.CaptionTrack, language string) (youtubei.CaptionTrack, bool) {
	usable := slices.DeleteFunc(slices.Clone(tracks), func(track youtubei.CaptionTrack) bool {
		address, err := url.Parse(track.BaseURL)
		// Forced-narrative tracks caption only what is not otherwise understood.
		return err != nil || track.BaseURL == "" || address.Query().Has("tlang") || track.Kind == "frc"
	})
	spoken := baseLanguage(language)
	recognized := slices.IndexFunc(usable, func(track youtubei.CaptionTrack) bool {
		return track.Kind == speechRecognition
	})
	if recognized >= 0 {
		spoken = baseLanguage(usable[recognized].LanguageCode)
	}
	for _, track := range usable {
		if track.Kind != speechRecognition && (spoken == "" || baseLanguage(track.LanguageCode) == spoken) {
			return track, true
		}
	}
	if recognized >= 0 {
		return usable[recognized], true
	}
	return youtubei.CaptionTrack{}, false
}

// baseLanguage is "en" of "en-US", "en_GB" or "EN".
func baseLanguage(language string) string {
	base, _, _ := strings.Cut(strings.ReplaceAll(language, "_", "-"), "-")
	return strings.ToLower(strings.TrimSpace(base))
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

// transcriptDue reports whether the episode's captions are to be asked for:
// never asked, or asked over a week ago and none were found.
func (db *Database) transcriptDue(ctx context.Context, origin, episode string, now time.Time) (bool, error) {
	var checked int64
	var added bool
	err := db.readers.QueryRowContext(
		context.WithoutCancel(ctx),
		"SELECT checked_at, added FROM transcript_checks WHERE origin IS ? AND episode_id IS ?",
		origin,
		episode,
	).Scan(&checked, &added)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return !added && now.Sub(time.UnixMilli(checked)) >= transcriptRecheck, nil
}

func (db *Database) transcriptChecked(
	ctx context.Context,
	origin, episode string,
	now time.Time,
	added bool,
) error {
	_, err := db.writer.ExecContext(
		context.WithoutCancel(ctx),
		"INSERT INTO transcript_checks VALUES (?,?,?,?) ON CONFLICT DO UPDATE SET "+
			"checked_at=excluded.checked_at, added=excluded.added",
		origin,
		episode,
		now.UTC().UnixMilli(),
		added,
	)
	return err
}
