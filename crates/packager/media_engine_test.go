package packager

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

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
	software := *engine
	software.options = maps.Clone(engine.options)
	switch engine.encoder {
	case "h264_videotoolbox":
		delete(software.options, "allow_sw")
		software.options["require_sw"] = "1"
	case "h264_mf":
		software.options["hw_encoding"] = "0"
	}
	for name, engine := range map[string]*mediaEngine{"gpu": engine, "software": &software} {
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

// An encoder that returns pictures out of order, as a graphics driver might,
// is caught partway, and an episode the app ended on is not tried there again:
// both leave the CPU an empty package to fill.
func TestCPUPackagesWhatTheGPUGetsWrong(t *testing.T) {
	t.Parallel()
	reordering := &mediaEngine{
		encoder: softwareVideoEncoder, options: map[string]string{"preset": "veryfast", "bf": "2", "b-pyramid": "none"},
		device: a.HardwareDeviceTypeNone, decoded: a.PixelFormatNone,
	}
	for name, abandoned := range map[string]bool{"reordered": false, "abandoned": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			directory := gpuFixture(t)
			if abandoned {
				// #nosec G703 -- The test writes inside its own temporary directory.
				requireNoError(t, os.WriteFile(filepath.Join(directory, gpuAttemptName), nil, 0o600))
			}
			done, reason := packageWith(t, directory, reordering)
			if done || abandoned != (reason == nil) || (!abandoned && !errors.Is(reason, errEngineMissedCut)) {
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
