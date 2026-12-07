package dissect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/xuri/excelize/v2"
)

type MatchReader struct {
	Root   *os.File
	paths  []string
	rounds []*Reader
	errs   []*RoundError // rounds that could not be read, see SkippedRounds

	queries   [][]byte
	listeners [][]func(r *Reader) error
}

func NewMatchReader(in *os.File) (m *MatchReader, err error) {
	paths, err := ListReplayFiles(in)
	if err != nil {
		return
	}
	m = &MatchReader{
		Root:   in,
		paths:  paths,
		rounds: make([]*Reader, len(paths)),
		errs:   make([]*RoundError, len(paths)),
	}
	return
}

// Listen registers a callback to be run during round Read whenever
// the pattern is found.
func (m *MatchReader) Listen(pattern []byte, callback func(r *Reader) error) {
	var i int
	for i = 0; i < len(m.queries); i++ {
		if bytes.Equal(m.queries[i], pattern) {
			m.listeners[i] = append(m.listeners[i], callback)
			return
		}
	}
	m.queries = append(m.queries, pattern)
	m.listeners = append(m.listeners, []func(reader *Reader) error{callback})
}

func (m *MatchReader) read(i int) error {
	if i < 0 || i >= len(m.paths) {
		return ErrInvalidFile
	}
	if m.rounds[i] != nil {
		return nil
	}
	if m.errs[i] != nil {
		return m.errs[i]
	}
	r, err := m.readRound(m.paths[i])
	if err != nil {
		// one retry: a round can fail once and read fine the next time (seen on a
		// machine short of memory), so only a second failure skips it
		log.Warn().Err(err).Str("file", m.paths[i]).Msg("round could not be read; retrying once")
		r, err = m.readRound(m.paths[i])
	}
	if err != nil {
		m.errs[i] = &RoundError{Index: i, Path: m.paths[i], Err: err}
		return m.errs[i]
	}
	m.rounds[i] = r
	return nil
}

// readRound reads one round file. A round whose Read failed is discarded,
// because its round end never ran and its derived data cannot be trusted.
// A panic while reading (a parser bug on an unexpected packet) is returned as
// an error, so one bad round file cannot take down the whole match.
func (m *MatchReader) readRound(path string) (r *Reader, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Error().Str("file", path).Interface("panic", p).Msg("round read panicked; skipping this round")
			r, err = nil, fmt.Errorf("dissect: panic while reading round: %v", p)
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err = NewReader(f)
	if err != nil {
		return nil, err
	}
	for q := 0; q < len(m.queries); q++ {
		for _, listener := range m.listeners[q] {
			r.Listen(m.queries[q], listener)
		}
	}
	if err := r.Read(); err != nil {
		return nil, err
	}
	return r, nil
}

// Read reads every round file. Unreadable files are skipped and reported
// in the returned *IncompleteMatchError; the readable rounds are kept.
func (m *MatchReader) Read() error {
	var skipped []*RoundError
	for i := range m.paths {
		if err := m.read(i); err != nil {
			var re *RoundError
			if !errors.As(err, &re) {
				return err
			}
			skipped = append(skipped, re)
		}
	}
	if len(skipped) > 0 {
		return &IncompleteMatchError{Skipped: skipped, Total: len(m.paths)}
	}
	return nil
}

// SkippedRounds returns the round files that could not be read, in file order.
func (m *MatchReader) SkippedRounds() []*RoundError {
	skipped := make([]*RoundError, 0)
	for _, e := range m.errs {
		if e != nil {
			skipped = append(skipped, e)
		}
	}
	return skipped
}

// SkippedRound is the JSON form of a round file that could not be read.
type SkippedRound struct {
	File  string `json:"file"`
	Index int    `json:"index"`
	Error string `json:"error"`
}

func (m *MatchReader) skippedRoundsJSON() []SkippedRound {
	var skipped []SkippedRound
	for _, e := range m.SkippedRounds() {
		skipped = append(skipped, SkippedRound{File: path.Base(e.Path), Index: e.Index, Error: e.Err.Error()})
	}
	return skipped
}

func (m *MatchReader) FirstRound() (r *Reader, err error) {
	return m.RoundAt(0)
}

func (m *MatchReader) LastRound() (r *Reader, err error) {
	return m.RoundAt(m.NumRounds() - 1)
}

func (m *MatchReader) RoundAt(i int) (r *Reader, err error) {
	if m.rounds[i] == nil {
		if err := m.read(i); err != nil {
			return nil, err
		}
	}
	return m.rounds[i], nil
}

