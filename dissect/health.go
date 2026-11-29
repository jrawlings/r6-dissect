package dissect

import (
	"bytes"
	"encoding/binary"
	"math"
)

// Y10S4+ player health component, for damage taken.
//
// Ported from prestonwillis10/r6-dissect (health.go). Only the health link and the
// current-health value are ported: this fork reads downs and revives its own way.
//
// Every player slot owns a health component object, linked during the prep phase by
//
//	1B <slot id: 4> 00 00 00 00 41 54 DC C4 <health id: 4> 00 00 00 00 0C 98 C6 3F ...
//
// Its properties are written either as the first property of a reference record
// (23 <health id> 00 00 00 00 <hash> <len> <value>) or as a continuation (22 <hash> <len> <value>)
// directly after one. The current-health property is
//
//	25 26 76 C9  uint32  current health (100/110/125 at spawn, 135/150 with Rook armor, 20 after a
//	                     revive, 0 when downed or dead)
//
// The player slot ID itself follows the DissectID in the player packet:
// 23 <slot id> 00 00 00 00 63 CC 18 8F.
var (
	healthLinkIndicator  = []byte{0x41, 0x54, 0xDC, 0xC4}
	healthValueIndicator = []byte{0x25, 0x26, 0x76, 0xC9, 0x04}
	playerSlotIDProperty = []byte{0x63, 0xCC, 0x18, 0x8F}
)

// continuation records follow their reference record closely (max 59 bytes observed)
const healthOwnerSearchWindow = 128

// healthSample is one current-health value of a health component. It is keyed by the component
// and resolved to a player after the round: the spawn snapshot is written before the player's
// slot is known.
type healthSample struct {
	health  [4]byte
	hp      uint32
	started bool // the round clock was running
	phase   RoundPhase
	elapsed float64
	tick    uint32 // Y11S3+: tick of the chunk the value was read from
	hasTick bool
}

func isZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// peekPlayerSlotID returns the player slot entity id that follows the DissectID in a
// Y10S4+ player packet (23 <slot id> 00 00 00 00 63 CC 18 8F), without moving the reader.
func (r *Reader) peekPlayerSlotID() []byte {
	end := r.offset + 160
	if end > len(r.b) {
		end = len(r.b)
	}
	if r.offset >= end {
		return nil
	}
	k := bytes.Index(r.b[r.offset:end], playerSlotIDProperty)
	if k < 9 {
		return nil
	}
	k += r.offset
	if r.b[k-9] != 0x23 || !isZero(r.b[k-4:k]) {
		return nil
	}
	return append([]byte(nil), r.b[k-8:k-4]...)
}

// readHealthLink links a health component to a player slot.
func readHealthLink(r *Reader) error {
	start := r.offset - len(healthLinkIndicator)
	if start < 9 || r.offset+8 > len(r.b) {
		return nil
	}
	if r.b[start-9] != 0x1B || !isZero(r.b[start-4:start]) || !isZero(r.b[r.offset+4:r.offset+8]) {
		return nil
	}
	var health, slot [4]byte
	copy(health[:], r.b[r.offset:r.offset+4])
	copy(slot[:], r.b[start-8:start-4])
	if health == [4]byte{} {
		return nil
	}
	r.healthToSlot[health] = slot
	return nil
}

// healthRecordOwner returns the health component that a property record starting at start belongs to.
func (r *Reader) healthRecordOwner(start int) (owner [4]byte, ok bool) {
	if start >= 9 && r.b[start-9] == 0x23 && isZero(r.b[start-4:start]) {
		copy(owner[:], r.b[start-8:start-4])
		_, ok = r.healthToSlot[owner]
		return owner, ok
	}
	if start < 1 || r.b[start-1] != 0x22 {
		return owner, false
	}
	limit := start - healthOwnerSearchWindow
	if limit < 0 {
		limit = 0
	}
	for p := start - 10; p >= limit; p-- {
		if r.b[p] != 0x23 || !isZero(r.b[p+5:p+9]) {
			continue
		}
		copy(owner[:], r.b[p+1:p+5])
		if _, known := r.healthToSlot[owner]; known {
			return owner, true
		}
	}
	return owner, false
}

func (r *Reader) playerIndexByHealth(health [4]byte) int {
	slot, ok := r.healthToSlot[health]
	if !ok {
		return -1
	}
	for i, p := range r.Header.Players {
		if bytes.Equal(p.slotID, slot[:]) {
			return i
		}
	}
	return -1
}

// readHealthValue records a current-health value, including values read before the round clock
// starts: they hold the defenders' spawn health.
func readHealthValue(r *Reader) error {
	start := r.offset - len(healthValueIndicator)
	if r.offset+4 > len(r.b) {
		return nil
	}
	owner, ok := r.healthRecordOwner(start)
	if !ok {
		return nil
	}
	s := healthSample{
		health:  owner,
		hp:      binary.LittleEndian.Uint32(r.b[r.offset : r.offset+4]),
		started: r.clock.started,
	}
	if s.started {
		s.phase = r.clock.phase
		s.elapsed = r.elapsed()
	}
	s.tick, s.hasTick = r.tickAt(start)
	r.healthSamples = append(r.healthSamples, s)
	return nil
}

