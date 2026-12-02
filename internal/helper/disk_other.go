//go:build !linux

package helper

import "fmt"

func diskAvail(string) (int64, error) {
	return 0, fmt.Errorf("disk stats are only available on linux")
}
