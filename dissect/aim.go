package dissect

import (
	"bytes"
	"encoding/binary"
	"math"
	"sort"
)

// Y11S3+: where each player looks (yaw and pitch) and their stance, from the camera.
//
// Besides the character, each player has a camera object in a stream of state lists. Entries of
// [u64 object][f32 x, y, z][u32 0] carry, for the camera, either its forward direction (a unit
// vector, about 29 times a second) or its position (sent as it moves). The camera whose positions
// sit just above a character's feet is that player's.
//
// Checked on kills: the killer's camera points at the victim within a median 4° of yaw and 3° of
// pitch. The camera sits about 1.0-1.4 m above the feet standing (lowest when sprinting) and 0.5-0.85 m crouched; the two overlap, so stance is an estimate.

// AimSample is where a player looked at a moment: yaw as in PlayerPosition (degrees, 0 = +x,
// 90 = +y) and pitch in degrees, positive up.
type AimSample struct {
	T     float64 `json:"t"`
	Yaw   float32 `json:"yaw"`
	Pitch float32 `json:"pitch"`
}

// StanceChange is a moment a player's stance changed: "stand", "crouch" or "prone", judged from
// the camera's height above the feet. It is only known while the player moves the camera.
type StanceChange struct {
	T      float64 `json:"t"`
	Stance string  `json:"stance"`
}

const (
	aimSampleStep  = 0.2 // seconds between kept aim samples
	cameraNearFeet = 1.0 // metres: a camera position counts only this close to the feet, sideways
	crouchHeight   = 0.85
	proneHeight    = 0.4
)

func unitVector(x, y, z float32) bool {
	n := x*x + y*y + z*z
	return n > 0.97 && n < 1.03
}

func readVec(b []byte) (float32, float32, float32) {
	return math.Float32frombits(binary.LittleEndian.Uint32(b)),
		math.Float32frombits(binary.LittleEndian.Uint32(b[4:])),
		math.Float32frombits(binary.LittleEndian.Uint32(b[8:]))
}

// cameraObjects pairs each character with its camera object: of the objects whose
// [u64 id][f32 x, y, z][u32 0] entries hold both unit vectors (directions) and positions, the
// camera is the one whose positions sit right above that character's feet.
func (r *Reader) cameraObjects(pawns map[uint32]*objectTrack) map[uint32]uint64 {
	b := r.b
	type cand struct {
		units int
		pos   []int // offsets of position entries
		some  []int // every 64th direction entry, to index its chunks
	}
	cands := make(map[uint64]*cand)
	for o := 0; o+24 <= len(b); o++ {
		if b[o+20] != 0 || b[o+21] != 0 || b[o+22] != 0 || b[o+23] != 0 || b[o]&0x0F != 0 {
			continue
		}
		id := binary.LittleEndian.Uint64(b[o:])
		if hi := id >> 32; hi < 0x100 || hi > 0xFFFF {
			continue
		}
		x, y, z := readVec(b[o+8:])
		c := cands[id]
		if unitVector(x, y, z) {
			if c == nil {
				c = &cand{}
				cands[id] = c
			}
			if c.units%64 == 0 {
				c.some = append(c.some, o)
			}
			c.units++
		} else if c != nil && math.Abs(float64(x)) < 500 && math.Abs(float64(y)) < 500 && math.Abs(float64(z)) < 200 {
			c.pos = append(c.pos, o)
		}
	}
	// the state stream is a chunk chain of its own: index it
	var marks []int
	for _, c := range cands {
		if c.units >= 200 && len(c.pos) >= 20 {
			marks = append(marks, c.some...)
			for k := 0; k < len(c.pos); k += 16 {
				marks = append(marks, c.pos[k])
			}
		}
	}
	r.coverChunks(marks)
	type feet struct {
		tick    uint32
		x, y, z float32
	}
	feetOf := func(o *objectTrack) []feet {
		var fs []feet
		for i, p := range o.positions {
			if i < len(o.flags) && (o.flags[i] == 1 || o.flags[i] == 3) {
				fs = append(fs, feet{o.ticks[i], p.X, p.Y, p.Z})
			}
		}
		sort.Slice(fs, func(i, j int) bool { return fs[i].tick < fs[j].tick })
		return fs
	}
	tracks := make(map[uint32][]feet)
	for id, o := range pawns {
		tracks[id] = feetOf(o)
	}
	type pair struct {
		pawn uint32
		cam  uint64
		n    int
	}
	var all []pair
	for id, c := range cands {
		if c.units < 200 || len(c.pos) < 20 {
			continue
		}
		hits := make(map[uint32]int)
		for _, o := range c.pos {
			tick, ok := r.tickAt(o)
			if !ok {
				continue
			}
			x, y, _ := readVec(b[o+8:])
			for pid, fs := range tracks {
				j := sort.Search(len(fs), func(j int) bool { return fs[j].tick >= tick })
				if j == len(fs) {
					j--
				}
				if j < 0 {
					continue
				}
				f := fs[j]
				if d := int64(f.tick) - int64(tick); d > 30 || d < -30 {
					continue
				}
				if math.Hypot(float64(x-f.x), float64(y-f.y)) <= cameraNearFeet {
					hits[pid]++
				}
			}
		}
		for pid, n := range hits {
			if n >= 10 && n*2 >= len(c.pos) {
				all = append(all, pair{pid, id, n})
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].n > all[j].n })
	out := make(map[uint32]uint64)
	used := make(map[uint64]bool)
	for _, p := range all {
		if _, done := out[p.pawn]; done || used[p.cam] {
			continue
		}
		out[p.pawn] = p.cam
		used[p.cam] = true
	}
	return out
}