// damageTakenFromSeries returns the HP a player lost, from the player's health values in read
// order. Attackers start from their last pre-action value (the round file opens with the value
// of the previous round, followed by the prep reset); defenders start from their first. Increases
// (revive, Rook armor, boost) are not damage, and neither is boost health decaying 1 HP/s above
// the starting value. A player who died and whose last value is above 0 lost the rest as well.
func damageTakenFromSeries(series []healthSample, attacker, died bool) int {
	if len(series) == 0 {
		return 0
	}
	base := 0
	if attacker {
		for i, s := range series {
			if !s.started || s.phase == PrepPhase {
				base = i
			}
		}
	}
	dmg := 0
	for i := base + 1; i < len(series); i++ {
		a, b := series[i-1].hp, series[i].hp
		if b >= a {
			continue
		}
		if a-b == 1 && a > series[base].hp {
			continue
		}
		dmg += int(a - b)
	}
	if last := series[len(series)-1].hp; died && last > 0 {
		dmg += int(last)
	}
	return dmg
}

// damageTaken returns the HP lost per player index, for players with at least one health value.
func (r *Reader) damageTaken() map[int]int {
	series := make(map[int][]healthSample)
	for _, s := range r.healthSamples {
		if i := r.playerIndexByHealth(s.health); i >= 0 {
			series[i] = append(series[i], s)
		}
	}
	died := make(map[string]bool)
	for _, u := range r.MatchFeedback {
		switch u.Type {
		case Kill:
			died[u.Target] = true
		case Death:
			died[u.Username] = true
		}
	}
	out := make(map[int]int, len(series))
	for i, s := range series {
		p := r.Header.Players[i]
		attacker := p.TeamIndex >= 0 && p.TeamIndex < len(r.Header.Teams) && r.Header.Teams[p.TeamIndex].Role == Attack
		out[i] = damageTakenFromSeries(s, attacker, died[p.Username])
	}
	return out
}

// HealthPoint is a player's health at a moment of the round.
type HealthPoint struct {
	T  float64 `json:"t"` // same scale as MatchUpdate.ElapsedSeconds
	HP uint32  `json:"hp"`
}

// PlayerHealth is a player's health through the round (Y11S3+): one point per change.
type PlayerHealth struct {
	Username string        `json:"username"`
	Points   []HealthPoint `json:"points"`
}

// healthTimeline puts every player's health changes on the round clock.
//
// The round file opens with a snapshot of every player's health, written before the first tick,
// and after that a value is only written when it changes. Defenders spawn before the file starts,
// so the snapshot holds their spawn health: it becomes their first point, at the first clock
// sample of prep. Attackers' snapshot is what they had at the end of the previous round; a reset to
// spawn health follows just before the action phase, unless the value did not change (they ended
// the last round unhurt). So an attacker with no reset starts from the snapshot at t = 0 when it is
// a spawn value (100 or more).
func (r *Reader) healthTimeline() []PlayerHealth {
	if len(r.clockSamples) == 0 {
		return nil
	}
	opening := make(map[int]uint32)
	for _, s := range r.healthSamples {
		if s.hasTick {
			continue
		}
		if i := r.playerIndexByHealth(s.health); i >= 0 {
			opening[i] = s.hp
		}
	}
	prepStart := math.Round(r.clockSamples[0].elapsed*100) / 100
	if prepStart > 0 {
		prepStart = 0
	}
	series := make(map[int][]HealthPoint)
	for i, hp := range opening {
		p := r.Header.Players[i]
		attacker := p.TeamIndex >= 0 && p.TeamIndex < len(r.Header.Teams) && r.Header.Teams[p.TeamIndex].Role == Attack
		if !attacker {
			series[i] = []HealthPoint{{T: prepStart, HP: hp}}
		}
	}
	for _, s := range r.healthSamples {
		if !s.hasTick {
			continue
		}
		i := r.playerIndexByHealth(s.health)
		if i < 0 {
			continue
		}
		t, ok := r.elapsedAt(s.tick)
		if !ok {
			continue
		}
		t = math.Round(t*100) / 100
		pts := series[i]
		if n := len(pts); n > 0 && pts[n-1].HP == s.hp {
			continue
		}
		series[i] = append(pts, HealthPoint{T: t, HP: s.hp})
	}
	for i, hp := range opening {
		p := r.Header.Players[i]
		attacker := p.TeamIndex >= 0 && p.TeamIndex < len(r.Header.Teams) && r.Header.Teams[p.TeamIndex].Role == Attack
		if !attacker || hp < 100 {
			continue
		}
		if pts := series[i]; len(pts) == 0 || pts[0].T > 0 {
			if len(pts) > 0 && pts[0].HP == hp {
				continue
			}
			series[i] = append([]HealthPoint{{T: 0, HP: hp}}, pts...)
		}
	}
	var out []PlayerHealth
	for i, p := range r.Header.Players {
		if pts := series[i]; len(pts) > 0 {
			out = append(out, PlayerHealth{Username: p.Username, Points: pts})
		}
	}
	return out
}
