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
	// older seasons have their own reinforcement records
	addReinforcements := len(r.Reinforcements) == 0
	for i, d := range ds {
		if used[i] {
			continue
		}
		switch d.delta {
		case 15:
			// +15 is a player's own gadget being used or set off (checked in-game), not a camera
		case 25:
			r.recordScoreBasedDestruction(d.username, "utility", d.time)
		case 10:
			if r.getPlayerTeamRole(d.username) == Attack {
				if k := r.attackerCameraKill(d); k >= 0 {
					r.CameraDestructions = append(r.CameraDestructions, CameraDestruction{
						DestroyedBy: d.username, TimeInSeconds: d.time, ObjectID: r.Cameras[k].ObjectID})
				}
				break
			}
			if r.getPlayerTeamRole(d.username) != Defense {
				break
			}
			switch r.defenderPlusTen(d) {
			case "reinforcement":
				if addReinforcements {
					r.Reinforcements = append(r.Reinforcements, Reinforcement{Username: d.username, TimeInSeconds: d.time})
				}
			case "drone":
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

// defenderPlusTen classifies a defender's own +10 (not part of a team-wide +10). Reinforcing puts
// the weapon away, so a gun drawn again within 3 s marks a reinforcement. Otherwise a gun in hand
// aimed within droneAimDeg of a drone's last known position marks a drone kill. Anything else
// (a gadget of theirs going off, taking fire while holding a gadget, ...) is "".
// Checked against moments confirmed in-game: 2 reinforcements, 2 drone kills, a Thorn trap going
// off and getting shot holding a C4.
func (r *Reader) defenderPlusTen(d scoreDelta) string {
	t, ok := r.scoreDeltaTime(d)
	if !ok {
		return ""
	}
	held, redrawn := r.heldAround(d.username, t)
	if redrawn {
		return "reinforcement"
	}
	if held != "primary" && held != "secondary" {
		return ""
	}
	var drones []PlayerPosition
	for _, g := range r.Gadgets {
		if g.Kind != "drone" || g.Team == string(Defense) {
			continue
		}
		var last *PlayerPosition
		for i := range g.Path {
			q := &g.Path[i]
			if q.T == nil || *q.T > t+0.5 {
				break
			}
			last = q
		}
		if last != nil {
			drones = append(drones, *last)
		}
	}
	if r.aimedAt(d.username, t, drones, droneAimDeg, droneMaxDist) >= 0 {
		return "drone"
	}
	return ""
}

// attackerCameraKill returns the camera an attacker's own +10 destroyed: they held a gun and aimed
// within cameraAimDeg of it, from 1.5 s before to 0.5 s after the score. -1 if none.
// Checked against 3 camera kills confirmed in-game (aim 0.4°, 0.6° and 1.1° off).
func (r *Reader) attackerCameraKill(d scoreDelta) int {
	if len(r.Cameras) == 0 {
		return -1
	}
	t, ok := r.scoreDeltaTime(d)
	if !ok {
		return -1
	}
	if held, _ := r.heldAround(d.username, t); held != "primary" && held != "secondary" {
		return -1
	}
	pts := make([]PlayerPosition, len(r.Cameras))
	for i, c := range r.Cameras {
		pts[i] = PlayerPosition{X: c.X, Y: c.Y, Z: c.Z}
	}
	return r.aimedAt(d.username, t, pts, cameraAimDeg, cameraMaxDist)
}

func (r *Reader) scoreDeltaTime(d scoreDelta) (float64, bool) {
	if !d.hasTick {
		return 0, false
	}
	return r.elapsedAt(d.tick)
}

// heldAround returns the slot a player held at t, and whether they drew a gun again from 0.5 s
// before to 3 s after t.
func (r *Reader) heldAround(username string, t float64) (held WeaponSlot, redrawn bool) {
	for _, h := range r.HeldItems {
		if h.Username != username {
			continue
		}
		if h.T > t-0.5 && h.T <= t+3 && (h.Slot == "primary" || h.Slot == "secondary") {
			redrawn = true
		}
		if h.T <= t {
			held = h.Slot
		}
	}
	return held, redrawn
}

// aimedAt returns the index of the first target the player aimed within maxDeg of (yaw and pitch,
// from eye height 1.5 m) from 1.5 s before to 0.5 s after t, ignoring targets beyond maxDist
// metres. The score lands around the shot, so the window spans both sides. -1 if none.
func (r *Reader) aimedAt(username string, t float64, targets []PlayerPosition, maxDeg, maxDist float64) int {
	var mv *EntityPositions
	for i := range r.Movements {
		if r.Movements[i].Username == username {
			mv = &r.Movements[i]
		}
	}
	if mv == nil || len(mv.Positions) == 0 || mv.Positions[0].T == nil {
		return -1
	}
	var aims []AimSample
	for _, a := range mv.Aim {
		if a.T >= t-1.5 && a.T <= t+0.5 {
			aims = append(aims, a)
		}
	}
	if len(aims) == 0 {
		return -1
	}
	pos, ok := nearestSample(mv.Positions, t-0.5, 1.5)
	if !ok {
		return -1
	}
	for k, q := range targets {
		dx, dy := float64(q.X-pos.X), float64(q.Y-pos.Y)
		dz := float64(q.Z - (pos.Z + 1.5))
		dist := math.Hypot(dx, dy)
		if dist < 0.5 || dist > maxDist {
			continue
		}
		bearing := math.Atan2(dy, dx) * 180 / math.Pi
		elev := math.Atan2(dz, dist) * 180 / math.Pi
		for _, a := range aims {
			yawErr := math.Mod(float64(a.Yaw)-bearing+540, 360) - 180
			if math.Hypot(yawErr, float64(a.Pitch)-elev) <= maxDeg {
				return k
			}
		}
	}
	return -1
}

const (
	droneAimDeg   = 10
	droneMaxDist  = 40
	cameraAimDeg  = 3
	cameraMaxDist = 40
)
