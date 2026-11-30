package dissect

import "math"

// Causes of damage in HealthEvent.Cause.
const (
	CauseGunfire    = "gunfire"     // a shooter's body or camera faced the player (ByLateTurn: a weaker guess)
	CauseGadget     = "gadget"      // an operator gadget that hurts players went off beside them (ByGadget)
	CauseTrap       = "trap"        // a trap not tracked as a gadget, known by its damage (ByTrap)
	CauseExplosive  = "explosive"   // a thrown or placed gadget ended beside the player as they were hit
	CauseHazard     = "hazard"      // a gas pipe or other map hazard exploding beside the player
	CauseHazardFire = "hazard fire" // burning from a map hazard
	CauseFire       = "fire"        // fire damage over time from an operator's gadget
	CauseOverTime   = "over time"   // other damage over time (gas, a Gu mine, Maestro's laser)
	CauseFall       = "fall"        // a drop of fallHeight or more just before, with no enemy near
	CauseMelee      = "melee"       // a kill the feed credits to the melee (always one hit)
)

const (
	fireTick      = 14   // HP of one tick of fire
	fireTickMin   = 0.28 // seconds between fire ticks
	fireTickMax   = 0.40
	fireTicks     = 3    // ticks in a row that make a fire
	hazardRadius  = 5.0  // metres from a hazard's effect
	hazardLead    = 0.7  // seconds a hazard's blast comes before its fire records start
	hazardBurn    = 20.0 // seconds a hazard's fire is taken to burn
	hazardShooter = 10.0 // metres: a shooter facing the player from further than this loses to a blast
	fallHeight    = 2.5  // metres dropped in fallWindow before the hit
	fallWindow    = 1.5
	fallClear     = 5.0 // metres: no enemy this close
	// weapon IDs of kill feed entries that are not a gun: confirmed against kills at arm's
	// length taking the player to 0 in one hit (melee), and kills a gas pipe finished
	meleeWeaponID  = 3099101909
	hazardWeaponID = 70077334926
)

// Operators whose own gadget burns or gasses players, by the cause it gives.
var overTimeOps = map[string]string{
	"Goyo": CauseFire, "Tachanka": CauseFire, "Capitao": CauseFire,
	"Smoke": CauseOverTime, "Lesion": CauseOverTime, "Maestro": CauseOverTime,
}

// fireRuns marks the points of pts that are fire ticks: fireTicks or more drops of exactly
// fireTick HP at fire's rhythm.
func fireRuns(pts []HealthPoint) map[int]bool {
	out := make(map[int]bool)
	drop := func(i int) int { return int(pts[i-1].HP) - int(pts[i].HP) }
	for i := 1; i < len(pts); {
		if drop(i) != fireTick {
			i++
			continue
		}
		j := i + 1
		for j < len(pts) && drop(j) == fireTick && pts[j].T-pts[j-1].T >= fireTickMin && pts[j].T-pts[j-1].T <= fireTickMax {
			j++
		}
		if j-i >= fireTicks {
			for k := i; k < j; k++ {
				out[k] = true
			}
		}
		i = j
	}
	return out
}

// hazardNear is the map hazard effect within hazardRadius of p whose blast or fire fits t.
// blast: the hit came up to hazardLead before the effect's records began (or just after).
func (r *Reader) hazardNear(p PlayerPosition, t float64, blast bool) (Effect, bool) {
	best, bestD := Effect{}, hazardRadius
	found := false
	for _, e := range r.Effects {
		if !e.Hazard {
			continue
		}
		if blast && (t < e.Start-hazardLead || t > e.Start+0.1) {
			continue
		}
		if !blast && (t < e.Start-hazardLead || t > e.Start+hazardBurn) {
			continue
		}
		if d := math.Sqrt(sq(e.X-p.X) + sq(e.Y-p.Y) + sq(e.Z-p.Z)); d <= bestD {
			best, bestD, found = e, d, true
		}
	}
	return best, found
}

// fellBefore reports a drop of fallHeight or more in the fallWindow before t.
func fellBefore(pos []PlayerPosition, t float64) bool {
	top, at := math.Inf(-1), math.NaN()
	for _, p := range pos {
		if p.T == nil || *p.T < t-fallWindow {
			continue
		}
		if *p.T > t+0.1 {
			break
		}
		top = math.Max(top, float64(p.Z))
		at = float64(p.Z)
	}
	return !math.IsNaN(at) && top-at >= fallHeight
}
