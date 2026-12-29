package main

import "testing"

func TestPairRating(t *testing.T) {
	for gap := -600; gap <= 600; gap++ {
		for place := -1; place <= 1; place++ {
			actual := ratingPair(int32(gap), int32(place))
			if actual != [...]int32{-800, 0, 800}[place+1]+int32(gap) {
				t.Fatalf("incorrect points for gap %d, outcome %d", gap, place)
			}
			if actual != -ratingPair(int32(-gap), int32(-place)) {
				t.Fatal("opposite outcomes must cancel")
			}
		}
	}
}

func TestRatingChanges(t *testing.T) {
	for _, c := range []struct {
		ratings, scores []int
		want            int
	}{
		{[]int{1200}, []int{0}, 16},
		{[]int{1200, 1200, 1200, 1200, 1200}, []int{0, 0, 0, 0, 0}, 16},
		{[]int{1200, 1200}, []int{0, 2}, 0},
		{[]int{1200}, []int{1}, 0},
		{[]int{1225}, []int{1}, 1},
		{[]int{1175}, []int{1}, -1},
		{[]int{3000}, []int{0}, 28},
		{[]int{100}, []int{0}, 4},
		{[]int{100}, []int{2}, -28},
		{[]int{900}, []int{2}, -22},
		{[]int{1700}, []int{2}, -6},
		{[]int{1700}, nil, 0},
		{[]int{3001}, []int{0}, 0},
		{nil, nil, 0},
	} {
		if got := ratingChange(1200, c.ratings, 1, c.scores); got != c.want {
			t.Fatalf("%v %v got %d want %d", c.ratings, c.scores, got, c.want)
		}
	}
	last := 0
	for i := 0; i < 4; i++ {
		win := ratingChange(1200, []int{botSkill(i)}, 1, []int{0})
		if win <= last {
			t.Fatal("stronger bot win must be worth more")
		}
		last = win
	}
	if suggestedBot(1200, 0) != 0 || suggestedBot(1200, 3) != 1 ||
		suggestedBot(1400, 10) != 2 || suggestedBot(1700, 15) != 3 {
		t.Fatal("incorrect experience threshold")
	}
}