// cameraTracks reads each player's aim and stance.
func (r *Reader) cameraTracks(o *objectTrack, cam uint64) ([]AimSample, []StanceChange) {
	var needle [8]byte
	binary.LittleEndian.PutUint64(needle[:], cam)
	type feet struct {
		tick    uint32
		x, y, z float32
	}
	var fs []feet
	for i, p := range o.positions {
		if i < len(o.flags) && (o.flags[i] == 1 || o.flags[i] == 3) {
			fs = append(fs, feet{o.ticks[i], p.X, p.Y, p.Z})
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].tick < fs[j].tick })
	var aims []AimSample
	var stances []StanceChange
	lastAim := math.Inf(-1)
	cur, pending, pendingN := "", "", 0
	b := r.b
	for i := 0; ; {
		k := bytes.Index(b[i:], needle[:])
		if k < 0 {
			break
		}
		at := i + k
		i = at + 8
		if at+20 > len(b) {
			break
		}
		x, y, z := readVec(b[at+8:])
		if math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.IsNaN(float64(z)) {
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
		if unitVector(x, y, z) {
			if t-lastAim >= aimSampleStep {
				yaw := math.Atan2(float64(y), float64(x)) * 180 / math.Pi
				pitch := math.Asin(math.Max(-1, math.Min(1, float64(z)))) * 180 / math.Pi
				aims = append(aims, AimSample{T: math.Round(t*100) / 100, Yaw: float32(math.Round(yaw*10) / 10), Pitch: float32(math.Round(pitch*10) / 10)})
				lastAim = t
			}
			continue
		}
		if len(fs) == 0 || math.Abs(float64(x)) > 500 || math.Abs(float64(y)) > 500 {
			continue
		}
		j := sort.Search(len(fs), func(j int) bool { return fs[j].tick >= tick })
		if j == len(fs) {
			j--
		}
		f := fs[j]
		if d := int64(f.tick) - int64(tick); d > 30 || d < -30 {
			continue
		}
		if math.Hypot(float64(x-f.x), float64(y-f.y)) > cameraNearFeet {
			continue
		}
		h := z - f.z
		s := "stand"
		switch {
		case h < proneHeight:
			s = "prone"
		case h < crouchHeight:
			s = "crouch"
		}
		if s == cur {
			pending, pendingN = "", 0
			continue
		}
		if s == pending {
			pendingN++
		} else {
			pending, pendingN = s, 1
		}
		if pendingN >= 2 || cur == "" {
			cur, pending, pendingN = s, "", 0
			stances = append(stances, StanceChange{T: math.Round(t*100) / 100, Stance: s})
		}
	}
	return aims, stances
}
