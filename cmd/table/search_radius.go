package main

func searchCompatible(x int32, y int32) int32 {
	if x <= 100+20*y {
		return 1
	} else {
		return 0
	}
}
