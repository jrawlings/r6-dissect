package dissect

import (
	"bytes"
	"encoding/binary"
	"math"
	"sort"
)

// Since Y11S3 the replay's network data is a series of chunks, each with a 12 byte
// header: [u32 tick][u32 payload length][u32 0]. The tick counter is shared by every
// stream in the file (positions, kill feed, timer), so it ties a position sample to the
// round clock even though the position stream is stored apart from the timer packets.
// The counter advances by about 143 per second of game time.

const (
	maxChunkTickStep = 2000     // largest tick step between two chunks of one stream
	maxChunkLength   = 100_000  // larger lengths are not chunk headers (real ones stay under 60 KB)
	maxTickZeroChunk = 4096     // tick-0 chunks are empty or a few bytes; longer ones are not headers
	chunkSearchBack  = 4096     // bytes searched before a marker for its chunk chain
	minChunkChain    = 8        // fewer chunks in a row are treated as a coincidence
	ticksPerSecond   = 143.0    // fallback when the timer gave too few samples
	extrapolateLimit = 15 * 143 // ticks a position may lie outside the timer samples
	minPawnRecords   = 100      // large position records an object needs to be a player
	pawnRecordLength = 500      // player objects send position records longer than this
)

type chunkSpan struct {
	start, end int // payload start and end in r.b
	tick       uint32
}

type clockSample struct {
	tick    uint32
	elapsed float64
	phase   RoundPhase
}

// objectTrack collects the position samples of one network object (Y11S3+).
type objectTrack struct {
	id         uint32
	entity     byte
	positions  []PlayerPosition
	ticks      []uint32
	raw        [][]byte
	largeCount int
	firstTick  uint32
	seen       bool
	flags      []byte // flag byte of each sample: 1 or 3 carry a real position
}

// walkChunks follows a chain of chunk headers from p.
func (r *Reader) walkChunks(p int) (spans []chunkSpan, end int) {
	var prev uint32
	for p+12 <= len(r.b) {
		tick := binary.LittleEndian.Uint32(r.b[p:])
		n := binary.LittleEndian.Uint32(r.b[p+4:])
		zero := binary.LittleEndian.Uint32(r.b[p+8:])
		// Bytes that only look like a header (tick 0 and a length like 0x01000000) would swallow
		// megabytes of real chunks and give every sample in them the tick 0.
		if zero != 0 || n > maxChunkLength || (tick == 0 && n > maxTickZeroChunk) || p+12+int(n) > len(r.b) {
			break
		}
		if len(spans) > 0 && (tick < prev || tick-prev > maxChunkTickStep) {
			break
		}
		spans = append(spans, chunkSpan{start: p + 12, end: p + 12 + int(n), tick: tick})
		prev = tick
		p += 12 + int(n)
	}
	return spans, p
}

