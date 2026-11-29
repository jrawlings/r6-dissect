package dissect

import (
	"math"
	"sort"
)

// Scan is a team-wide +10: the game gives every player on a team +10 score at once, the dead
// included. On attack in prep it is an enemy scanned by a drone. Most of the time it follows within
// a second of a teammate being downed or killed (AfterTeammateDown); what it rewards then isn't
// known. The others, during the action phase, are most likely scans by drones or cameras.
type Scan struct {
	Team              TeamRole `json:"team"`
	T                 float64  `json:"t"`       // same scale as MatchUpdate.ElapsedSeconds
	Players           int      `json:"players"` // teammates credited
	AfterTeammateDown bool     `json:"afterTeammateDown,omitempty"`
}

type scoreDelta struct {
	idx      int
	username string
	delta    uint32
	time     float64 // countdown, as the score-based guesses use
	elapsed  float64
	tick     uint32
	hasTick  bool
}

func (r *Reader) noteScoreDelta(idx int, username string, delta uint32) {
	d := scoreDelta{idx: idx, username: username, delta: delta, time: r.time, elapsed: r.elapsed()}
	d.tick, d.hasTick = r.tickAt(r.offset)
	r.scoreDeltas = append(r.scoreDeltas, d)
}

// minScanPlayers is the fewest teammates a team-wide +10 is credited to. The game credits the
// whole team, but score records of a player or two are sometimes missing.
const minScanPlayers = 4

// classifyScoreDeltas turns team-wide +10s into scans and passes the rest to the score-based
// guesses (drone, camera, gadget). A +10 that four or more teammates get within a second is a
// scan, never a drone or camera kill.
func (r *Reader) classifyScoreDeltas() {
	ds := r.scoreDeltas
	team := func(d scoreDelta) int {
		if d.idx < 0 || d.idx >= len(r.Header.Players) {
			return -1
		}
		return r.Header.Players[d.idx].TeamIndex
	}
	used := make([]bool, len(ds))
	for i, d := range ds {
		if used[i] || d.delta != 10 || team(d) < 0 {
			continue
		}
		group := []int{}
		seen := map[int]bool{}
		for j := i; j < len(ds); j++ {
			e := ds[j]
			if math.Abs(e.time-d.time) > 1 {
				if e.time > d.time {
					break
				}
				continue
			}
			if used[j] || e.delta != 10 || team(e) != team(d) || seen[e.idx] {
				continue
			}
			seen[e.idx] = true
			group = append(group, j)
		}
		if len(group) < minScanPlayers {
			continue
		}
		t := d.elapsed
		if d.hasTick {
			if et, ok := r.elapsedAt(d.tick); ok {
				t = math.Round(et*100) / 100
			}
		}
		ti := team(d)
		var role TeamRole
		if ti < len(r.Header.Teams) {
			role = r.Header.Teams[ti].Role
		}
		r.Scans = append(r.Scans, Scan{Team: role, T: t, Players: len(group), AfterTeammateDown: r.teammateDownBefore(ti, t)})
		for _, j := range group {
			used[j] = true
		}
	}
	sort.SliceStable(r.Scans, func(a, b int) bool { return r.Scans[a].T < r.Scans[b].T })
	for i, d := range ds {
		if used[i] {
			continue
		}
		switch d.delta {
		case 15:
			// defenders get +15 for other things; only attackers destroy cameras
			if r.getPlayerTeamRole(d.username) == Attack {
				r.recordScoreBasedDestruction(d.username, "camera", d.time)
			}
		case 25:
			r.recordScoreBasedDestruction(d.username, "utility", d.time)
		case 10:
			if r.getPlayerTeamRole(d.username) == Defense {
				r.recordScoreBasedDestruction(d.username, "drone", d.time)
			}
		case 20:
			r.recordScoreBasedDestruction(d.username, "gadget_deploy", d.time)
		}
	}
}

// teammateDownBefore reports whether a player of team ti was downed or killed in the second before t.
func (r *Reader) teammateDownBefore(ti int, t float64) bool {
	for _, u := range r.MatchFeedback {
		if u.Type != Kill && u.Type != DBNO {
			continue
		}
		et := u.ElapsedSeconds
		if u.T != nil {
			et = *u.T
		}
		if dt := t - et; dt < 0 || dt > 1 {
			continue
		}
		for _, p := range r.Header.Players {
			if p.Username == u.Target && p.TeamIndex == ti {
				return true
			}
		}
	}
	return false
}
