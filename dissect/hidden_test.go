package dissect

import "testing"

// Y11S4 replays can carry an empty player name; the player gets a stable placeholder.
func TestHiddenPlayerName(t *testing.T) {
	if got := hiddenPlayerName("d70d6fa9-a338-4a87-9600-a298fabcccc3"); got != "Hidden-d70d6fa9" {
		t.Errorf("hiddenPlayerName = %q, want Hidden-d70d6fa9", got)
	}
	if got := hiddenPlayerName("abc"); got != "Hidden-abc" {
		t.Errorf("short id: got %q", got)
	}
}

func TestSoleHiddenPlayer(t *testing.T) {
	r := &Reader{}
	r.Header.Players = []Player{{Username: "a"}, {Username: "Hidden-d70d6fa9", hidden: true}, {Username: "b"}}
	if got := r.soleHiddenPlayer(); got != 1 {
		t.Errorf("one hidden player: got %d, want 1", got)
	}
	r.Header.Players = append(r.Header.Players, Player{Username: "Hidden-12345678", hidden: true})
	if got := r.soleHiddenPlayer(); got != -1 {
		t.Errorf("two hidden players should be ambiguous: got %d", got)
	}
	r.Header.Players = []Player{{Username: "a"}}
	if got := r.soleHiddenPlayer(); got != -1 {
		t.Errorf("no hidden players: got %d", got)
	}
}
