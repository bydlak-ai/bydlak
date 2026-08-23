package pagination

func PageCount(total, pageSize int) int {
	return total / pageSize
}
