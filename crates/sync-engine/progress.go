package syncengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jonboulle/clockwork"
)

// Transfer totals use decimal units. Both sides share the unit the whole
// transfer needs, so "980.0 MB / 1.20 GB" never appears.
const (
	megabyte = 1e6
	gigabyte = 1e9
)

// TransferTotals formats sent and total bytes in MB, or in GB once the total
// reaches one gigabyte, with two decimals there so progress keeps moving.
func TransferTotals(sent, total int64) string {
	if total >= gigabyte {
		return fmt.Sprintf("%.2f / %.2f GB", float64(sent)/gigabyte, float64(total)/gigabyte)
	}
	return fmt.Sprintf("%.1f / %.1f MB", float64(sent)/megabyte, float64(total)/megabyte)
}

// TransferSpeed formats bytes per second in MB/s, with a decimal under ten.
func TransferSpeed(perSecond int64) string {
	speed := float64(perSecond) / megabyte
	const wholeFrom = 10
	if speed < wholeFrom {
		return fmt.Sprintf("%.1f MB/s", speed)
	}
	return fmt.Sprintf("%.0f MB/s", speed)
}

type Phase struct{ value string }

const (
	phaseQueued         = "queued"
	phaseDownloading    = "downloading"
	phasePreparing      = "preparing"
	phaseUploading      = "uploading"
	phasePublishing     = "publishing"
	phaseRetrying       = "retrying"
	phaseComplete       = "complete"
	phaseSkipped        = "skipped"
	phaseFailed         = "failed"
	phaseResolving      = "resolving"
	phaseWaitingPrepare = "waiting_to_prepare"
	phaseWaitingUpload  = "waiting_to_upload"
)

const (
	mediaStage        = 2
	networkStageCount = 2
	stageCount        = 3
)

func Queued() Phase           { return Phase{phaseQueued} }
func Downloading() Phase      { return Phase{phaseDownloading} }
func Preparing() Phase        { return Phase{phasePreparing} }
func Uploading() Phase        { return Phase{phaseUploading} }
func Publishing() Phase       { return Phase{phasePublishing} }
func Retrying() Phase         { return Phase{phaseRetrying} }
func Complete() Phase         { return Phase{phaseComplete} }
func Skipped() Phase          { return Phase{phaseSkipped} }
func Failed() Phase           { return Phase{phaseFailed} }
func Resolving() Phase        { return Phase{phaseResolving} }
func WaitingToPrepare() Phase { return Phase{phaseWaitingPrepare} }
func WaitingToUpload() Phase  { return Phase{phaseWaitingUpload} }
func NewPhaseFromValue(value string) (Phase, error) {
	if !slices.Contains(
		[]string{
			phaseQueued,
			phaseDownloading,
			phasePreparing,
			phaseUploading,
			phasePublishing,
			phaseRetrying,
			phaseComplete,
			phaseSkipped,
			phaseFailed,
			phaseResolving,
			phaseWaitingPrepare,
			phaseWaitingUpload,
		},
		value,
	) {
		return Phase{}, fmt.Errorf("invalid phase %q", value)
	}
	return Phase{value}, nil
}
func (p Phase) String() string { return p.value }
func (p Phase) Active() bool {
	return p.value != "" && p != Complete() && p != Skipped() && p != Failed() && p != Queued()
}

// StageShares is how much of each stage of its import an episode is through,
// from 0 to 1. A stage keeps its share while the episode waits, is paused or
// is retried, so it never shows less than what is saved.
type StageShares struct{ Download, Prepare, Upload float64 }

func (s *StageShares) of(stage Stage) *float64 {
	switch stage {
	case UploadStage():
		return &s.Upload
	case PrepareStage():
		return &s.Prepare
	default:
		return &s.Download
	}
}

