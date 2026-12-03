package dissect

import (
	"math"
	"sort"
)

// HealthEvent is one change in a player's health (Y11S3+), read from the health timeline.
//
// Kind is "hit" (health dropped), "down" (dropped to 0), "revive" (rose from 0) or "heal" (rose
// otherwise, including armor and boosts). For a down the kill feed records, By is the player the
// feed credits. For other hits and downs, By is inferred from positions and facing: the enemy
// aimed at the player at that moment (within 15°, at most 60 m away). A teammate aimed at the
// player (within 10°, at most 40 m) is named instead, with ByTeammate set, when no enemy fits or
// the teammate is aimed at least 5° more squarely, and every living enemy has a position from the
// last 10 s, unless their aim runs on past the player to an
// enemy: friendly fire, which the kill feed mostly doesn't record. Downed players are never named. On a
// sample of 63 rounds the inference names the feed's killer 72% of the time, someone else 10%
// (1.3% a teammate) and no one 16%.
type HealthEvent struct {
	T        float64 `json:"t"`
	Username string  `json:"username"`
	Kind     string  `json:"kind"`
	HP       uint32  `json:"hp"`
	Change   int     `json:"change"`
	// Cause: what did the damage (see the Cause constants), when it can be told; By is who
	// is responsible, when known
	Cause      string   `json:"cause,omitempty"`
	By         string   `json:"by,omitempty"`
	ByFacing   *float64 `json:"byFacing,omitempty"`   // degrees between By's facing and the player
	ByDistance *float64 `json:"byDistance,omitempty"` // metres
	// ByTeammate is set when By is on the player's own team: no enemy was aimed at the player, but a
	// teammate was (team damage), or the kill feed credits a teammate. Most team downs never reach
	// the kill feed.
	ByTeammate bool `json:"byTeammate,omitempty"`
	// ByLateTurn: no enemy faced or aimed at the victim at the moment of the hit, and the one
	// named turned onto them within half a second before to 0.3 s after it: a weaker guess
	// (right about 2 times in 3, against about 85% otherwise)
	ByLateTurn bool `json:"byLateTurn,omitempty"`
	// ByGadget: the damage came as a gadget that hurts players (a Thorn, Kapkan or Goyo trap,
	// a Shumikha grenade...) went off within gadgetBlastRadius of the victim; By is its owner
	ByGadget uint32 `json:"byGadget,omitempty"`
	// ByTrap: the damage matches an operator's trap that isn't tracked as a gadget (a Kapkan
	// trap hits an attacker for exactly kapkanTrapDamage); By is the operator's player
	ByTrap string `json:"byTrap,omitempty"`
	// ByEffect: the map hazard effect (Effects[].id) that blew up or burned the player
	ByEffect uint32 `json:"byEffect,omitempty"`
	// Periodic marks a hit in a run of equal small hits at a steady rhythm: damage over time
	// from a gadget (Maestro's Evil Eye, gas, fire, a Gu mine), not a gunshot. No shooter is
	// inferred for these.
	Periodic bool `json:"periodic,omitempty"`
	// downs only: whether the kill feed has a down or kill of this player within 2 seconds.
	// Downs that are revived are often missing from the feed.
	InFeed bool `json:"inFeed,omitempty"`
	// Bullets (Y11S3+, gunfire with a known shooter) estimates how many bullets landed in this
	// health drop, from the shooter's weapon damage (see bullets.go)
	Bullets int `json:"bullets,omitempty"`
}

const (
	shooterMaxFacing   = 15.0
	shooterMaxDistance = 60.0
	teamMaxFacing      = 10.0 // stricter for teammates: they are often near the player and facing the same way
	teamMaxDistance    = 40.0
	teamLineOfFire     = 20.0 // degrees: an enemy this close to a teammate's aim, beyond the victim, explains it
	teamMargin         = 5.0  // a teammate is named over an enemy only when aimed this many degrees closer
	enemyUnplacedAfter = 10.0 // seconds without a position after which an enemy counts as unplaced
	cameraShotMaxErr   = 10.0 // degrees: an enemy's camera this close to the victim names them when no body faced them
	positionTolerance  = 1.0
	yawTolerance       = 0.5
	facingLead         = 0.02 // seconds: ignore facing recorded at the moment of the damage itself
	facingHold         = 2.5  // seconds a still player's last facing is trusted
	gadgetBlastRadius  = 5.0  // metres from where a gadget ended
	kapkanTrapDamage   = 62   // HP: one hit of a Kapkan trap (confirmed in-game, 29 Nov 2026)
	turnLead           = 0.5  // seconds before a hit, and
	turnLag            = 0.3  // after it, in which a shooter's turn onto the victim is accepted
)

