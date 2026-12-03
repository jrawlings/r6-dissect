package dissect

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"runtime"
	"slices"
	"sort"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/rs/zerolog/log"
)

var strSep = []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}

type Reader struct {
	b                        []byte
	offset                   int
	queries                  [][]byte
	listeners                [][]func(r *Reader) error
	time                     float64 // in seconds
	timeRaw                  string  // raw dissect format
	clock                    roundClock
	lastDefuserPlayerIndex   int
	planted                  bool
	defuserDisabling         bool
	lastDefuserTimer         float64
	readPartial              bool // reads up to the player info packets
	playersRead              int
	lastKillerFromScoreboard string
	pendingSBIDs             [][4]byte          // Y10S4+: sbIDs in header-entry order for deferred mapping
	readPlayerOrder          []int              // Y10S4+: player indices in readPlayer order
	scoreboardIDToPlayer     map[[4]byte]int    // Y10S4+: maps scoreboard entry ID to player index
	scoreboardInitialKills   map[[4]byte]uint32 // Y10S4+: cumulative kills at round start per sbID
	scoreboardFinalKills     map[int]uint32     // Y10S4+: latest cumulative kills seen per player index
	pendingDefuserPlantIdx   int                // Y10S4+: index into MatchFeedback for DefuserPlantComplete/DisableComplete with unknown player (-1 = none)
	pendingDefuserIsPlant    bool               // Y10S4+: true if pending event is plant (attacker), false if disable (defender)
	lastPlayerScores         map[int]uint32     // Y10S4+: last known score per player index (for detecting +100 plant/disable bonus)
	pendingRevives           []scoreReviveCandidate
	positionsByEntity        map[byte]*EntityPositions
	positionRawAfter         map[byte][][]byte       // raw bytes after XYZ per entity for quaternion calibration
	chunks                   []chunkSpan             // Y11S3+: tick-stamped chunks of the network stream, see ticks.go
	clockSamples             []clockSample           // Y11S3+: ticks of the timer packets
	magazines                map[uint64]uint64       // Y11S3+: magazine object -> its weapon, see shots.go
	itemEvents               []itemEvent             // Y11S3+: held and reload flags of items, see items.go
	objects                  map[uint32]*objectTrack // Y11S3+: position samples per network object
	roomEntityToPlayer       map[byte]int            // maps room entity bytes to player indices for location tracking
	roomEntityOrder          []byte                  // tracks entity bytes in first-appearance order (first 10 = players)
	inventory                *inventoryState         // Y8S1+: player inventories for loadouts
	healthToSlot             map[[4]byte][4]byte     // Y10S4+: maps a health component entity ID to its player slot entity ID
	healthSamples            []healthSample          // Y10S4+: current health values of all health components, in read order
	Header                   Header                  `json:"header"`
	MatchFeedback            []MatchUpdate           `json:"matchFeedback"`
	Warnings                 []ReadWarning           `json:"warnings,omitempty"` // listeners that failed, see ReadWarning
	UtilityEvents            []UtilityEvent          `json:"utilityEvents,omitempty"`
	CameraDestructions       []CameraDestruction     `json:"cameraDestructions,omitempty"`
	DroneDestructions        []DroneDestruction      `json:"droneDestructions,omitempty"`
	Scans                    []Scan                  `json:"scans,omitempty"`
	Cameras                  []Camera                `json:"cameras,omitempty"`
	Effects                  []Effect                `json:"effects,omitempty"`
	scoreDeltas              []scoreDelta            // small score gains, classified after the round
	extraCams                map[uint32][]uint64     // pawn -> cameras it had besides its main one
	Reinforcements           []Reinforcement         `json:"reinforcements,omitempty"`
	Barricades               []BarricadePlace        `json:"barricades,omitempty"`
	GadgetDeployments        []GadgetDeployment      `json:"gadgetDeployments,omitempty"`
	Movements                []EntityPositions       `json:"movements,omitempty"`
	Health                   []PlayerHealth          `json:"health,omitempty"`
	HealthEvents             []HealthEvent           `json:"healthEvents,omitempty"`
	HeldItems                []HeldItem              `json:"heldItems,omitempty"`
	Gadgets                  []Gadget                `json:"gadgets,omitempty"`
	Reloads                  []Reload                `json:"reloads,omitempty"`
	Shots                    []Shot                  `json:"shots,omitempty"`
	LocationEvents           []LocationEvent         `json:"locationEvents,omitempty"`
	Scoreboard               Scoreboard
}

