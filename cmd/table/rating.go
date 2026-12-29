package main

// Each opponent contributes one result. A larger table changes the sample
// size, not the points budget. Game scores are used only for finishing order.
func ratingChange(own int, opponents []int, ownScore int, scores []int) int {
	if len(opponents) == 0 || len(opponents) > 5 || len(scores) != len(opponents) || own < 100 || own > 3000 {
		return 0
	}
	total := 0
	for i, opponent := range opponents {
		if opponent < 100 || opponent > 3000 {
			return 0
		}
		var outcome int32
		switch {
		case ownScore > scores[i]:
			outcome = 1
		case ownScore < scores[i]:
			outcome = -1
		}
		difference := max(-600, min(600, opponent-own))
		total += int(ratingPair(int32(difference), outcome))
	}
	// Round to nearest, with ties away from zero. Swapping the two
	// players must reverse the sign, including at the half-point boundary.
	scale := 50 * len(opponents)
	if total < 0 {
		return (total - scale/2) / scale
	}
	return (total + scale/2) / scale
}

// Initial estimates, kept separate from the human leaderboard.
func botSkill(level int) int {
	return [...]int{900, 1200, 1450, 1700}[max(0, min(3, level))]
}

func suggestedBot(rating, played int) int {
	switch {
	case played < 3 || rating < 1100:
		return 0
	case rating < 1325 || played < 6:
		return 1
	case rating < 1575 || played < 12:
		return 2
	default:
		return 3
	}
}
