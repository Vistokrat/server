package main

import "testing"

func TestPauseMajority(t *testing.T) {
	t.Run("tie refused", func(t *testing.T) {
		if pauseMajority(3, 6) != 0 {
			t.Fatal("a tied vote started a pause")
		}
	})
	// For two to six seats, a tie never stops play.
	for _, tc := range []struct{ seats, firstWinning int32 }{{2, 2}, {3, 2}, {4, 3}, {5, 3}, {6, 4}} {
		for yes := int32(0); yes <= tc.seats; yes++ {
			got := pauseMajority(yes, tc.seats)
			if (got != 0 && got != 1) || (got == 1) != (yes >= tc.firstWinning) {
				t.Fatalf("%d votes at %d seats: %d", yes, tc.seats, got)
			}
		}
	}
}
