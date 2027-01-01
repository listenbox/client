package packager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	a "github.com/asticode/go-astiav"
)

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mediaFixture(name string) string { return filepath.Join("tests", "fixtures", "media", name) }
func TestLinkedFfmpegConfigurationIsVisibleInCi(t *testing.T) {
	t.Parallel()
	configuration := FFmpegConfiguration()
	t.Log("FFmpeg configure:", configuration)
	for _, required := range []string{"--enable-static", "--disable-everything", "--disable-network", "--disable-debug"} {
		if !strings.Contains(configuration, required) {
			t.Fatalf("linked configuration is missing %s", required)
		}
	}
	// The client is GPL-3.0-or-later, so it may link x264; nonfree codecs
	// could not be distributed at all.
	if a.FindEncoder(a.CodecIDMp3) != nil || !strings.Contains(configuration, "--enable-libx264") ||
		strings.Contains(configuration, "--enable-nonfree") {
		t.Fatal("linked codecs differ from the distributable build")
	}
}

//nolint:cyclop,funlen // Inspect every decoded stream and packet from the independently opened media artifact.
func decodedMedia(t *testing.T, path string, kind a.MediaType) {
	t.Helper()
	input, err := openMedia(path)
	requireNoError(t, err)
	defer closeMedia(input)
	stream, err := mediaStream(input, kind)
	requireNoError(t, err)
	want := a.CodecIDAac
	if kind == a.MediaTypeVideo {
		want = a.CodecIDH264
	}
	if stream.CodecParameters().CodecID() != want {
		t.Fatalf("%s: codec=%s", path, stream.CodecParameters().CodecID())
	}
	decoder := a.AllocCodecContext(a.FindDecoder(want))
	if decoder == nil {
		t.Fatal("allocate decoder")
	}
	defer decoder.Free()
	requireNoError(t, stream.CodecParameters().ToCodecContext(decoder))
	requireNoError(t, decoder.Open(a.FindDecoder(want), nil))
	packet, frame := a.AllocPacket(), a.AllocFrame()
	defer packet.Free()
	defer frame.Free()
	var samples, frames int
	receive := func() {
		for {
			err := decoder.ReceiveFrame(frame)
			if waitingMedia(err) {
				return
			}
			requireNoError(t, err)
			samples += frame.NbSamples()
			frames++
			if kind == a.MediaTypeVideo && (frame.Width() != 1280 || frame.Height() != 720) {
				t.Fatalf("decoded %dx%d", frame.Width(), frame.Height())
			}
			frame.Unref()
		}
	}
	for {
		err := input.ReadFrame(packet)
		if errors.Is(err, a.ErrEof) {
			break
		}
		requireNoError(t, err)
		if packet.StreamIndex() == stream.Index() {
			requireNoError(t, decoder.SendPacket(packet))
			receive()
		}
		packet.Unref()
	}
	requireNoError(t, decoder.SendPacket(nil))
	receive()
	minimum, maximum := 1.8, 2.3
	if kind == a.MediaTypeAudio {
		seconds := float64(samples) / float64(decoder.SampleRate())
		if seconds < minimum || seconds > maximum {
			t.Fatalf("decoded %.2fs from %s", seconds, path)
		}
	} else {
		seconds := float64(frames) / 30
		if seconds < minimum-.3 || seconds > maximum+.3 {
			t.Fatalf("decoded %d frames from %s", frames, path)
		}
	}
}

func preparedAudio(t *testing.T, name string) {
	t.Helper()
	output := filepath.Join(t.TempDir(), AudioName)
	requireNoError(t, PrepareAudio(t.Context(), mediaFixture(name), output, nil, nil))
	stat, err := os.Stat(output)
	requireNoError(t, err)
	if stat.Size() < 5000 || stat.Size() > 60000 {
		t.Fatalf("audio size=%d", stat.Size())
	}
	fast, err := FastStart(output)
	requireNoError(t, err)
	if !fast {
		t.Fatal("M4A does not start before its media data")
	}
	decodedMedia(t, output, a.MediaTypeAudio)
}

