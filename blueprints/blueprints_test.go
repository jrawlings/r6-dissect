package blueprints

import "testing"

func TestLookupAndLocate(t *testing.T) {
	m, ok := ForMap("ChaletY10", 0)
	if !ok {
		t.Fatal("Chalet not found by name")
	}
	if m2, ok := ForMap("", m.MapIDs[0]); !ok || m2 != m {
		t.Fatal("Chalet not found by id")
	}
	// Chalet's 1F bomb site (Bar / Gaming Room): defenders' median position at the end of
	// prep. On blueprint 2 the doorway between the bar and the billiards room is near (694, 670).
	f, px, py, ok := m.Locate(-7.0, -16.5, 0.0)
	if !ok || f.Name != "1F" || f.Image != "r6-maps-chalet-blueprint-2.jpg" {
		t.Fatalf("floor = %v, %v", f, ok)
	}
	if px < 654 || px > 734 || py < 630 || py > 710 {
		t.Fatalf("site lands at %.0f, %.0f, not between the bar and the billiards room", px, py)
	}
	for _, m := range All() {
		if len(m.Floors) == 0 || m.Zip == "" {
			t.Errorf("%s: incomplete calibration", m.Name)
		}
	}
}