// NewReader decompresses in using zstd and
// validates the dissect header.
func NewReader(in io.Reader) (r *Reader, err error) {
	br := bufio.NewReader(in)
	chunkedCompression, err := testFileCompression(br)
	if err != nil {
		return r, err
	}
	log.Debug().Bool("chunkedCompression (>=Y8S4)", chunkedCompression).Send()
	r = &Reader{
		readPartial:            false,
		lastDefuserPlayerIndex: -1,
		pendingDefuserPlantIdx: -1,
		scoreboardIDToPlayer:   make(map[[4]byte]int),
		scoreboardInitialKills: make(map[[4]byte]uint32),
		scoreboardFinalKills:   make(map[int]uint32),
		lastPlayerScores:       make(map[int]uint32),
		positionsByEntity:      make(map[byte]*EntityPositions),
		positionRawAfter:       make(map[byte][][]byte),
		objects:                make(map[uint32]*objectTrack),
		roomEntityToPlayer:     make(map[byte]int),
		healthToSlot:           make(map[[4]byte][4]byte),
		MatchFeedback:          make([]MatchUpdate, 0),
		UtilityEvents:          make([]UtilityEvent, 0),
		CameraDestructions:     make([]CameraDestruction, 0),
		DroneDestructions:      make([]DroneDestruction, 0),
		Reinforcements:         make([]Reinforcement, 0),
		Barricades:             make([]BarricadePlace, 0),
		GadgetDeployments:      make([]GadgetDeployment, 0),
		Movements:              make([]EntityPositions, 0),
	}
	if chunkedCompression {
		if err = r.readChunkedData(br); err != nil {
			return r, err
		}
	} else {
		if err = r.readNonChunkedData(br); err != nil {
			return r, err
		}
	}
	log.Debug().Int("size", len(r.b)).Send()
	log.Debug().Str("season", r.Header.GameVersion).Int("code", r.Header.CodeVersion).Send()
	r.Listen([]byte{0x22, 0x07, 0x94, 0x9B, 0xDC}, readPlayer)
	r.Listen([]byte{0x22, 0xA9, 0x26, 0x0B, 0xE4}, readAtkOpSwap)
	r.Listen([]byte{0xAF, 0x98, 0x99, 0xCA}, readSpawn)
	if r.Header.CodeVersion >= Y8S1 {
		r.Listen([]byte{0x1F, 0x07, 0xEF, 0xC9}, readTime)
	} else {
		r.Listen([]byte{0x1E, 0xF1, 0x11, 0xAB}, readY7Time)
	}
	r.Listen([]byte{0x59, 0x34, 0xE5, 0x8B, 0x04}, readMatchFeedback)
	r.Listen([]byte{0x22, 0xA9, 0xC8, 0x58, 0xD9}, readDefuserTimer)
	r.Listen([]byte{0xEC, 0xDA, 0x4F, 0x80}, readScoreboardScore)
	r.Listen([]byte{0x4D, 0x73, 0x7F, 0x9E}, readScoreboardAssists)
	r.Listen([]byte{0x1C, 0xD2, 0xB1, 0x9D}, readScoreboardKills)
	r.Listen([]byte{0x60, 0x73, 0x85, 0xFE}, readPosition)
	if r.Header.CodeVersion >= Y10S4 {
		r.Listen(healthLinkIndicator, readHealthLink)
		r.Listen(healthValueIndicator, readHealthValue)
	}
	r.listenLoadouts()
	r.listenItems()
	return r, err
}

