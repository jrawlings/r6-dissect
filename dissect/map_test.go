package dissect

import "testing"

// Oregon was modernized in Y11S1 and got a new map ID; replays recorded on it
// showed up as "Map(434715462383)".
func TestOregonY11IsKnown(t *testing.T) {
	if got := Map(434715462383).String(); got != "OregonY11" {
		t.Errorf("Map(434715462383).String() = %q, want OregonY11", got)
	}
	if got := Oregon.String(); got != "Oregon" {
		t.Errorf("old Oregon renamed to %q", got)
	}
}

// Villa, Calypso Casino, Coastline and Outback replays recorded in Y11S3 carry IDs
// the parser didn't know (checked against the in-game replay list).
func TestY11S3MapsAreKnown(t *testing.T) {
	for id, want := range map[Map]string{
		409325881472: "VillaY11",
		419965653950: "CalypsoCasino",
		436375283234: "CoastlineY11",
		441825219764: "OutbackY11",
	} {
		if got := id.String(); got != want {
			t.Errorf("Map(%d).String() = %q, want %q", int64(id), got, want)
		}
	}
	if Villa.String() != "Villa" || Coastline.String() != "Coastline" || Outback.String() != "Outback" {
		t.Error("old Villa/Coastline/Outback names changed")
	}
}

// Kanal, Presidential Plane, Emerald Plains and Stadium Bravo showed up with new IDs in Y11S3/Y11S4
// replays (identified from their bomb site names and R6 Tracker).
func TestY11NewMapIDsAreKnown(t *testing.T) {
	for id, want := range map[Map]string{
		441408792952: "KanalY11",
		439976373310: "PresidentialPlaneY11",
		441842102525: "EmeraldPlainsY11",
		447442858240: "StadiumBravoY11",
		430788891316: "ThemeParkY11",
		423767322185: "SkyscraperY11",
		446546313105: "HouseY11",
		376550097074: "CloseQuarter",
	} {
		if got := id.String(); got != want {
			t.Errorf("Map(%d).String() = %q, want %q", int64(id), got, want)
		}
	}
	if Kanal.String() != "Kanal" || PresidentialPlane.String() != "PresidentialPlane" || StadiumBravo.String() != "StadiumBravo" {
		t.Error("old map names changed")
	}
}

// Y11S4 split ranked into Solo/Duo and Flex; Solo/Duo replays carry match type 22.
func TestRankedSoloDuoOrFlexMatchType(t *testing.T) {
	if got := MatchType(22).String(); got != "RankedSoloDuoOrFlex" {
		t.Errorf("MatchType(22).String() = %q, want RankedSoloDuoOrFlex", got)
	}
	if Ranked.String() != "Ranked" || Unranked.String() != "Unranked" {
		t.Error("existing match type names changed")
	}
}

func TestY11MatchTypes(t *testing.T) {
	for id, want := range map[MatchType]string{6: "ThreeVsThree", 7: "UnrankedY11", 13: "TeamDeathmatch", 22: "RankedSoloDuoOrFlex", 9: "Unranked"} {
		if got := id.String(); got != want {
			t.Errorf("MatchType(%d).String() = %q, want %q", int(id), got, want)
		}
	}
}
