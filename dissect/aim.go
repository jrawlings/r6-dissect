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
// pitch. Stretches where the direction has flipped past straight down are dropped (see
// dropFlippedAim). The camera sits about 1.0-1.4 m above the feet standing (lowest when sprinting) and 0.5-0.85 m crouched; the two overlap, so stance is an estimate.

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

// counterEntry reports a camera entry that holds a small counter and two
// values in [-1, 1] rather than a position: its first word reads as a zero or
// subnormal float. In some rounds these outnumber the real positions.
func counterEntry(b []byte) bool {
	return binary.LittleEndian.Uint32(b)&0x7F800000 == 0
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
		} else if c != nil && !counterEntry(b[o+8:]) && math.Abs(float64(x)) < 500 && math.Abs(float64(y)) < 500 && math.Abs(float64(z)) < 200 {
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
		pawn     uint32
		cam      uint64
		n, total int
		cmp      int    // positions with a sample of the pawn's feet within 30 ticks
		lo, hi   uint32 // ticks of the first and last matching position
	}
	var all []pair
	best := make(map[uint64]int) // most matches any pawn has with a camera
	for id, c := range cands {
		if c.units < 200 || len(c.pos) < 20 {
			continue
		}
		type hit struct {
			n, cmp int
			lo, hi uint32
		}
		hits := make(map[uint32]*hit)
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
				h := hits[pid]
				if h == nil {
					h = &hit{lo: tick, hi: tick}
					hits[pid] = h
				}
				h.cmp++
				if math.Hypot(float64(x-f.x), float64(y-f.y)) <= cameraNearFeet {
					h.n++
					h.lo, h.hi = min(h.lo, tick), max(h.hi, tick)
				}
			}
		}
		for pid, h := range hits {
			if h.n > best[id] {
				best[id] = h.n
			}
			if h.n >= 10 {
				all = append(all, pair{pid, id, h.n, len(c.pos), h.cmp, h.lo, h.hi})
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].n > all[j].n })
	out := make(map[uint32]uint64)
	used := make(map[uint64]bool)
	for _, p := range all {
		if _, done := out[p.pawn]; done || used[p.cam] || p.n*2 < p.total {
			continue
		}
		out[p.pawn] = p.cam
		used[p.cam] = true
	}
	// A pawn left without a camera (often a player who stood still a lot: a still player sends no
	// feet positions, so a camera can't follow them on half of all its positions) takes the
	// camera that is near its feet for at least half of the positions that can be compared, and
	// that no other pawn still without a camera matches better.
	// Its look direction must also agree with the body's facing (within 30°) on at least 70% of
	// at least 20 comparable samples, as cameras matched the first way do (median 85%).
	// A pawn that matches the camera better but already has its own camera doesn't count:
	// teammates standing together match each other's cameras.
	byCam := make(map[uint64][]pair)
	for _, p := range all {
		byCam[p.cam] = append(byCam[p.cam], p)
	}
	rival := func(p pair) bool {
		for _, q := range byCam[p.cam] {
			if q.pawn == p.pawn || q.n <= p.n {
				continue
			}
			if _, has := out[q.pawn]; !has {
				return true
			}
		}
		return false
	}
	// A camera on the feet two times in three, and no other character on it more often
	// (it may fill their gaps), may follow the body only half the time (the body's facing
	// lags the camera): that looser pass runs after the 70% one, so it only adds cameras.
	for _, loose := range []bool{false, true} {
		for _, p := range all {
			if _, done := out[p.pawn]; done || used[p.cam] || p.n*2 < p.cmp || rival(p) {
				continue
			}
			share := 0.7
			if loose {
				if p.n*3 < p.cmp*2 || p.n < best[p.cam] {
					continue
				}
				share = 0.5
			}
			if o := pawns[p.pawn]; o == nil || !r.aimFollowsBody(o, p.cam, share) {
				continue
			}
			out[p.pawn] = p.cam
			used[p.cam] = true
		}
	}
	// A player's camera can change ID during the round (at the start of the action phase, for
	// one): a pawn also takes other cameras that are near its feet for at least half of the
	// positions that can be compared (a still player sends no feet positions) and that no other
	// pawn matches better. Their samples only fill the gaps in the
	// main camera's track (see tracksFor).
	r.extraCams = make(map[uint32][]uint64)
	for _, p := range all {
		if used[p.cam] || p.n*2 < p.cmp || p.n < best[p.cam] {
			continue
		}
		if _, ok := out[p.pawn]; !ok {
			continue
		}
		r.extraCams[p.pawn] = append(r.extraCams[p.pawn], p.cam)
		used[p.cam] = true
	}
	return out
}

