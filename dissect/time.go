package dissect

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"
)

// RoundPhase identifies which countdown the in-game timer is showing.
type RoundPhase string

const (
	PrepPhase      RoundPhase = "Prep"
	ActionPhase    RoundPhase = "Action"
	PostPlantPhase RoundPhase = "PostPlant"
)

// the timer restarts its countdown at every phase change (prep -> action -> defuser planted),
// so the raw timer value alone is ambiguous. We track the phase and a monotonic clock instead.
type roundClock struct {
	phase        RoundPhase
	phaseStart   float64 // timer value when the current phase started
	phaseElapsed float64 // elapsed seconds when the current phase started
	started      bool
	tick         float64 // last timer value that counted as a tick (differs from r.time after a round-end reset)
	// set after a plant until the timer shows the defuser countdown
	awaitCountdown bool
	// the last action-phase tick, and whether the clock left the action phase through a
	// timer jump (rather than a completed plant), see stampPlantComplete
	last         actionTick
	jumpedToPost bool
}

type actionTick struct {
	valid   bool
	time    float64
	timeRaw string
	elapsed float64
}

// prepPhaseMax is the longest timer value we consider to be a preparation phase countdown.
const prepPhaseMax = 60

func (r *Reader) updateClock(t float64) {
	c := &r.clock
	// when a round ends early the game sends 0 right after a higher value. That is a reset,
	// not a tick (in the post-plant phase it is the defuser timer), so events after it
	// belong to the last real tick. Natural expiry (1 -> 0) still counts.
	if c.started && t == 0 && c.tick > 1 {
		r.time = t // the reported time stays the raw timer value
		return
	}
	if c.awaitCountdown {
		if t != c.tick {
			c.phaseStart = t
			c.awaitCountdown = false
		}
		r.time = t
		c.tick = t
		return
	}
	// a lone 0 before the first countdown is a placeholder, not a countdown
	if !c.started && t == 0 {
		r.time = t
		c.tick = t
		return
	}
	// a new countdown starts with the first timer value or whenever the timer jumps up
	if !c.started || t > c.tick+1 {
		switch {
		case c.phase == ActionPhase || c.phase == PostPlantPhase:
			if c.phase == ActionPhase {
				c.jumpedToPost = true
			}
			// the only countdown after the action phase is the defuser timer
			c.phaseElapsed = r.elapsed()
			c.phase = PostPlantPhase
		case t <= prepPhaseMax:
			c.phase = PrepPhase
		default:
			c.phase = ActionPhase
			c.phaseElapsed = 0
		}
		c.phaseStart = t
		c.started = true
	}
	r.time = t
	c.tick = t
}

// startPostPlant switches the clock to the post-plant phase when the defuser was planted.
// The timer then shows the defuser countdown, which is not always an upward jump
// (e.g. when the defuser is planted with more than 45 seconds left).
func (r *Reader) startPostPlant() {
	c := &r.clock
	if !c.started || c.phase != ActionPhase {
		return
	}
	c.phaseElapsed = r.elapsed()
	c.phase = PostPlantPhase
	c.phaseStart = c.tick
	c.jumpedToPost = false
	c.awaitCountdown = true
}

// elapsed returns the seconds since the start of the action phase.
// The value is negative during the preparation phase.
func (r *Reader) elapsed() float64 {
	if r.clock.phase == PrepPhase {
		return -r.clock.tick
	}
	return r.clock.phaseElapsed + r.clock.phaseStart - r.clock.tick
}

// stamp sets the round phase and monotonic time of u to the current clock.
func (r *Reader) stamp(u *MatchUpdate) {
	if !r.clock.started {
		return
	}
	u.Phase = r.clock.phase
	u.ElapsedSeconds = r.elapsed()
}

// noteTick remembers the last action-phase tick. It runs after the raw time is set.
func (r *Reader) noteTick() {
	if r.clock.started && r.clock.phase == ActionPhase && r.clock.tick == r.time {
		r.clock.last = actionTick{true, r.time, r.timeRaw, r.elapsed()}
	}
}

