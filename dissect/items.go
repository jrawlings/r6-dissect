package dissect

import (
	"math"
	"sort"
)

// Y11S3+: which item each player holds, and when they reload.
//
// Items (weapons, gadgets, the drone) are objects listed in each player's inventory (see
// loadout.go). Two one-byte properties of an item are written whenever they change:
//
//	23 <item> 3BD73FC1 01 <0|1>   the item is the one in the player's hands
//	23 <item> F8885FD5 01 <0|1>   the weapon is being reloaded
//
// Checked on the archive's matches: at kills, the held item is the slot the kill weapon is in
// 85% of the time (most misses are a switch in the same instant), and reloads last a fixed
// time per weapon (a tactical and a full reload).
var (
	heldField   = []byte{0x3B, 0xD7, 0x3F, 0xC1}
	reloadField = []byte{0xF8, 0x88, 0x5F, 0xD5}
)

type itemEvent struct {
	item   uint64
	reload bool
	on     bool
	ammo   *uint32 // set for a magazine count (see shots.go)
	tick   uint32
}

// HeldItem is a moment a player took an item in hand.
type HeldItem struct {
	T        float64    `json:"t"`
	Username string     `json:"username"`
	Slot     WeaponSlot `json:"slot"` // primary, secondary, gadget, ability or drone
	ItemID   uint64     `json:"itemID,omitempty"`
}

// Reload is a reload of a weapon, from start to end (an end is missing when the round ends first,
// or the player dies or switches away).
type Reload struct {
	Start    float64    `json:"start"`
	End      *float64   `json:"end,omitempty"`
	Username string     `json:"username"`
	Slot     WeaponSlot `json:"slot"`
}

func (r *Reader) listenItems() {
	if r.inventory == nil {
		return
	}
	read := func(reload bool) func(*Reader) error {
		return func(r *Reader) error {
			start := r.offset - 4
			if r.chunks == nil || start < 9 || start+6 > len(r.b) || r.b[start-9] != 0x23 || r.b[start+4] != 1 {
				return nil
			}
			tick, ok := r.tickAt(start)
			if !ok {
				return nil
			}
			v := r.b[start+5]
			if v > 1 {
				return nil
			}
			r.itemEvents = append(r.itemEvents, itemEvent{item: readHandle(r.b[start-8 : start]), reload: reload, on: v == 1, tick: tick})
			return nil
		}
	}
	r.Listen(heldField, read(false))
	r.Listen(reloadField, read(true))
	r.Listen(ammoField, readAmmo)
	r.Listen(magazineField, readMagazineOwner)
}

var slotNames = [inventorySlots]WeaponSlot{"drone", PrimarySlot, SecondarySlot, AbilitySlot, GadgetSlot}

// finalizeItems resolves item events to players and slots, on the round clock.
func (r *Reader) finalizeItems() {
	inv := r.inventory
	if inv == nil || len(r.itemEvents) == 0 {
		return
	}
	type owner struct {
		player int
		slot   WeaponSlot
	}
	owners := make(map[uint64]owner)
	for handle, slots := range inv.inventories {
		p := r.playerIndexByObject(inv.owners[handle])
		if p < 0 {
			continue
		}
		for s, item := range slots.slots {
			if item != 0 {
				owners[item] = owner{p, slotNames[s]}
			}
		}
	}
	sort.SliceStable(r.itemEvents, func(i, j int) bool { return r.itemEvents[i].tick < r.itemEvents[j].tick })
	for mag, weapon := range r.magazines {
		if o, ok := owners[weapon]; ok {
			owners[mag] = o
		}
	}
	open := make(map[uint64]int)    // item -> index in r.Reloads
	ammo := make(map[uint64]uint32) // magazine -> last count
	round := func(v float64) float64 { return math.Round(v*100) / 100 }
	for _, e := range r.itemEvents {
		o, ok := owners[e.item]
		if !ok {
			continue
		}
		t, ok := r.elapsedAt(e.tick)
		if !ok {
			continue
		}
		t = round(t)
		name := r.Header.Players[o.player].Username
		if e.ammo != nil {
			if o.slot == PrimarySlot || o.slot == SecondarySlot {
				last, seen := ammo[e.item]
				if n := shotsBetween(last, *e.ammo, seen); n > 0 {
					r.Shots = append(r.Shots, Shot{T: t, Username: name, Slot: o.slot, ItemID: inv.assets[r.magazines[e.item]], Count: n})
				}
			}
			ammo[e.item] = *e.ammo
			continue
		}
		switch {
		case !e.reload && e.on:
			r.HeldItems = append(r.HeldItems, HeldItem{T: t, Username: name, Slot: o.slot, ItemID: inv.assets[e.item]})
		case e.reload && e.on:
			if _, busy := open[e.item]; !busy {
				open[e.item] = len(r.Reloads)
				r.Reloads = append(r.Reloads, Reload{Start: t, Username: name, Slot: o.slot})
			}
		case e.reload && !e.on:
			if i, busy := open[e.item]; busy {
				end := t
				r.Reloads[i].End = &end
				delete(open, e.item)
			}
		}
	}
	r.itemEvents = nil
}
