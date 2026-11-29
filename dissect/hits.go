package dissect

import (
	"math"
	"sort"
)

// HealthEvent is one change in a player's health (Y11S3+), read from the health timeline.
//
// Kind is "hit" (health dropped), "down" (dropped to 0), "revive" (rose from 0) or "heal" (rose
// otherwise, including armor and boosts). For hits and downs, By is the enemy who was aimed at the
// player at that moment (within 15°, at most 60 m away), the most likely shooter. It is inferred
// from positions and facing, not read from the replay: checked against the kill feed it names the
// killer for 82% of killing hits, names someone else for 7% and no one for 11%.
type HealthEvent struct {
	T          float64  `json:"t"`
	Username   string   `json:"username"`
	Kind       string   `json:"kind"`
	HP         uint32   `json:"hp"`
	Change     int      `json:"change"`
	By         string   `json:"by,omitempty"`
	ByFacing   *float64 `json:"byFacing,omitempty"`   // degrees between By's facing and the player
	ByDistance *float64 `json:"byDistance,omitempty"` // metres
	// downs only: whether the kill feed has a down or kill of this player within 2 seconds.
	// Downs that are revived are often missing from the feed.
	InFeed bool `json:"inFeed,omitempty"`
}

const (
	shooterMaxFacing   = 15.0
	shooterMaxDistance = 60.0
	positionTolerance  = 1.0
	yawTolerance       = 0.5
)

type timedTrack struct {
	team   int
	pos    []PlayerPosition // samples with T
	yaw    []PlayerPosition // samples with T and Yaw
	diedAt float64
}

func nearestSample(s []PlayerPosition, t, tol float64) (PlayerPosition, bool) {
	i := sort.Search(len(s), func(i int) bool { return *s[i].T >= t })
	best, bestD := -1, tol
	for _, k := range []int{i - 1, i} {
		if k < 0 || k >= len(s) {
			continue
		}
		if d := math.Abs(*s[k].T - t); d <= bestD {
			best, bestD = k, d
		}
	}
	if best < 0 {
		return PlayerPosition{}, false
	}
	return s[best], true
}

// healthEvents turns the health timeline into hits, downs, revives and heals.
func (r *Reader) healthEvents() []HealthEvent {
	if len(r.Health) == 0 {
		return nil
	}
	team := make(map[string]int)
	for _, p := range r.Header.Players {
		team[p.Username] = p.TeamIndex
	}
	tracks := make(map[string]*timedTrack)
	for _, m := range r.Movements {
		if m.Username == "" {
			continue
		}
		tr := &timedTrack{team: team[m.Username], diedAt: math.Inf(1)}
		for _, p := range m.Positions {
			if p.T == nil {
				continue
			}
			tr.pos = append(tr.pos, p)
			if p.Yaw != 0 {
				tr.yaw = append(tr.yaw, p)
			}
		}
		tracks[m.Username] = tr
	}
	for _, u := range r.MatchFeedback {
		if u.Type != Kill || u.T == nil {
			continue
		}
		if tr, ok := tracks[u.Target]; ok && *u.T < tr.diedAt {
			tr.diedAt = *u.T
		}
	}
	shooter := func(victim string, t float64) (string, float64, float64, bool) {
		v, ok := tracks[victim]
		if !ok {
			return "", 0, 0, false
		}
		vp, ok := nearestSample(v.pos, t, positionTolerance)
		if !ok {
			return "", 0, 0, false
		}
		best, bestF, bestD := "", shooterMaxFacing, 0.0
		for name, tr := range tracks {
			if tr.team == v.team || tr.diedAt < t-0.2 {
				continue
			}
			kp, ok := nearestSample(tr.pos, t, positionTolerance)
			if !ok {
				continue
			}
			ky, ok := nearestSample(tr.yaw, t, yawTolerance)
			if !ok {
				continue
			}
			d := math.Sqrt(sq(kp.X-vp.X) + sq(kp.Y-vp.Y) + sq(kp.Z-vp.Z))
			if d < 0.5 || d > shooterMaxDistance {
				continue
			}
			bearing := math.Atan2(float64(vp.Y-ky.Y), float64(vp.X-ky.X)) * 180 / math.Pi
			f := math.Abs(math.Mod(float64(ky.Yaw)-bearing+540, 360) - 180)
			if f <= bestF {
				best, bestF, bestD = name, f, d
			}
		}
		return best, bestF, bestD, best != ""
	}
	inFeed := func(victim string, t float64) bool {
		for _, u := range r.MatchFeedback {
			if (u.Type == Kill || u.Type == DBNO) && u.Target == victim && u.T != nil && math.Abs(*u.T-t) <= 2 {
				return true
			}
		}
		return false
	}
	var out []HealthEvent
	for _, h := range r.Health {
		for i := 1; i < len(h.Points); i++ {
			a, b := h.Points[i-1], h.Points[i]
			change := int(b.HP) - int(a.HP)
			if change == 0 || change == -1 { // -1: boost health decaying
				continue
			}
			e := HealthEvent{T: b.T, Username: h.Username, HP: b.HP, Change: change}
			switch {
			case change < 0 && b.HP == 0:
				e.Kind = "down"
				e.InFeed = inFeed(h.Username, b.T)
			case change < 0:
				e.Kind = "hit"
			case a.HP == 0:
				e.Kind = "revive"
			default:
				e.Kind = "heal"
			}
			if change < 0 {
				if by, f, d, ok := shooter(h.Username, b.T); ok {
					f, d = math.Round(f), math.Round(d*10)/10
					e.By, e.ByFacing, e.ByDistance = by, &f, &d
				}
			}
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}

func sq(v float32) float64 { return float64(v) * float64(v) }
