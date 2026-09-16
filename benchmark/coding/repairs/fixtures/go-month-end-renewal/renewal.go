package fixture

import "time"

func NextRenewal(at time.Time) time.Time {
	return at.AddDate(0, 1, 0)
}
