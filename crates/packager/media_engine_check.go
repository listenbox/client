package packager

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	a "github.com/asticode/go-astiav"
)

// A graphics driver can return a wrong picture and no error: green, sheared or
// in other colors. So before an episode the GPU made is kept, pictures from
// across it are compared with the source's, both decoded on the CPU and shrunk
// until only what they show is left.

const (
	checkedPictures = 8
	checkedWidth    = 64
	checkedHeight   = 36
	// checkedDistance is how far apart, of 255, the same picture may be.
	checkedDistance = 5
)

var errEnginePicture = errors.New("the video encoder made another picture")

// checkPictures compares every rung the GPU encoded with the source. It goes
// by the median: a repeated or dropped source frame can put one picture on the
// other side of a scene's cut.
func (p *videoPreparation) checkPictures(ctx context.Context, input *a.FormatContext) error {
	for _, v := range p.encoders {
		if v.engine == nil {
			continue
		}
		numbers, made, err := v.keyPictures(ctx)
		if err != nil {
			return err
		}
		distances := make([]float64, len(made))
		for index, picture := range made {
			original, err := v.sourcePicture(ctx, input, p.source, numbers[index])
			if err != nil {
				return err
			}
			distances[index] = pictureDistance(picture, original)
		}
		slices.Sort(distances)
		if len(distances) == 0 || distances[len(distances)/2] > checkedDistance {
			return fmt.Errorf("%w: %.1f from the source", errEnginePicture, distances)
		}
	}
	return nil
}

// keyPictures returns keyframes spread over the encoded rung, and their
// numbers in it.
func (v *videoEncoder) keyPictures(ctx context.Context) ([]int64, [][]byte, error) {
	input, err := openMedia(v.media)
	if err != nil {
		return nil, nil, err
	}
	defer closeMedia(input)
	stream, err := mediaStream(input, a.MediaTypeVideo)
	if err != nil {
		return nil, nil, err
	}
	var first *int64
	var numbers []int64
	var pictures [][]byte
	spread := func(packet *a.Packet) bool {
		at := packet.Pts()
		if first == nil {
			first = &at
		}
		number := int64(math.Round(float64(at-*first) * stream.TimeBase().Float64() * v.rate.Float64()))
		if !packet.Flags().Has(a.PacketFlagKey) || number < int64(len(numbers))*v.next/checkedPictures {
			return false
		}
		numbers = append(numbers, number)
		return true
	}
	err = decodePictures(ctx, input, stream, spread, func(frame *a.Frame) (bool, error) {
		picture, err := shrunkPicture(frame)
		pictures = append(pictures, picture)
		return true, err
	})
	if err == nil && len(pictures) != len(numbers) {
		err = fmt.Errorf("%w: %d of %d keyframes decode", errEnginePicture, len(pictures), len(numbers))
	}
	return numbers, pictures, err
}

// sourcePicture returns the source's picture a rung shows as its number-th.
func (v *videoEncoder) sourcePicture(
	ctx context.Context, input *a.FormatContext, source *a.Stream, number int64,
) ([]byte, error) {
	perPicture := 1 / (v.inputTime.Float64() * v.rate.Float64())
	at := *v.first + int64(math.Round(float64(number)*perPicture))
	if err := input.SeekFrame(source.Index(), at, a.NewSeekFlags(a.SeekFlagBackward)); err != nil {
		return nil, err
	}
	var picture []byte
	every := func(*a.Packet) bool { return true }
	err := decodePictures(ctx, input, source, every, func(frame *a.Frame) (bool, error) {
		var err error
		picture, err = shrunkPicture(frame)
		return float64(frame.Pts()) < float64(at)-perPicture/2, err
	})
	return picture, err
}

// decodePictures decodes on the CPU the packets that wanted picks, until seen
// says it needs no more pictures.
func decodePictures(
	ctx context.Context,
	input *a.FormatContext,
	stream *a.Stream,
	wanted func(*a.Packet) bool,
	seen func(*a.Frame) (bool, error),
) error {
	decoder, err := newVideoDecoder(stream, nil, false)
	if err != nil {
		return err
	}
	defer closeVideoDecoder(decoder)
	packet, frame := a.AllocPacket(), a.AllocFrame()
	defer packet.Free()
	defer frame.Free()
	for ended := false; !ended; {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := input.ReadFrame(packet)
		ended = errors.Is(err, a.ErrEof)
		if ended {
			err = decoder.SendPacket(nil)
		} else if err == nil && packet.StreamIndex() == stream.Index() && wanted(packet) {
			err = decoder.SendPacket(packet)
		}
		packet.Unref()
		if err != nil {
			return err
		}
		more, err := receivePictures(decoder, frame, seen)
		if err != nil || !more {
			return err
		}
	}
	return nil
}

func receivePictures(decoder *a.CodecContext, frame *a.Frame, seen func(*a.Frame) (bool, error)) (bool, error) {
	for {
		err := decoder.ReceiveFrame(frame)
		if waitingMedia(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		more, err := seen(frame)
		frame.Unref()
		if err != nil || !more {
			return false, err
		}
	}
}

func shrunkPicture(frame *a.Frame) ([]byte, error) {
	scaler, err := a.CreateSoftwareScaleContext(
		frame.Width(), frame.Height(), frame.PixelFormat(),
		checkedWidth, checkedHeight, a.PixelFormatYuv420P,
		a.NewSoftwareScaleContextFlags(a.SoftwareScaleContextFlagArea),
	)
	if err != nil {
		return nil, err
	}
	defer scaler.Free()
	shrunk := a.AllocFrame()
	defer shrunk.Free()
	shrunk.SetWidth(checkedWidth)
	shrunk.SetHeight(checkedHeight)
	shrunk.SetPixelFormat(a.PixelFormatYuv420P)
	if err := scaler.ScaleFrame(frame, shrunk); err != nil {
		return nil, err
	}
	return shrunk.Data().Bytes(1)
}

// pictureDistance is the mean difference of two shrunk pictures' brightness or
// of one of their two colors, whichever is largest.
func pictureDistance(one, other []byte) float64 {
	const brightness, color = checkedWidth * checkedHeight, checkedWidth * checkedHeight / 4
	if len(one) != brightness+2*color || len(other) != len(one) {
		return math.MaxUint8
	}
	largest := 0.0
	for _, plane := range [][2]int{{0, brightness}, {brightness, brightness + color}, {brightness + color, len(one)}} {
		sum := 0.0
		for index := plane[0]; index < plane[1]; index++ {
			sum += math.Abs(float64(one[index]) - float64(other[index]))
		}
		largest = max(largest, sum/float64(plane[1]-plane[0]))
	}
	return largest
}
