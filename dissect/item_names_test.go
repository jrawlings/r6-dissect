package dissect

import "testing"

func TestItemNames(t *testing.T) {
	for id, want := range map[uint64]string{
		1366019328:   "552 Commando", // the Grim loadout in ROADMAP.md
		127174503972: "Bailiff 410",  // ditto
		133651070240: "Claymore",     // ditto
		374667788026: "Kawan Hive Launcher",
		249219679725: "Drone",
		1366019496:   "P12",   // the ID the Loadout comment already named
		1366019640:   "UMP45", // Castle: full-auto hits of 42, not shotgun pellets
		68967567352:  "M762",  // Zofia: 45 per hit (LMG-E is 41)
		395972905309: "H.U.L.L. Adaptable Shield",
		10929932395:  "Mk17 CQB",       // Blackbeard's rifle, in his secondary slot
		457403192970: "E-Heal Monitor", // Doc, Y11S4
		133651069228: "Stim Pistol",    // Doc, Y11S3
	} {
		if got := ItemName(id); got != want {
			t.Errorf("ItemName(%d) = %q, want %q", id, got, want)
		}
	}
	if got := ItemName(263048049828); got != "" {
		t.Errorf("Zero's unidentified secondary should stay unnamed, got %q", got)
	}
}

func TestLoadoutNamesFilled(t *testing.T) {
	l := Loadout{Primary: 1366019328, Secondary: 127174503972, Gadget: 133651070240, Ability: 374667788026}
	l.PrimaryName, l.SecondaryName = ItemName(l.Primary), ItemName(l.Secondary)
	l.GadgetName, l.AbilityName = ItemName(l.Gadget), ItemName(l.Ability)
	if l.PrimaryName != "552 Commando" || l.GadgetName != "Claymore" {
		t.Errorf("names not filled: %+v", l)
	}
	if l.Slot(1366019328) != PrimarySlot {
		t.Error("Slot changed by the name fields")
	}
}