func (m *MatchReader) NumRounds() int {
	return len(m.paths)
}

func (m *MatchReader) WriteExcel(out io.Writer) error {
	f := excelize.NewFile()
	defer f.Close()

	first, err := f.NewSheet("Match")
	if err := f.DeleteSheet("Sheet1"); err != nil {
		return err
	}
	if err != nil {
		return err
	}

	c := newExcelCompass(f, "Match")

	for i, r := range m.rounds {
		if r == nil { // a skipped round, see SkippedRounds
			continue
		}
		sheet := fmt.Sprintf("Round %d", i+1)
		_, err := f.NewSheet(sheet)
		if err != nil {
			return err
		}
		c.Sheet(sheet)

		// Conditional stats
		openingKill := r.OpeningKill()
		openingDeath := r.OpeningDeath()
		openingDeathUsername := openingDeath.Username

		if openingDeath.Type == Kill {
			openingDeathUsername = openingDeath.Target
		}

		c.Heading("Statistics")
		c.Down(1).Str("Player")
		c.Right(1).Str("Team Index")
		c.Right(1).Str("Kills")
		c.Right(1).Str("DBNOs")
		c.Right(1).Str("Revives")
		c.Right(1).Str("Died")
		c.Right(1).Str("Assists")
		c.Right(1).Str("Hs%")
		c.Right(1).Str("Headshots")
		c.Right(1).Str("1vX")
		c.Right(1).Str("Operator")

		winningTeamIndex := 0
		if r.Header.Teams[1].Won {
			winningTeamIndex = 1
		}

		for _, s := range r.PlayerStats() {
			c.Down(1).Left(10).Str(s.Username)
			c.Right(1).Int(s.TeamIndex)
			c.Right(1).Int(s.Kills)
			c.Right(1).Int(s.DBNOs)
			c.Right(1).Int(s.Revives)
			c.Right(1).Bool(s.Died)
			c.Right(1).Int(s.Assists)
			c.Right(1).Float(s.HeadshotPercentage, 3)
			c.Right(1).Int(s.Headshots)
			c.Right(1).Int(s.OneVx)
			c.Right(1).Str(s.Operator)
			log.Debug().Interface("round_player_stats", s).Send()
		}

		c.Down(2).Left(10).Heading("Round info")
		c.Down(1).Str("Name")
		c.Right(1).Str("Value")
		c.Right(1).Str("Time")
		c.Down(1).Left(2).Str("Site")
		c.Right(1).Str(r.Header.Site)
		c.Down(1).Left(1).Str("Winning team")
		c.Right(1).Str(fmt.Sprintf("%s [%d]", r.Header.Teams[winningTeamIndex].Name, winningTeamIndex))
		c.Down(1).Left(2).Str("Win condition")
		c.Right(1).Str(string(r.Header.Teams[winningTeamIndex].WinCondition))
		c.Down(1).Left(2).Str("Opening kill")
		c.Right(1).Str(openingKill.Username)
		c.Right(1).Str(openingKill.Time)
		c.Down(1).Left(3).Str("Opening death")
		c.Right(1).Str(openingDeathUsername)
		c.Right(1).Str(openingDeath.Time)

		if r.Header.GameMode == Bomb {
			var plant MatchUpdate
			var defuse MatchUpdate
			for _, update := range r.MatchFeedback {
				if update.Type == DefuserPlantComplete {
					plant = update
				} else if update.Type == DefuserDisableComplete {
					defuse = update
				}
			}
			c.Down(1).Left(2).Str("Planted at")
			if plant.Time != "" {
				c.Right(1).Str(plant.Time)
			} else {
				c.Right(1).Str("")
			}
			c.Down(1).Left(2).Str("Defused at")
			if defuse.Time != "" {
				c.Right(1).Str(defuse.Time)
			} else {
				c.Right(1).Str("")
			}
		}

		c.Down(2).Left(2).Heading("Kill/death feed")
		c.Down(1).Str("Player")
		c.Right(1).Str("Target")
		c.Right(1).Str("Time")
		c.Right(1).Str("Headshot")

		for _, a := range r.KillsAndDeaths() {
			c.Down(1).Left(3)
			if a.Type == Kill {
				c.Str(a.Username)
				c.Right(1).Str(a.Target)
			} else {
				c.Str(a.Username)
				c.Right(1).Str("")
			}
			c.Right(1).Str(a.Time)
			headshot := false
			if a.Type == Kill && *a.Headshot {
				headshot = true
			}
			c.Right(1).Bool(headshot)
		}

		c.Reset().Right(10).Heading("Trades")
		c.Down(1).Str("Player 1")
		c.Right(1).Str("Player 2")
		c.Right(1).Str("Time")
		trades := r.Trades()

		for _, trade := range trades {
			c.Down(1).Left(2).Str(trade[0].Username)
			c.Right(1).Str(trade[0].Target)
			c.Right(1).Str(trade[1].Time)
		}
	}

	c.Sheet("Match")
	c.Heading("Statistics")
	c.Down(1).Str("Player")
	c.Right(1).Str("Team Index")
	c.Right(1).Str("Rounds")
	c.Right(1).Str("Kills")
	c.Right(1).Str("DBNOs")
	c.Right(1).Str("Revives")
	c.Right(1).Str("Deaths")
	c.Right(1).Str("Assists")
	c.Right(1).Str("Hs%")
	c.Right(1).Str("Headshots")

	for _, s := range m.PlayerStats() {
		c.Down(1).Left(10).Str(s.Username)
		c.Right(1).Int(s.TeamIndex)
		c.Right(1).Int(s.Rounds)
		c.Right(1).Int(s.Kills)
		c.Right(1).Int(s.DBNOs)
		c.Right(1).Int(s.Revives)
		c.Right(1).Int(s.Deaths)
		c.Right(1).Int(s.Assists)
		c.Right(1).Float(s.HeadshotPercentage, 3)
		c.Right(1).Int(s.Headshots)
		log.Debug().Interface("match_player_stats", s).Send()
	}

	f.SetActiveSheet(first)

	return f.Write(out)
}

