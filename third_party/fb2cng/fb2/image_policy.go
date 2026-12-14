package fb2

import (
	"fbc/common"
)

// ImagePolicy separates raster compatibility from backend vector capability.
// In particular, Kindle JPEG preparation does not imply support for native SVG.
type ImagePolicy struct {
	RequireJPEG      bool
	NativeSVG        bool
	KindleSVGStrokes bool
}

// ImagePolicyFor selects the capabilities of the output adapters.
func ImagePolicyFor(format common.OutputFmt) ImagePolicy {
	requireJPEG := format.IsKindle()
	return ImagePolicy{
		RequireJPEG:      requireJPEG,
		NativeSVG:        format.IsKindle(),
		KindleSVGStrokes: requireJPEG,
	}
}
