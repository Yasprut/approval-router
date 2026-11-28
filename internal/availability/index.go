package availability

func indexPeriods(periods map[string]Period) map[string][]Period {
	index := make(map[string][]Period)
	for _, period := range periods {
		index[period.PersonID] = append(index[period.PersonID], period)
	}
	return index
}
