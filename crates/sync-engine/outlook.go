package syncengine

import (
	"math"
	"time"
)

// An import downloads, prepares and uploads many episodes at once, each stage
// at its own speed, and preparing alone sets most video imports' pace. How far
// a sync has come weighs every episode by its length and every stage by the
// time it usually takes. The time left is a guess from the first moment, at
// the speeds the stages usually have, and follows the speeds this sync measures
// as they come in: the slowest stage decides it.

const (
	// paceHalfLife is how fast a stage's older speed stops counting.
	paceHalfLife = 3 * time.Minute
	// paceUsual is how long a stage runs before its own speed counts for more
	// than the usual one.
	paceUsual = 5 * time.Second
	// unknownEpisodeSeconds stands in for the length of an episode YouTube
	// has not told yet.
	unknownEpisodeSeconds = 30 * 60
	// unknownShortSeconds does for a Short, which lasts three minutes at most
	// and mostly under one.
	unknownShortSeconds = 60
)

// Outlook is how far a show's sync has come and how much longer it takes.
type Outlook struct {
	// Done is the share of the sync's work that is done, from 0 to 1.
	Done float64
	// Left is about how long the rest takes. It moves with the sync's speed.
	Left time.Duration
	// Receiving and Sending are the bytes per second the show's episodes are
	// downloading from YouTube and uploading to Listenbox.
	Receiving, Sending int64
}

// pace is how fast a show's episodes go through a stage: the seconds of media
// it finished, and the seconds it worked on any of them. Both fade together.
type pace struct{ work, busy float64 }

// needed is how many seconds a stage takes for left seconds of media, which
// usually take it usual. It counts as having run at that speed for paceUsual
// before this sync, so a stage nothing has timed yet has a speed too.
func (p pace) needed(left, usual float64) float64 {
	before := paceUsual.Seconds()
	return left * (p.busy + before) / (p.work + before*left/usual)
}

// seconds is the episode's length, which weighs it in its show's sync.
func (d Download) seconds() float64 {
	if d.DurationSeconds == nil || *d.DurationSeconds <= 0 {
		if d.short {
			return unknownShortSeconds
		}
		return unknownEpisodeSeconds
	}
	return float64(*d.DurationSeconds)
}

// weights are the parts of an episode's import its stages usually take: a
// video's encoding outweighs both transfers, an audio episode is only copied.
//
//nolint:mnd // Each is a set of parts of one whole.
func (d Download) weights() StageShares {
	if d.audio {
		return StageShares{Download: 0.5, Prepare: 0.1, Upload: 0.4}
	}
	return StageShares{Download: 0.2, Prepare: 0.5, Upload: 0.3}
}

// unfinished is whether this sync still has the episode's import to do. One
// put off to the next sync keeps the reason it was.
func (d Download) unfinished() bool {
	return d.Phase.Active() || d.Phase == Queued() && d.Reason == ""
}

// usually is how long an episode's import takes for each second of its media,
// all stages together: a video is often encoded, an audio episode only copied.
//
//nolint:mnd // Measured on real imports.
func (d Download) usually() float64 {
	if d.audio {
		return 0.02
	}
	return 0.33
}

// stage is the one working on the episode, or false when none is. An episode
// waiting for its turn, maybe behind another show's, says nothing of its speed.
func (d Download) stage() (Stage, bool) {
	switch d.Phase {
	case Resolving(), Downloading():
		return DownloadStage(), true
	case Preparing():
		return PrepareStage(), true
	case Uploading(), Publishing():
		return UploadStage(), true
	default:
		return Stage{}, false
	}
}

// beginStream starts the download of one of an episode's streams.
func (m *DownloadManager) beginStream(id string, span streamSpan) {
	m.update(id, func(item *Download) {
		item.stream = span
		item.Total, item.Received, item.Ranges = 0, 0, nil
		item.segments, item.segmentsDone = 0, 0
		item.Shares.Download = span.from
	})
}