type Download struct {
	ID, SourceID, SourceTitle, SourceURL, Title string
	DurationSeconds                             *int64
	Position                                    *int64
	Phase                                       Phase
	Reason, Error                               string
	Attempt                                     int
	Received, Total, Uploaded, UploadTotal      int64
	Started                                     time.Time
	Ranges                                      []ByteRange
	Shares                                      StageShares
	// Earlier is an episode a finished sync imported before this one began:
	// none of this sync's work.
	Earlier bool
	rate    trafficRate
	// audio is an audio podcast's episode, which takes no video encoding.
	audio bool
	// short is a YouTube Short, whose length its playlist does not tell.
	short  bool
	stream streamSpan
	// segments counts a post-live stream's segments, whose bytes are unknown
	// until they arrive, and segmentsDone those that have.
	segments, segmentsDone int64
}

// streamSpan is the part of the download stage that the stream being
// downloaded fills: a video's picture and its audio come one after the other.
type streamSpan struct{ from, width float64 }

type trafficRate struct {
	since, lastProgress time.Time
	bytes, perSecond    int64
}

func (r *trafficRate) record(bytes int64, now time.Time) {
	if r.since.IsZero() {
		r.since = now
	}
	r.bytes += bytes
	if bytes > 0 {
		r.lastProgress = now
	}
	if elapsed := now.Sub(r.since); elapsed >= time.Second {
		r.perSecond = int64(float64(r.bytes) / elapsed.Seconds())
		r.bytes = 0
		r.since = now
	}
}

func (r *trafficRate) current(now time.Time) int64 {
	if now.Sub(r.lastProgress) >= 3*time.Second {
		return 0
	}
	return r.perSecond
}
func (d Download) BytesPerSecond(now time.Time) int64 { return d.rate.current(now) }

// downloaded is the download stage's share, from what the current stream has.
func (d Download) downloaded() float64 {
	share := 0.0
	switch {
	case d.Total > 0:
		share = float64(d.Received) / float64(d.Total)
	case d.segments > 0:
		share = float64(d.segmentsDone) / float64(d.segments)
	}
	return d.stream.from + d.stream.width*share
}

// leaveWaiting puts an unfinished episode off to the next sync, not failed.
func leaveWaiting(item *Download) {
	item.Phase, item.Error = Queued(), ""
	if item.Shares.Prepare < 1 {
		// An encode cut short starts over.
		item.Shares.Prepare = 0
	}
}

// sentUnpublished is as far as an upload gets on bytes alone: Listenbox still
// has to publish the episode.
const sentUnpublished = 0.99

// sent is the upload stage's share.
func (d Download) sent() float64 {
	if d.UploadTotal <= 0 {
		return 0
	}
	return min(float64(d.Uploaded)/float64(d.UploadTotal), sentUnpublished)
}

type ByteRange struct {
	Start, End, Received int64
	Complete             bool
}

// Pass is a show's sync asking YouTube about its imported episodes after
// their media: Done of the Total episodes due. It can stop before Total, at
// its time bound or a rate limit; the next sync asks about the rest.
type Pass struct {
	Kind        PassKind
	Done, Total int
}

// PassKind is what a pass adds to the episodes it asks about.
type PassKind struct{ value string }

func TranscriptPass() PassKind { return PassKind{"transcripts"} }
func ChapterPass() PassKind    { return PassKind{"chapters"} }

type DownloadManager struct {
	mu                        sync.Mutex
	items                     map[string]Download
	passes                    map[string]Pass
	paces                     map[string]*[stageCount]pace
	Changed                   func()
	changed                   chan struct{}
	adaptive                  networkLimits
	active, waiting           [3]int
	bytes                     [2]int64
	failed, populationChanged [2]bool
	sampledAt                 time.Time
	clock                     clockwork.Clock
}

func NewDownloadManager() *DownloadManager { return newDownloadManager(clockwork.NewRealClock()) }
func newDownloadManager(clock clockwork.Clock) *DownloadManager {
	return &DownloadManager{
		items:     make(map[string]Download),
		passes:    make(map[string]Pass),
		paces:     make(map[string]*[stageCount]pace),
		changed:   make(chan struct{}),
		adaptive:  newNetworkLimits(),
		clock:     clock,
		sampledAt: clock.Now(),
	}
}