// stampPlantComplete stamps a plant completion. The timer can jump up to the defuser
// countdown before the packet that completes the plant is read; the plant still happened
// at the last action-phase tick.
func (r *Reader) stampPlantComplete(u *MatchUpdate) {
	c := &r.clock
	if c.jumpedToPost && c.phase == PostPlantPhase && c.last.valid {
		u.Phase = ActionPhase
		u.Time = c.last.timeRaw
		u.TimeInSeconds = c.last.time
		u.ElapsedSeconds = c.last.elapsed
		return
	}
	r.stamp(u)
}

// backfillLeadingUpdates gives events recorded before the clock started the phase and
// elapsed time of the first stamped event, so elapsedSeconds never decreases.
func (r *Reader) backfillLeadingUpdates() {
	first := -1
	for i := range r.MatchFeedback {
		if r.MatchFeedback[i].Phase != "" {
			first = i
			break
		}
	}
	for i := 0; i < first; i++ {
		r.MatchFeedback[i].Phase = r.MatchFeedback[first].Phase
		r.MatchFeedback[i].ElapsedSeconds = r.MatchFeedback[first].ElapsedSeconds
	}
}

// relabelPostPlantWithoutPlant labels events Action when the round had no plant. Any upward
// timer jump in the action phase is read as the defuser countdown, but when the action timer
// runs out without a plant, the next countdown is the end of the round.
func (r *Reader) relabelPostPlantWithoutPlant() {
	for _, u := range r.MatchFeedback {
		if u.Type == DefuserPlantComplete {
			return
		}
	}
	for i := range r.MatchFeedback {
		if r.MatchFeedback[i].Phase == PostPlantPhase {
			r.MatchFeedback[i].Phase = ActionPhase
		}
	}
}

func readTime(r *Reader) error {
	time, err := r.Uint32()
	if err != nil {
		return err
	}
	r.updateClock(float64(time))
	r.timeRaw = fmt.Sprintf("%d:%02d", time/60, time%60)
	r.noteTick()
	r.noteClockSample()
	return nil
}

func readY7Time(r *Reader) error {
	time, err := r.String()
	if err != nil {
		return err
	}
	parts := strings.Split(time, ":")
	if len(parts) == 1 {
		seconds, err := strconv.ParseFloat(parts[0], 64)
		if err != nil {
			return err
		}
		r.updateClock(seconds)
		r.timeRaw = parts[0]
		r.noteTick()
		return nil
	}
	minutes, err := strconv.Atoi(parts[0])
	if err != nil {
		return err
	}
	seconds, err := strconv.Atoi(parts[1])
	if err != nil {
		return err
	}
	r.updateClock(float64((minutes * 60) + seconds))
	r.timeRaw = time
	r.noteTick()
	return nil
}

