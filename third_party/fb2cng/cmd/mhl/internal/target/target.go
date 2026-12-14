package target

import "fbc/common"

const (
	EPUB = "fb2epub"
	MOBI = "fb2mobi"
)

func Supported(name string) bool {
	switch name {
	case EPUB, MOBI:
		return true
	default:
		return false
	}
}

func DefaultOutputFormat(name string) common.OutputFmt {
	switch name {
	case MOBI:
		return common.OutputFmtKfx
	default:
		return common.OutputFmtEpub2
	}
}

func SupportsOutputFormat(name string, format common.OutputFmt) bool {
	switch name {
	case MOBI:
		return format.IsKindle()
	case EPUB:
		return format == common.OutputFmtEpub2 || format == common.OutputFmtEpub3
	default:
		return false
	}
}
