package dissect

import "testing"

func portTestReader() *Reader {
	return &Reader{
		Header: Header{
			CodeVersion: Y11S3,
			Teams:       [2]Team{{Role: Attack}, {Role: Defense}},
			Players: []Player{
				{Username: "packetKiller", TeamIndex: 0, Loadout: &Loadout{Primary: 111}},
				{Username: "candidate", TeamIndex: 0, Loadout: &Loadout{Primary: 222}},
				{Username: "target", TeamIndex: 1, Loadout: &Loadout{Primary: 333}},
			},
		},
	}
}

func TestWeaponConfirmsFeedKiller(t *testing.T) {
	kill := MatchUpdate{Type: Kill, Username: "packetKiller", Target: "target", WeaponID: 111, feedKiller: "packetKiller"}

	r := portTestReader()
	if !r.weaponConfirmsFeedKiller(&kill, "candidate") {
		t.Error("weapon in the packet killer's loadout only: the kill must stay with the packet killer")
	}

	r.MatchFeedback = []MatchUpdate{{Type: DBNO, Username: "candidate", Target: "target"}}
	if r.weaponConfirmsFeedKiller(&kill, "candidate") {
		t.Error("candidate downed the target: the scoreboard may credit them")
	}

	r = portTestReader()
	r.Header.Players[1].Loadout.Primary = 111
	if r.weaponConfirmsFeedKiller(&kill, "candidate") {
		t.Error("both carry the weapon: no evidence either way")
	}

	r = portTestReader()
	gadget := kill
	gadget.WeaponID = 999
	if r.weaponConfirmsFeedKiller(&gadget, "candidate") {
		t.Error("weapon in no loadout (e.g. a gadget): no evidence")
	}
	unknown := kill
	unknown.WeaponID = 0
	if r.weaponConfirmsFeedKiller(&unknown, "candidate") {
		t.Error("no weapon ID: no evidence")
	}
}

// A kill whose target is missing from the player list used to index Players[-1] in roundEnd.
func TestRoundEndUnknownPlayers(t *testing.T) {
	r := portTestReader()
	r.Header.CodeVersion = Y9S1 // before the scoreboard reconciliation, which needs scoreboard data
	r.MatchFeedback = []MatchUpdate{
		{Type: Kill, Username: "packetKiller", Target: "left the match"},
		{Type: Death, Username: "also gone"},
	}
	r.roundEnd() // must not panic
}

// A player who joined mid-match can be in the header without a scoreboard row.
func TestPlayerStatsMoreHeaderPlayersThanScoreboardRows(t *testing.T) {
	r := portTestReader()
	r.Scoreboard.Players = []ScoreboardPlayer{{Score: 10}, {Score: 20}}
	r.MatchFeedback = []MatchUpdate{{Type: Kill, Username: "packetKiller", Target: "target"}}
	stats := r.PlayerStats() // must not panic
	if len(stats) != 3 || stats[0].Kills != 1 || stats[2].Score != 0 {
		t.Errorf("unexpected stats: %+v", stats)
	}
}

func TestInsertMatchUpdateByTimeUsesElapsedAcrossPhases(t *testing.T) {
	r := &Reader{MatchFeedback: []MatchUpdate{
		{Type: Kill, TimeInSeconds: 30, Phase: ActionPhase, ElapsedSeconds: 150},
		{Type: DefuserPlantComplete, TimeInSeconds: 20, Phase: ActionPhase, ElapsedSeconds: 160},
		// the timer restarts at 45 after the plant
		{Type: Kill, TimeInSeconds: 40, Phase: PostPlantPhase, ElapsedSeconds: 165},
	}}
	// a revive in the post-plant phase at 0:35 (elapsed 170) belongs last, although its timer
	// value is higher than the action-phase events'
	r.insertMatchUpdateByTime(MatchUpdate{Type: Revive, TimeInSeconds: 35, Phase: PostPlantPhase, ElapsedSeconds: 170})
	if r.MatchFeedback[3].Type != Revive {
		t.Errorf("revive inserted at the wrong place: %+v", r.MatchFeedback)
	}
}

func TestScoreReviveInPrepIsIgnored(t *testing.T) {
	r := &Reader{
		Header: Header{Players: []Player{{Username: "reviver"}, {Username: "downed"}, {Username: "enemy", TeamIndex: 1}}},
		MatchFeedback: []MatchUpdate{
			{Type: DBNO, Username: "enemy", Target: "downed", TimeInSeconds: 60, Phase: ActionPhase, ElapsedSeconds: 120},
		},
		pendingRevives: []scoreReviveCandidate{{Username: "reviver", Time: "0:15", TimeInSeconds: 15, Phase: PrepPhase, ElapsedSeconds: -15}},
	}
	r.detectRevivesFromScore()
	if len(r.MatchFeedback) != 1 {
		t.Errorf("a +50 during prep must not become a revive: %+v", r.MatchFeedback)
	}
}
