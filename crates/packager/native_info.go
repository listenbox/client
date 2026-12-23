package packager

/*
#cgo pkg-config: --static libavformat libavdevice libavfilter libavcodec libswresample libswscale libavutil
#cgo linux LDFLAGS: -lstdc++
#cgo darwin windows LDFLAGS: -lc++
#include <errno.h>
#include <libavcodec/avcodec.h>
*/
import "C"

import a "github.com/asticode/go-astiav"

// errNoSuchEncoder is Windows having no encoder of the kind asked for. astiav
// doesn't name it.
const errNoSuchEncoder = a.Error(-C.ENOSYS)

// FFmpegConfiguration identifies the linked, source-built codec library in
// diagnostics. astiav exposes codecs but not avcodec_configuration itself.
func FFmpegConfiguration() string { return C.GoString(C.avcodec_configuration()) }
