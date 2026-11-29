// Package blueprints places replay positions on Ubisoft's published map blueprints.
//
// Ubisoft publishes a top-down blueprint image per floor for every map
// (https://www.ubisoft.com/en-us/game/rainbow-six/siege/game-info/maps, "download blueprints").
// The images are not included here. blueprints.json records, for each calibrated map, where to
// download them, which image shows which floor, the height range of each floor, and the
// transform from replay coordinates (the x, y, z of movement samples) to pixels in those images.
//
// The transforms were fitted to Y11S3 replays by matching defenders' positions on each floor to
// that floor's building outline, and checked by placing each bomb site in its rooms.
package blueprints

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed blueprints.json
var raw []byte

// Floor is one level of a map and the blueprint image that shows it.
type Floor struct {
	Name  string  `json:"name"` // "B", "1F", "2F", "3F"
	ZMin  float64 `json:"zMin"` // a sample belongs to this floor when ZMin <= z < ZMax
	ZMax  float64 `json:"zMax"`
	Image string  `json:"image"` // file name inside the map's zip
}

// Map is the calibration for one map.
type Map struct {
	Name     string   `json:"name"`
	MapNames []string `json:"mapNames"` // map names as replays report them, e.g. "ChaletY10"
	MapIDs   []uint64 `json:"mapIds"`
	Zip      string   `json:"zip"` // Ubisoft download of the blueprint images
	// ImageSize is the width and height in pixels of the images the transform applies to.
	ImageSize [2]int `json:"imageSize"`
	// WorldToImage maps replay (x, y) to image (px, py):
	// px = a*x + b*y + c, py = d*x + e*y + f, as [[a, b, c], [d, e, f]].
	WorldToImage [2][3]float64 `json:"worldToImage"`
	Floors       []Floor       `json:"floors"`
	// FitScore is the overlap between the fitted positions and the building (0-1).
	FitScore float64 `json:"fitScore"`
}

type file struct {
	Maps []Map `json:"maps"`
}

var maps []Map

func init() {
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		panic("blueprints: " + err.Error())
	}
	maps = f.Maps
}

// All returns every calibrated map.
func All() []Map { return maps }

// ForMap finds the calibration for a replay's map by its id or name ("ChaletY10" or "Chalet").
func ForMap(name string, id uint64) (*Map, bool) {
	for i := range maps {
		m := &maps[i]
		for _, v := range m.MapIDs {
			if id != 0 && v == id {
				return m, true
			}
		}
	}
	for i := range maps {
		m := &maps[i]
		if strings.EqualFold(m.Name, name) {
			return m, true
		}
		for _, n := range m.MapNames {
			if strings.EqualFold(n, name) {
				return m, true
			}
		}
	}
	return nil, false
}

// ToImage converts replay (x, y) to pixels in the map's blueprint images.
func (m *Map) ToImage(x, y float64) (px, py float64) {
	a := m.WorldToImage
	return a[0][0]*x + a[0][1]*y + a[0][2], a[1][0]*x + a[1][1]*y + a[1][2]
}

// FloorAt is the floor a height belongs to, if any.
func (m *Map) FloorAt(z float64) (*Floor, bool) {
	for i := range m.Floors {
		if f := &m.Floors[i]; z >= f.ZMin && z < f.ZMax {
			return f, true
		}
	}
	return nil, false
}

// Locate places a replay position on a blueprint: the floor (and so the image) it is on, and
// the pixel. ok is false when the height is outside every calibrated floor (roofs, for example).
func (m *Map) Locate(x, y, z float64) (floor *Floor, px, py float64, ok bool) {
	f, ok := m.FloorAt(z)
	if !ok {
		return nil, 0, 0, false
	}
	px, py = m.ToImage(x, y)
	return f, px, py, true
}
