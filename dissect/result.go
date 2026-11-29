package dissect

// MatchResult is the final score of the match, read from the header of the
// last recorded round (team scores there already include that round).
type MatchResult struct {
	// Score is each team's final score, by team index.
	Score [2]int `json:"score"`
	// ToWin is the score a team needed to win: RoundsPerMatch/2+1 in
	// regulation, plus RoundsPerMatchOvertime/2 once both teams reached
	// RoundsPerMatch/2.
	ToWin    int  `json:"toWin"`
	Overtime bool `json:"overtime"`
	// Winner is the team index with Won set, or -1 if neither has it.
	Winner int `json:"winner"`
	// EndedEarly is true when neither team reached ToWin: the match was
	// ended before it was decided on rounds (a surrender, or the replay is
	// missing its last rounds). It says nothing about which team ended it.
	EndedEarly bool `json:"endedEarly"`
}

func (m *MatchReader) Result() *MatchResult {
	var last *Reader
	for _, r := range m.rounds {
		if r != nil {
			last = r
		}
	}
	if last == nil || last.Header.RoundsPerMatch <= 0 || len(last.Header.Teams) < 2 {
		return nil
	}
	h := last.Header
	res := &MatchResult{Winner: -1}
	half := h.RoundsPerMatch / 2
	res.ToWin = half + 1
	for i := 0; i < 2; i++ {
		res.Score[i] = h.Teams[i].Score
		if h.Teams[i].Won {
			res.Winner = i
		}
	}
	if res.Score[0] >= half && res.Score[1] >= half && h.RoundsPerMatchOvertime > 0 {
		res.Overtime = true
		res.ToWin += h.RoundsPerMatchOvertime / 2
	}
	res.EndedEarly = res.Score[0] < res.ToWin && res.Score[1] < res.ToWin
	return res
}
