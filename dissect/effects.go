package dissect

import (
	"bytes"
	"encoding/binary"
	"math"
	"sort"
)

// Effect is a fire or explosion the replay draws (Y11S3+): a gas pipe going off, a fire, a
// blast. Its record holds a counter that grows while the effect spreads, at a fixed spot.
type Effect struct {
	ID    uint32  `json:"id"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	X     float32 `json:"x"`
	Y     float32 `json:"y"`
	Z     float32 `json:"z"`
	Size  uint32  `json:"size"`
	// Hazard: the effect sits on a map object of the kinds gas pipes are (two entity types,
	// within hazardObjectReach): a gas pipe or similar map hazard going off
	Hazard bool `json:"hazard,omitempty"`
	// nearest static map object, for working out what the effect came from
	nearEntity byte
	nearDist   float64
}

// hazardObjectReach is how close (metres, flat) a hazard's effect is to its map object
const hazardObjectReach = 1.0

// effectTag starts an effect record: [id u32] 1e 00 00 00 [count u32] [x y z f32] 1.0
var effectTag = []byte{0x1e, 0, 0, 0}

func (r *Reader) findEffects(pawns map[uint32]*objectTrack) {
	one := []byte{0, 0, 0x80, 0x3f}
	f := func(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(r.b[o:])) }
	byID := make(map[uint32]*Effect)
	for i := 4; ; {
		k := bytes.Index(r.b[i:], effectTag)
		if k < 0 {
			break
		}
		at := i + k
		i = at + 1
		if at+24 > len(r.b) || !bytes.Equal(r.b[at+20:at+24], one) {
			continue
		}
		n := binary.LittleEndian.Uint32(r.b[at+4:])
		x, y, z := f(at+8), f(at+12), f(at+16)
		if n == 0 || n > 500 || !plausible(x, y, z) {
			continue
		}
		tick, ok := r.tickAt(at)
		if !ok {
			continue
		}
		t, ok := r.elapsedAt(tick)
		if !ok {
			continue
		}
		id := binary.LittleEndian.Uint32(r.b[at-4:])
		e := byID[id]
		if e == nil {
			e = &Effect{ID: id, Start: t, End: t, X: x, Y: y, Z: z}
			byID[id] = e
		}
		e.Start, e.End = math.Min(e.Start, t), math.Max(e.End, t)
		if n > e.Size {
			e.Size = n
		}
	}
	r.Effects = r.Effects[:0]
	for _, e := range byID {
		e.Start, e.End = math.Round(e.Start*100)/100, math.Round(e.End*100)/100
		e.nearDist = math.Inf(1)
		for oid, o := range r.objects {
			if _, isPawn := pawns[oid]; isPawn || len(o.positions) == 0 || len(o.positions) > 3 {
				continue
			}
			p := o.positions[0]
			dz := math.Abs(float64(p.Z - e.Z))
			if dz > 1.5 {
				continue
			}
			if d := math.Hypot(float64(p.X-e.X), float64(p.Y-e.Y)); d < e.nearDist {
				e.nearDist, e.nearEntity = d, o.entity
			}
		}
		e.Hazard = e.nearDist <= hazardObjectReach && (e.nearEntity == 128 || e.nearEntity == 192)
		r.Effects = append(r.Effects, *e)
	}
	sort.Slice(r.Effects, func(i, j int) bool { return r.Effects[i].Start < r.Effects[j].Start })
}

func plausible(x, y, z float32) bool {
	return math.Abs(float64(x)) < 300 && math.Abs(float64(y)) < 300 && math.Abs(float64(z)) < 60 &&
		!math.IsNaN(float64(x)) && !math.IsNaN(float64(y)) && !math.IsNaN(float64(z))
}
