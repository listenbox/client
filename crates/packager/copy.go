package packager

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	a "github.com/asticode/go-astiav"
)

// A YouTube video is H.264 with a keyframe at most about five seconds after
// the last. Cut at those keyframes, its picture is already the HLS Apple asks
// for, so the top rung copies it instead of encoding it again. YouTube puts the
// keyframes of a video's smaller pictures at the same moments, so the rung under
// it is copied too when one was downloaded, and only the seek preview is left to
// encode. Otherwise the lower rungs are encoded with keyframes where the copied
// picture has them. Either way every rung cuts the same segments, and the
// packager checks that they did before it keeps the copy.

const (
	// Segments shorter than 8.5 seconds keep EXT-X-TARGETDURATION at eight or
	// less, near the six Apple recommends. YouTube leaves an occasional keyframe
	// up to seven seconds after the last.
	copiedSegmentAim = 8.5
	// Apple Podcasts takes a target of up to ten, so no segment may reach 10.5.
	// Only a picture no length cuts under copiedSegmentAim comes near: YouTube's
	// last keyframe can be nine seconds before the end, and encoding a two-hour
	// picture for its last segment takes an hour, for a worse picture and twice
	// the upload.
	copiedSegmentLimit = 10.5
	// Apple's HLS authoring rules cap H.264 at High Profile, Level 4.2.
	copiedMaximumLevel = 42
	// The shortest segment length a copy may be cut at, in tenths of a second.
	copiedShortestSegmentTenths = 10
	copiedSegmentStepTenths     = 5
	tenthsPerSecond             = 10
)

// errUnalignedCopy is a copied top rung whose segments the encoded rungs did
// not cut the same way.
var errUnalignedCopy = errors.New("encoded renditions did not cut the copied picture's segments")

// videoCopy is how the top rung copies the source picture. The zero value
// copies nothing.
type videoCopy struct {
	// segment is the length, in seconds, every normal rung is cut at.
	segment float64
	// keyframes are the frame numbers, at the source frame rate, of the
	// source's keyframes, which the encoded rungs repeat.
	keyframes []int64
	// bitrate is the source picture's average bits per second.
	bitrate int64
	// height is the source picture's.
	height int
	// smaller is the height of the downloaded picture the rung under the top
	// copies, 0 when that rung is encoded.
	smaller int
}

// encodedFrom is the picture the encoded rungs are made from. With both pictures
// copied that is only the seek preview, and the smaller one has all it needs
// for a fraction of the decoding.
func (c videoCopy) encodedFrom() string {
	if c.smaller > 0 {
		return SourceSmallerName
	}
	return SourceVideoName
}

// planVideoCopies plans what a directory's downloaded pictures give the
// package as they are.
func planVideoCopies(directory string, maxHeight int) (videoCopy, error) {
	copied, err := planVideoCopy(filepath.Join(directory, SourceVideoName), maxHeight)
	if err != nil || copied.segment == 0 {
		return copied, err
	}
	path := filepath.Join(directory, SourceSmallerName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return copied, nil
	}
	smaller, err := planVideoCopy(path, copied.height-1)
	if err != nil {
		return videoCopy{}, err
	}
	if smaller.segment == copied.segment && slices.Equal(smaller.keyframes, copied.keyframes) {
		copied.smaller = smaller.height
	}
	return copied, nil
}

// planVideoCopy reads the source picture's packets, without decoding them, and
// picks the segment length to cut it at. A picture Apple would not take as it
// is, one taller than maxHeight, or one no length cuts short enough, is encoded.
func planVideoCopy(path string, maxHeight int) (videoCopy, error) {
	input, err := openMedia(path)
	if err != nil {
		return videoCopy{}, err
	}
	defer closeMedia(input)
	source, err := mediaStream(input, a.MediaTypeVideo)
	if err != nil {
		return videoCopy{}, err
	}
	parameters := source.CodecParameters()
	if !copyable(parameters, maxHeight) {
		return videoCopy{}, nil
	}
	rate, fps, err := sourceVideoRate(source)
	if err != nil || fps > maximumVideoFrameRate {
		return videoCopy{}, err
	}
	scan := keyframeScan{base: source.TimeBase(), rate: rate.Float64(), first: math.MinInt64}
	if err := scan.read(input, source.Index()); err != nil {
		return videoCopy{}, err
	}
	copied := scan.plan()
	copied.height = parameters.Height()
	return copied, nil
}

// copyable reports whether Apple takes a picture encoded like this as it is.
func copyable(parameters *a.CodecParameters, maxHeight int) bool {
	aspect := parameters.SampleAspectRatio()
	squarePixels := aspect.Num() == aspect.Den() || aspect.Num() == 0
	width, height := parameters.Width(), parameters.Height()
	return parameters.CodecID() == a.CodecIDH264 && int(parameters.Level()) <= copiedMaximumLevel &&
		parameters.PixelFormat() == a.PixelFormatYuv420P && squarePixels &&
		height <= maxHeight && width%2 == 0 && height%2 == 0
}