func (m *MatchReader) WriteJSON(out io.Writer) error {
	encoder := json.NewEncoder(out)
	return encoder.Encode(m.Data())
}

func (m *MatchReader) WriteJSONWithAnalysis(out io.Writer) error {
	type round struct {
		Header
		MatchFeedback      []MatchUpdate       `json:"matchFeedback"`
		PlayerStats        []PlayerRoundStats  `json:"stats"`
		UtilityEvents      []UtilityEvent      `json:"utilityEvents,omitempty"`
		CameraDestructions []CameraDestruction `json:"cameraDestructions,omitempty"`
		DroneDestructions  []DroneDestruction  `json:"droneDestructions,omitempty"`
		Scans              []Scan              `json:"scans,omitempty"`
		Cameras            []Camera            `json:"cameras,omitempty"`
		Effects            []Effect            `json:"effects,omitempty"`
		Reinforcements     []Reinforcement     `json:"reinforcements,omitempty"`
		Barricades         []BarricadePlace    `json:"barricades,omitempty"`
		GadgetDeployments  []GadgetDeployment  `json:"gadgetDeployments,omitempty"`
		Movements          []EntityPositions   `json:"movements,omitempty"`
		Health             []PlayerHealth      `json:"health,omitempty"`
		HealthEvents       []HealthEvent       `json:"healthEvents,omitempty"`
		HeldItems          []HeldItem          `json:"heldItems,omitempty"`
		Gadgets            []Gadget            `json:"gadgets,omitempty"`
		Reloads            []Reload            `json:"reloads,omitempty"`
		Shots              []Shot              `json:"shots,omitempty"`
		LocationEvents     []LocationEvent     `json:"locationEvents,omitempty"`
		Warnings           []ReadWarning       `json:"warnings,omitempty"`
	}
	type output struct {
		Rounds        []round            `json:"rounds"`
		PlayerStats   []PlayerMatchStats `json:"stats"`
		Result        *MatchResult       `json:"result,omitempty"`
		SkippedRounds []SkippedRound     `json:"skippedRounds,omitempty"`
		Analysis      *MatchAnalysis     `json:"analysis,omitempty"`
	}
	rounds := make([]round, 0)
	for _, r := range m.rounds {
		if r == nil { // a skipped round, see SkippedRounds
			continue
		}
		rounds = append(rounds, round{
			Header:             r.Header,
			MatchFeedback:      r.MatchFeedback,
			PlayerStats:        r.PlayerStats(),
			UtilityEvents:      r.UtilityEvents,
			CameraDestructions: r.CameraDestructions,
			DroneDestructions:  r.DroneDestructions,
			Scans:              r.Scans,
			Cameras:            r.Cameras,
			Effects:            r.Effects,
			Reinforcements:     r.Reinforcements,
			Barricades:         r.Barricades,
			GadgetDeployments:  r.GadgetDeployments,
			Movements:          r.Movements,
			Health:             r.Health,
			HealthEvents:       r.HealthEvents,
			HeldItems:          r.HeldItems,
			Gadgets:            r.Gadgets,
			Reloads:            r.Reloads,
			Shots:              r.Shots,
			LocationEvents:     r.LocationEvents,
			Warnings:           r.Warnings,
		})
	}
	encoder := json.NewEncoder(out)
	return encoder.Encode(output{
		Rounds:        rounds,
		PlayerStats:   m.PlayerStats(),
		Result:        m.Result(),
		SkippedRounds: m.skippedRoundsJSON(),
		Analysis:      AnalyzeMatch(m),
	})
}

