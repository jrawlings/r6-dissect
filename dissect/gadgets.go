package dissect

import (
	"math"
	"sort"
)

// Gadget is a non-player object that moved through the round with a position (Y11S3+): a drone,
// a thrown or fired utility (grenade, projectile), or a placed device or camera.
//
// Kind is a guess from how the object is sent and how far it moved: "drone" (long-lived and
// moving), "thrown" (a short arc), or "placed" (barely moves). Owner is the player standing within
// 2 m of the object when it first appears, so it is empty for drones launched in the preparation
// phase, before attackers' characters exist, and for anything that appears away from its user.
type Gadget struct {
	ObjectID uint32           `json:"objectId"`
	Kind     string           `json:"kind"`
	Owner    string           `json:"owner,omitempty"`
	Team     string           `json:"team,omitempty"`
	Start    float64          `json:"start"`
	End      float64          `json:"end"`
	Path     []PlayerPosition `json:"path"` // about two samples a second
}

const (
	gadgetMinSamples  = 10
	gadgetOwnerRadius = 2.0
	gadgetPathStep    = 0.5 // seconds between kept samples
)

func (r *Reader) finalizeGadgets(pawns map[uint32]*objectTrack) {
	r.findCameras(pawns)
	r.findEffects(pawns)
	if len(r.clockSamples) == 0 {
		return
	}
	// player tracks on the round clock, for owners
	type sample struct {
		t       float64
		x, y, z float32
	}
	players := make(map[string][]sample)
	team := make(map[string]string)
	for _, p := range r.Header.Players {
		if p.TeamIndex >= 0 && p.TeamIndex < len(r.Header.Teams) {
			team[p.Username] = string(r.Header.Teams[p.TeamIndex].Role)
		}
	}
	for _, m := range r.Movements {
		if m.Username == "" {
			continue
		}
		for _, p := range m.Positions {
			if p.T != nil {
				players[m.Username] = append(players[m.Username], sample{*p.T, p.X, p.Y, p.Z})
			}
		}
	}
	near := func(s []sample, t float64) (sample, bool) {
		i := sort.Search(len(s), func(i int) bool { return s[i].t >= t })
		best, bd := -1, 1.0
		for _, k := range []int{i - 1, i} {
			if k >= 0 && k < len(s) && math.Abs(s[k].t-t) <= bd {
				best, bd = k, math.Abs(s[k].t-t)
			}
		}
		if best < 0 {
			return sample{}, false
		}
		return s[best], true
	}
	var out []Gadget
	for id, o := range r.objects {
		if _, isPawn := pawns[id]; isPawn {
			continue
		}
		var path []PlayerPosition
		var times []float64
		for i, p := range o.positions {
			if i >= len(o.flags) || (o.flags[i] != 1 && o.flags[i] != 3) {
				continue
			}
			if junkGadgetSample(p) {
				continue
			}
			t, ok := r.elapsedAt(o.ticks[i])
			if !ok {
				continue
			}
			p.Yaw = 0
			times = append(times, t)
			path = append(path, p)
		}
		if len(path) < gadgetMinSamples {
			continue
		}
		var moved float64
		minX, maxX, minY, maxY := path[0].X, path[0].X, path[0].Y, path[0].Y
		for _, p := range path {
			minX, maxX = min(minX, p.X), max(maxX, p.X)
			minY, maxY = min(minY, p.Y), max(maxY, p.Y)
		}
		moved = math.Hypot(float64(maxX-minX), float64(maxY-minY))
		dur := times[len(times)-1] - times[0]
		g := Gadget{ObjectID: id, Start: math.Round(times[0]*100) / 100, End: math.Round(times[len(times)-1]*100) / 100}
		switch {
		case moved < 1.5:
			g.Kind = "placed"
		case dur <= 8:
			g.Kind = "thrown"
		default:
			g.Kind = "drone"
		}
		first := path[0]
		bestD := gadgetOwnerRadius
		for name, s := range players {
			if q, ok := near(s, times[0]); ok {
				d := math.Sqrt(sq(q.x-first.X) + sq(q.y-first.Y) + sq(q.z-first.Z))
				if d <= bestD {
					g.Owner, bestD = name, d
				}
			}
		}
		if g.Owner != "" {
			g.Team = team[g.Owner]
		} else if g.Kind == "drone" && times[0] < 0 {
			g.Team = string(Attack) // only attackers have drones out in the preparation phase
		}
		last := math.Inf(-1)
		for i, p := range path {
			if times[i]-last >= gadgetPathStep || i == len(path)-1 {
				t := math.Round(times[i]*100) / 100
				p.T = &t
				g.Path = append(g.Path, p)
				last = times[i]
			}
		}
		out = append(out, g)
	}
	// r.objects is a map, so break start-time ties by object ID to keep the output order stable
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].ObjectID < out[j].ObjectID
	})
	r.Gadgets = out
}

// junkGadgetSample reports a position record that isn't a position: x exactly 0 (or a denormal)
// with small y and z, or a unit vector. Stationary drones send these between real positions.
func junkGadgetSample(p PlayerPosition) bool {
	if math.Abs(float64(p.X)) < 1e-3 && math.Abs(float64(p.Y)) < 2 && math.Abs(float64(p.Z)) < 2 {
		return true
	}
	n := p.X*p.X + p.Y*p.Y + p.Z*p.Z
	return n > 0.98 && n < 1.02
}