// indexChunks finds the chunk chains that contain the given marker offsets.
func (r *Reader) indexChunks(markers []int) {
	sort.Ints(markers)
	var spans []chunkSpan
	for i := 0; i < len(markers); {
		m := markers[i]
		var best []chunkSpan
		bestEnd := -1
		for s := max(0, m-chunkSearchBack); s < m; s++ {
			// a chunk header has 4 zero bytes at s+8
			if s+12 > len(r.b) || r.b[s+8] != 0 || r.b[s+9] != 0 || r.b[s+10] != 0 || r.b[s+11] != 0 {
				continue
			}
			chain, end := r.walkChunks(s)
			if len(chain) >= minChunkChain && end > m && end > bestEnd {
				best, bestEnd = chain, end
			}
		}
		if best == nil {
			i++
			continue
		}
		spans = append(spans, best...)
		i = sort.SearchInts(markers, bestEnd)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	r.chunks = spans
}

// coverChunks adds the chunk chains around offsets that no indexed chunk contains yet.
func (r *Reader) coverChunks(offsets []int) {
	var missing []int
	for _, o := range offsets {
		if _, ok := r.tickAt(o); !ok {
			missing = append(missing, o)
		}
	}
	if len(missing) == 0 {
		return
	}
	old := r.chunks
	r.indexChunks(missing)
	r.chunks = append(r.chunks, old...)
	sort.Slice(r.chunks, func(i, j int) bool { return r.chunks[i].start < r.chunks[j].start })
}

// tickAt returns the tick of the chunk that contains offset off.
func (r *Reader) tickAt(off int) (uint32, bool) {
	i := sort.Search(len(r.chunks), func(i int) bool { return r.chunks[i].start > off }) - 1
	if i < 0 || off >= r.chunks[i].end {
		return 0, false
	}
	return r.chunks[i].tick, true
}

// noteClockSample remembers the tick of a timer packet that moved the round clock.
func (r *Reader) noteClockSample() {
	if r.chunks == nil || !r.clock.started || r.clock.tick != r.time {
		return
	}
	tick, ok := r.tickAt(r.offset)
	if !ok {
		return
	}
	e := r.elapsed()
	if n := len(r.clockSamples); n > 0 {
		last := r.clockSamples[n-1]
		if tick <= last.tick || e < last.elapsed {
			return
		}
	}
	r.clockSamples = append(r.clockSamples, clockSample{tick: tick, elapsed: e, phase: r.clock.phase})
}

// elapsedAt converts a tick to seconds since the start of the action phase, like
// MatchUpdate.ElapsedSeconds (negative during the preparation phase).
func (r *Reader) elapsedAt(tick uint32) (float64, bool) {
	s := r.clockSamples
	if len(s) == 0 {
		return 0, false
	}
	rate := ticksPerSecond
	if first, last := s[0], s[len(s)-1]; last.elapsed-first.elapsed >= 10 {
		rate = float64(last.tick-first.tick) / (last.elapsed - first.elapsed)
	}
	i := sort.Search(len(s), func(i int) bool { return s[i].tick > tick })
	switch {
	case i == 0:
		d := float64(s[0].tick - tick)
		if d > extrapolateLimit {
			return 0, false
		}
		return s[0].elapsed - d/rate, true
	case i == len(s):
		d := float64(tick - s[i-1].tick)
		if d > extrapolateLimit {
			return 0, false
		}
		return s[i-1].elapsed + d/rate, true
	}
	a, b := s[i-1], s[i]
	f := float64(tick-a.tick) / float64(b.tick-a.tick)
	return a.elapsed + f*(b.elapsed-a.elapsed), true
}

// actionStartTick is the tick of the first action-phase timer sample.
func (r *Reader) actionStartTick() (uint32, bool) {
	for _, s := range r.clockSamples {
		if s.phase != PrepPhase {
			return s.tick, true
		}
	}
	return 0, false
}

// trackObjectPosition files a position sample under its network object. It returns
// false when the packet is not inside an indexed chunk (older replays).
func (r *Reader) objectForPosition(markerStart int) (*objectTrack, uint32, bool) {
	if r.chunks == nil || markerStart < 12 {
		return nil, 0, false
	}
	tick, ok := r.tickAt(markerStart)
	if !ok {
		return nil, 0, false
	}
	id := binary.LittleEndian.Uint32(r.b[markerStart-12:])
	n := binary.LittleEndian.Uint32(r.b[markerStart-4:])
	if n < 20 || n > 100000 {
		return nil, 0, false
	}
	o, ok := r.objects[id]
	if !ok {
		o = &objectTrack{id: id, firstTick: tick}
		r.objects[id] = o
	}
	if n > pawnRecordLength {
		o.largeCount++
	}
	return o, tick, true
}

var positionMarker = []byte{0x60, 0x73, 0x85, 0xFE}

// pawnRefOffsets are the distances from the end of a player ID to the object ID of the
// player's character in the replay's player lists:
//
//	id 01 04 obj | id 01 01 obj (the recording player) | id 21 04 ff obj | id 39 04 slot team ff obj | id 39 14 slot team ff f32 f32 obj
var pawnRefOffsets = []int{2, 3, 5, 13}

// pawnForPlayer finds the player's character object from the player lists.
func (r *Reader) pawnForPlayer(id uint64, pawns map[uint32]*objectTrack) (uint32, int) {
	if id == 0 {
		return 0, 0
	}
	var needle [8]byte
	binary.LittleEndian.PutUint64(needle[:], id)
	counts := make(map[uint32]int)
	for i := 0; ; {
		k := bytes.Index(r.b[i:], needle[:])
		if k < 0 {
			break
		}
		end := i + k + 8
		for _, off := range pawnRefOffsets {
			q := end + off
			if q+16 > len(r.b) {
				break
			}
			obj := binary.LittleEndian.Uint32(r.b[q:])
			if _, ok := pawns[obj]; !ok {
				continue
			}
			if off == 13 {
				// 39 [flags with 0x10 or 0x04] slot team ff|01 f32 f32 obj: either flag
				// says the two floats are there (0x05 shows up in some rounds since Y11S4)
				if r.b[end] != 0x39 || r.b[end+1]&0x14 == 0 {
					continue
				}
			} else if b := r.b[q-1]; b != 0x04 && b != 0xFF && !(off == 2 && b == 0x01) {
				continue
			}
			// the object ID is a u64; skip position records that only follow the ID by chance
			if binary.LittleEndian.Uint32(r.b[q+4:]) != 0 || bytes.Equal(r.b[q+12:q+16], positionMarker) {
				continue
			}
			counts[obj]++
			break
		}
		i = end
	}
	var best uint32
	bestN := 0
	for obj, n := range counts {
		if n > bestN || (n == bestN && obj < best) {
			best, bestN = obj, n
		}
	}
	return best, bestN
}

// finalizeObjectPositions turns the per-object samples into player movements with
// round-clock timestamps (Y11S3+).
func (r *Reader) finalizeObjectPositions() {
	pawns := make(map[uint32]*objectTrack)
	for id, o := range r.objects {
		// a player who never leaves spawn (idle or disconnected) sends only a few positions
		// but keeps streaming large records
		if o.largeCount >= minPawnRecords && (len(o.positions) >= 10 || (len(o.positions) > 0 && o.largeCount >= 10*minPawnRecords)) {
			pawns[id] = o
		}
	}
	type claim struct {
		player int
		n      int
	}
	owner := make(map[uint32]claim)
	playerPawn := make(map[int]uint32)
	for i, p := range r.Header.Players {
		obj, n := r.pawnForPlayer(p.ID, pawns)
		if n == 0 {
			continue
		}
		if c, taken := owner[obj]; taken {
			if c.n >= n {
				continue
			}
			delete(playerPawn, c.player)
		}
		owner[obj] = claim{i, n}
		playerPawn[i] = obj
	}
	// Pair players the ID tables missed with the characters left over, team by team.
	// Defenders' characters exist from the start of the round and attackers' from the action
	// phase. A team with one unmatched player and one such character pairs them. Otherwise
	// characters with a camera are preferred (holograms and other doubles have none), a
	// character can only go to a player if it ends when they do (0-6 seconds after the kill
	// feed's down or kill of them, or within 10 seconds of the round's end if they survived), and among the possible
	// pairings the one whose cameras best agree with each player's kills and downs in the feed
	// wins, if it is clearly best. When only one player in the round is unmatched and nothing
	// fits their side, any leftover character is considered the same way.
	const survivorSlack = 10 // seconds a survivor's character may stop before the round's last sample
	cams := r.cameraObjects(pawns)
	var roundEnd uint32
	for _, o := range pawns {
		if n := len(o.ticks); n > 0 && o.ticks[n-1] > roundEnd {
			roundEnd = o.ticks[n-1]
		}
	}
	endsWith := func(o *objectTrack, name string) bool {
		n := len(o.ticks)
		if n == 0 {
			return false
		}
		last := int64(o.ticks[n-1])
		// a body can keep sending a few samples long after the kill without moving: it also
		// ends when it stops moving for good (within half a metre of where it comes to rest)
		still := last
		if m := len(o.positions); m > 0 && m <= n {
			end := o.positions[m-1]
			for i := m - 1; i >= 0; i-- {
				p := o.positions[i]
				dx, dy, dz := float64(p.X-end.X), float64(p.Y-end.Y), float64(p.Z-end.Z)
				if dx*dx+dy*dy+dz*dz > 0.25 {
					break
				}
				still = int64(o.ticks[i])
			}
		}
		gone := false
		for _, u := range r.MatchFeedback {
			if (u.Type == Kill || u.Type == DBNO) && u.Target == name && u.hasTick {
				gone = true
				if d := last - int64(u.tick); d >= 0 && d <= 6*ticksPerSecond {
					return true
				}
				// a player standing still when shot comes to rest just before the kill
				if d := still - int64(u.tick); d >= -2*ticksPerSecond && d <= 6*ticksPerSecond {
					return true
				}
			}
		}
		// a survivor standing still sends no positions, so their samples can stop a few seconds early
		return !gone && int64(roundEnd)-last <= survivorSlack*ticksPerSecond
	}
	start, haveStart := r.actionStartTick()
	unmatched := func(team int) []int {
		var out []int
		for i, p := range r.Header.Players {
			if _, mapped := playerPawn[i]; !mapped && (team < 0 || p.TeamIndex == team) {
				out = append(out, i)
			}
		}
		return out
	}
	// aimScore says how well a character's camera agrees with a player's kills and downs in the
	// feed: +1 for each one where it pointed within 20° of the victim (whose character is
	// known) just before, -1 where it pointed more than 60° away. Finishing a downed player
	// doesn't count.
	wasDowned := func(name string, tick uint32) bool {
		for _, u := range r.MatchFeedback {
			if u.Type == DBNO && u.Target == name && u.hasTick && u.tick <= tick {
				return true
			}
		}
		return false
	}
	aims := make(map[uint32][]AimSample)
	aimScore := func(id uint32, pi int) int {
		a, ok := aims[id]
		if !ok {
			if cam, has := cams[id]; has {
				a, _ = r.tracksFor(pawns[id], cam)
			}
			aims[id] = a
		}
		if len(a) == 0 {
			return 0
		}
		o := pawns[id]
		score := 0
		for _, u := range r.MatchFeedback {
			if (u.Type != Kill && u.Type != DBNO) || u.Username != r.Header.Players[pi].Username || !u.hasTick {
				continue
			}
			if u.Type == Kill && wasDowned(u.Target, u.tick) {
				continue // finishing a downed player: they lie at the killer's aim point's feet
			}
			vi := -1
			for k, p := range r.Header.Players {
				if p.Username == u.Target {
					vi = k
				}
			}
			vobj, ok := playerPawn[vi]
			if vi < 0 || !ok {
				continue
			}
			t, ok := r.elapsedAt(u.tick)
			if !ok {
				continue
			}
			t -= 0.3
			s, ok1 := nearestAim(a, t, 0.6)
			kp, ok2 := trackAt(r, o, t)
			vp, ok3 := trackAt(r, pawns[vobj], t)
			if !ok2 || !ok3 {
				continue
			}
			dx, dy, dz := float64(vp.X-kp.X), float64(vp.Y-kp.Y), float64(vp.Z-kp.Z)
			n := math.Sqrt(dx*dx + dy*dy + dz*dz)
			if n < 1 {
				continue
			}
			var off float64
			if ok1 {
				yaw, pitch := float64(s.Yaw)*math.Pi/180, float64(s.Pitch)*math.Pi/180
				dot := (math.Cos(pitch)*math.Cos(yaw)*dx + math.Cos(pitch)*math.Sin(yaw)*dy + math.Sin(pitch)*dz) / n
				off = math.Acos(math.Max(-1, math.Min(1, dot))) * 180 / math.Pi
			} else if y, ok := bodyYawAt(r, o, t, 0.6); ok {
				// the camera has a gap here: the body's facing, in the x-y plane, stands in
				b := math.Atan2(dy, dx) * 180 / math.Pi
				off = math.Abs(math.Mod(y-b+540, 360) - 180)
			} else {
				continue
			}
			switch {
			case off <= 20:
				score++
			case off > 60:
				score--
			}
		}
		return score
	}
	// hitScore says how well a character agrees with the hits a player took: +1 for each drop in
	// their health while an enemy whose character is known aimed within 15° of it. Health is
	// recorded per player, apart from characters, so this tells apart players who killed nobody.
	drops := make(map[int][]uint32)
	{
		last := make(map[int]uint32)
		seen := make(map[int]bool)
		for _, hs := range r.healthSamples {
			i := r.playerIndexByHealth(hs.health)
			if i < 0 {
				continue
			}
			if seen[i] && hs.hasTick && hs.hp < last[i] && hs.hp > 0 {
				drops[i] = append(drops[i], hs.tick)
			}
			last[i], seen[i] = hs.hp, true
		}
	}
	aimTrack := func(id uint32) []AimSample {
		a, ok := aims[id]
		if !ok {
			if cam, has := cams[id]; has {
				a, _ = r.tracksFor(pawns[id], cam)
			}
			aims[id] = a
		}
		return a
	}
	hitScore := func(id uint32, pi int) int {
		team := r.Header.Players[pi].TeamIndex
		score := 0
		for _, tk := range drops[pi] {
			t, ok := r.elapsedAt(tk)
			if !ok {
				continue
			}
			vp, ok := trackAt(r, pawns[id], t)
			if !ok {
				continue
			}
			for ei, eobj := range playerPawn {
				if r.Header.Players[ei].TeamIndex == team {
					continue
				}
				s, ok1 := nearestAim(aimTrack(eobj), t-0.1, 0.4)
				kp, ok2 := trackAt(r, pawns[eobj], t)
				if !ok1 || !ok2 {
					continue
				}
				dx, dy := float64(vp.X-kp.X), float64(vp.Y-kp.Y)
				dz := float64(vp.Z-kp.Z) + 0.3 // aim at the body, from the eye
				n := math.Sqrt(dx*dx + dy*dy + dz*dz)
				if n < 1 || n > 60 {
					continue
				}
				yaw, pitch := float64(s.Yaw)*math.Pi/180, float64(s.Pitch)*math.Pi/180
				dot := (math.Cos(pitch)*math.Cos(yaw)*dx + math.Cos(pitch)*math.Sin(yaw)*dy + math.Sin(pitch)*dz) / n
				if math.Acos(math.Max(-1, math.Min(1, dot)))*180/math.Pi <= 15 {
					score++
					break
				}
			}
		}
		return score
	}
	for pass := 0; pass < 2; pass++ { // a second pass can resolve players once others are paired
		for team := range r.Header.Teams {
			players := unmatched(team)
			if len(players) == 0 {
				continue
			}
			defending := r.Header.Teams[team].Role == Defense
			var sided, free []uint32
			for id, o := range pawns {
				if _, taken := owner[id]; taken {
					continue
				}
				free = append(free, id)
				if haveStart && (o.firstTick+ticksPerSecond*3 < start) == defending {
					sided = append(sided, id)
				}
			}
			sort.Slice(sided, func(i, j int) bool { return sided[i] < sided[j] })
			sort.Slice(free, func(i, j int) bool { return free[i] < free[j] })
			cands, strict := sided, false
			if len(cands) == 0 && len(unmatched(-1)) == 1 {
				cands, strict = free, true
			}
			// when every other team is fully paired, no leftover character can be theirs
			if len(cands) == 0 && len(unmatched(-1)) == len(players) {
				cands, strict = free, true
			}
			if len(players) == 1 && len(cands) == 1 && !strict {
				owner[cands[0]] = claim{players[0], 0}
				playerPawn[players[0]] = cands[0]
				continue
			}
			var withCam []uint32
			for _, id := range cands {
				if _, ok := cams[id]; ok {
					withCam = append(withCam, id)
				}
			}
			if len(players) > 4 || len(cands) > 6 {
				continue
			}
			// try every way to give the players distinct characters; a pairing counts only if
			// the character ends when the player does, and the best sets must beat the rest
			// on how well the cameras agree with the kill feed and the hits taken. Players
			// paired the same way in every best set are kept, even if the others tie.
			search := func(cands []uint32) map[int]uint32 {
				best, second := math.MinInt32, math.MinInt32
				var bestSets []map[int]uint32
				var try func(k int, used map[uint32]bool, set map[int]uint32, score int)
				try = func(k int, used map[uint32]bool, set map[int]uint32, score int) {
					if k == len(players) {
						if len(set) == 0 {
							return
						}
						cp := make(map[int]uint32, len(set))
						for p, id := range set {
							cp[p] = id
						}
						switch {
						case score > best:
							if best > second {
								second = best
							}
							best, bestSets = score, []map[int]uint32{cp}
						case score == best:
							bestSets = append(bestSets, cp)
						case score > second:
							second = score
						}
						return
					}
					pi := players[k]
					try(k+1, used, set, score) // leave this player unmatched
					for _, id := range cands {
						if used[id] || !endsWith(pawns[id], r.Header.Players[pi].Username) {
							continue
						}
						used[id], set[pi] = true, id
						try(k+1, used, set, score+1+aimScore(id, pi)+hitScore(id, pi))
						delete(used, id)
						delete(set, pi)
					}
				}
				try(0, map[uint32]bool{}, map[int]uint32{}, 0)
				if len(bestSets) == 0 {
					return nil
				}
				agreed := make(map[int]uint32)
				for pi, id := range bestSets[0] {
					same := true
					for _, s := range bestSets[1:] {
						if s[pi] != id {
							same = false
							break
						}
					}
					if same {
						agreed[pi] = id
					}
				}
				if len(bestSets) == 1 && best <= second {
					return nil
				}
				return agreed
			}
			// characters with a camera first (holograms and other doubles have none)
			var got map[int]uint32
			if len(withCam) > 0 {
				got = search(withCam)
			}
			if len(got) == 0 {
				got = search(cands)
			}
			for pi, id := range got {
				owner[id] = claim{pi, 0}
				playerPawn[pi] = id
			}
		}
	}

	// Some operators play a second body (Skopos's two talons): an unclaimed character whose
	// object type is rare among the round's characters and matches exactly one claimed
	// character's is that player's other body. Its samples join the player's track, and its
	// camera fills gaps in their aim.
	{
		kinds := make(map[byte]int)
		for _, o := range pawns {
			kinds[o.entity]++
		}
		common, most := byte(0), 0
		for e, n := range kinds {
			if n > most {
				common, most = e, n
			}
		}
		var ids []uint32
		for id := range pawns {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			o := pawns[id]
			if _, taken := owner[id]; taken || o.entity == common {
				continue
			}
			match, n := -1, 0
			for pi, pid := range playerPawn {
				if pawns[pid].entity == o.entity {
					match, n = pi, n+1
				}
			}
			if n != 1 {
				continue
			}
			main := pawns[playerPawn[match]]
			mergeTracks(main, o)
			owner[id] = claim{match, 0}
			if cam, ok := cams[id]; ok {
				if r.extraCams == nil {
					r.extraCams = make(map[uint32][]uint64)
				}
				r.extraCams[main.id] = append(r.extraCams[main.id], cam)
			}
		}
	}
	stamp := func(o *objectTrack) {
		for i := range o.positions {
			if e, ok := r.elapsedAt(o.ticks[i]); ok {
				t := math.Round(e*100) / 100
				o.positions[i].T = &t
			}
		}
	}
	emit := func(o *objectTrack, player int) {
		stamp(o)
		ep := EntityPositions{EntityID: o.entity, ObjectID: o.id, Positions: o.positions}
		if cam, ok := cams[o.id]; ok {
			ep.Aim, ep.Stance = r.tracksFor(o, cam)
		}
		ep.Idle = idle(ep.Positions, ep.Aim)
		if player >= 0 {
			p := r.Header.Players[player]
			ep.Username = p.Username
			if p.TeamIndex >= 0 && p.TeamIndex < len(r.Header.Teams) {
				ep.Team = string(r.Header.Teams[p.TeamIndex].Role)
			}
		}
		r.Movements = append(r.Movements, ep)
	}
	for i := range r.Header.Players {
		if obj, ok := playerPawn[i]; ok {
			emit(pawns[obj], i)
		}
	}
	// when a player could not be matched, keep the unmatched characters so their samples
	// are not lost. Otherwise they are other objects (or respawns in arcade modes).
	r.finalizeGadgets(pawns)
	if len(playerPawn) == len(r.Header.Players) {
		r.objects = nil
		return
	}
	var rest []uint32
	for id := range pawns {
		if _, taken := owner[id]; !taken {
			rest = append(rest, id)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
	for _, id := range rest {
		emit(pawns[id], -1)
	}
	r.objects = nil
}

// facingYaw reads the character's rotation, a unit quaternion (x, y, z, w) that follows
// the position in records whose flag byte is 3, and returns the direction the character
// faces as an angle in the map's x-y plane in degrees: 0 faces +x, 90 faces +y.
// Checked against kills: the killer faces the victim with a median error of about 6°.
// The quaternion only turns around the vertical axis, so there is no pitch.
func facingYaw(raw []byte) float32 {
	if len(raw) < 20 {
		return 0
	}
	f := func(i int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i:]))) }
	x, y, z, w := f(4), f(8), f(12), f(16)
	if m := x*x + y*y + z*z + w*w; m < 0.95 || m > 1.05 {
		return 0
	}
	// the model's forward axis is +y, a quarter turn from the rotation's angle
	yaw := math.Atan2(2*(w*z+x*y), 1-2*(y*y+z*z))*180/math.Pi + 90
	if yaw > 180 {
		yaw -= 360
	}
	yaw = math.Round(yaw*10) / 10
	if yaw == 0 {
		yaw = 0.1 // 0 means "no rotation" in the output
	}
	return float32(yaw)
}

