package syncengine

import (
	"fmt"
	"testing"
	"time"

	"github.com/jonboulle/clockwork"
)

// An hourly sync usually brings one new episode, whose stages follow each
// other: the last one begins when the sync is nearly over, so a time that
// waited for every stage to be measured would hardly ever be shown.
func TestTimeLeftIsToldFromTheStartAndFollowsTheSpeed(t *testing.T) {
	t.Parallel()
	clock := clockwork.NewFakeClock()
	manager := newDownloadManager(clock)
	length := int64(2 * 60 * 60)
	video := Video{ID: "new", DurationSeconds: &length}
	id := manager.enqueue("show", "Show", []Video{video}, nil, false, true)[0]
	between := func(moment string, least, most time.Duration) {
		t.Helper()
		if left := manager.Outlooks()["show"].Left; left < least || left > most {
			t.Fatalf("%s: %s left, want %s to %s", moment, left, least, most)
		}
	}
	// work takes a stage from one share to another at an even speed.
	work := func(stage Stage, from, to float64, takes time.Duration) {
		t.Helper()
		release, err := manager.acquireStage(t.Context(), id, stage)
		requireNoError(t, err)
		seconds := int(takes.Seconds())
		for second := 1; second <= seconds; second++ {
			clock.Advance(time.Second)
			manager.advance(id, stage, from+(to-from)*float64(second)/float64(seconds))
		}
		release(nil)
	}

	between("queued", time.Minute, 2*time.Hour)
	work(DownloadStage(), 0, 0.1, 10*time.Second)
	between("a fast download", time.Minute, time.Hour)
	work(DownloadStage(), 0.1, 0.5, 40*time.Minute)
	between("a download that slowed down", time.Hour, 2*time.Hour)
	work(DownloadStage(), 0.5, 1, time.Minute)
	// The time behind another podcast's episodes is not this one's speed.
	manager.update(id, func(item *Download) { item.Phase = WaitingToPrepare() })
	for range 600 {
		clock.Advance(time.Second)
		manager.update(id, func(*Download) {})
	}
	between("waiting to prepare", 10*time.Minute, time.Hour)
	work(PrepareStage(), 0, 0.5, 5*time.Minute)
	between("half prepared", 5*time.Minute, 30*time.Minute)
	work(PrepareStage(), 0.5, 1, 5*time.Minute)
	work(UploadStage(), 0, 0.5, 2*time.Minute)
	between("half uploaded", time.Minute, 4*time.Minute)
}

// YouTube tells no length for a playlist's Shorts. A hundred of them are about
// two hours of video, not the two days that as many videos could be.
func TestShortsOfUnknownLengthAreCountedAsShort(t *testing.T) {
	t.Parallel()
	manager := newDownloadManager(clockwork.NewFakeClock())
	shorts := make([]Video, 100)
	for i := range shorts {
		shorts[i] = Video{ID: fmt.Sprintf("short-%d", i), Short: true}
	}
	manager.enqueue("show", "Show", shorts, nil, false, true)
	if left := manager.Outlooks()["show"].Left; left < time.Minute || left > 2*time.Hour {
		t.Fatalf("%s left for a hundred Shorts", left)
	}
}
