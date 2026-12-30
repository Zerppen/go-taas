package controller

import (
	"fmt"
	"math"
)

func intToInt32(value int, field string) (int32, error) {
	if int64(value) < math.MinInt32 ||
		int64(value) > math.MaxInt32 {
		return 0, fmt.Errorf("%s is out of int32 range: %d", field, value)
	}
	return int32(value), nil
}
