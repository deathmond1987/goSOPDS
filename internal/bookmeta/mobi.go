package bookmeta

import (
	"encoding/binary"
	"errors"
	"strings"
	"time"
)

var errMOBI = errors.New("invalid mobi file")

type MobiFile struct {
	data       []byte
	numRecords int
	offsets    []uint32
	record0    []byte
	palmName   string
	modDate    uint32
	isMobi     bool
	headerLen  uint32
	minVersion uint32
	firstImage uint32
	fullOff    uint32
	fullLen    uint32
	exth       map[uint32][]byte
}

func OpenMobi(data []byte) (*MobiFile, error) {
	if len(data) < 78 {
		return nil, errMOBI
	}
	mf := &MobiFile{data: data, exth: map[uint32][]byte{}}
	name, err := toStr(data[0:32])
	if err != nil {
		return nil, errMOBI
	}
	mf.palmName = strings.Trim(name, "\x00 \t")
	mf.modDate = binary.BigEndian.Uint32(data[40:44])
	mf.numRecords = int(binary.BigEndian.Uint16(data[76:78]))
	if mf.numRecords <= 0 || 78+mf.numRecords*8 > len(data) {
		return nil, errMOBI
	}
	mf.offsets = make([]uint32, mf.numRecords)
	for i := 0; i < mf.numRecords; i++ {
		mf.offsets[i] = binary.BigEndian.Uint32(data[78+i*8 : 82+i*8])
	}
	off0 := int(mf.offsets[0])
	end0 := len(data)
	if mf.numRecords > 1 {
		end0 = int(mf.offsets[1])
		if end0 > len(data) {
			end0 = len(data)
		}
	}
	if off0 > len(data) || off0 > end0 {
		return nil, errMOBI
	}
	mf.record0 = data[off0:end0]
	if string(data[60:64])+string(data[64:68]) != "BOOKMOBI" {
		return mf, nil
	}
	mf.isMobi = true
	if len(mf.record0) < 132 {
		return nil, errMOBI
	}
	mf.headerLen = binary.BigEndian.Uint32(mf.record0[20:24])
	mf.fullOff = binary.BigEndian.Uint32(mf.record0[84:88])
	mf.fullLen = binary.BigEndian.Uint32(mf.record0[88:92])
	mf.minVersion = binary.BigEndian.Uint32(mf.record0[104:108])
	mf.firstImage = binary.BigEndian.Uint32(mf.record0[108:112])
	exthFlags := binary.BigEndian.Uint32(mf.record0[128:132])
	if mf.fullLen > 0 {
		if int(mf.fullOff)+int(mf.fullLen) > len(mf.record0) {
			return nil, errMOBI
		}
		if _, err := toStr(mf.record0[mf.fullOff : mf.fullOff+mf.fullLen]); err != nil {
			return nil, errMOBI
		}
	}
	if mf.headerLen > 0xE4 && mf.minVersion >= 5 && exthFlags&0x40 != 0 {
		if err := mf.parseEXTH(); err != nil {
			return nil, err
		}
	}
	return mf, nil
}

func (mf *MobiFile) parseEXTH() error {
	addr := int(0x10 + mf.headerLen)
	if addr+12 > len(mf.record0) {
		return errMOBI
	}
	if string(mf.record0[addr:addr+4]) != "EXTH" {
		return errMOBI
	}
	count := binary.BigEndian.Uint32(mf.record0[addr+8 : addr+12])
	off := 12
	for i := uint32(0); i < count; i++ {
		if addr+off+8 > len(mf.record0) {
			return errMOBI
		}
		rtype := binary.BigEndian.Uint32(mf.record0[addr+off : addr+off+4])
		rlen := int(binary.BigEndian.Uint32(mf.record0[addr+off+4 : addr+off+8]))
		if rlen < 8 || addr+off+rlen > len(mf.record0) {
			return errMOBI
		}
		mf.exth[rtype] = mf.record0[addr+off+8 : addr+off+rlen]
		off += rlen
	}
	return nil
}

func (mf *MobiFile) DocDate() string {
	v := mf.modDate
	base := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	if v&0x80000000 != 0 {
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return base.Add(time.Duration(v) * time.Second).Format("2006-01-02")
}

func (mf *MobiFile) Cover() ([]byte, error) {
	if !mf.isMobi {
		return nil, errMOBI
	}
	b, ok := mf.exth[201]
	if !ok || len(b) != 4 {
		return nil, errMOBI
	}
	rn := int(binary.BigEndian.Uint32(b[:4])) + int(mf.firstImage)
	if rn < 0 || rn >= mf.numRecords {
		return nil, errMOBI
	}
	off := int(mf.offsets[rn])
	end := len(mf.data)
	if rn+1 < mf.numRecords {
		end = int(mf.offsets[rn+1])
		if end > len(mf.data) {
			end = len(mf.data)
		}
	}
	if off > len(mf.data) || off > end {
		return nil, errMOBI
	}
	return mf.data[off:end], nil
}

func parseMOBI(data []byte, filename string) (*Meta, error) {
	mf, err := OpenMobi(data)
	if err != nil {
		return nil, err
	}
	m := &Meta{Name: filename, Title: filename, Format: extFormat(filename)}
	if mf.isMobi && mf.fullLen > 0 {
		b := mf.record0[mf.fullOff : mf.fullOff+mf.fullLen]
		if len(b) > 0 {
			s, terr := toStr(b)
			if terr != nil {
				return nil, errMOBI
			}
			if t := strings.TrimSpace(s); t != "" {
				m.Title = t
			}
		}
	} else if t := strings.TrimSpace(mf.palmName); t != "" {
		m.Title = t
	}
	if mf.isMobi {
		author := "unknown"
		if b, ok := mf.exth[100]; ok {
			s, terr := toStr(b)
			if terr != nil {
				return nil, errMOBI
			}
			author = s
		}
		m.Authors = []Author{{Name: author}}
	}
	m.DocDate = mf.DocDate()
	return m, nil
}