func (m *MatchReader) Data() any {
	type round struct {
		Header
		MatchFeedback      []MatchUpdate       `json:"matchFeedback"`
		PlayerStats        []PlayerRoundStats  `json:"stats"`
		UtilityEvents      []UtilityEvent      `json:"utilityEvents,omitempty"`
		CameraDestructions []CameraDestruction `json:"cameraDestructions,omitempty"`
		DroneDestructions  []DroneDestruction  `json:"droneDestructions,omitempty"`
		Scans              []Scan              `json:"scans,omitempty"`
		Cameras            []Camera            `json:"cameras,omitempty"`
		Effects            []Effect            `json:"effects,omitempty"`
		Reinforcements     []Reinforcement     `json:"reinforcements,omitempty"`
		Barricades         []BarricadePlace    `json:"barricades,omitempty"`
		GadgetDeployments  []GadgetDeployment  `json:"gadgetDeployments,omitempty"`
		Movements          []EntityPositions   `json:"movements,omitempty"`
		Health             []PlayerHealth      `json:"health,omitempty"`
		HealthEvents       []HealthEvent       `json:"healthEvents,omitempty"`
		HeldItems          []HeldItem          `json:"heldItems,omitempty"`
		Gadgets            []Gadget            `json:"gadgets,omitempty"`
		Reloads            []Reload            `json:"reloads,omitempty"`
		Shots              []Shot              `json:"shots,omitempty"`
		LocationEvents     []LocationEvent     `json:"locationEvents,omitempty"`
		Warnings           []ReadWarning       `json:"warnings,omitempty"`
	}
	type output struct {
		Rounds        []round            `json:"rounds"`
		PlayerStats   []PlayerMatchStats `json:"stats"`
		Result        *MatchResult       `json:"result,omitempty"`
		SkippedRounds []SkippedRound     `json:"skippedRounds,omitempty"`
	}
	rounds := make([]round, 0)
	for _, r := range m.rounds {
		if r == nil { // a skipped round, see SkippedRounds
			continue
		}
		rounds = append(rounds, round{
			Header:             r.Header,
			MatchFeedback:      r.MatchFeedback,
			PlayerStats:        r.PlayerStats(),
			UtilityEvents:      r.UtilityEvents,
			CameraDestructions: r.CameraDestructions,
			DroneDestructions:  r.DroneDestructions,
			Scans:              r.Scans,
			Cameras:            r.Cameras,
			Effects:            r.Effects,
			Reinforcements:     r.Reinforcements,
			Barricades:         r.Barricades,
			GadgetDeployments:  r.GadgetDeployments,
			Movements:          r.Movements,
			Health:             r.Health,
			HealthEvents:       r.HealthEvents,
			HeldItems:          r.HeldItems,
			Gadgets:            r.Gadgets,
			Reloads:            r.Reloads,
			Shots:              r.Shots,
			LocationEvents:     r.LocationEvents,
			Warnings:           r.Warnings,
		})
	}
	return output{
		Rounds:        rounds,
		PlayerStats:   m.PlayerStats(),
		Result:        m.Result(),
		SkippedRounds: m.skippedRoundsJSON(),
	}
}

func ListReplayFiles(root *os.File) ([]string, error) {
	files, err := root.ReadDir(0)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0)
	for _, file := range files {
		name := file.Name()
		if file.Type().IsDir() || !strings.HasSuffix(name, ".rec") {
			continue
		}
		paths = append(paths, path.Join(root.Name(), name))
	}
	if len(paths) == 0 {
		return paths, ErrInvalidFolder
	}
	slices.Sort(paths)
	return paths, nil
}