// tickNew notes the chunk tick of match updates appended since index n by the packet at off.
func (r *Reader) tickNew(n, off int) {
	if r.chunks == nil {
		return
	}
	tick, ok := r.tickAt(off)
	if !ok {
		return
	}
	for i := n; i < len(r.MatchFeedback); i++ {
		r.MatchFeedback[i].tick, r.MatchFeedback[i].hasTick = tick, true
	}
}

// stampExactTimes sets T on match updates read from a tick-stamped packet.
func (r *Reader) stampExactTimes() {
	for i := range r.MatchFeedback {
		u := &r.MatchFeedback[i]
		if !u.hasTick {
			continue
		}
		if t, ok := r.elapsedAt(u.tick); ok {
			t = math.Round(t*100) / 100
			u.T = &t
		}
	}
}

// nearestAim is the aim sample closest to t, within tol seconds.
func nearestAim(a []AimSample, t, tol float64) (AimSample, bool) {
	i := sort.Search(len(a), func(i int) bool { return a[i].T >= t })
	best, bestD := -1, tol
	for _, k := range []int{i - 1, i} {
		if k >= 0 && k < len(a) {
			if d := math.Abs(a[k].T - t); d <= bestD {
				best, bestD = k, d
			}
		}
	}
	if best < 0 {
		return AimSample{}, false
	}
	return a[best], true
}

