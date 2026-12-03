package dissect

import "math"

// Y11S3+: an estimate of the bullets in each gunfire hit.
//
// The replay writes health about 15 times a second, so one health drop can be several bullets.
// The weapon is the one the shooter last fired (from shots[]) up to half a second before the hit,
// or else the one in their hands. Then:
//
//   - a hit that leaves the player standing: drop / (0.9 × body damage), rounded, at least 1 (body
//     hits take 1.0 of the damage, limbs about 0.75, and 1.1 is common too);
//   - a down or kill: the HP left can be less than the bullets did, so the same estimate is a
//     floor; a headshot kill in the feed is 1;
//   - a weapon with no known damage (pellet shotguns, rare guns): 1.
const (
	bulletLookback = 0.5 // seconds before a hit that a shot can be the one that landed
	bulletSlack    = 0.1 // shots and health share a tick but are written in either order
)

func (r *Reader) estimateBullets() {
	if len(r.HealthEvents) == 0 {
		return
	}
	for i := range r.HealthEvents {
		e := &r.HealthEvents[i]
		if e.Cause != CauseGunfire || e.By == "" || e.Change >= 0 {
			continue
		}
		weapon := r.weaponAt(e.By, e.T)
		if weapon == 0 && len(r.Shots) == 0 {
			continue // no item data for this round
		}
		if e.Kind != "hit" && r.headshotKill(e.By, e.Username, e.T) {
			e.Bullets = 1
			continue
		}
		e.Bullets = bulletsFor(weapon, -e.Change)
	}
}

func bulletsFor(weapon uint64, damage int) int {
	d, ok := bodyDamage[weapon]
	if !ok || d == 0 {
		return 1
	}
	n := int(math.Round(float64(damage) / (0.9 * float64(d))))
	if n < 1 {
		n = 1
	}
	return n
}

// weaponAt is the weapon the player last fired within bulletLookback before t, or else the gun
// (primary or secondary) last in their hands, or 0.
func (r *Reader) weaponAt(username string, t float64) uint64 {
	for i := len(r.Shots) - 1; i >= 0; i-- {
		s := r.Shots[i]
		if s.Username != username || s.T > t+bulletSlack {
			continue
		}
		if s.T >= t-bulletLookback {
			return s.ItemID
		}
		break
	}
	for i := len(r.HeldItems) - 1; i >= 0; i-- {
		h := r.HeldItems[i]
		if h.Username != username || h.T > t {
			continue
		}
		if h.Slot == PrimarySlot || h.Slot == SecondarySlot {
			return h.ItemID
		}
		return 0
	}
	return 0
}

// headshotKill: the feed has a headshot kill of target by killer within a second of t.
func (r *Reader) headshotKill(killer, target string, t float64) bool {
	for _, a := range r.MatchFeedback {
		if a.Type != Kill || a.Username != killer || a.Target != target || a.Headshot == nil || !*a.Headshot {
			continue
		}
		if a.T != nil && math.Abs(*a.T-t) <= 1 {
			return true
		}
	}
	return false
}