// advance moves an episode's stage on to share, by work done now.
func (m *DownloadManager) advance(id string, stage Stage, share float64) {
	m.update(id, func(item *Download) { m.advanceLocked(item, stage, share, true) })
}

// advanceLocked sets a stage's share. Only work done now counts toward the
// stage's speed: what an earlier attempt saved is found again at once.
func (m *DownloadManager) advanceLocked(item *Download, stage Stage, share float64, worked bool) {
	current := item.Shares.of(stage)
	share = min(max(share, 0), 1)
	if worked && share > *current {
		paces := m.paces[item.SourceID]
		if paces == nil {
			paces = new([stageCount]pace)
			m.paces[item.SourceID] = paces
		}
		paces[stage.index].work += (share - *current) * item.seconds()
	}
	*current = share
}

func (m *DownloadManager) samplePacesLocked(elapsed time.Duration) {
	fade := math.Exp2(-elapsed.Seconds() / paceHalfLife.Seconds())
	sampled := make(map[string]*[stageCount]bool)
	for _, item := range m.items {
		stage, busy := item.stage()
		paces := m.paces[item.SourceID]
		if !busy || paces == nil {
			continue
		}
		seen := sampled[item.SourceID]
		if seen == nil {
			seen = new([stageCount]bool)
			sampled[item.SourceID] = seen
		}
		if seen[stage.index] {
			continue
		}
		seen[stage.index] = true
		pace := &paces[stage.index]
		pace.work *= fade
		pace.busy = pace.busy*fade + elapsed.Seconds()
	}
}

// Outlooks is each show's outlook, for the shows whose sync has episodes to
// import.
func (m *DownloadManager) Outlooks() map[string]Outlook {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Now()
	sums := make(map[string]*outlookSum)
	for _, item := range m.items {
		if item.Earlier {
			continue
		}
		sum := sums[item.SourceID]
		if sum == nil {
			sum = new(outlookSum)
			sums[item.SourceID] = sum
		}
		sum.add(item, now)
	}
	outlooks := make(map[string]Outlook, len(sums))
	for show, sum := range sums {
		outlooks[show] = sum.outlook(m.paces[show])
	}
	return outlooks
}

// outlookSum adds up a show's episodes, in seconds of media.
type outlookSum struct {
	total, done float64
	left        [stageCount]float64
	// usual is the seconds each stage usually takes for left.
	usual              [stageCount]float64
	unfinished         int
	receiving, sending int64
}

func (sum *outlookSum) add(item Download, now time.Time) {
	seconds := item.seconds()
	sum.total += seconds
	if !item.unfinished() {
		sum.done += seconds
		return
	}
	sum.unfinished++
	weights := item.weights()
	for _, stage := range []Stage{DownloadStage(), PrepareStage(), UploadStage()} {
		share := *item.Shares.of(stage)
		sum.done += seconds * share * *weights.of(stage)
		sum.left[stage.index] += seconds * (1 - share)
		sum.usual[stage.index] += seconds * (1 - share) * *weights.of(stage) * item.usually()
	}
	switch item.Phase {
	case Downloading():
		sum.receiving += item.BytesPerSecond(now)
	case Uploading():
		sum.sending += item.BytesPerSecond(now)
	}
}

func (sum *outlookSum) outlook(paces *[stageCount]pace) Outlook {
	outlook := Outlook{Done: sum.done / sum.total, Receiving: sum.receiving, Sending: sum.sending}
	if paces == nil {
		paces = new([stageCount]pace)
	}
	slowest, all := 0.0, 0.0
	for index, left := range sum.left {
		if left <= 0 {
			continue
		}
		needed := paces[index].needed(left, sum.usual[index])
		slowest = max(slowest, needed)
		all += needed
	}
	if sum.unfinished > 0 {
		// The stages overlap across episodes, so the slowest decides, but each
		// episode still goes through the others before or after it.
		seconds := slowest + (all-slowest)/float64(sum.unfinished)
		outlook.Left = time.Duration(seconds * float64(time.Second))
	}
	return outlook
}