type timedTrack struct {
	team   int
	pos    []PlayerPosition // samples with T
	yaw    []PlayerPosition // samples with T and Yaw
	diedAt float64
}

// facingAt is the player's facing just before t. Position records are only sent when the
// character moves or turns, so the last facing holds until the next record: a player standing
// still and shooting sends nothing. The damage lands a moment after the shot, so a record at t
// itself may already show the shooter turning away.
func facingAt(s []PlayerPosition, t float64) (PlayerPosition, bool) {
	i := sort.Search(len(s), func(i int) bool { return *s[i].T > t-facingLead })
	if i == 0 || t-*s[i-1].T > facingHold {
		return nearestSample(s, t, yawTolerance)
	}
	return s[i-1], true
}

// turnSamples are the facings recorded from turnLead before t to turnLag after it: a shooter
// swinging across the victim as they fire may face them only between two records.
func turnSamples(s []PlayerPosition, t float64) []PlayerPosition {
	i := sort.Search(len(s), func(i int) bool { return *s[i].T >= t-turnLead })
	j := sort.Search(len(s), func(j int) bool { return *s[j].T > t+turnLag })
	return s[i:j]
}

// harmfulGadgetOps are the operators whose own gadget damages players when it goes off. Their
// gadgets end as they detonate, so a hit nearby at that moment is theirs. Grenades and charges
// anyone can carry are left out: the owner of a gadget is not always known, and many gadgets
// (cameras, jammers, barricades) end when shot in the middle of a gunfight.
var harmfulGadgetOps = map[string]bool{
	"Thorn": true, "Kapkan": true, "Goyo": true, "Tachanka": true, "Kaid": true, "Bandit": true,
	"Ash": true, "Zofia": true, "Fuze": true, "Capitao": true,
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
	killedAt := make(map[string]float64)
	for _, u := range r.MatchFeedback {
		if u.Type == Kill && u.T != nil {
			if k, ok := killedAt[u.Target]; !ok || *u.T < k {
				killedAt[u.Target] = *u.T
			}
		}
	}
	killedBefore := func(name string, t float64) bool {
		k, ok := killedAt[name]
		return ok && k < t-0.2
	}
	downAt := make(map[string][]HealthPoint)
	for _, h := range r.Health {
		downAt[h.Username] = h.Points
	}
	// down reports whether a player was on 0 HP (downed or dead) at t: they can't shoot.
	down := func(name string, t float64) bool {
		ps := downAt[name]
		i := sort.Search(len(ps), func(i int) bool { return ps[i].T > t-facingLead })
		return i > 0 && ps[i-1].HP == 0
	}
	// aimAt measures how squarely a player faced the victim at t, and how far away they were.
	// aimWith is aimAt with the shooter's facing taken from face
	aimWith := func(n, victim string, t float64, face func([]PlayerPosition, float64) (PlayerPosition, bool)) (facing, dist float64, ok bool) {
		v, tr := tracks[victim], tracks[n]
		if v == nil || tr == nil {
			return 0, 0, false
		}
		vp, ok1 := nearestSample(v.pos, t, positionTolerance)
		kp, ok2 := nearestSample(tr.pos, t, positionTolerance)
		ky, ok3 := face(tr.yaw, t)
		if !ok1 || !ok2 || !ok3 {
			return 0, 0, false
		}
		d := math.Sqrt(sq(kp.X-vp.X) + sq(kp.Y-vp.Y) + sq(kp.Z-vp.Z))
		bearing := math.Atan2(float64(vp.Y-ky.Y), float64(vp.X-ky.X)) * 180 / math.Pi
		return math.Abs(math.Mod(float64(ky.Yaw)-bearing+540, 360) - 180), d, true
	}
	aimAt := func(n, victim string, t float64) (facing, dist float64, ok bool) {
		return aimWith(n, victim, t, facingAt)
	}
	// pastVictim reports whether a teammate's aim runs on past the victim (at distance d) to a
	// living enemy: they were shooting at that enemy, not at the victim.
	pastVictim := func(mate string, team int, d, t float64) bool {
		for n, tr := range tracks {
			if tr.team == team || tr.diedAt < t-0.2 || down(n, t) {
				continue
			}
			if f, de, ok := aimAt(mate, n, t); ok && de > d && f <= teamLineOfFire {
				return true
			}
		}
		return false
	}
	// unplaced reports whether a living enemy of team has no position within enemyUnplacedAfter
	// seconds of t (no character, a second body such as Skopos's, or a long still stretch): they
	// may be the shooter, so a teammate aimed at the victim proves nothing.
	unplaced := func(team int, t float64) bool {
		for _, p := range r.Header.Players {
			if p.TeamIndex == team || down(p.Username, t) {
				continue
			}
			tr := tracks[p.Username]
			if tr == nil {
				if !killedBefore(p.Username, t) {
					return true
				}
				continue
			}
			if tr.diedAt < t-0.2 {
				continue
			}
			if _, ok := nearestSample(tr.pos, t, enemyUnplacedAfter); !ok {
				return true
			}
		}
		return false
	}
	aims := make(map[string][]AimSample)
	for _, m := range r.Movements {
		if m.Username != "" {
			aims[m.Username] = m.Aim
		}
	}
	cameraShooter := func(victim string, team int, t float64) (string, float64, float64, bool) {
		v := tracks[victim]
		vp, ok := nearestSample(v.pos, t, positionTolerance)
		if !ok {
			return "", 0, 0, false
		}
		best, bestErr, bestD := "", cameraShotMaxErr, 0.0
		for n, tr := range tracks {
			if tr.team == team || tr.diedAt < t-0.2 || down(n, t) {
				continue
			}
			kp, ok1 := nearestSample(tr.pos, t, positionTolerance)
			a, ok2 := nearestAim(aims[n], t-0.05, 0.3)
			if !ok1 || !ok2 {
				continue
			}
			dx, dy := float64(vp.X-kp.X), float64(vp.Y-kp.Y)
			dz := float64(vp.Z+1.0) - float64(kp.Z+1.5)
			d := math.Sqrt(dx*dx + dy*dy + dz*dz)
			if d < 0.5 || d > shooterMaxDistance {
				continue
			}
			yaw, pitch := float64(a.Yaw)*math.Pi/180, float64(a.Pitch)*math.Pi/180
			dot := (math.Cos(pitch)*math.Cos(yaw)*dx + math.Cos(pitch)*math.Sin(yaw)*dy + math.Sin(pitch)*dz) / d
			if e := math.Acos(math.Max(-1, math.Min(1, dot))) * 180 / math.Pi; e <= bestErr {
				best, bestErr, bestD = n, e, d
			}
		}
		return best, bestErr, bestD, best != ""
	}
	// shooter returns the enemy aimed at the victim, or a teammate (team damage) when no enemy
	// fits or the teammate is aimed clearly closer, and every living enemy has been placed.
	shooter := func(victim string, t float64) (name string, facing, dist float64, teammate, late, ok bool) {
		v, ok := tracks[victim]
		if !ok {
			return "", 0, 0, false, false, false
		}
		type cand struct {
			name string
			f, d float64
		}
		enemy, mate := cand{f: shooterMaxFacing}, cand{f: teamMaxFacing}
		for n, tr := range tracks {
			if n == victim || tr.diedAt < t-0.2 || down(n, t) {
				continue
			}
			f, d, ok := aimAt(n, victim, t)
			if !ok || d < 0.5 || d > shooterMaxDistance {
				continue
			}
			if tr.team != v.team {
				if f <= enemy.f {
					enemy = cand{n, f, d}
				}
			} else if d <= teamMaxDistance && f <= mate.f && !pastVictim(n, v.team, d, t) {
				mate = cand{n, f, d}
			}
		}
		if mate.name != "" && (enemy.name == "" || mate.f+teamMargin < enemy.f) && !unplaced(v.team, t) {
			return mate.name, mate.f, mate.d, true, false, true
		}
		if enemy.name != "" {
			return enemy.name, enemy.f, enemy.d, false, false, true
		}
		// no enemy's body faced the victim: an enemy whose camera aimed within cameraShotMaxErr
		// of them (3D, eye to body) is named instead. On downs the kill feed names, this picks
		// the feed's killer 91% of the time.
		if n, f, d, ok := cameraShooter(victim, v.team, t); ok {
			return n, f, d, false, false, true
		}
		// nor did any camera: an enemy whose body swung onto the victim around the hit
		swing := cand{f: shooterMaxFacing}
		for n, tr := range tracks {
			if tr.team == v.team || tr.diedAt < t-0.2 || down(n, t) {
				continue
			}
			for _, at := range turnSamples(tr.yaw, t) {
				one := func([]PlayerPosition, float64) (PlayerPosition, bool) { return at, true }
				if f, d, ok := aimWith(n, victim, t, one); ok && d >= 0.5 && d <= shooterMaxDistance && f <= swing.f {
					swing = cand{n, f, d}
				}
			}
		}
		if swing.name != "" {
			return swing.name, swing.f, swing.d, false, true, true
		}
		return "", 0, 0, false, false, false
	}
	// feedKiller is who the kill feed credits with downing or killing the victim around t.
	feedWeapon := make(map[string]uint64) // victim+killer -> weapon of the feed's kill at this down
	feedKiller := func(victim string, t float64) (string, bool) {
		for _, u := range r.MatchFeedback {
			if (u.Type == Kill || u.Type == DBNO) && u.Target == victim && u.T != nil && math.Abs(*u.T-t) <= 2 {
				if u.Type == Kill {
					feedWeapon[victim+"\x00"+u.Username] = u.WeaponID
				}
				return u.Username, true
			}
		}
		return "", false
	}
	opOf := make(map[string]string)
	for _, p := range r.Header.Players {
		opOf[p.Username] = p.Operator.String()
	}
	// gadgetHit names the owner of a harmful gadget that ended near the victim as they were hit
	type blast struct {
		gadget int
		victim string
	}
	blasts := make(map[blast]bool) // a gadget goes off once: it explains one hit per player
	gadgetHit := func(victim string, t float64, e *HealthEvent) bool {
		v := tracks[victim]
		if v == nil {
			return false
		}
		vp, ok := nearestSample(v.pos, t, positionTolerance)
		if !ok {
			return false
		}
		best, bestD := -1, gadgetBlastRadius
		for gi, g := range r.Gadgets {
			if g.Owner == "" || !harmfulGadgetOps[opOf[g.Owner]] || len(g.Path) == 0 || blasts[blast{gi, victim}] {
				continue
			}
			if dt := t - g.End; dt < -0.1 || dt > 0.4 {
				continue
			}
			q := g.Path[len(g.Path)-1]
			if d := math.Sqrt(sq(q.X-vp.X) + sq(q.Y-vp.Y) + sq(q.Z-vp.Z)); d <= bestD {
				best, bestD = gi, d
			}
		}
		if best < 0 {
			return false
		}
		blasts[blast{best, victim}] = true
		g := r.Gadgets[best]
		d := math.Round(bestD*10) / 10
		e.By, e.ByGadget, e.ByDistance = g.Owner, g.ObjectID, &d
		e.ByTeammate = team[g.Owner] == team[victim]
		return true
	}
	// trapHit names a defending Kapkan for an attacker's hit of exactly kapkanTrapDamage: the
	// traps are not tracked as gadgets, and nobody was facing the victim
	trapHit := func(victim string, change int, e *HealthEvent) bool {
		if change != -kapkanTrapDamage {
			return false
		}
		for _, p := range r.Header.Players {
			if p.Operator.String() != "Kapkan" || p.TeamIndex == team[victim] {
				continue
			}
			if p.TeamIndex < 0 || p.TeamIndex >= len(r.Header.Teams) || r.Header.Teams[p.TeamIndex].Role != Defense {
				continue
			}
			e.By, e.ByTrap = p.Username, "Kapkan"
			return true
		}
		return false
	}
	posAt := func(u string, t float64) (PlayerPosition, bool) {
		if tr := tracks[u]; tr != nil {
			return nearestSample(tr.pos, t, positionTolerance)
		}
		return PlayerPosition{}, false
	}
	dist := func(a, b PlayerPosition) float64 { return math.Sqrt(sq(a.X-b.X) + sq(a.Y-b.Y) + sq(a.Z-b.Z)) }
	// nearestEnemy is the closest living, placed enemy of victim at t
	nearestEnemy := func(victim string, t float64) (string, float64) {
		vp, ok := posAt(victim, t)
		if !ok {
			return "", math.Inf(1)
		}
		name, best := "", math.Inf(1)
		for n, tr := range tracks {
			if tr.team == team[victim] || tr.diedAt < t-0.2 {
				continue
			}
			if p, ok := posAt(n, t); ok {
				if d := dist(p, vp); d < best {
					name, best = n, d
				}
			}
		}
		return name, best
	}
	// explosiveHit: any thrown or placed gadget (a grenade, a charge...) ending beside the
	// victim as they were hit; its owner, when known, is responsible
	explosiveHit := func(victim string, t float64, e *HealthEvent) bool {
		vp, ok := posAt(victim, t)
		if !ok {
			return false
		}
		best, bestD := -1, gadgetBlastRadius
		for gi, g := range r.Gadgets {
			if (g.Kind != "thrown" && g.Kind != "placed") || len(g.Path) == 0 || blasts[blast{gi, victim}] {
				continue
			}
			if dt := t - g.End; dt < -0.1 || dt > 0.4 {
				continue
			}
			q := g.Path[len(g.Path)-1]
			if math.Abs(float64(q.X)) < 1 && math.Abs(float64(q.Y)) < 1 {
				continue
			}
			if d := dist(q, vp); d <= bestD {
				best, bestD = gi, d
			}
		}
		if best < 0 {
			return false
		}
		blasts[blast{best, victim}] = true
		g := r.Gadgets[best]
		d := math.Round(bestD*10) / 10
		e.Cause, e.By, e.ByGadget, e.ByDistance = CauseExplosive, g.Owner, g.ObjectID, &d
		e.ByTeammate = g.Owner != "" && team[g.Owner] == team[victim]
		return true
	}
	// overTimeSource names what burned or gassed the victim: a map hazard's fire, else an
	// enemy gadget of an operator whose gadget does damage over time
	overTimeSource := func(victim string, t float64, fire bool, e *HealthEvent) {
		e.Cause = CauseOverTime
		if fire {
			e.Cause = CauseFire
		}
		vp, ok := posAt(victim, t)
		if !ok {
			return
		}
		if fire {
			if hz, ok := r.hazardNear(vp, t, false); ok {
				e.Cause, e.ByEffect = CauseHazardFire, hz.ID
				return
			}
		}
		// an enemy's gadget first; the player's own team's fire burns them too (a Volcan
		// shield shot beside them)
		for _, own := range []bool{false, true} {
			best, bestD := -1, hazardRadius
			for gi, g := range r.Gadgets {
				c, ok := overTimeOps[opOf[g.Owner]]
				if !ok || (team[g.Owner] == team[victim]) != own || len(g.Path) == 0 || (fire && c != CauseFire) {
					continue
				}
				if t < g.Start || t > g.End+hazardBurn {
					continue
				}
				q, _ := nearestSample(g.Path, t, math.Inf(1))
				if d := dist(q, vp); d <= bestD {
					best, bestD = gi, d
				}
			}
			if best >= 0 {
				g := r.Gadgets[best]
				d := math.Round(bestD*10) / 10
				e.Cause, e.By, e.ByGadget, e.ByDistance, e.ByTeammate = overTimeOps[opOf[g.Owner]], g.Owner, g.ObjectID, &d, own
				return
			}
		}
	}
	type trigger struct {
		t  float64
		by string
	}
	lastTrigger := make(map[string]trigger) // a gadget or trap that just hit the player can set off a hazard
	// attribute sets the cause of a hit and who is responsible, strongest evidence first
	attribute := func(e *HealthEvent, victim string, t float64, change int, overTime, fireTick bool) {
		if overTime || fireTick {
			overTimeSource(victim, t, fireTick, e)
			return
		}
		vp, placed := posAt(victim, t)
		blastHazard := func() bool {
			if !placed {
				return false
			}
			hz, ok := r.hazardNear(vp, t, true)
			if !ok {
				return false
			}
			e.Cause, e.ByEffect = CauseHazard, hz.ID
			if l := lastTrigger[victim]; l.by != "" && t-l.t <= 0.3 {
				e.By = l.by // the gadget or trap that just hit the player set it off
				e.ByTeammate = team[l.by] == team[victim]
			}
			return true
		}
		by, f, d, mate, late, ok := shooter(victim, t)
		blastOrTrap := func(withGadgets bool) bool {
			if withGadgets && gadgetHit(victim, t, e) {
				e.Cause = CauseGadget
				return true
			}
			if trapHit(victim, change, e) {
				e.Cause = CauseTrap
				return true
			}
			return blastHazard()
		}
		if ok && !late {
			// a trap or hazard going off beats a shooter who only happens to face the player
			// from afar (a gadget doesn't: many end when shot during the fight)
			if d > hazardShooter && blastOrTrap(false) {
				return
			}
			f, d = math.Round(f), math.Round(d*10)/10
			e.Cause, e.By, e.ByFacing, e.ByDistance, e.ByTeammate = CauseGunfire, by, &f, &d, mate
			return
		}
		if blastOrTrap(true) || explosiveHit(victim, t, e) {
			return
		}
		if placed {
			if tr := tracks[victim]; tr != nil && fellBefore(tr.pos, t) {
				if _, near := nearestEnemy(victim, t); near > fallClear {
					e.Cause = CauseFall
					return
				}
			}
		}
		if ok {
			f, d = math.Round(f), math.Round(d*10)/10
			e.Cause, e.By, e.ByFacing, e.ByDistance, e.ByTeammate, e.ByLateTurn = CauseGunfire, by, &f, &d, mate, true
		}
	}
	var out []HealthEvent
	for _, h := range r.Health {
		pts := h.Points
		// before the action phase a character that doesn't exist yet reads 0 HP: skip to its
		// first real value, so the start of the round isn't reported as a revive
		for len(pts) > 1 && pts[0].HP == 0 && pts[0].T < 0 {
			pts = pts[1:]
		}
		periodic := periodicHits(pts)
		fire := fireRuns(pts)
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			change := int(b.HP) - int(a.HP)
			if change == 0 || change == -1 { // -1: boost health decaying
				continue
			}
			e := HealthEvent{T: b.T, Username: h.Username, HP: b.HP, Change: change, Periodic: periodic[i]}
			switch {
			case change < 0 && b.HP == 0:
				e.Kind = "down"
			case change < 0:
				e.Kind = "hit"
			case a.HP == 0:
				e.Kind = "revive"
			default:
				e.Kind = "heal"
			}
			killer, inFeed := "", false
			if e.Kind == "down" {
				killer, inFeed = feedKiller(h.Username, b.T)
				e.InFeed = inFeed
			}
			if change < 0 {
				attribute(&e, h.Username, b.T, change, periodic[i], fire[i])
				if e.Cause == CauseGadget || e.Cause == CauseTrap || e.Cause == CauseExplosive {
					lastTrigger[h.Username] = trigger{b.T, e.By}
				}
			}
			if inFeed && killer != "" {
				// the feed names who downed the player: use it rather than infer
				if e.By != killer {
					e.ByFacing, e.ByDistance, e.ByGadget, e.ByTrap, e.ByLateTurn = nil, nil, 0, "", false
					if e.Cause == CauseGunfire || e.Cause == "" {
						e.Cause = CauseGunfire
						if f, d, ok := aimAt(killer, h.Username, b.T); ok {
							f, d = math.Round(f), math.Round(d*10)/10
							e.ByFacing, e.ByDistance = &f, &d
						}
					}
				}
				e.By = killer
				e.ByTeammate = team[killer] == team[h.Username]
				// the feed's weapon names a melee or a map hazard (credited to whoever set it off)
				switch feedWeapon[h.Username+"\x00"+killer] {
				case meleeWeaponID:
					e.Cause, e.ByFacing, e.ByGadget, e.ByTrap, e.ByEffect = CauseMelee, nil, 0, "", 0
				case hazardWeaponID:
					e.Cause, e.ByFacing, e.ByGadget, e.ByTrap = CauseHazard, nil, 0, ""
				}
			}
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out
}

func sq(v float32) float64 { return float64(v) * float64(v) }

// periodicHits marks, by index into pts, drops that belong to a run of at least four equal drops
// of at most 10 HP, each 0.15-0.6 s after the last: damage over time rather than gunfire.
func periodicHits(pts []HealthPoint) map[int]bool {
	out := make(map[int]bool)
	drop := func(i int) int { return int(pts[i-1].HP) - int(pts[i].HP) }
	for i := 1; i < len(pts); {
		d := drop(i)
		if d <= 1 || d > 10 {
			i++
			continue
		}
		j := i + 1
		for j < len(pts) && drop(j) == d && pts[j].T-pts[j-1].T >= 0.15 && pts[j].T-pts[j-1].T <= 0.6 {
			j++
		}
		if j-i >= 4 {
			for k := i; k < j; k++ {
				out[k] = true
			}
		}
		i = j
	}
	return out
}
