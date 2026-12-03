package dissect

import "encoding/binary"

// Y11S3+: shots fired, from each weapon's magazine count.
//
// Each weapon has a magazine object, declared right after a record of the weapon:
//
//	1B|23 <weapon> <properties...> 1A 1ED17FD6 <magazine>
//
// (gadgets and abilities carry the same property, set to 0). The rounds in the magazine are a
// four-byte property of that object, written whenever the count changes:
//
//	23 <magazine> 77CA96DE 04 <uint32>
//
// A rifle with a 40-round magazine reads 41 when full (one in the chamber), counts down one per
// shot, drops to 1 when the magazine comes out on a reload (the chambered round stays) and goes
// back up to 41 when the new one goes in. A shotgun loaded shell by shell counts up one at a time.
// So a fall in the count is shots fired, except a fall to 1 from 3 or more, which is a magazine
// coming out. Counts are written per change but can skip a value when two shots land in the same
// update, so a fall of several is that many shots.
var (
	ammoField     = []byte{0x77, 0xCA, 0x96, 0xDE}
	magazineField = []byte{0x1E, 0xD1, 0x7F, 0xD6}
)

// magazineLookback is how far before the magazine property the weapon's record starts (26 to
// 40 bytes in practice).
const magazineLookback = 80

// readAmmo reads 23 <magazine> 77CA96DE 04 <count>.
func readAmmo(r *Reader) error {
	start := r.offset - 4
	if r.chunks == nil || start < 9 || start+9 > len(r.b) || r.b[start-9] != 0x23 || r.b[start+4] != 4 {
		return nil
	}
	tick, ok := r.tickAt(start)
	if !ok {
		return nil
	}
	v := binary.LittleEndian.Uint32(r.b[start+5 : start+9])
	if v > maxMagazine {
		return nil
	}
	r.itemEvents = append(r.itemEvents, itemEvent{item: readHandle(r.b[start-8 : start]), ammo: &v, tick: tick})
	return nil
}

// readMagazineOwner reads 1ED17FD6 <magazine> and links it to the weapon whose record it is in:
// the nearest 1B or 23 tag before it followed by an object handle.
func readMagazineOwner(r *Reader) error {
	start := r.offset - 4
	if start+12 > len(r.b) {
		return nil
	}
	mag := readHandle(r.b[start+4 : start+12])
	if mag == 0 || mag>>32 != 0 {
		return nil
	}
	for i := start - 9; i >= 0 && i > start-magazineLookback; i-- {
		if (r.b[i] == 0x1B || r.b[i] == 0x23) && isObjectHandle(r.b[i+1:i+9]) {
			if r.magazines == nil {
				r.magazines = make(map[uint64]uint64)
			}
			r.magazines[mag] = readHandle(r.b[i+1 : i+9])
			return nil
		}
	}
	return nil
}

// isObjectHandle: handles are small numbers whose top byte of the low half is F0 (f005d04e).
func isObjectHandle(b []byte) bool {
	return b[3] == 0xF0 && b[4] == 0 && b[5] == 0 && b[6] == 0 && b[7] == 0
}

// maxMagazine is the largest count read as ammo; bigger values are another property's.
const maxMagazine = 400

// Shot is one or more shots a player fired with a weapon at the same moment (Count is more
// than 1 when the game wrote several in one update).
type Shot struct {
	T        float64    `json:"t"`
	Username string     `json:"username"`
	Slot     WeaponSlot `json:"slot"` // primary or secondary
	ItemID   uint64     `json:"itemID,omitempty"`
	Count    int        `json:"count"`
}

// shotsBetween is how many shots took the count from last to now (0 for the first count seen,
// a reload or a refill).
func shotsBetween(last, now uint32, seen bool) int {
	if !seen || now >= last {
		return 0
	}
	if now == 1 && last > 2 { // the magazine came out
		return 0
	}
	return int(last - now)
}

// shotsAndHits counts each player's shots fired, and gunfire hits on enemies, the bullets
// estimated in them and the HP they took, this round. ok is false when the round has no ammo data (before Y11S3, or no inventory
// found).
func (r *Reader) shotsAndHits() (shots, hits, bullets, damage []int, ok bool) {
	if len(r.Shots) == 0 {
		return nil, nil, nil, nil, false
	}
	index := make(map[string]int)
	for i, p := range r.Header.Players {
		index[p.Username] = i
	}
	shots = make([]int, len(r.Header.Players))
	hits = make([]int, len(r.Header.Players))
	damage = make([]int, len(r.Header.Players))
	bullets = make([]int, len(r.Header.Players))
	for _, s := range r.Shots {
		if i, ok := index[s.Username]; ok {
			shots[i] += s.Count
		}
	}
	for _, e := range r.HealthEvents {
		if e.Cause != CauseGunfire || e.By == "" || e.ByTeammate || e.Change >= 0 {
			continue
		}
		if i, ok := index[e.By]; ok {
			hits[i]++
			bullets[i] += e.Bullets
			damage[i] -= e.Change
		}
	}
	return shots, hits, bullets, damage, true
}