func TestAacIsRemuxedToPlayableFastStartM4A(
	t *testing.T,
) {
	t.Parallel()
	preparedAudio(t, "aac.m4a")
}

func TestOpusIsDecodedResampledAndEncodedToAac(t *testing.T) {
	t.Parallel()
	preparedAudio(t, "opus.webm")
}

func prepareVideoFixture(t *testing.T, separate, long bool) string {
	t.Helper()
	video, audio, least := "avc-aac.mp4", "", int64(2)
	if long {
		video, least = "avc-aac-long-gop.mp4", 8
	}
	switch {
	case separate && long:
		audio = "opus-long.webm"
	case separate:
		audio = "opus.webm"
	}
	return prepareFixture(t, video, audio, least)
}

// prepareFixture packages a fixture that lasts at least that many seconds and
// at most one more. audio is empty when the video has its own.
func prepareFixture(t *testing.T, video, audio string, least int64) string {
	t.Helper()
	separate := audio != ""
	directory := filepath.Join(t.TempDir(), "native media ü")
	requireNoError(t, os.Mkdir(directory, 0o700))
	copyFile := func(from, to string) {
		raw, err := os.ReadFile(mediaFixture(from))
		requireNoError(t, err)
		// #nosec G703 -- The test owns the configured temporary profile and artifact paths.
		requireNoError(t, os.WriteFile(filepath.Join(directory, to), raw, 0o600))
	}
	copyFile(video, SourceVideoName)
	if separate {
		copyFile(audio, SourceAudioName)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	encoded := 0.0
	seconds, err := PrepareVideo(ctx, directory, separate, 1080, "en", nil, nil, func(share float64) {
		if share <= encoded || share > 1 {
			t.Errorf("encoding went from %f to %f", encoded, share)
		}
		encoded = share
	}, nil)
	requireNoError(t, err)
	if encoded < 0.9 {
		t.Errorf("encoding was last reported at %f", encoded)
	}
	if seconds < least || seconds > least+1 {
		t.Fatalf("duration=%d", seconds)
	}
	return directory
}

func assertVideoPackage(t *testing.T, separate bool) {
	t.Helper()
	directory := prepareVideoFixture(t, separate, false)
	audio := filepath.Join(directory, AudioName)
	fast, err := FastStart(audio)
	requireNoError(t, err)
	if !fast {
		t.Fatal(AudioName, "is not fast start")
	}
	decodedMedia(t, audio, a.MediaTypeAudio)
	// Video is HLS only: no progressive MP4 sits beside the package.
	if _, err := os.Stat(filepath.Join(directory, "video.mp4")); !os.IsNotExist(err) {
		t.Fatalf("progressive video.mp4 was prepared: %v", err)
	}
	master, err := os.ReadFile(filepath.Join(directory, "hls/master.m3u8"))
	requireNoError(t, err)
	for _, required := range []string{"RESOLUTION=1280x720", "audio/index.m3u8", "video/index.m3u8"} {
		if !strings.Contains(string(master), required) {
			t.Fatalf("master missing %s: %s", required, master)
		}
	}
	assertSeparateRendition(t, filepath.Join(directory, "hls", "audio"), a.MediaTypeAudio)
	assertSeparateRendition(t, filepath.Join(directory, "hls", "video"), a.MediaTypeVideo)
}

// assertSeparateRendition requires a published rendition of separate init.mp4
// and <ordinal>.m4s objects whose concatenation decodes.
func assertSeparateRendition(t *testing.T, root string, typ a.MediaType) {
	t.Helper()
	playlist, err := os.ReadFile(filepath.Join(root, "index.m3u8"))
	requireNoError(t, err)
	for _, required := range []string{"#EXT-X-ENDLIST", `#EXT-X-MAP:URI="init.mp4"` + "\n"} {
		if !strings.Contains(string(playlist), required) {
			t.Fatalf("%s playlist missing %s", root, required)
		}
	}
	if strings.Contains(string(playlist), "BYTERANGE") {
		t.Fatalf("%s playlist still addresses byte ranges", root)
	}
	joined, err := os.ReadFile(filepath.Join(root, "init.mp4"))
	requireNoError(t, err)
	segments := 0
	for line := range strings.SplitSeq(string(playlist), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if line != hlsSegmentName(segments) {
			t.Fatalf("segment %d is %q", segments, line)
		}
		body, err := os.ReadFile(filepath.Join(root, line))
		requireNoError(t, err)
		joined = append(joined, body...)
		segments++
	}
	if segments < 1 || segments > 2 {
		t.Fatalf("segments=%d", segments)
	}
	if _, err := os.Stat(filepath.Join(root, "media.mp4")); !os.IsNotExist(err) {
		t.Fatalf("%s single-file payload remains: %v", root, err)
	}
	payload := filepath.Join(t.TempDir(), "joined.mp4")
	// #nosec G703 -- The test writes inside its own temporary directory.
	requireNoError(t, os.WriteFile(payload, joined, 0o600))
	decodedMedia(t, payload, typ)
}

func TestCombinedAvcAacProducesPlayableAudioAndHls(t *testing.T) {
	t.Parallel()
	assertVideoPackage(t, false)
}

func TestSeparateOpusAndAvcProducePlayableAudioAndHls(t *testing.T) {
	t.Parallel()
	assertVideoPackage(t, true)
}

func TestStillVideoIsSizedByItsPicture(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	raw, err := os.ReadFile(mediaFixture("avc-aac-flat.mp4"))
	requireNoError(t, err)
	// #nosec G703 -- The test writes inside its own temporary directory.
	requireNoError(t, os.WriteFile(filepath.Join(directory, "source-video"), raw, 0o600))
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	_, err = PrepareVideo(ctx, directory, false, 1080, "en", nil, nil, nil, nil)
	requireNoError(t, err)
	renditions, err := os.ReadDir(filepath.Join(directory, "hls", "video"))
	requireNoError(t, err)
	var size int64
	for _, entry := range renditions {
		info, err := entry.Info()
		requireNoError(t, err)
		size += info.Size()
	}
	if bitrate := size * 8 / 7; bitrate > 450_000 {
		t.Fatalf("still 720p video = %d bps", bitrate)
	}
}

func TestInvalidAudioFailsWithoutLeavingAnOutput(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	source, output := filepath.Join(
		directory,
		"invalid",
	), filepath.Join(
		directory,
		AudioName,
	)
	requireNoError(t, os.WriteFile(source, []byte("not a media container"), 0o600))
	if err := PrepareAudio(t.Context(), source, output, nil, nil); err == nil {
		t.Fatal("invalid audio succeeded")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("failed preparation left output")
	}
	_, err := os.Stat(source)
	requireNoError(t, err)
}

func TestCancelledPreparationDoesNotCreateOutput(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	output := filepath.Join(t.TempDir(), AudioName)
	if err := PrepareAudio(
		ctx,
		mediaFixture("opus.webm"),
		output,
		nil,
		nil,
	); !errors.Is(
		err,
		context.Canceled,
	) {
		t.Fatalf("cancellation: %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("cancelled preparation left output")
	}
}

// An import paused while it packages starts over in the same directory. Windows
// deletes the first attempt's files only once all of them are closed.
func TestInterruptedPreparationStartsOver(t *testing.T) {
	t.Parallel()
	directory := prepareVideoFixture(t, false, false)
	prepareAgain := func(ctx context.Context, progress func(float64)) error {
		requireNoError(t, os.Remove(filepath.Join(directory, AudioName)))
		requireNoError(t, os.RemoveAll(filepath.Join(directory, "hls")))
		_, err := PrepareVideo(ctx, directory, false, 1080, "en", nil, nil, progress, nil)
		return err
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := prepareAgain(ctx, func(float64) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted packaging: %v", err)
	}
	requireNoError(t, prepareAgain(t.Context(), nil))
}

func validateLongGOP(t *testing.T, separate bool) {
	t.Helper()
	requireAppleTools(t)
	validateAppleHls(t, prepareVideoFixture(t, separate, true))
}

func requireAppleTools(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("mediastreamvalidator"); err != nil {
		t.Skip("requires the Apple HLS tools used by CI")
	}
}

//nolint:cyclop,funlen // Verify every segment and finding returned by the independent platform validator.
func validateAppleHls(t *testing.T, directory string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	defer cancel()
	reportPath := filepath.Join(directory, "validation.json")
	command := exec.CommandContext(
		ctx,
		"mediastreamvalidator",
		// Keep the 1.x JSON, error codes and requirement levels read below.
		"--compatible-output=full",
		"--quiet",
		"--timeout",
		"5",
		"--validation-data-path",
		reportPath,
		filepath.Join(directory, "hls/master.m3u8"),
	)
	output, commandError := command.CombinedOutput()
	raw, err := os.ReadFile(reportPath)
	requireNoError(t, err)
	var report map[string]any
	requireNoError(t, json.Unmarshal(raw, &report))
	variants, ok := report["variants"].([]any)
	if !ok {
		t.Fatalf("no validated variants: %s\n%s", raw, output)
	}
	visited := 0
	for _, entry := range variants {
		variant := validationValue[map[string]any](t, entry)
		if _, ok := variant["url"].(string); !ok {
			continue
		}
		visited++
		parsed, _ := variant["parsedSegmentsCount"].(float64)
		processed, _ := variant["processedSegmentsCount"].(float64)
		if parsed <= 1 || processed != parsed {
			t.Fatalf("validator did not consume all segments: %+v", variant)
		}
		var measured float64
		for _, discontinuity := range validationValue[[]any](t, variant["discontinuities"]) {
			discontinuity := validationValue[map[string]any](t, discontinuity)
			measurements := validationValue[map[string]any](t, discontinuity["measurements"])
			measured += validationValue[float64](t, measurements["measuredSegments"])
		}
		if measured != processed {
			t.Fatalf("validator did not analyze media: %+v", variant)
		}
	}
	// The audio playlist is traversed twice: as the audio rendition and as the
	// audio-only variant Apple Podcasts requires.
	if visited != 5 {
		t.Fatalf("visited %d media variants", visited)
	}
	var findings []any
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			if level, ok := value["errorRequirementLevel"].(float64); ok &&
				(level == 1 || level >= 6) {
				findings = append(findings, value)
			}
			for _, child := range value {
				visit(child)
			}
		case []any:
			for _, child := range value {
				visit(child)
			}
		}
	}
	visit(report)
	if len(findings) > 0 {
		t.Fatalf("Apple HLS MUST-fix findings: %v", findings)
	}
	if commandError != nil {
		t.Fatal(fmt.Errorf("Apple HLS validation: %w\n%s", commandError, output))
	}
}

func TestAppleHlsCombinedLongGopIsPlayable(t *testing.T) { t.Parallel(); validateLongGOP(t, false) }

func TestAppleHlsSeparateOpusLongGopIsPlayable(
	t *testing.T,
) {
	t.Parallel()
	validateLongGOP(t, true)
}

// YouTube's last keyframe may come nine seconds before the end. Apple Podcasts
// takes such a segment, so the picture stays YouTube's own: encoding two hours
// over again for its last seconds takes an hour.
func TestPictureWithALongLastSegmentIsCopied(t *testing.T) {
	t.Parallel()
	directory := prepareFixture(t, "avc-aac-long-tail.mp4", "", 13)
	cut, err := playlistDurations(filepath.Join(directory, "hls/video/index.m3u8"))
	requireNoError(t, err)
	if len(cut) != 2 || math.Abs(cut[0]-5) > 0.05 || math.Abs(cut[1]-8.92) > 0.05 {
		t.Fatalf("the picture is not cut at its own keyframes: %v", cut)
	}
	requireAppleTools(t)
	validateAppleHls(t, directory)
}

//nolint:ireturn // Preserve the concrete type selected by the validator field contract.
func validationValue[T any](t *testing.T, value any) T {
	t.Helper()
	parsed, ok := value.(T)
	if !ok {
		t.Fatalf("media validator field has type %T, expected %T", value, *new(T))
	}
	return parsed
}