func (r *Reader) readChunkedData(genericReader io.Reader) error {
	log.Debug().Msg("reading data")
	temp, err := io.ReadAll(genericReader)
	if err != nil {
		return err
	}
	r.b = temp
	log.Debug().Msg("reading header magic")
	if err := r.readHeaderMagic(); err != nil {
		return err
	}
	log.Debug().Msg("reading header")
	h, err := r.readHeader()
	r.Header = h
	if err != nil {
		return err
	}
	log.Debug().Msg("decompressing data")
	zstdMagic := []byte{0x28, 0xB5, 0x2F, 0xFD}
	zstdReader, _ := zstd.NewReader(nil)
	memoryReader := bytes.NewReader(nil)
	patternIndex := 0
	sections := 0
	data := make([]byte, 0)
	for !errors.Is(err, io.EOF) {
		for patternIndex != 4 {
			b, scanErr := r.Bytes(1)
			if errors.Is(scanErr, io.EOF) {
				err = scanErr
				break
			}
			if scanErr != nil {
				return scanErr
			}
			if b[0] == zstdMagic[patternIndex] {
				patternIndex++
			} else {
				patternIndex = 0
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		sections++
		patternIndex = 0
		memoryReader.Reset(r.b[r.offset-4:])
		tempReader := countedReader{memoryReader, 0}
		if err = zstdReader.Reset(&tempReader); err != nil {
			return err
		}
		decompressed, err := io.ReadAll(zstdReader)
		if err != nil && !(len(decompressed) > 0 && errors.Is(err, zstd.ErrMagicMismatch)) {
			return err
		}
		for _, b := range decompressed {
			data = append(data, b)
		}
		r.offset += tempReader.n
	}
	r.b = data
	r.offset = 0
	log.Debug().Int("zstd_sections", sections).Send()
	return nil
}

func (r *Reader) readNonChunkedData(genericReader io.Reader) error {
	zstdReader, err := zstd.NewReader(genericReader)
	if err != nil {
		return err
	}
	decompressed, err := io.ReadAll(zstdReader)
	if err != nil && !(len(decompressed) > 0 && errors.Is(err, zstd.ErrMagicMismatch)) {
		return err
	}
	r.b = decompressed
	if err = r.readHeaderMagic(); err != nil {
		return err
	}
	h, err := r.readHeader()
	r.Header = h
	return err
}

type match struct {
	offset        int
	listenerIndex int
}

// findQueries returns every occurrence of every query in r.b[start:end],
// ordered by offset and then by listener index (registration order).
//
// Each query is searched for on its own with bytes.Index over the whole
// range, so an occurrence is never lost to a block split or to a partial
// match of the same query that started a few bytes earlier. After an
// occurrence the search resumes past its last byte, so occurrences of one
// query never overlap. An empty query matches nothing.
func (r *Reader) findQueries(start, end int) []match {
	if start < 0 || end > len(r.b) || start >= end {
		return nil
	}
	b := r.b[start:end]
	found := make([][]match, len(r.queries))
	var wg sync.WaitGroup
	for j, query := range r.queries {
		if len(query) == 0 {
			continue
		}
		wg.Add(1)
		go func(j int, query []byte) {
			defer wg.Done()
			var out []match
			for i := 0; i <= len(b)-len(query); {
				k := bytes.Index(b[i:], query)
				if k < 0 {
					break
				}
				i += k + len(query)
				out = append(out, match{offset: start + i - 1, listenerIndex: j})
			}
			found[j] = out
		}(j, query)
	}
	wg.Wait()
	matches := slices.Concat(found...)
	slices.SortFunc(matches, func(a, b match) int {
		return cmp.Or(cmp.Compare(a.offset, b.offset), cmp.Compare(a.listenerIndex, b.listenerIndex))
	})
	return matches
}

// Read continues reading the replay past the header until the EOF.
//
// It returns an error only when the replay has no data after its header
// (ErrNoReplayData). A listener that fails is skipped for that one packet and
// recorded in Warnings; every later listener and the end-of-round work still run.
func (r *Reader) Read() error {
	if r.offset >= len(r.b) {
		// nothing after the header to scan
		return ErrNoReplayData
	}
	end := len(r.b)
	if r.readPartial {
		end /= 3
	}
	matches := r.findQueries(r.offset, end)
	if !r.readPartial {
		r.indexChunks(r.chunkMarkers(matches))
	}
	log.Debug().Int("matches", len(matches)).Msg("calling listeners")
	for _, entry := range matches {
		for _, listener := range r.listeners[entry.listenerIndex] {
			r.offset = entry.offset + 1
			n := len(r.MatchFeedback)
			if err := listener(r); err != nil {
				r.listenerFailed(entry.listenerIndex, listener, entry.offset, err)
			}
			r.stampNew(n)
			r.tickNew(n, entry.offset)
		}
	}
	if !r.readPartial {
		n := len(r.MatchFeedback)
		// before roundEnd: scoreboard kill reconciliation checks kill weapons against loadouts
		r.applyLoadouts()
		r.roundEnd()
		r.stampNew(n)
		r.detectRevivesFromScore()
		r.detectBleedouts()
		r.finalizePositions()
		r.Health = r.healthTimeline()
		r.stampExactTimes()
		r.HealthEvents = r.healthEvents()
		r.finalizeItems()
		// after finalizeItems: reads shots and held items
		r.estimateBullets()
		// after finalizeItems and finalizePositions: reads held items, aim and drone paths
		r.classifyScoreDeltas()
		r.backfillLeadingUpdates()
		// after revives are inserted, which carry the phase of their score update
		r.relabelPostPlantWithoutPlant()
		// after applyLoadouts, which it reads
		r.classifyKillWeapons()
	}
	r.b = nil
	return nil
}

// ReadPartial continues reading the replay past the header until the full player list is read.
// This information does not include dynamic data, such as attack operator swaps.
// Use ReadPartial for faster, minimal reads.
func (r *Reader) ReadPartial() error {
	r.readPartial = true
	log.Debug().Msg("using partial read")
	err := r.Read()
	r.readPartial = false
	return err
}

// Listen registers a callback to be run during Read whenever
// the pattern is found.
func (r *Reader) Listen(pattern []byte, callback func(r *Reader) error) {
	var i int
	for i = 0; i < len(r.queries); i++ {
		if bytes.Equal(r.queries[i], pattern) {
			r.listeners[i] = append(r.listeners[i], callback)
			return
		}
	}
	r.queries = append(r.queries, pattern)
	r.listeners = append(r.listeners, []func(reader *Reader) error{callback})
}

// Seek skips through the replay until the pattern is found.
func (r *Reader) Seek(pattern []byte) error {
	start := r.offset
	i := 0
	for {
		b, err := r.Bytes(1)
		if err != nil {
			if Ok(err) {
				pc, _, _, ok := runtime.Caller(1)
				details := runtime.FuncForPC(pc)
				if ok && details != nil {
					log.Warn().Int("bytes", r.offset-start).Interface("func", details.Name()).Msg("large seek")
				} else {
					log.Warn().Int("bytes", r.offset-start).Msg("large seek")
				}
			}
			return err
		}
		if b[0] != pattern[i] {
			i = 0
			continue
		}
		i++
		if i == len(pattern) {
			return nil
		}
	}
}

// Skip increases the replay offset by n bytes.
func (r *Reader) Skip(n int) error {
	r.offset += n
	if r.offset >= len(r.b) {
		return io.EOF
	}
	return nil
}

func (r *Reader) Bytes(n int) ([]byte, error) {
	if err := r.Skip(n); err != nil {
		return []byte{}, err
	}
	return r.b[r.offset-n : r.offset], nil
}

func (r *Reader) PeekBack(n int) []byte {
	start := r.offset - n
	if start < 0 {
		start = 0
	}
	return r.b[start:r.offset]
}

func (r *Reader) Int() (int, error) {
	b, err := r.Bytes(1)
	if err != nil {
		return -1, err
	}
	return int(b[0]), nil
}

func (r *Reader) String() (string, error) {
	size, err := r.Int()
	if err != nil {
		return "", err
	}
	b, err := r.Bytes(size)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (r *Reader) Uint32() (uint32, error) {
	if err := r.Skip(1); err != nil {
		return 0, err
	}
	b, err := r.Bytes(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (r *Reader) Uint64() (uint64, error) {
	if err := r.Skip(1); err != nil { // size- unnecessary since we already know the length
		return 0, err
	}
	b, err := r.Bytes(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

func (r *Reader) Write(w io.Writer) (n int, err error) {
	return w.Write(r.b)
}

func (r *Reader) Float32() (float32, error) {
	b, err := r.Bytes(4)
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(binary.LittleEndian.Uint32(b)), nil
}

func readPosition(r *Reader) error {
	obj, tick, tracked := r.objectForPosition(r.offset - len(positionMarker))
	entityID, err := r.Bytes(1)
	if err != nil {
		return err
	}
	flags, err := r.Bytes(1)
	if err != nil {
		return err
	}
	x, err := r.Float32()
	if err != nil {
		return err
	}
	y, err := r.Float32()
	if err != nil {
		return err
	}
	z, err := r.Float32()
	if err != nil {
		return err
	}
	if math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.IsNaN(float64(z)) {
		return nil
	}
	if math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0) || math.IsInf(float64(z), 0) {
		return nil
	}
	if math.Abs(float64(x)) < 0.01 && math.Abs(float64(y)) < 0.01 {
		return nil
	}
	if x < -500 || x > 500 || y < -500 || y > 500 || z < -100 || z > 100 {
		return nil
	}
	eid := entityID[0]
	// Read raw bytes after XYZ for quaternion rotation calibration (up to 100 bytes)
	rawAfter, rawErr := r.Bytes(100)
	if tracked {
		if !obj.seen {
			obj.entity = eid
			obj.seen = true
		}
		pos := PlayerPosition{X: x, Y: y, Z: z}
		if flags[0] == 0x03 && rawErr == nil {
			pos.Yaw = facingYaw(rawAfter)
		}
		obj.positions = append(obj.positions, pos)
		obj.ticks = append(obj.ticks, tick)
		obj.flags = append(obj.flags, flags[0])
		obj.raw = append(obj.raw, rawAfter)
		return nil
	}
	ep, ok := r.positionsByEntity[eid]
	if !ok {
		ep = &EntityPositions{EntityID: eid}
		r.positionsByEntity[eid] = ep
	}
	ep.Positions = append(ep.Positions, PlayerPosition{
		X: x,
		Y: y,
		Z: z,
	})
	if rawErr == nil {
		r.positionRawAfter[eid] = append(r.positionRawAfter[eid], rawAfter)
	}
	return nil
}

// chunkMarkers returns the start offsets of the position and timer packets, which
// locate the tick-stamped chunk streams.
func (r *Reader) chunkMarkers(matches []match) []int {
	var out []int
	for _, m := range matches {
		q := r.queries[m.listenerIndex]
		if bytes.Equal(q, positionMarker) || bytes.Equal(q, []byte{0x1F, 0x07, 0xEF, 0xC9}) {
			out = append(out, m.offset-len(q)+1)
		}
	}
	return out
}

func (r *Reader) finalizePositions() {
	if len(r.objects) > 0 {
		// Y11S3+: samples are filed per network object and carry ticks
		r.finalizeObjectPositions()
		r.positionRawAfter = nil
		return
	}
	candidates := make([]*EntityPositions, 0)
	for _, ep := range r.positionsByEntity {
		if len(ep.Positions) < 10 {
			continue
		}
		candidates = append(candidates, ep)
	}

	// Player entities have the lowest entity IDs, matching header order
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].EntityID < candidates[j].EntityID
	})

	playerCount := len(r.Header.Players)
	if playerCount == 0 {
		playerCount = 10
	}
	if len(candidates) > playerCount {
		candidates = candidates[:playerCount]
	}

	for i, ep := range candidates {
		if i < 5 {
			ep.Team = string(TeamRole(r.Header.Teams[0].Role))
		} else {
			ep.Team = string(TeamRole(r.Header.Teams[1].Role))
		}
		if i < len(r.Header.Players) {
			ep.Username = r.Header.Players[i].Username
		}

		// Calibrate quaternion offsets for this entity and extract yaw/pitch
		raw := r.positionRawAfter[ep.EntityID]
		quatOffsets := calibrateQuaternionOffsets(raw)
		if len(quatOffsets) > 0 {
			extractRotations(ep, quatOffsets, raw)
		}

		log.Debug().
			Uint8("entityID", ep.EntityID).
			Str("player", ep.Username).
			Str("team", ep.Team).
			Int("positions", len(ep.Positions)).
			Ints("quatOffsets", quatOffsets).
			Msg("entity_player_mapping")
		r.Movements = append(r.Movements, *ep)
	}

	// Free raw rotation data
	r.positionRawAfter = nil

	log.Debug().Int("entities", len(r.Movements)).Msg("position_tracking_complete")
}

// calibrateQuaternionOffsets finds all offsets after position XYZ where
// a unit quaternion (4 floats with magnitude ≈ 1.0) appears consistently.
// Returns offsets sorted by priority: view direction (high pitch variance) first,
// then body rotation offsets. This allows per-position fallback.
func calibrateQuaternionOffsets(rawSlices [][]byte) []int {
	if len(rawSlices) == 0 {
		return nil
	}

	type candidate struct {
		offset   int
		count    int
		pitchVar float64
	}
	threshold := len(rawSlices) / 10 // 10% minimum for entities with mixed packet formats
	if threshold < 3 {
		threshold = 3
	}

	var candidates []candidate

	for tryOff := 0; tryOff <= 84; tryOff++ {
		if tryOff+16 > 100 {
			break
		}
		quatCount := 0
		var pitchSum, pitchSqSum float64
		for _, raw := range rawSlices {
			if tryOff+16 > len(raw) {
				continue
			}
			q0 := math.Float32frombits(binary.LittleEndian.Uint32(raw[tryOff : tryOff+4]))
			q1 := math.Float32frombits(binary.LittleEndian.Uint32(raw[tryOff+4 : tryOff+8]))
			q2 := math.Float32frombits(binary.LittleEndian.Uint32(raw[tryOff+8 : tryOff+12]))
			q3 := math.Float32frombits(binary.LittleEndian.Uint32(raw[tryOff+12 : tryOff+16]))

			if math.IsNaN(float64(q0)) || math.IsInf(float64(q0), 0) ||
				math.IsNaN(float64(q1)) || math.IsInf(float64(q1), 0) ||
				math.IsNaN(float64(q2)) || math.IsInf(float64(q2), 0) ||
				math.IsNaN(float64(q3)) || math.IsInf(float64(q3), 0) {
				continue
			}

			mag := q0*q0 + q1*q1 + q2*q2 + q3*q3
			if mag > 0.95 && mag < 1.05 {
				quatCount++
				sinP := float64(2 * (q0*q2 - q3*q1))
				if sinP > 1 {
					sinP = 1
				} else if sinP < -1 {
					sinP = -1
				}
				pitch := math.Asin(sinP) * 180 / math.Pi
				pitchSum += pitch
				pitchSqSum += pitch * pitch
			}
		}
		if quatCount >= threshold {
			var pitchVar float64
			if quatCount > 1 {
				mean := pitchSum / float64(quatCount)
				pitchVar = pitchSqSum/float64(quatCount) - mean*mean
			}
			candidates = append(candidates, candidate{tryOff, quatCount, pitchVar})
		}
	}

	if len(candidates) == 0 {
		return nil
	}

	// Sort: high pitch variance first (view direction), then by count
	sort.Slice(candidates, func(i, j int) bool {
		ci, cj := candidates[i], candidates[j]
		if (ci.pitchVar > 1.0) != (cj.pitchVar > 1.0) {
			return ci.pitchVar > 1.0
		}
		return ci.count > cj.count
	})

	offsets := make([]int, len(candidates))
	for i, c := range candidates {
		offsets[i] = c.offset
	}
	return offsets
}

// extractRotations reads quaternion data from stored raw bytes and populates
// Yaw/Pitch fields on each PlayerPosition. Tries offsets in priority order
// (view direction first, then body rotation) and uses the first valid quaternion.
func extractRotations(ep *EntityPositions, quatOffsets []int, rawSlices [][]byte) {
	if len(rawSlices) != len(ep.Positions) {
		return
	}

	for i, raw := range rawSlices {
		for _, quatOffset := range quatOffsets {
			if quatOffset+16 > len(raw) {
				continue
			}
			q0 := math.Float32frombits(binary.LittleEndian.Uint32(raw[quatOffset : quatOffset+4]))
			q1 := math.Float32frombits(binary.LittleEndian.Uint32(raw[quatOffset+4 : quatOffset+8]))
			q2 := math.Float32frombits(binary.LittleEndian.Uint32(raw[quatOffset+8 : quatOffset+12]))
			q3 := math.Float32frombits(binary.LittleEndian.Uint32(raw[quatOffset+12 : quatOffset+16]))

			mag := q0*q0 + q1*q1 + q2*q2 + q3*q3
			if mag < 0.95 || mag > 1.05 {
				continue
			}

			// Quaternion to Euler: yaw (Z-axis rotation) and pitch (Y-axis rotation)
			yaw := float32(math.Atan2(float64(2*(q0*q3+q1*q2)), float64(1-2*(q2*q2+q3*q3))) * 180 / math.Pi)
			sinP := float64(2 * (q0*q2 - q3*q1))
			if sinP > 1 {
				sinP = 1
			} else if sinP < -1 {
				sinP = -1
			}
			pitch := float32(math.Asin(sinP) * 180 / math.Pi)

			if !math.IsNaN(float64(yaw)) && !math.IsNaN(float64(pitch)) {
				ep.Positions[i].Yaw = yaw
				ep.Positions[i].Pitch = pitch
				break // Use first valid quaternion (highest priority offset)
			}
		}
	}
}

// stampNew stamps match updates appended since index n that do not have a phase yet.
func (r *Reader) stampNew(n int) {
	for i := n; i < len(r.MatchFeedback); i++ {
		if r.MatchFeedback[i].Phase == "" {
			r.stamp(&r.MatchFeedback[i])
		}
	}
}
