package dissect

import "math"

type UtilityEvent struct {
	Operator      string  `json:"operator"`
	Username      string  `json:"username"`
	UtilityType   string  `json:"utilityType"`
	Action        string  `json:"action"`
	TimeInSeconds float64 `json:"time"`
}

type CameraDestruction struct {
	DestroyedBy   string  `json:"destroyedBy"`
	TimeInSeconds float64 `json:"time"`
	ObjectID      uint32  `json:"objectId,omitempty"` // the camera in cameras[] (Y11S3+)
}

type DroneDestruction struct {
	DestroyedBy   string  `json:"destroyedBy"`
	TimeInSeconds float64 `json:"time"`
}

type Reinforcement struct {
	Username      string  `json:"username"`
	TimeInSeconds float64 `json:"time"`
}

type BarricadePlace struct {
	Username      string  `json:"username"`
	TimeInSeconds float64 `json:"time"`
}

type GadgetDeployment struct {
	Username      string  `json:"username"`
	Operator      string  `json:"operator"`
	GadgetType    string  `json:"gadgetType"`
	TimeInSeconds float64 `json:"time"`
}

type PlayerPosition struct {
	X     float32 `json:"x"`
	Y     float32 `json:"y"`
	Z     float32 `json:"z"`
	Yaw   float32 `json:"yaw,omitempty"`
	Pitch float32 `json:"pitch,omitempty"`
	// T is the round clock of the sample in seconds since the start of the action phase,
	// like MatchUpdate.ElapsedSeconds (negative in the preparation phase). Y11S3+ only.
	T *float64 `json:"t,omitempty"`
}

type EntityPositions struct {
	EntityID  byte             `json:"entityId"`
	ObjectID  uint32           `json:"objectId,omitempty"` // Y11S3+: network object of the player's character
	Username  string           `json:"username,omitempty"`
	Team      string           `json:"team"`
	Positions []PlayerPosition `json:"positions"`
	// Y11S3+: where the player looked, about five times a second, and their stance changes
	Aim    []AimSample    `json:"aim,omitempty"`
	Stance []StanceChange `json:"stance,omitempty"`
	// Y11S3+: the player never left their spawn point (within idleRadius) and never moved
	// their camera, for at least idleMinSeconds: AFK or disconnected
	Idle bool `json:"idle,omitempty"`
}

const (
	idleRadius     = 2.0  // metres
	idleMinSeconds = 30.0 // seconds alive
)

// idle reports a character that stayed on its spawn point for the whole round with a
// camera that never moved.
func idle(ps []PlayerPosition, aims []AimSample) bool {
	if len(aims) > 0 {
		return false
	}
	var first, last *PlayerPosition
	for i := range ps {
		if ps[i].T == nil {
			continue
		}
		if first == nil {
			first = &ps[i]
		}
		last = &ps[i]
		if math.Hypot(float64(ps[i].X-first.X), float64(ps[i].Y-first.Y)) > idleRadius {
			return false
		}
	}
	return first != nil && *last.T-*first.T >= idleMinSeconds
}

type LocationEvent struct {
	Username      string  `json:"username,omitempty"`
	Room          string  `json:"room"`
	TimeInSeconds float64 `json:"time"`
}
