package main

import "testing"

func TestSearchRadiusRejectsDistantRivals(t *testing.T) {
	for _, test := range []struct{ difference, seconds, expected int32 }{
		{0, 0, 1}, {100, 0, 1}, {101, 0, 0},
		{120, 1, 1}, {121, 1, 0}, {400, 15, 1}, {401, 15, 0},
		{2900, 139, 0}, {2900, 140, 1},
	} {
		if got := searchCompatible(test.difference, test.seconds); got != test.expected {
			t.Fatalf("difference %d at %ds, got %d", test.difference, test.seconds, got)
		}
	}
}
