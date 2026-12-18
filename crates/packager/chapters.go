package packager

import (
	"slices"
	"time"
	"unicode/utf8"

	a "github.com/asticode/go-astiav"
)

// bakedChapterTitleBytes is as much of a title as Nero's chpl box keeps.
const bakedChapterTitleBytes = 255

// Chapter is a chapter to bake into prepared media.
type Chapter struct {
	Start time.Duration
	Title string
}

// addChapters marks chapters on an MP4 output before its header: the
// muxer writes them as a QuickTime chapter track and a chpl box. Each ends
// where the next starts, the last where the media does; ones starting past
// its end are left out.
func addChapters(out *mediaOutput, chapters []Chapter, duration time.Duration) error {
	chapters = slices.DeleteFunc(slices.Clone(chapters), func(chapter Chapter) bool {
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
