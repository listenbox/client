package packager

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	a "github.com/asticode/go-astiav"
)

func gpuFixture(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	raw, err := os.ReadFile(mediaFixture("avc-aac.mp4"))
	requireNoError(t, err)
	// #nosec G703 -- The test writes inside its own temporary directory.
	requireNoError(t, os.WriteFile(filepath.Join(directory, SourceVideoName), raw, 0o600))
	requireNoError(t, PrepareAudio(
		t.Context(), filepath.Join(directory, SourceVideoName), filepath.Join(directory, AudioName), nil, nil,
	))
	return directory
}

// newEngine is an engine like another one that has yet to ask for its encoder.
func newEngine(like *mediaEngine) *mediaEngine {
	return &mediaEngine{
		encoder: like.encoder, options: maps.Clone(like.options), device: like.device, decoded: like.decoded,
	}
}

// packageWith packages a fixture with an engine, every rung encoded, and says
// whether the engine did it and why not.
func packageWith(t *testing.T, directory string, engine *mediaEngine) (bool, error) {
	t.Helper()
	var reason error
	_, done, err := prepareVideoOnGPU(
		t.Context(), directory, 1080, "en", videoCopy{}, engine, nil, func(err error) { reason = err },
	)
	requireNoError(t, err)
	return done, reason
}

// Each kind of computer's own encoder makes a playable package: the GPU's
// where there is one, and the system's software version of it everywhere, so
// a machine without a GPU still proves how the encoder is driven.
func TestSystemVideoEncoderMakesAPlayablePackage(t *testing.T) {
	t.Parallel()
	engine := findMediaEngine()
	if engine == nil {
		t.Skip("this system has no GPU encoder")
	}
	software := newEngine(engine)
	switch engine.encoder {
	case "h264_videotoolbox":
		delete(software.options, "allow_sw")
		software.options["require_sw"] = "1"
	case "h264_mf":
		software.options["hw_encoding"] = "0"
	}
	for name, engine := range map[string]*mediaEngine{"gpu": engine, "software": software} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			directory := gpuFixture(t)
			if done, reason := packageWith(t, directory, engine); !done {
				if name == "gpu" {
					t.Skip("this computer has no GPU to encode with")
				}
				t.Fatal("the system's encoder did not make the package: ", reason)
			}
			assertSeparateRendition(t, filepath.Join(directory, "hls", "video"), a.MediaTypeVideo)
		})
	}
}

// Episodes package side by side, and their encoders open and close at any
// moment. On Windows one that opened while another closed hung them all. This
// has a process of its own: encoders open one at a time in each, and the other
// tests' would wait for all of these.
func TestEncodersOpenAndCloseSideBySide(t *testing.T) {
	t.Parallel()
	engine := findMediaEngine()
	if engine == nil {
		t.Skip("this system has no GPU encoder")
	}
	if os.Getenv("LISTENBOX_ENCODERS_SIDE_BY_SIDE") == "" {
		executable, err := os.Executable()
		requireNoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		// #nosec G204 G702 -- the test binary itself.
		command := exec.CommandContext(ctx, executable, "-test.run=^"+t.Name()+"$")
		command.Env = append(os.Environ(), "LISTENBOX_ENCODERS_SIDE_BY_SIDE=1")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("encoders side by side: %v, %v\n%s", err, ctx.Err(), output)
		}
		return
	}
	var episodes sync.WaitGroup
	for range 8 {
		root := t.TempDir()
		episodes.Go(func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			input, err := openMedia(mediaFixture("avc-aac.mp4"))
			if err != nil {
				t.Error(err)
				return
			}
			defer closeMedia(input)
			source, err := mediaStream(input, a.MediaTypeVideo)
			if err != nil {
				t.Error(err)
				return
			}
			for range 2 {
				encoder, err := newVideoEncoder(
					source, filepath.Join(root, "index.m3u8"), 640, 360, a.NewRational(30, 1), videoBitrate180p,
					false, 2, videoCut{segment: 6}, newEngine(engine),
				)
				if err == nil {
					encoder.close()
				} else if !errors.Is(err, errNoEngine) {
					t.Error(err)
				}
			}
		})
	}
	episodes.Wait()
}

// A graphics driver might return pictures out of order, or other pictures than
// it was given: here, only their top left part. Both are caught, and an episode
// the app ended on is not tried there again. All leave the CPU an empty package
// to fill.
func TestCPUPackagesWhatTheGPUGetsWrong(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		options map[string]string
		want    error
	}{
		"reordered":     {map[string]string{"bf": "2", "b-pyramid": "none"}, errEngineMissedCut},
		"other picture": {map[string]string{"x264-params": "crop-rect=0,0,320,180"}, errEnginePicture},
		"abandoned":     {map[string]string{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			directory := gpuFixture(t)
			test.options["preset"] = "veryfast"
			engine := &mediaEngine{
				encoder: softwareVideoEncoder, options: test.options,
				device: a.HardwareDeviceTypeNone, decoded: a.PixelFormatNone,
			}
			if test.want == nil {
				// #nosec G703 -- The test writes inside its own temporary directory.
				requireNoError(t, os.WriteFile(filepath.Join(directory, gpuAttemptName), nil, 0o600))
			}
			done, reason := packageWith(t, directory, engine)
			if done || !errors.Is(reason, test.want) {
				t.Fatalf("done=%t reason=%v", done, reason)
			}
			if _, err := os.Stat(filepath.Join(directory, "hls")); !os.IsNotExist(err) {
				t.Fatalf("a partial package is left: %v", err)
			}
			_, err := prepareVideo(t.Context(), directory, 1080, "en", videoCopy{}, nil, nil)
			requireNoError(t, err)
			assertSeparateRendition(t, filepath.Join(directory, "hls", "video"), a.MediaTypeVideo)
		})
	}
}