func (m *DownloadManager) Changes() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changed
}

func (m *DownloadManager) Snapshot() []Download {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]Download, 0, len(m.items))
	for _, item := range m.items {
		item.Ranges = slices.Clone(item.Ranges)
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b Download) int {
		if a.SourceID != b.SourceID {
			return compare(a.SourceID, b.SourceID)
		}
		if a.Position != nil && b.Position != nil {
			return int(*a.Position - *b.Position)
		}
		return compare(a.SourceURL, b.SourceURL)
	})
	return items
}

func (m *DownloadManager) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items = make(map[string]Download)
	m.paces = make(map[string]*[stageCount]pace)
}

// Passes is the pass each show's sync is running, by show.
func (m *DownloadManager) Passes() map[string]Pass {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.passes)
}

func (m *DownloadManager) Limits() (int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.adaptive.directions[0].limit, m.adaptive.directions[1].limit
}

// changePass applies change to show's running pass; a false return ends it.
func (m *DownloadManager) changePass(show string, change func(*Pass) bool) {
	m.mu.Lock()
	pass := m.passes[show]
	if change(&pass) {
		m.passes[show] = pass
	} else {
		delete(m.passes, show)
	}
	m.signalLocked()
	notify := m.Changed
	m.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (m *DownloadManager) signalLocked() { close(m.changed); m.changed = make(chan struct{}) }

func compare(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func (m *DownloadManager) update(id string, change func(*Download)) {
	m.mu.Lock()
	item := m.items[id]
	change(&item)
	m.items[id] = item
	m.sampleLocked()
	m.signalLocked()
	notify := m.Changed
	m.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// enqueue lists a sync's videos. finished is whether an earlier sync finished:
// until one has, the episodes a stopped import left behind are part of it.
func (m *DownloadManager) enqueue(
	show, title string,
	videos []Video,
	existing map[string]bool,
	audio, finished bool,
) []string {
	var additions []string
	for i, video := range videos {
		id := show + "/" + video.ID
		position := int64(i)
		phase := Queued()
		if existing[video.URL()] {
			phase = Complete()
		} else {
			additions = append(additions, id)
		}
		m.update(id, func(item *Download) {
			now := m.clock.Now()
			shares := item.Shares
			if phase == Complete() {
				shares = StageShares{Download: 1, Prepare: 1, Upload: 1}
			} else if item.Phase == Complete() {
				shares = StageShares{}
			}
			*item = Download{
				ID:              id,
				SourceID:        show,
				SourceTitle:     title,
				SourceURL:       video.URL(),
				Title:           video.Title,
				DurationSeconds: video.DurationSeconds,
				Position:        &position,
				Phase:           phase,
				Started:         now,
				Shares:          shares,
				Earlier:         phase == Complete() && finished,
				audio:           audio,
				short:           video.Short,
				rate:            trafficRate{since: now, lastProgress: now},
			}
		})
	}
	return additions
}

func (m *DownloadManager) rangeProgress(id string, start, received int64, complete, network bool) {
	m.mu.Lock()
	item := m.items[id]
	for i, r := range item.Ranges {
		if r.Start == start {
			received = min(received, r.End-r.Start+1)
			if network {
				m.bytes[0] += max(0, received-r.Received)
				item.rate.record(max(0, received-r.Received), m.clock.Now())
			}
			item.Received += received - r.Received
			item.Ranges[i].Received = received
			item.Ranges[i].Complete = complete
			m.advanceLocked(&item, DownloadStage(), item.downloaded(), network)
			break
		}
	}
	m.items[id] = item
	m.sampleLocked()
	m.signalLocked()
	notify := m.Changed
	m.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// streamProgress counts one segment of a post-live recording, whose length is
// unknown until it finishes.
func (m *DownloadManager) streamProgress(id string, received int64, network bool) {
	m.mu.Lock()
	item := m.items[id]
	if network {
		m.bytes[0] += received
		item.rate.record(received, m.clock.Now())
	}
	item.Received += received
	item.segmentsDone++
	m.advanceLocked(&item, DownloadStage(), item.downloaded(), network)
	m.items[id] = item
	m.sampleLocked()
	m.signalLocked()
	notify := m.Changed
	m.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (m *DownloadManager) uploadProgress(id string, count int64) {
	m.mu.Lock()
	item := m.items[id]
	item.Uploaded = min(item.UploadTotal, item.Uploaded+count)
	item.rate.record(count, m.clock.Now())
	m.advanceLocked(&item, UploadStage(), item.sent(), true)
	m.items[id] = item
	m.bytes[1] += count
	m.sampleLocked()
	m.signalLocked()
	notify := m.Changed
	m.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (m *DownloadManager) sampleLocked() {
	now := m.clock.Now()
	elapsed := now.Sub(m.sampledAt)
	if elapsed < time.Second {
		return
	}
	var observations [2]observation
	for i := range observations {
		observations[i] = observation{
			rate:      float64(m.bytes[i]) / elapsed.Seconds(),
			active:    m.active[i],
			saturated: m.active[i] >= m.adaptive.directions[i].limit && m.waiting[i] > 0,
			stable:    !m.populationChanged[i],
			failed:    m.failed[i],
		}
	}
	m.adaptive.sample(observations)
	m.samplePacesLocked(elapsed)
	m.bytes = [2]int64{}
	m.failed = [2]bool{}
	m.populationChanged = [2]bool{}
	m.sampledAt = now
}

func (m *DownloadManager) sampleLoop(ctx context.Context) {
	ticker := m.clock.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.Chan():
			m.mu.Lock()
			m.sampleLocked()
			m.signalLocked()
			m.mu.Unlock()
		}
	}
}

type Stage struct{ index int }

func DownloadStage() Stage { return Stage{0} }
func UploadStage() Stage   { return Stage{1} }
func PrepareStage() Stage  { return Stage{2} }

func (m *DownloadManager) acquireStage(
	ctx context.Context,
	id string,
	stage Stage,
) (func(error), error) {
	index := stage.index
	m.mu.Lock()
	m.waiting[index]++
	waitingPhase := Queued()
	activePhase := Resolving()
	if index == 1 {
		waitingPhase, activePhase = WaitingToUpload(), Uploading()
	}
	if index == mediaStage {
		waitingPhase, activePhase = WaitingToPrepare(), Preparing()
	}
	item := m.items[id]
	item.Phase = waitingPhase
	m.items[id] = item
	m.signalLocked()
	for {
		if ctx.Err() != nil {
			m.waiting[index]--
			m.signalLocked()
			m.mu.Unlock()
			return nil, ctx.Err()
		}
		limit := 2
		if index < networkStageCount {
			limit = m.adaptive.directions[index].limit
		}
		if m.active[index] < limit {
			m.waiting[index]--
			m.active[index]++
			if index < networkStageCount {
				m.populationChanged[index] = true
			}
			item := m.items[id]
			item.Phase = activePhase
			m.items[id] = item
			m.signalLocked()
			m.mu.Unlock()
			return m.stageRelease(ctx, index), nil
		}
		changed := m.changed
		m.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		m.mu.Lock()
	}
}

func (m *DownloadManager) stageRelease(ctx context.Context, index int) func(error) {
	var once sync.Once
	return func(err error) {
		once.Do(func() {
			m.mu.Lock()
			m.active[index]--
			if index < networkStageCount {
				m.populationChanged[index] = true
				if err != nil && ctx.Err() == nil && retryable(err) {
					m.failed[index] = true
				}
			}
			m.sampleLocked()
			m.signalLocked()
			m.mu.Unlock()
		})
	}
}
