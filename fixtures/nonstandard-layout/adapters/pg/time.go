package pg

import (
	"time"
)

func timeFromUnix(unix int64) time.Time {
	if unix <= 0 {
		return time.Unix(0, 0).UTC()
	}
	return time.Unix(unix, 0).UTC()
}
