package fixture

func PrefixWithinBytes(s string, budget int) string {
	if budget <= 0 {
		return ""
	}
	if budget >= len(s) {
		return s
	}
	return s[:budget]
}