// bodyYawAt is the facing of a character's body nearest the round time t, within tol seconds.
func bodyYawAt(r *Reader, o *objectTrack, t, tol float64) (float64, bool) {
	best, bestD, found := 0.0, tol, false
	for i, p := range o.positions {
		if i >= len(o.ticks) || p.Yaw == 0 {
			continue
		}
		e, ok := r.elapsedAt(o.ticks[i])
		if !ok {
			continue
		}
		if d := math.Abs(e - t); d <= bestD {
			best, bestD, found = float64(p.Yaw), d, true
		}
	}
	return best, found
}

// trackAt is a character's position nearest the round time t, within a second.
func trackAt(r *Reader, o *objectTrack, t float64) (PlayerPosition, bool) {
	var best PlayerPosition
	bestD := 1.0
	found := false
	for i, p := range o.positions {
		if i >= len(o.ticks) {
			break
		}
		e, ok := r.elapsedAt(o.ticks[i])
		if !ok {
			continue
		}
		if d := math.Abs(e - t); d <= bestD {
			best, bestD, found = p, d, true
		}
	}
	return best, found
}

// mergeTracks adds b's samples to a, in tick order.
func mergeTracks(a, b *objectTrack) {
	type sample struct {
		p    PlayerPosition
		tick uint32
		raw  []byte
		flag byte
	}
	var all []sample
	add := func(o *objectTrack) {
		for i := range o.positions {
			s := sample{p: o.positions[i], tick: o.ticks[i]}
			if i < len(o.raw) {
				s.raw = o.raw[i]
			}
			if i < len(o.flags) {
				s.flag = o.flags[i]
			}
			all = append(all, s)
		}
	}
	add(a)
	add(b)
	sort.SliceStable(all, func(i, j int) bool { return all[i].tick < all[j].tick })
	a.positions, a.ticks, a.raw, a.flags = nil, nil, nil, nil
	for _, s := range all {
		a.positions = append(a.positions, s.p)
		a.ticks = append(a.ticks, s.tick)
		a.raw = append(a.raw, s.raw)
		a.flags = append(a.flags, s.flag)
	}
	a.largeCount += b.largeCount
	if b.firstTick < a.firstTick {
		a.firstTick = b.firstTick
	}
}
