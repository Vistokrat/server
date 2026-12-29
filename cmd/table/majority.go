package main

func pauseMajority(x int32, y int32) int32 {
	if 2*x > y {
		return 1
	} else {
		return 0
	}
}
