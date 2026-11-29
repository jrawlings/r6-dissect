package dissect

import (
	"bytes"
	"sort"
)

// Camera is one of the map's built-in cameras (Y11S3+): a fixed map object, sent once when the
// round file opens, whose record carries the camera signature below. Its ID is stable from match to
// match on a map.
type Camera struct {
	ObjectID uint32  `json:"objectId"`
	X        float32 `json:"x"`
	Y        float32 `json:"y"`
	Z        float32 `json:"z"`
}

var (
	cameraSigA = []byte{0x01, 0x00, 0x80, 0x00}
	cameraSigB = []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x82, 0x42, 0x00, 0x00, 0x01}
)

// isCameraRecord reports whether the bytes after a flag-31 object record's position are a
// built-in camera's: a rotation, then 01 00 80 00, five varying bytes, then 6 zero bytes,
// 82 42 00 00 01. Checked on Bank, Chalet, Consulate, Kafe and Outback: 6 to 10 objects a map,
// including every object attackers were seen shooting for a lone +10.
func isCameraRecord(raw []byte) bool {
	return len(raw) >= 40 && bytes.Equal(raw[20:24], cameraSigA) && bytes.Equal(raw[29:40], cameraSigB)
}

func (r *Reader) findCameras(pawns map[uint32]*objectTrack) {
	for id, o := range r.objects {
		if _, isPawn := pawns[id]; isPawn {
			continue
		}
		for i, p := range o.positions {
			if i < len(o.flags) && o.flags[i] == 31 && i < len(o.raw) && isCameraRecord(o.raw[i]) {
				r.Cameras = append(r.Cameras, Camera{ObjectID: id, X: p.X, Y: p.Y, Z: p.Z})
				break
			}
		}
	}
	sortCameras(r.Cameras)
}

func sortCameras(c []Camera) {
	sort.Slice(c, func(i, j int) bool { return c[i].ObjectID < c[j].ObjectID })
}
