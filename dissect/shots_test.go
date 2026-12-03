package dissect

import "testing"

func TestShotsBetween(t *testing.T) {
	for _, c := range []struct {
		last, now uint32
		seen      bool
		want      int
	}{
		{0, 41, false, 0}, // first count seen
		{41, 40, true, 1}, // a shot
		{30, 28, true, 2}, // two shots in one update
		{9, 1, true, 0},   // the magazine came out on a reload
		{1, 41, true, 0},  // the new one went in
		{2, 1, true, 1},   // the last round but one
		{1, 0, true, 1},   // the last round
		{3, 4, true, 0},   // a shell loaded
	} {
		if got := shotsBetween(c.last, c.now, c.seen); got != c.want {
			t.Errorf("shotsBetween(%d, %d, %v) = %d, want %d", c.last, c.now, c.seen, got, c.want)
		}
	}
}

func TestReadMagazineOwner(t *testing.T) {
	// 23 <weapon> 3BD73FC1 01 01 1A A57AAA29 <x> 5F85CC85 22 B669CB6A 01 01 1A 1ED17FD6 <magazine>,
	// as written for a primary in Y11S4
	b := []byte{0x23, 0x58, 0xFF, 0x05, 0xF0, 0, 0, 0, 0, 0x3B, 0xD7, 0x3F, 0xC1, 0x01, 0x01,
		0x1A, 0xA5, 0x7A, 0xAA, 0x29, 0x4C, 0xD0, 0x05, 0xF0, 0, 0, 0, 0, 0x5F, 0x85, 0xCC, 0x85,
		0x22, 0xB6, 0x69, 0xCB, 0x6A, 0x01, 0x01, 0x1A, 0x1E, 0xD1, 0x7F, 0xD6,
		0x4E, 0xD0, 0x05, 0xF0, 0, 0, 0, 0}
	r := &Reader{b: b, offset: 44}
	if err := readMagazineOwner(r); err != nil {
		t.Fatal(err)
	}
	if got := r.magazines[0xF005D04E]; got != 0xF005FF58 {
		t.Errorf("magazine owner = %x, want f005ff58", got)
	}
}

func TestBulletsFor(t *testing.T) {
	var id uint64
	for k, v := range bodyDamage {
		if ItemName(k) == "F2" {
			id = k
			if v != 37 {
				t.Fatalf("F2 body damage = %d, want 37", v)
			}
		}
	}
	for _, c := range []struct{ damage, want int }{
		{37, 1}, {27, 1}, {41, 1}, // body, limb, the common 1.1
		{54, 2}, {74, 2}, {111, 3},
	} {
		if got := bulletsFor(id, c.damage); got != c.want {
			t.Errorf("bulletsFor(F2, %d) = %d, want %d", c.damage, got, c.want)
		}
	}
	if got := bulletsFor(0, 90); got != 1 {
		t.Errorf("unknown weapon: got %d, want 1", got)
	}
}