// tracksFor reads a pawn's aim and stance from its camera, filling gaps of more than
// aimGapFill seconds in that track with samples from the extra cameras it had during the round.
func (r *Reader) tracksFor(o *objectTrack, cam uint64) ([]AimSample, []StanceChange) {
	aims, stances := r.cameraTracks(o, cam)
	extra := r.extraCams[o.id]
	if len(extra) == 0 {
		return aims, stances
	}
	main := aims
	covered := func(t float64) bool {
		i := sort.Search(len(main), func(i int) bool { return main[i].T >= t })
		for _, k := range []int{i - 1, i} {
			if k >= 0 && k < len(main) && math.Abs(main[k].T-t) <= aimGapFill/2 {
				return true
			}
		}
		return false
	}
	for _, c := range extra {
		a, _ := r.cameraTracks(o, c)
		for _, s := range a {
			if !covered(s.T) {
				aims = append(aims, s)
			}
		}
	}
	sort.SliceStable(aims, func(i, j int) bool { return aims[i].T < aims[j].T })
	var merged []AimSample
	for _, a := range aims {
		if n := len(merged); n > 0 && a.T-merged[n-1].T < aimSampleStep {
			continue
		}
		merged = append(merged, a)
	}
	return merged, stances
}

const aimGapFill = 1.0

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
	type camEntry struct {
		tick    uint32
		t       float64
		x, y, z float32
	}
	var entries []camEntry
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
		if counterEntry(b[at+8:]) {
			continue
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
		entries = append(entries, camEntry{tick, t, x, y, z})
	}
	// a camera's records are not stored in time order (the state stream comes in several
	// chains): sort them before thinning, or one late record hides all earlier ones
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].tick < entries[j].tick })
	for _, e := range entries {
		tick, t, x, y, z := e.tick, e.t, e.x, e.y, e.z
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
	return dropFlippedAim(aims, r.bodyYaw(o)), stances
}

// Sometimes a camera's forward vector swings down past vertical and stays there for a second or
// more, pointing at the floor behind the player while the character still faces forward (and
// while the player is visibly shooting). A player can't look past straight down, so these stretches
// aren't where the player looked. They are found as runs of samples pitched below
// flippedPitch whose direction mostly points more than 90° away from the character's facing, and
// dropped, with the transition samples either side.
const (
	flippedPitch     = -50
	flippedEdgePitch = -30 // samples this steep next to a flipped run belong to it
)

type yawAt struct {
	t   float64
	yaw float32
}

// aimFollowsBody reports whether a camera's look direction stays within 30° of the character's
// body facing (held up to 2.5 s) on at least 70% of at least 20 comparable samples.
func (r *Reader) aimFollowsBody(o *objectTrack, cam uint64, minShare float64) bool {
	body := r.bodyYaw(o)
	if len(body) == 0 {
		return false
	}
	aims, _ := r.cameraTracks(o, cam)
	n, k := 0, 0
	for _, a := range aims {
		i := sort.Search(len(body), func(i int) bool { return body[i].t > a.T })
		if i == 0 || a.T-body[i-1].t > 2.5 {
			continue
		}
		n++
		if math.Abs(math.Mod(float64(a.Yaw-body[i-1].yaw)+540, 360)-180) <= 30 {
			k++
		}
	}
	return n >= 20 && float64(k) >= minShare*float64(n)
}

// bodyYaw is the character's facing over time, from position records that carry it.
func (r *Reader) bodyYaw(o *objectTrack) []yawAt {
	var out []yawAt
	for i, p := range o.positions {
		if p.Yaw == 0 || i >= len(o.ticks) {
			continue
		}
		if t, ok := r.elapsedAt(o.ticks[i]); ok {
			out = append(out, yawAt{t, p.Yaw})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].t < out[j].t })
	return out
}

func dropFlippedAim(aims []AimSample, body []yawAt) []AimSample {
	if len(body) == 0 {
		return aims
	}
	facing := func(t float64) (float32, bool) {
		i := sort.Search(len(body), func(i int) bool { return body[i].t > t })
		if i == 0 || t-body[i-1].t > 2.5 {
			return 0, false
		}
		return body[i-1].yaw, true
	}
	drop := make([]bool, len(aims))
	for i := 0; i < len(aims); {
		if aims[i].Pitch >= flippedPitch {
			i++
			continue
		}
		j := i
		for j < len(aims) && aims[j].Pitch < flippedPitch {
			j++
		}
		away, known := 0, 0
		for k := i; k < j; k++ {
			if y, ok := facing(aims[k].T); ok {
				known++
				if d := math.Abs(math.Mod(float64(aims[k].Yaw-y)+540, 360) - 180); d > 90 {
					away++
				}
			}
		}
		if known > 0 && away*2 > known {
			a, b := i, j
			for a > 0 && aims[a-1].Pitch < flippedEdgePitch {
				a--
			}
			for b < len(aims) && aims[b].Pitch < flippedEdgePitch {
				b++
			}
			for k := a; k < b; k++ {
				drop[k] = true
			}
		}
		i = j
	}
	out := aims[:0:0]
	for k, a := range aims {
		if !drop[k] {
			out = append(out, a)
		}
	}
	return out
}