// read scans every packet of the picture's stream.
func (scan *keyframeScan) read(input *a.FormatContext, index int) error {
	packet := a.AllocPacket()
	defer packet.Free()
	for {
		err := input.ReadFrame(packet)
		if errors.Is(err, a.ErrEof) {
			return nil
		}
		if err != nil {
			return err
		}
		if packet.StreamIndex() == index {
			scan.packet(packet)
		}
		packet.Unref()
	}
}

// keyframeScan collects the source's keyframes as the HLS muxer sees them.
type keyframeScan struct {
	base      a.Rational
	rate      float64
	first     int64   // the first packet's timestamp, in the stream's time base
	start     int64   // and in microseconds, as the muxer measures segments
	end       int64   // microseconds from the first packet to the last frame's end
	cuts      []int64 // microseconds from the first packet to each keyframe
	keyframes []int64
	bytes     int64
	copyable  bool
}

func (scan *keyframeScan) packet(packet *a.Packet) {
	pts := packet.Pts()
	key := packet.Flags().Has(a.PacketFlagKey)
	if scan.first == math.MinInt64 {
		// The muxer measures from the first packet; a picture that does not
		// open on a keyframe cannot be cut from its start.
		scan.first, scan.copyable = pts, key && pts != math.MinInt64
		scan.start = a.RescaleQ(pts, scan.base, a.NewRational(1, mediaTimeBase))
	}
	if !scan.copyable {
		return
	}
	if pts == math.MinInt64 {
		scan.copyable = false
		return
	}
	scan.bytes += int64(packet.Size())
	at := a.RescaleQ(pts, scan.base, a.NewRational(1, mediaTimeBase)) - scan.start
	scan.end = max(scan.end, at+a.RescaleQ(packet.Duration(), scan.base, a.NewRational(1, mediaTimeBase)))
	if key {
		scan.cuts = append(scan.cuts, at)
		// The encoders number frames the same way they number decoded ones.
		frame := float64(pts-scan.first) * scan.base.Float64() * scan.rate
		scan.keyframes = append(scan.keyframes, int64(math.Floor(frame+frameBoundaryEpsilon)))
	}
}

// plan picks the longest segment length whose cuts at the source's keyframes
// keep every segment under copiedSegmentAim, or else the one whose longest
// segment is the shortest, if that is under copiedSegmentLimit.
func (scan *keyframeScan) plan() videoCopy {
	if !scan.copyable || scan.end <= 0 {
		return videoCopy{}
	}
	picked, longest := 0, int64(copiedSegmentLimit*mediaTimeBase)
	shortest, step := copiedShortestSegmentTenths, copiedSegmentStepTenths
	for tenths := segmentSeconds * tenthsPerSecond; tenths >= shortest; tenths -= step {
		segment := int64(tenths) * mediaTimeBase / tenthsPerSecond
		if cut := longestCopiedSegment(scan.cuts, scan.end, segment); cut < longest {
			picked, longest = tenths, cut
		}
		if longest < int64(copiedSegmentAim*mediaTimeBase) {
			break
		}
	}
	if picked == 0 {
		return videoCopy{}
	}
	return videoCopy{
		segment:   float64(picked) / tenthsPerSecond,
		keyframes: scan.keyframes,
		bitrate:   scan.bytes * bitsPerByte * mediaTimeBase / scan.end,
	}
}

// longestCopiedSegment replays FFmpeg's HLS muxer on keyframes: its nth cut
// falls on the first keyframe at least n segment lengths into the stream.
func longestCopiedSegment(keyframes []int64, end, segment int64) int64 {
	longest, cut, number := int64(0), int64(0), int64(1)
	for _, at := range keyframes {
		if at > cut && at >= segment*number {
			longest = max(longest, at-cut)
			cut = at
			number++
		}
	}
	return max(longest, end-cut)
}

// verifyCopiedSegments proves every normal rung cut the same segments as the
// copied one, each shorter than copiedSegmentLimit.
func verifyCopiedSegments(playlists []string, fps float64) error {
	var reference []float64
	for _, playlist := range playlists {
		durations, err := playlistDurations(playlist)
		if err != nil {
			return err
		}
		if reference == nil {
			reference = durations
		}
		if len(durations) != len(reference) {
			return fmt.Errorf("%w: %s has %d segments, want %d", errUnalignedCopy, playlist, len(durations), len(reference))
		}
		at, want := 0.0, 0.0
		for index, duration := range durations {
			if duration >= copiedSegmentLimit || math.Abs(at-want) > 0.5/fps {
				return fmt.Errorf("%w: %s segment %d", errUnalignedCopy, playlist, index)
			}
			at += duration
			want += reference[index]
		}
	}
	return nil
}

func playlistDurations(path string) ([]float64, error) {
	file, err := os.Open(path) // #nosec G304 -- the playlist is generated inside the owned media directory.
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var durations []float64
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		value, found := strings.CutPrefix(lines.Text(), "#EXTINF:")
		if !found {
			continue
		}
		value, _, _ = strings.Cut(value, ",")
		duration, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil, err
		}
		durations = append(durations, duration)
	}
	return durations, lines.Err()
}
