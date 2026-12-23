package packager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	a "github.com/asticode/go-astiav"
)

// A computer's GPU has an engine that decodes and encodes video. Packaging a
// 1080p episode with it takes a quarter of the CPU time x264 does. Only the
// resize between the two stays on the CPU: it is cheap, and sharper than the
// GPU's own. The CPU does whatever the GPU can't: a source its decoder doesn't
// know is decoded there, and an episode its encoder refuses or gets wrong is
// encoded over again with x264.

// errEngineMissedCut means the encoder returned other pictures than it
// was given, or left out a keyframe a segment starts with.
var errEngineMissedCut = errors.New("the video encoder missed a picture or a keyframe")

const (
	gpuAttemptName    = "gpu-attempt"
	engineSourceShare = 1.5
)

var (
	errEngineSource = errors.New("the GPU takes no such picture")
	// errNoEngine is a computer without a GPU, or one that is busy or too old:
	// nothing to report.
	errNoEngine = errors.New("no GPU encoder opens")
)

// mediaEngine is how one kind of computer reaches its GPU.
type mediaEngine struct {
	encoder string
	options map[string]string
	device  a.HardwareDeviceType
	// decoded is the format of a picture still in the GPU's memory.
	decoded a.PixelFormat
	// missing is set once the system says that it has no such encoder, which
	// can take Windows seconds. No episode after that asks again.
	// engineLifecycle guards it.
	missing bool
}

// The linked FFmpeg has each engine's encoder only on the system it is for.
var mediaEngines = []mediaEngine{
	{
		encoder: "h264_videotoolbox",
		options: map[string]string{"allow_sw": "0"},
		device:  a.HardwareDeviceTypeVideoToolbox,
		decoded: a.PixelFormatVideotoolbox,
	},
	{
		// Media Foundation takes whichever encoder the graphics driver
		// brings: NVIDIA's, AMD's, Intel's or Qualcomm's. Recording a camera
		// is the one scenario in which none may drop pictures.
		encoder: "h264_mf",
		options: map[string]string{"hw_encoding": "1", "rate_control": "u_vbr", "scenario": "camera_record"},
		device:  a.HardwareDeviceTypeD3D11VA,
		decoded: a.PixelFormatD3D11,
	},
}

// findMediaEngine is this kind of computer's engine, or nil. Whether this
// computer has the GPU for it shows once its encoder opens.
func findMediaEngine() *mediaEngine {
	for index := range mediaEngines {
		if a.FindEncoderByName(mediaEngines[index].encoder) != nil {
			return &mediaEngines[index]
		}
	}
	return nil
}

// engineLifecycle lets one encoder open or close at a time. Windows starts its
// media system for each one that opens and stops it for each that closes or
// fails to open; episodes doing both at once have waited for each other forever.
var engineLifecycle sync.Mutex

// open opens encoder, the engine's or, when e is nil, the CPU's.
func (e *mediaEngine) open(encoder *a.CodecContext, codec *a.Codec, options *a.Dictionary) error {
	if e == nil {
		return encoder.Open(codec, options)
	}
	engineLifecycle.Lock()
	defer engineLifecycle.Unlock()
	if e.missing {
		return errNoSuchEncoder
	}
	err := encoder.Open(codec, options)
	e.missing = errors.Is(err, errNoSuchEncoder)
	return err
}

// free closes and frees encoder.
func (e *mediaEngine) free(encoder *a.CodecContext) {
	if e != nil {
		engineLifecycle.Lock()
		defer engineLifecycle.Unlock()
	}
	encoder.Free()
}

// takes says whether the engine packages such a source: the 8-bit video-range
// picture nearly every one has.
func (e *mediaEngine) takes(source *a.CodecParameters) bool {
	return source.PixelFormat() == a.PixelFormatYuv420P && source.ColorRange() != a.ColorRangeJpeg
}

// engineBitrate bounds a rung of a source that isn't copied. The GPU aims at a
// size, not at a quality as x264 does, and would fill the ladder's on a still
// picture: a rung gets half more than its share of the source's own bitrate,
// since the source's codec may be the better one.
func engineBitrate(ladder, source int64, share float64) int64 {
	if source <= 0 {
		return ladder
	}
	return min(ladder, max(int64(engineSourceShare*share*float64(source)), videoBitrate180p))
}

// decode makes decoder, not yet open, decode on the GPU where it can.
func (e *mediaEngine) decode(decoder *a.CodecContext) {
	device, err := a.CreateHardwareDeviceContext(e.device, "", nil, 0)
	if err != nil {
		return
	}
	defer device.Free()
	decoder.SetHardwareDeviceContext(device)
	// go-astiav finds the callback by its decoder, and a decoder's further
	// threads each work on a copy it doesn't know.
	decoder.SetThreadCount(1)
	decoder.SetPixelFormatCallback(func(formats []a.PixelFormat) a.PixelFormat {
		// FFmpeg offers the GPU's format first, and asks again without it
		// when the GPU turns out not to take the source.
		for _, format := range formats {
			if format == e.decoded || format == a.PixelFormatYuv420P {
				return format
			}
		}
		return a.PixelFormatNone
	})
}

// fetch brings a picture decoded on the GPU into the computer's memory.
func (e *mediaEngine) fetch(decoded, fetched *a.Frame) (*a.Frame, error) {
	if e == nil || decoded.PixelFormat() != e.decoded {
		return decoded, nil
	}
	if err := decoded.TransferHardwareData(fetched); err != nil {
		return nil, fmt.Errorf("fetch a picture from the GPU: %w", err)
	}
	fetched.SetPts(decoded.Pts())
	return fetched, nil
}

// prepareVideoOnGPU packages the episode on the GPU, and says whether it did.
// If not, the package is empty again and the CPU's to make, and failed, when
// not nil, gets the reason.
//
// A file in the directory marks the attempt. One found there means the app
// ended during the last attempt, perhaps because of the graphics driver: the
// CPU takes that episode.
func prepareVideoOnGPU(
	ctx context.Context,
	directory string,
	maxHeight int,
	language string,
	copied videoCopy,
	engine *mediaEngine,
	progress func(float64),
	failed func(error),
) (int64, bool, error) {
	mark := filepath.Join(directory, gpuAttemptName)
	// #nosec G304 -- a fixed name in the owned media directory.
	file, err := os.OpenFile(mark, os.O_CREATE|os.O_EXCL, fileMode)
	if errors.Is(err, os.ErrExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if err := file.Close(); err != nil {
		return 0, false, err
	}
	// Windows starts and stops its encoders for the thread that asks.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	duration, attemptErr := prepareVideo(ctx, directory, maxHeight, language, copied, engine, progress)
	if err := os.Remove(mark); err != nil {
		return 0, false, err
	}
	if attemptErr == nil {
		return duration, true, nil
	}
	if ctx.Err() != nil {
		return 0, false, attemptErr
	}
	slog.Info("the CPU encodes this episode", "reason", attemptErr)
	if failed != nil && !errors.Is(attemptErr, errEngineSource) && !errors.Is(attemptErr, errNoEngine) {
		failed(fmt.Errorf("package on the GPU: %w", attemptErr))
	}
	return 0, false, os.RemoveAll(filepath.Join(directory, "hls"))
}