func (r *Reader) roundEnd() {
	log.Debug().Msg("round_end")

	planter := -1
	disabler := -1
	deaths := make(map[int]int)
	sizes := make(map[int]int)
	roles := make(map[int]TeamRole)

	for _, p := range r.Header.Players {
		sizes[p.TeamIndex] += 1
		roles[p.TeamIndex] = r.Header.Teams[p.TeamIndex].Role
	}

	if r.Header.CodeVersion >= Y9S4 {
		team0Won := r.Header.Teams[0].StartingScore < r.Header.Teams[0].Score
		r.Header.Teams[0].Won = team0Won
		r.Header.Teams[1].Won = !team0Won
	}

	if r.Header.CodeVersion >= Y10S4 {
		r.reconcileKillsFromScoreboard()
	}

	for i := range r.MatchFeedback {
		u := &r.MatchFeedback[i]
		switch u.Type {
		case Kill:
			// a target missing from the player list (e.g. a player who left before the round
			// file's player packets) is not counted rather than indexing Players[-1]
			if ti := r.PlayerIndexByUsername(u.Target); ti >= 0 {
				deaths[r.Header.Players[ti].TeamIndex]++
			} else {
				log.Debug().Str("target", u.Target).Msg("kill target not in player list")
			}
			// fix killer username
			if len(u.usernameFromScoreboard) > 0 {
				log.Debug().
					Str("original", u.Username).
					Str("corrected", u.usernameFromScoreboard).
					Str("target", u.Target).
					Msg("scoreboard_kill_correction")
				u.Username = u.usernameFromScoreboard
			}
			break
		case Death:
			if ti := r.PlayerIndexByUsername(u.Username); ti >= 0 {
				deaths[r.Header.Players[ti].TeamIndex]++
			} else {
				log.Debug().Str("username", u.Username).Msg("death player not in player list")
			}
			break
		case DefuserPlantComplete:
			planter = r.PlayerIndexByUsername(u.Username)
			break
		case DefuserDisableStart:
			disabler = r.PlayerIndexByUsername(u.Username)
			break
		case DefuserDisableComplete:
			if r.Header.CodeVersion >= Y9S4 {
				winningTeam := 0
				if r.Header.Teams[1].Won {
					winningTeam = 1
				}
				r.Header.Teams[winningTeam].WinCondition = DisabledDefuser
			} else {
				playerIdx := r.PlayerIndexByUsername(u.Username)
				if playerIdx < 0 || playerIdx >= len(r.Header.Players) {
					log.Debug().Msg("warn: defuser disable player not found")
					return
				}
				ti := r.Header.Players[playerIdx].TeamIndex
				r.Header.Teams[ti].Won = true
				r.Header.Teams[ti].WinCondition = DisabledDefuser
			}
			return
		}
	}

	if r.Header.CodeVersion >= Y9S4 && planter > -1 {
		defenseTeamIndex := -1
		for i, team := range r.Header.Teams {
			if team.Role == Defense {
				defenseTeamIndex = i
				break
			}
		}
		if defenseTeamIndex >= 0 && r.Header.Teams[defenseTeamIndex].Won {
			username := ""
			if disabler >= 0 && disabler < len(r.Header.Players) {
				username = r.Header.Players[disabler].Username
			}
			u := MatchUpdate{
				Type:          DefuserDisableComplete,
				Username:      username,
				Time:          r.timeRaw,
				TimeInSeconds: r.time,
			}
			r.stamp(&u)
			r.MatchFeedback = append(r.MatchFeedback, u)
			log.Debug().Interface("match_update", u).Msg("inferred DefuserDisableComplete")
			r.Header.Teams[defenseTeamIndex].WinCondition = DisabledDefuser
			return
		}
	}

	if planter > -1 {
		r.Header.Teams[r.Header.Players[planter].TeamIndex].Won = true
		r.Header.Teams[r.Header.Players[planter].TeamIndex].WinCondition = DefusedBomb
		return
	}

	if r.Header.CodeVersion >= Y10S4 {
		if deaths[0] == sizes[0] && sizes[0] > 0 {
			r.Header.Teams[1].Won = true
			r.Header.Teams[1].WinCondition = KilledOpponents
			return
		}
		if deaths[1] == sizes[1] && sizes[1] > 0 {
			r.Header.Teams[0].Won = true
			r.Header.Teams[0].WinCondition = KilledOpponents
			return
		}
		for i := range r.Header.Teams {
			if r.Header.Teams[i].Won && r.Header.Teams[i].WinCondition == "" {
				if r.Header.Teams[i].Role == Defense {
					r.Header.Teams[i].WinCondition = Time
				}
			}
		}
		return
	}

	if r.Header.CodeVersion >= Y9S4 {
		return
	}

	if deaths[0] == sizes[0] {
		if planter > -1 && roles[0] == Attack { // ignore attackers killed post-plant
			return
		}
		r.Header.Teams[1].Won = true
		r.Header.Teams[1].WinCondition = KilledOpponents
		return
	}
	if deaths[1] == sizes[1] {
		if planter > -1 && roles[1] == Attack { // ignore attackers killed post-plant
			return
		}
		r.Header.Teams[0].Won = true
		r.Header.Teams[0].WinCondition = KilledOpponents
		return
	}

	i := 0
	if roles[1] == Defense {
		i = 1
	}

	r.Header.Teams[i].Won = true
	r.Header.Teams[i].WinCondition = Time
}
